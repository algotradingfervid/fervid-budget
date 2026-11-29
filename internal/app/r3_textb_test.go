package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"fervidbudget/internal/store"
)

// r3TextBDeductionForm is the fixture's review form with n ₹0.01 TDS lines.
func r3TextBDeductionForm(t *testing.T, f reviewAppFixture, n int) url.Values {
	t.Helper()
	form := f.approveForm(t, "0.01")
	for _, k := range []string{"ded_kind", "ded_section", "ded_rate", "ded_amount", "ded_note"} {
		form.Del(k)
	}
	for range n {
		form.Add("ded_kind", "tds")
		form.Add("ded_section", "194C")
		form.Add("ded_rate", "")
		form.Add("ded_amount", "0.01")
		form.Add("ded_note", "")
	}
	return form
}

// R3-15 (INP-08): an approval with more than 50 deduction lines is refused
// with a sentence on the review form, and nothing is saved.
func TestR3TextBDeductionLinesAreCapped(t *testing.T) {
	f := newReviewAppFixture(t)
	f.s.login(f.am.Email, amPassword)
	resp := f.s.postForm(f.path("accounts-approve"), r3TextBDeductionForm(t, f, maxDeductionLines+1))
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "refused review", strings.ToLower(body), "at most 50 deduction lines")
	req, err := f.s.st.Request(f.s.ctx, f.id)
	if err != nil || req.Status != "accounts_review" {
		t.Fatalf("status = %q (%v), want still in Accounts review", req.Status, err)
	}
}

// Positive control: exactly 50 lines approve.
func TestR3TextBFiftyDeductionLinesApprove(t *testing.T) {
	f := newReviewAppFixture(t)
	f.s.login(f.am.Email, amPassword)
	resp := f.s.postForm(f.path("accounts-approve"), r3TextBDeductionForm(t, f, maxDeductionLines))
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusSeeOther)
	ds, err := f.s.st.RequestDeductions(f.s.ctx, f.id)
	if err != nil || len(ds) != maxDeductionLines {
		t.Fatalf("%d deduction lines saved (%v), want 50\n%s", len(ds), err, firstLines(body))
	}
}

// R3-15 (INP-07): a stored attachment name is at most 255 characters, keeps
// its extension, and has no bidi controls.
func TestR3TextBAttachmentNameIsCappedAndCleaned(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"\u202egnp.exe.png", "gnp.exe.png"},
		{"in\u2066voi\u2069ce\u200f.pdf", "invoice.pdf"},
		{strings.Repeat("क", 20000) + ".pdf", strings.Repeat("क", 251) + ".pdf"},
		{strings.Repeat("r", 300), strings.Repeat("r", 255)},
		{"plain name.pdf", "plain name.pdf"}, // positive control
		{strings.Repeat("文", 82) + ".pdf", strings.Repeat("文", 82) + ".pdf"},
	} {
		got := attachmentName(tc.in)
		if got != tc.want {
			t.Errorf("attachmentName(%.40q) = %.40q (%d characters), want %.40q", tc.in, got, utf8.RuneCountInString(got), tc.want)
		}
		if n := utf8.RuneCountInString(got); n > 255 {
			t.Errorf("attachmentName(%.40q) has %d characters", tc.in, n)
		}
	}
}

// R3-15 (INP-07): end to end, an upload with a 20,000-character name is
// stored under a capped name, and its download header stays small.
func TestR3TextBLongAttachmentNameUpload(t *testing.T) {
	s := newAppTestServer(t)
	_, head := s.seedHead("Long filenames")
	manager := seedSecondApprover(t, s)
	requester := s.seedRequester("r3-textb@example.test", "Filename requester", "RequesterPass123")
	s.login(requester.Email, "RequesterPass123")
	fields := url.Values{"csrf": {s.csrf()}, "type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Long filename"}, "project_id": {"1"}, "head_id": {strconvFormat(head)}, "amount": {"23.45"}, "purpose": {"Cap the filename"}, "expense_date": {"2026-07-17"}, "manager_id": {strconvFormat(manager)}}
	body, ct := attachmentMultipart(t, fields, "\u202e"+strings.Repeat("क", 20000)+".pdf", []byte(validTestPDF))
	requireStatus(t, s.request(http.MethodPost, "/requests", body, ct), http.StatusSeeOther)
	requests, err := s.st.ListRequests(s.ctx, store.RequestListOptions{Scope: "own", ViewerID: requester.ID})
	if err != nil || len(requests) != 1 {
		t.Fatalf("created request: %v %v", requests, err)
	}
	atts, err := s.st.RequestAttachments(s.ctx, requests[0].ID)
	if err != nil || len(atts) != 1 {
		t.Fatalf("attachments: %v %v", atts, err)
	}
	if want := strings.Repeat("क", 251) + ".pdf"; atts[0].OriginalName != want {
		t.Fatalf("stored name has %d characters, want the capped name", utf8.RuneCountInString(atts[0].OriginalName))
	}
	resp := s.request(http.MethodGet, fmt.Sprintf("/requests/%d/attachments/%d", requests[0].ID, atts[0].ID), nil, "")
	requireStatus(t, resp, http.StatusOK)
	if n := len(resp.Header.Get("Content-Disposition")); n > 8192 {
		t.Fatalf("Content-Disposition is %d bytes", n)
	}
}

// R3 review: a refused form names the file it dropped by the same cleaned,
// capped name an upload is stored under.
func TestR3TextBDroppedAttachmentNameIsCleaned(t *testing.T) {
	s := newAppTestServer(t)
	_, head := s.seedHead("Dropped filename")
	manager := seedSecondApprover(t, s)
	requester := s.seedRequester("r3-textb-drop@example.test", "Dropped requester", "RequesterPass123")
	s.login(requester.Email, "RequesterPass123")
	fields := url.Values{"csrf": {s.csrf()}, "type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Dropped file"}, "project_id": {"1"}, "head_id": {strconvFormat(head)}, "amount": {"23.45"}, "purpose": {""}, "expense_date": {"2026-07-17"}, "manager_id": {strconvFormat(manager)}}
	body, ct := attachmentMultipart(t, fields, "\u202e"+strings.Repeat("क", 300)+".pdf", []byte(validTestPDF))
	resp := s.request(http.MethodPost, "/requests", body, ct)
	requireStatus(t, resp, http.StatusBadRequest)
	page := responseBody(t, resp)
	mustContain(t, "refused form", page, "“"+strings.Repeat("क", 251)+".pdf” was not saved")
	mustNotContain(t, "refused form", page, "\u202e", strings.Repeat("क", 252))
}

// R3 review: a stored twin vendor is refused, naming the other vendor,
// before the deactivation question is asked.
func TestR3TextBTwinVendorDeactivationIsRefusedFirst(t *testing.T) {
	s := newAppTestServer(t)
	var ids []int64
	for _, name := range []string{"Acme ₹ Traders", "Acme\u00a0₹ Traders"} {
		res, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO vendors(name,name_key,vendor_type,status) VALUES(?,?,'company','active')`, name, store.NameKey(name))
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		ids = append(ids, id)
	}
	s.loginAdmin()
	form := url.Values{"name": {"Acme ₹ Traders"}, "vendor_type": {"company"}, "status": {"inactive"}, "city": {"Pune"}}
	resp := s.postForm(fmt.Sprintf("/vendors/%d", ids[1]), form)
	requireStatus(t, resp, http.StatusBadRequest)
	page := responseBody(t, resp)
	mustContain(t, "twin deactivation", page, "Another vendor, Acme ₹ Traders, already has this name. Rename one of them.", `value="Pune"`)
	mustNotContain(t, "twin deactivation", page, "Deactivate anyway", `name="confirm"`)

	// Positive control: renamed, the same deactivation asks to confirm.
	form.Set("name", "Acme ₹ Traders Pune")
	resp = s.postForm(fmt.Sprintf("/vendors/%d", ids[1]), form)
	requireStatus(t, resp, http.StatusOK)
	page = responseBody(t, resp)
	mustContain(t, "renamed twin", page, `name="confirm"`)
}

// R3 re-review: the next-FY ceiling binds writers only. A stored row with a
// far-future period (saved before the ceiling) still opens its drill-down.
func TestR3TextBFarFuturePeriodDrillDownOpens(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE payment_requests SET statutory_period='2099-10' WHERE statutory_period='2026-10'`); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	resp := s.htmxGet("/reports/statutory/deductions?period=2099-10&kind=tds&from=2026-04&to=2026-11")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "far-future drill-down", body, `<tr class="is-open"`, `<tr class="drill"`, "October 2099")
}
