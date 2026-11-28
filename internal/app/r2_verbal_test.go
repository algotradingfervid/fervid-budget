package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// Round-2 VERBAL fixes on the screens: DAT-05 and DAT-02 (ruling R2-5),
// DAT-04 and INP-08.

// r2VerbalEditAmount has the requester change the request's amount, as the
// edit form would.
func r2VerbalEditAmount(t *testing.T, s *appTestServer, requester store.User, id, amount int64) {
	t.Helper()
	r, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	vendorID := int64(0)
	if r.VendorID != nil {
		vendorID = *r.VendorID
	}
	in := store.RequestInput{Treatment: r.Treatment, Type: r.Type, ProjectID: *r.ProjectID, HeadID: *r.HeadID, VendorID: vendorID,
		VendorPayee: r.VendorPayee, ShortTitle: r.ShortTitle, Amount: amount, Purpose: r.Purpose, InvoiceNo: r.InvoiceNo,
		InvoiceDate: r.InvoiceDate, Urgent: r.Urgent, UrgencyReason: r.UrgencyReason, ManagerID: r.ManagerID}
	if err := s.st.UpdateRequest(s.ctx, requester, id, in); err != nil {
		t.Fatal(err)
	}
}

// DAT-05 (t08): the requester raises the amount after Accounts opened the
// confirm window. Confirming the old window pays nothing and shows, on the
// same window, what the request asks for now; confirming that pays it.
func TestR2VerbalStaleConfirmWindowIsRefusedOnTheWindow(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	vendorID := s.seedVendor(store.VendorInput{Name: "Shakti Power Systems", VendorType: "company", Status: "active"})
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET amount=100000, vendor_id=?, vendor_payee='', invoice_no='INV-1', invoice_date='2026-07-01',
		verbal_how='', verbal_on=NULL, verbal_note='', verbal_recorded_by=NULL WHERE id=?`, vendorID, f.id); err != nil {
		t.Fatal(err)
	}
	s.login(f.accountant.Email, verbalAccountantPassword)
	path := fmt.Sprintf("/requests/%d/pay-verbal", f.id)
	sheet := s.get(path)
	mustContain(t, "sheet", sheet, "₹1,000.00")
	shown := requestRevisionFromPage(t, sheet)

	r2VerbalEditAmount(t, s, f.requester, f.id, 90000000)

	day := time.Now().Format("2006-01-02")
	form := url.Values{"checked": {"on"}, "verbal_how": {"phone"}, "verbal_on": {day}, "verbal_note": {"OK on phone for 1,000"}, "revision": {shown}}
	resp := s.postForm(path, form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("stale confirm: status = %d, want 400\n%s", resp.StatusCode, firstLines(body))
	}
	mustContain(t, "refused window", body, "This request changed after you opened it. Nothing was paid.", "₹9,00,000.00",
		`value="OK on phone for 1,000"`)
	if got := requestStatusApp(t, s, f.id); got != "pending" {
		t.Fatalf("status = %q after a stale confirm, want pending", got)
	}
	// Positive control: the window as shown again pays the new amount.
	form.Set("revision", requestRevisionFromPage(t, body))
	resp = s.postForm(path, form)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	req, err := s.st.Request(s.ctx, f.id)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "processing" || req.ApprovedAmount == nil || *req.ApprovedAmount != 90000000 {
		t.Fatalf("after the fresh confirm: status %q approved %v", req.Status, req.ApprovedAmount)
	}
}

// DAT-02 (t02): the Accounts Manager's review page was open when an edit
// voided the verbal approval. The pay-out is refused, and the sentence is
// shown on the request page, not an error page.
func TestR2VerbalAMPayoutAfterTheVerbalApprovalWasVoided(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='pending', approved_amount=NULL, approved_by=NULL, approved_at=NULL, urgent=1, urgency_reason='Site stops tomorrow',
		invoice_date='2026-07-01', verbal_how='phone', verbal_on=date('now','localtime'), verbal_note='yes on call', verbal_recorded_by=? WHERE id=?`, f.requester.ID, f.id); err != nil {
		t.Fatal(err)
	}
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	mustContain(t, "verbal review page", page, "I've checked this verbal approval")
	form := url.Values{"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)}, "deductions": {"none"}, "checked": {"on"}}

	r2VerbalEditAmount(t, s, f.requester, f.id, 12000000)

	resp := s.postForm(f.path("accounts-approve"), form)
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusConflict)
	mustContain(t, "request page", body, `class="alert error"`, "This request changed after you opened it.", requestNumber(141))
	mustNotContain(t, "request page", body, "error-state")
	if got := requestStatusApp(t, s, f.id); got != "pending" {
		t.Fatalf("status = %q, want pending", got)
	}
}

// INP-08: a deduction rate that is not a percentage is refused on the review
// page, with the typed value kept and its field marked.
func TestR2VerbalReviewRefusesAWordRate(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	form := f.approveForm(t, "2,000")
	form.Set("ded_rate", "five hundred")
	resp := s.postForm(f.path("accounts-approve"), form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400\n%s", resp.StatusCode, firstLines(body))
	}
	mustContain(t, "refused rate", body, "Write each deduction&#39;s rate as a percentage from 0 to 100, such as 2 or 1.5.",
		`value="five hundred" inputmode="decimal" class="bad" aria-invalid="true"`)
	mustNotContain(t, "net block", body, "at five hundred%")
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("status = %q", got)
	}
	// Positive control: "2%" is a percentage.
	form = f.approveForm(t, "2,000")
	form.Set("ded_rate", "2%")
	requireStatus(t, s.postForm(f.path("accounts-approve"), form), http.StatusSeeOther)
	if ds, err := s.st.RequestDeductions(s.ctx, f.id); err != nil || len(ds) != 1 || ds[0].Rate != "2" {
		t.Fatalf("saved lines = %+v, %v", ds, err)
	}
}

// DAT-04 (t04): on a second review the history's net is of the unpaid
// balance, not of the whole approved amount.
func TestR2VerbalSecondReviewNetIsOfTheUnpaidBalance(t *testing.T) {
	after := `{"Amount":5000000,"ApprovedAmount":5000000,"PaidAmount":2100000,"Deductions":[{"Kind":"tds","Amount":50000}]}`
	if got, want := accountsApproveBody(store.AuditEntry{AfterJSON: after}), "Net to transfer ₹28,500.00."; got != want {
		t.Errorf("second review body = %q, want %q", got, want)
	}
	first := `{"Amount":5000000,"ApprovedAmount":5000000,"PaidAmount":0,"Deductions":[{"Kind":"tds","Amount":100000}]}`
	if got, want := accountsApproveBody(store.AuditEntry{AfterJSON: first}), "Net to transfer ₹49,000.00."; !strings.HasPrefix(got, want) {
		t.Errorf("first review body = %q, want %q", got, want)
	}
}
