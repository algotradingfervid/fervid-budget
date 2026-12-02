package app

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// fix4 follow-ups from the video re-recording (2026-12-02).

// An administrator who rejects a returned request is the one the banner names,
// not the approver.
func TestFix4RejectBannerNamesWhoRejected(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Fix4")
	requester := s.seedRequester("fix4-req@example.test", "Rhea Requester", "RequesterPass123")
	approverID := seedSecondApprover(t, s)
	approver := mustUser(t, s, approverID)
	id := s.seedPendingRequest(1, requester.ID, approverID, headID, 100000)
	if err := s.st.ReturnRequest(s.ctx, approver, id, "Attach the bill please"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	rev := requestRevisionFromPage(t, s.get(fmt.Sprintf("/requests/%d", id)))
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reject", id), url.Values{"reason": {"Requester has left; closing it"}, "revision": {rev}}), http.StatusSeeOther)
	body := s.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "rejected request", body, admin.Name+" rejected this")
	mustNotContain(t, "rejected request", body, approver.Name+" rejected this")
}

// The vendor create history lists the fields it was given with the screen's
// labels and values, and never says payment details "changed".
func TestFix4VendorCreateHistoryUsesScreenLabels(t *testing.T) {
	got := strings.Join(vendorAuditChanges(store.AuditEntry{Action: "create", AfterJSON: `{"audit_version":2,"name":"Fix4 Traders","vendor_type":"company","status":"active","msme_udyam":"UDYAM-KR-03-0012345","tds_rate":"2","address":"12 MG Road","bank_changed":true,"bank_changed_parts":["account number","IFSC"]}`}), "|")
	for _, want := range []string{"Vendor name: “Fix4 Traders”", "Type: “Company”", "Status: “Active”", "MSME / Udyam number: “UDYAM-KR-03-0012345”", "Default TDS rate: “2”", "Billing address: “12 MG Road”", "Payment details given: account number, IFSC. Bank and UPI values are kept out of the audit log."} {
		if !strings.Contains(got, want) {
			t.Errorf("create history %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "changed") || strings.Contains(got, "“company”") || strings.Contains(got, "“active”") {
		t.Errorf("create history claims a change or shows raw values: %q", got)
	}
	// An older create row without the parts still claims no change.
	older := strings.Join(vendorAuditChanges(store.AuditEntry{Action: "create", AfterJSON: `{"audit_version":2,"name":"S","bank_changed":true}`}), "|")
	if strings.Contains(older, "changed") || !strings.Contains(older, "Payment details given.") {
		t.Errorf("older create history = %q", older)
	}
	// An edit shows the labels too.
	edit := strings.Join(vendorAuditChanges(store.AuditEntry{Action: "update", BeforeJSON: `{"audit_version":2,"status":"active"}`, AfterJSON: `{"audit_version":2,"status":"inactive"}`}), "|")
	if edit != "Status: “Active” → “Inactive”" {
		t.Errorf("edit history = %q", edit)
	}
}

// Viewing a future month, a retired head's hint names that month.
func TestFix4BudgetsRetiredHintNamesTheMonth(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Fix4Retire")
	next := time.Now().AddDate(0, 1, 0)
	next = time.Date(next.Year(), next.Month(), 1, 0, 0, 0, 0, time.Local)
	month := next.Format("2006-01")
	if err := draftSetBudget(s.st, s.ctx, admin, headID, month, 129000000); err != nil {
		t.Fatal(err)
	}
	fix2budRetire(t, s, headID)
	s.loginAdmin()
	body := s.get("/budgets?month=" + month)
	mustContain(t, "future month", body, "Retired, with nothing paid against it in "+next.Format("January 2006"))
	mustNotContain(t, "future month", body, "this month")
}

// The Monthly Plans subtitle fits a reader who can only view.
func TestFix4MonthlyPlansSubtitleForViewers(t *testing.T) {
	s := newAppTestServer(t)
	s.seedUserWithGrants("fix4-viewer@example.test", "ViewerPass12345", "Fix4 Month Viewer", []store.Grant{{Resource: "month", Action: "view"}})
	s.login("fix4-viewer@example.test", "ViewerPass12345")
	body := s.get("/months")
	mustNotContain(t, "viewer", body, "Create each month")
	mustContain(t, "viewer", body, "Review each month’s plan")
	s.loginAdmin()
	mustContain(t, "admin", s.get("/months"), "Create each month")
}

// A vendor field error is a sentence, under the field and in the summary.
func TestFix4VendorFieldErrorIsASentence(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.postForm("/vendors", url.Values{"name": {"Fix4 IFSC"}, "vendor_type": {"company"}, "status": {"active"}, "bank_ifsc": {"HDFC000052"}, "default_payment_mode": {"NEFT"}})
	body := responseBody(t, resp)
	mustContain(t, "IFSC refusal", body, `<span id="b-ifsc-error" class="field-error">An IFSC is four letters, a zero and six letters or digits, such as HDFC0000521.</span>`)
	mustNotContain(t, "IFSC refusal", body, ">an IFSC is")
}

// The Backups page keeps operator detail (server paths, the database file
// and environment names) behind a closed "For the operator" disclosure.
func TestFix4BackupsOperatorDetailIsDisclosed(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	body := s.get("/backups")
	start := strings.Index(body, "<h1>Backups</h1>")
	if start < 0 {
		t.Fatal("no Backups heading")
	}
	page := body[start:]
	if end := strings.Index(page, "</main>"); end >= 0 {
		page = page[:end]
	}
	mustContain(t, "backups", page, `<details id="recovery-instructions">`, "For the operator", "FERVID_DB", "fervid.db", "Stored on the application server")
	visible := regexp.MustCompile(`(?s)<details.*?</details>`).ReplaceAllString(page, "")
	for _, hidden := range []string{"fervid", "Fervid", "FERVID", "Stored on the application server"} {
		if strings.Contains(visible, hidden) {
			t.Errorf("visible Backups text shows %q outside the operator disclosure:\n%s", hidden, visible)
		}
	}
	if strings.Contains(page, `<details id="recovery-instructions" open`) {
		t.Error("the operator disclosure is open")
	}
}

// An empty statutory split shows a neutral line, not "Fully split".
func TestFix4EmptySplitIsNeutral(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.request(http.MethodGet, "/requests/new/statutory-fields?statutory_category=epf", nil, "")
	body := responseBody(t, resp)
	mustContain(t, "empty split", body, "Lines total", "No amounts yet")
	mustNotContain(t, "empty split", body, "Fully split", "is-bad")
}

// A reversed payment's reason that already ends a sentence gets no second
// full stop; one that does not gets one.
func TestFix4WithStop(t *testing.T) {
	for in, want := range map[string]string{
		"the money did not go out.": "the money did not go out.",
		"wrong UTR":                 "wrong UTR.",
		"Why?":                      "Why?",
		"“typed wrong.”":            "“typed wrong.”",
		"":                          "",
	} {
		if got := withStop(in); got != want {
			t.Errorf("withStop(%q) = %q, want %q", in, got, want)
		}
	}
}

// The reversed-payment banner adds a full stop only when the reason lacks one.
func TestFix4ReversedBannerHasOneFullStop(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("Fix4 Reverse")
	rev, _ := reverseAdminClient(t, s)
	for i, reason := range []string{"The money did not go out.", "Typed the wrong UTR"} {
		_, payID := s.settleOneRequest(i+1, headID, 500000, "3000.00", "partial", reverseToday())
		requireStatus(t, rev.postForm(fmt.Sprintf("/payments/%d/reverse", payID), url.Values{"reason": {reason}}), http.StatusSeeOther)
		body := rev.get(fmt.Sprintf("/payments/%d", payID))
		mustContain(t, "reversed banner", body, "Reason: "+strings.TrimSuffix(reason, ".")+". It no longer counts")
		mustNotContain(t, "reversed banner", body, "..")
	}
}
