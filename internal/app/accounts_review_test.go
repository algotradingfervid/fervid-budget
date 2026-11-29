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

const (
	amPassword  = "ManagerPass123"
	accPassword = "AccountsPass123"
)

type reviewAppFixture struct {
	s                  *appTestServer
	requester, am, acc store.User
	approverID, headID int64
	vendorID, id       int64 // id: ₹1,00,000 vendor invoice waiting in Accounts review
}

func newReviewAppFixture(t *testing.T) reviewAppFixture {
	t.Helper()
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Review")
	if err := s.st.SetAppSetting(s.ctx, admin, store.SettingAccountsReview, "1"); err != nil {
		t.Fatal(err)
	}
	requester := s.seedRequester("sneha@example.test", "Sneha Pillai", "RequesterPass123")
	approverID := seedSecondApprover(t, s)
	am := s.seedRoleUser("priya@example.test", "Priya Nair", amPassword, "Accounts Manager")
	acc := s.seedRoleUser("lakshmi@example.test", "Lakshmi Iyer", accPassword, "Accounts")
	vendorID := s.seedVendor(store.VendorInput{Name: "Sundaram Electricals Pvt Ltd", VendorType: "company", Status: "active", TDSSection: "194C", TDSRate: "2"})
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(141), "status": "accounts_review", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, headID), "head_id": headID, "amount": int64(10000000),
		"purpose": "Panel wiring", "short_title": "Panel wiring, Block C", "vendor_id": vendorID, "vendor_payee": "",
		"invoice_no": "INV-7781", "requester_id": requester.ID, "manager_id": approverID,
		"approved_amount": int64(10000000), "approved_by": approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	return reviewAppFixture{s: s, requester: requester, am: am, acc: acc, approverID: approverID, headID: headID, vendorID: vendorID, id: id}
}

func (f reviewAppFixture) path(suffix string) string {
	return fmt.Sprintf("/requests/%d/%s", f.id, suffix)
}

func TestAccountsReviewRoutePermissions(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.acc.Email, accPassword)
	for _, path := range []string{"/accounts-review", f.path("accounts-review"), f.path("deductions/row")} {
		resp := s.request(http.MethodGet, path, nil, "")
		requireStatus(t, resp, http.StatusForbidden)
		resp.Body.Close()
	}
	for _, path := range []string{f.path("accounts-approve"), f.path("accounts-send-back")} {
		resp := s.postForm(path, url.Values{})
		requireStatus(t, resp, http.StatusForbidden)
		resp.Body.Close()
	}
	mustNotContain(t, "plain Accounts nav", s.get("/accounts-queue"), `href="/accounts-review"`)

	s.login(f.am.Email, amPassword)
	for _, path := range []string{"/accounts-review", f.path("accounts-review"), f.path("deductions/row")} {
		resp := s.request(http.MethodGet, path, nil, "")
		requireStatus(t, resp, http.StatusOK)
		resp.Body.Close()
	}
}

func TestAccountsReviewListRenders(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	page := s.get("/accounts-review")
	mustContain(t, "review list", page,
		"<h1>Accounts review</h1>", "Approved by management, waiting for your check, deductions and assignment.",
		requestNumber(141), "Sneha Pillai", "Sundaram Electricals Pvt Ltd", "Kavita Rao", f.path("accounts-review"),
		`href="/accounts-review"`)
	nav := between(t, page, `href="/accounts-review"`, "</a>")
	mustContain(t, "nav badge", nav, "Accounts review", ">1<")
}

func TestAccountsReviewPanelPrefillsVendorTDS(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	mustContain(t, "review panel", page,
		"Check before you approve", "<legend>Deductions", "Suggested from the vendor master: 194C at 2% of ₹1,00,000.00. Change it if this invoice is different.",
		`value="194C"`, `value="2,000"`, "Net to transfer", "₹98,000.00", "Only active people who can record payments and see this request are listed.",
		"Lakshmi Iyer", "Approve &amp; assign", "Send back", "Waiting on you · approved by Kavita Rao")
	// The request page offers the review to the Accounts Manager.
	mustContain(t, "request page", s.get(fmt.Sprintf("/requests/%d", f.id)), f.path("accounts-review"))
}

func (f reviewAppFixture) approveForm(t *testing.T, amount string) url.Values {
	t.Helper()
	page := f.s.get(f.path("accounts-review"))
	return url.Values{
		"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)}, "note": {"Pay before Friday — vendor is holding delivery."},
		"deductions": {"deduct"}, "ded_kind": {"tds"}, "ded_section": {"194C"}, "ded_rate": {"2"}, "ded_amount": {amount}, "ded_note": {""},
	}
}

func TestAccountsApproveBadDeductionReRendersInline(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	resp := s.postForm(f.path("accounts-approve"), f.approveForm(t, "1,00,000"))
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400\n%s", resp.StatusCode, firstLines(body))
	}
	mustContain(t, "refused review", body, "Net to transfer must be more than ₹0",
		"The deductions add up to ₹1,00,000.00, the whole approved amount. Correct the amount to approve.",
		`value="1,00,000"`, `aria-invalid="true"`)
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("status = %q", got)
	}
	resp = s.postForm(f.path("accounts-approve"), f.approveForm(t, "-5"))
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "negative", body, "A deduction can&#39;t be negative.")
	form := f.approveForm(t, "2,000")
	form.Del("assignee_id")
	resp = s.postForm(f.path("accounts-approve"), form)
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "no assignee", body, "Choose who will pay it.")
}

func TestAccountsApproveRedirectsWithNoticeAndAssigns(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	resp := s.postForm(f.path("accounts-approve"), f.approveForm(t, "2,000"))
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "/accounts-review?assigned=") {
		t.Fatalf("redirect = %q", loc)
	}
	mustContain(t, "notice", s.get(loc), requestNumber(141)+" is approved for payment and assigned to Lakshmi Iyer.")
	if got := requestStatusApp(t, s, f.id); got != "processing" {
		t.Fatalf("status = %q", got)
	}
	if !hasEvent(notificationTitles(t, s, f.acc.ID), "request_assigned") {
		t.Errorf("the assignee was not told")
	}
	thread := s.get(fmt.Sprintf("/requests/%d", f.id))
	mustContain(t, "history", thread, "Priya Nair approved it for payment with TDS ₹2,000.00 (194C) and assigned it to Lakshmi Iyer")

	// The colleague's "Assigned to me" tab.
	s.login(f.acc.Email, accPassword)
	queue := s.get("/accounts-queue")
	mustContain(t, "assigned to me", queue, "Assigned to me", "Net to transfer", "Assigned by", "₹98,000.00",
		"of ₹1,00,000.00 · TDS ₹2,000.00", "Pay before Friday — vendor is holding delivery.", "Priya Nair", "Record payment")
}

func TestAccountsSendBackNeedsAComment(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	rev := requestRevisionFromPage(t, page)
	mustContain(t, "send-back window", page, "Send back to Kavita Rao?", "What needs fixing",
		"It goes back to <b>Awaiting approval</b> with Kavita Rao, and Sneha Pillai is told.")
	resp := s.postForm(f.path("accounts-send-back"), url.Values{"revision": {rev}, "comment": {""}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "empty comment", body, "Write what needs fixing. Kavita Rao and Sneha Pillai will read it.")
	resp = s.postForm(f.path("accounts-send-back"), url.Values{"revision": {rev}, "comment": {"Invoice is for Block D, not C"}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := requestStatusApp(t, s, f.id); got != "pending" {
		t.Fatalf("status = %q", got)
	}
	if !hasEvent(notificationTitles(t, s, f.approverID), "request_sent_back") {
		t.Errorf("the approver was not told")
	}
}

func TestManagerApprovalGoesToAccountsReview(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	pending := s.seedPendingRequest(150, f.requester.ID, f.approverID, f.headID, 500000)
	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(fmt.Sprintf("/requests/%d", pending))
	resp := s.postForm(fmt.Sprintf("/requests/%d/approve", pending), url.Values{"approved_amount": {"5,000"}, "revision": {requestRevisionFromPage(t, page)}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := requestStatusApp(t, s, pending); got != "accounts_review" {
		t.Fatalf("status = %q", got)
	}
	s.login(f.am.Email, amPassword)
	mustContain(t, "review list", s.get("/accounts-review"), requestNumber(150))
}

// An urgent request on a verbal approval waits for the Accounts Manager, who
// takes it, sets its deductions and assigns it in one step (spec §7.4).
func TestAccountsManagerAssignsAVerbalApproval(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(158), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(18500000),
		"purpose": "Generator repair", "short_title": "Generator alternator repair", "vendor_payee": "Shakti Power Systems",
		"requester_id": f.requester.ID, "manager_id": f.approverID, "urgent": 1, "urgency_reason": "Generator down",
		"submitted_at": sqlNow, "verbal_how": "phone", "verbal_on": time.Now().Format("2006-01-02"), "verbal_note": "on call", "verbal_recorded_by": f.requester.ID,
	})
	s.login(f.am.Email, amPassword)
	mustContain(t, "review list", s.get("/accounts-review"), requestNumber(158), "Verbal approval")
	page := s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	mustContain(t, "verbal review", page, "checked this verbal approval", `name="checked"`)
	form := url.Values{"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)},
		"deductions": {"deduct"}, "ded_kind": {"tds"}, "ded_section": {"194C"}, "ded_rate": {""}, "ded_amount": {"3,700"}, "ded_note": {""}}
	resp := s.postForm(fmt.Sprintf("/requests/%d/accounts-approve", id), form)
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "unticked", body, "checked this verbal approval")
	form.Set("checked", "on")
	resp = s.postForm(fmt.Sprintf("/requests/%d/accounts-approve", id), form)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	req, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "processing" || !req.PaidOnVerbal || req.ProcessingBy == nil || *req.ProcessingBy != f.acc.ID {
		t.Fatalf("after verbal assign: status %q verbal %v holder %v", req.Status, req.PaidOnVerbal, req.ProcessingBy)
	}
	if ds, _ := s.st.RequestDeductions(s.ctx, id); len(ds) != 1 || ds[0].Amount != 370000 {
		t.Fatalf("verbal deductions = %+v", ds)
	}
}
