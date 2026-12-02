package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// Round 2 fix group "wording": refusals redraw in place as sentences, a page
// never offers what the server refuses, and notices say what really happened.
// Each test acts on one screen and checks another.

// r2wordingNoticeBody is the newest in-app body of event for user uid, or "".
func r2wordingNoticeBody(t *testing.T, s *appTestServer, uid int64, event string) string {
	t.Helper()
	var body string
	err := s.st.DB().QueryRow(`SELECT body FROM notifications WHERE user_id=? AND event=? ORDER BY id DESC LIMIT 1`, uid, event).Scan(&body)
	if err != nil && !strings.Contains(err.Error(), "no rows") {
		t.Fatal(err)
	}
	return body
}

// br2-B04a, br3-B01: a hold reason to correct reopens the hold sheet on the
// request page, with what was typed and a sentence; the queue is untouched.
func TestR2WordingHoldRefusalRedrawsTheSheet(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Hold words")
	id := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 250000)
	s.loginAdmin()

	resp := s.postForm(fmt.Sprintf("/requests/%d/hold", id), url.Values{"reason": {"   "}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank hold reason = %d, want 400", resp.StatusCode)
	}
	page := responseBody(t, resp)
	mustContain(t, "blank reason", page, `id="hold-sheet" data-open-on-load`, "A hold reason is required.", "PR-2026-000001")
	mustNotContain(t, "blank reason", page, "Bad Request", "a hold reason is required")

	long := strings.Repeat("ask ", 501)
	resp = s.postForm(fmt.Sprintf("/requests/%d/hold", id), url.Values{"reason": {long}})
	page = responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("long hold reason = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "long reason", page, `id="hold-sheet" data-open-on-load`, "Keep the hold reason within 2000 characters.", strings.TrimSpace(long))

	// Another surface: nothing was held, so the queue still offers it and the
	// hold tab is empty.
	mustContain(t, "queue after refusals", s.get("/accounts-queue"), "PR-2026-000001")
	mustNotContain(t, "hold tab after refusals", s.get("/accounts-queue?tab=hold"), "PR-2026-000001")
}

// br3-B01: a hold or unhold from a second tab, after the request already went
// on or off hold, lands on the request with a notice; a refusal that is not
// about a stale tab is drawn in place as a sentence with the store's status.
func TestR2WordingHoldFromAStaleTab(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Stale hold")
	id := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 250000)
	s.loginAdmin()
	path := fmt.Sprintf("/requests/%d", id)

	requireStatus(t, s.postForm(path+"/hold", url.Values{"reason": {"Which site?"}}), http.StatusSeeOther)
	resp := s.postForm(path+"/hold", url.Values{"reason": {"Which site?"}})
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != path+"?already=held" {
		t.Fatalf("second hold went to %q", loc)
	}
	mustContain(t, "after second hold", s.get(path+"?already=held"), "This request is already on hold, so nothing was changed.")
	// The notice follows the state, so it never contradicts the page.
	mustNotContain(t, "stale notice", s.get(path+"?already=unheld"), "already off hold")

	requireStatus(t, s.postForm(path+"/unhold", url.Values{}), http.StatusSeeOther)
	resp = s.postForm(path+"/unhold", url.Values{})
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != path+"?already=unheld" {
		t.Fatalf("second unhold went to %q", loc)
	}
	mustContain(t, "after second unhold", s.get(path+"?already=unheld"), "This request is already off hold, so nothing was changed.")
	mustNotContain(t, "stale notice", s.get(path+"?already=held"), "already on hold")

	// Reserved: a hold is refused as a sentence on the request page, 403.
	requireStatus(t, s.postForm(path+"/record-payment", url.Values{}), http.StatusSeeOther)
	resp = s.postForm(path+"/hold", url.Values{"reason": {"too late"}})
	page := responseBody(t, resp)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("hold on a reserved request = %d, want 403", resp.StatusCode)
	}
	mustContain(t, "reserved hold refusal", page, `class="alert error"`, "Only an approved, not-already-held request can be held", "PR-2026-000001")
	mustNotContain(t, "reserved hold refusal", page, `class="e-msg"`)
}

// br2-B04b: a blank comment from the partial-review screen is refused there.
func TestR2WordingPartialReviewCommentRefusedInPlace(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Partial words")
	id := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 10000000)
	s.loginAdmin()
	s.seedPartialReview(id, headID, "vendor short-shipped")
	s.accountsR3LoginApprover()

	resp := s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {"   "}, "return_to": {"partial-review"}})
	page := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank partial-review comment = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "partial review refusal", page, "Partial payment PR-2026-000001", `class="alert error"`, "Comment cannot be empty.")
	mustNotContain(t, "partial review refusal", page, `class="e-msg"`)

	long := strings.Repeat("why ", 1001)
	page = responseBody(t, s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {long}, "return_to": {"partial-review"}}))
	mustContain(t, "kept comment", page, "Partial payment PR-2026-000001", strings.TrimSpace(long))
}

// r2a-L08, r2a-U1: a rejected statutory request whose split head or category
// was retired is not offered for re-raising; the page says why, and a post
// is refused with the same sentence.
func TestR2WordingStatutoryReraiseNotOffered(t *testing.T) {
	s := newAppTestServer(t)
	admin, headA := s.seedHead("Payroll")
	_, headB := s.seedHead("Stat head")
	approver := lfholdUser(t, s, s.accountsR3Approver())
	id, err := s.st.CreateRequest(s.ctx, admin, store.RequestInput{
		Treatment: "budget", Type: "statutory", StatutoryCategory: "epf", StatutoryPeriod: currentMonthForTest(),
		VendorPayee: "EPFO", NeededBy: "2026-11-15", ShortTitle: "EPF", Amount: 1000000, Purpose: "EPF", ManagerID: approver.ID,
		Splits: []store.Split{{ProjectID: projectOf(t, s, headA), HeadID: headA, Amount: 600000}, {ProjectID: projectOf(t, s, headB), HeadID: headB, Amount: 400000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.RejectRequest(s.ctx, approver, id, "Wrong period"); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/requests/%d", id)
	s.loginAdmin()
	mustContain(t, "rejected statutory", s.get(path), `action="`+path+`/reraise"`)

	if _, err := s.st.DB().Exec(`UPDATE heads SET active=0 WHERE id=?`, headB); err != nil {
		t.Fatal(err)
	}
	want := "Its budget head Rent Stat head has been retired. Raise a new request against an open head."
	page := s.get(path)
	mustContain(t, "retired split head", page, want)
	mustNotContain(t, "retired split head", page, `action="`+path+`/reraise"`)
	resp := s.postForm(path+"/reraise", url.Values{})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("re-raise over a retired split head = %d", resp.StatusCode)
	}
	mustContain(t, "re-raise refusal", responseBody(t, resp), want)

	if _, err := s.st.DB().Exec(`UPDATE heads SET active=1 WHERE id=?`, headB); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`UPDATE statutory_categories SET active=0 WHERE code='epf'`); err != nil {
		t.Fatal(err)
	}
	page = s.get(path)
	mustContain(t, "retired category", page, "has been retired. Raise a new request in a category that is still in use.")
	mustNotContain(t, "retired category", page, `action="`+path+`/reraise"`)
	// Another surface: no copy was made, so the request list has one request.
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM payment_requests WHERE reraised_from_id=?`, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("copies = %d (%v), want 0", n, err)
	}
}

// r2a-L11: the edit form marks a stored vendor deactivated since, and the
// save is refused by name.
func TestR2WordingEditFormMarksAnInactiveVendor(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Vendor words")
	id, vendorID := s.seedVendorRequest(1, admin.ID, s.accountsR3Approver(), headID, 500000, "Delta Works")
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='pending', approved_amount=NULL, approved_by=NULL, approved_at=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	mustNotContain(t, "edit form, vendor active", s.get(fmt.Sprintf("/requests/%d/edit", id)), `id="vendor-inactive"`)
	if _, err := s.st.DB().Exec(`UPDATE vendors SET status='inactive' WHERE id=?`, vendorID); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "edit form, vendor inactive", s.get(fmt.Sprintf("/requests/%d/edit", id)),
		`id="vendor-inactive">Delta Works is no longer active. Choose an active vendor before you save.`, "Delta Works (inactive)")
}

// br2-B05: the cancel form is not offered once part is paid; the request
// page already says so.
func TestR2WordingCancelFormNotOfferedWhenPartPaid(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Cancel words")
	s.loginAdmin()
	id, _ := s.settleOneRequest(1, headID, 1000000, "4000.00", "installment", currentMonthForTest()+"-01")
	s.login("r3.raiser@example.test", accountsR3StandInPassword)
	mustContain(t, "request page", s.get(fmt.Sprintf("/requests/%d", id)), "Part of it has already been paid, so it can no longer be cancelled.")
	resp := s.request(http.MethodGet, fmt.Sprintf("/requests/%d/cancel", id), nil, "")
	page := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("cancel form when part paid = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "cancel form", page, "Part of it has already been paid, so it can no longer be cancelled.")
	mustNotContain(t, "cancel form", page, `name="reason"`)
}

// r2b-L03, r2b-L04: the requester's answer to a hold in review goes only to
// those who may lift it; releasing assigned work back into review tells the
// Accounts Manager it needs review again.
func TestR2WordingHoldAnsweredAndReleaseAudience(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	requireStatus(t, s.postForm(f.path("hold"), url.Values{"reason": {"Which block?"}}), http.StatusSeeOther)
	s.login(f.requester.Email, "RequesterPass123")
	requireStatus(t, s.postForm(f.path("comment"), url.Values{"body": {"Block C"}}), http.StatusSeeOther)
	if n := countEvent(t, s, f.am.ID, notify.EventHoldAnswered); n != 1 {
		t.Errorf("the Accounts Manager got %d hold-answered notices, want 1", n)
	}
	if n := countEvent(t, s, f.acc.ID, notify.EventHoldAnswered); n != 0 {
		t.Errorf("an accountant who cannot lift the hold got %d hold-answered notices", n)
	}
	// The accountant's own page agrees: no Release hold for them.
	s.login(f.acc.Email, accPassword)
	mustNotContain(t, "accountant's page", s.get(f.path("")[:len(f.path(""))-1]), ">Release hold</button>")

	s.login(f.am.Email, amPassword)
	requireStatus(t, s.postForm(f.path("unhold"), url.Values{}), http.StatusSeeOther)
	resp := s.postForm(f.path("accounts-approve"), f.approveForm(t, "2,000"))
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	before := countEvent(t, s, f.am.ID, notify.EventAccountsReviewNeeded)
	s.login(f.acc.Email, accPassword)
	requireStatus(t, s.postForm(f.path("release"), url.Values{"reason": {"Cannot reach the vendor"}, "confirm": {"on"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("status after release = %q", got)
	}
	if n := countEvent(t, s, f.am.ID, notify.EventAccountsReviewNeeded); n != before+1 {
		t.Errorf("the Accounts Manager got %d accounts_review_needed after the release, want %d", n, before+1)
	}
	if n := countEvent(t, s, f.acc.ID, notify.EventAccountsReviewNeeded); n != 0 {
		t.Errorf("the releaser got %d accounts_review_needed", n)
	}
	// And the review list the notice points to lists it.
	s.login(f.am.Email, amPassword)
	mustContain(t, "review list", s.get("/accounts-review"), requestNumber(141))
}

// r2a-L05: declining a cancellation on a held request says it is back on
// hold, not "approved again … no longer frozen".
func TestR2WordingDeclineNoticeFollowsTheState(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Decline words")
	requester := s.seedRequester("decline.words@example.test", "Decline Raiser", "DeclinePass1234")
	id := s.seedApprovedRequest(1, requester.ID, admin.ID, headID, 270000)
	s.accountsR3LoginPayer()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/hold", id), url.Values{"reason": {"Need the GST receipt"}}), http.StatusSeeOther)
	s.login("decline.words@example.test", "DeclinePass1234")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/cancel-request", id), url.Values{"reason": {"Order withdrawn"}}), http.StatusSeeOther)
	s.loginAdmin()
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/cancellation", id),
		url.Values{"decision": {"decline"}, "note": {"Still needed"}}), http.StatusSeeOther)

	body := r2wordingNoticeBody(t, s, requester.ID, notify.EventCancellationDeclined)
	mustContain(t, "decline notice", body, "It is back on hold, waiting on the requester")
	mustNotContain(t, "decline notice", body, "approved again")
	// The request page agrees.
	s.login("decline.words@example.test", "DeclinePass1234")
	mustContain(t, "request page", s.get(fmt.Sprintf("/requests/%d", id)), "This request is on hold")
}

// r2d-L05: with review off, a reservation handed on does not claim the
// request "has been reviewed".
func TestR2WordingAssignedNoticeWithReviewOff(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Assign words")
	colleague := s.seedColleague("taker.words@example.test", "Taker Words", "TakerPass12345")
	id := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 160000)
	s.loginAdmin()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", id), url.Values{}), http.StatusSeeOther)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reassign", id),
		url.Values{"to_user_id": {strconvFormat(colleague.ID)}, "reason": {"Off sick"}, "confirm": {"on"}}), http.StatusSeeOther)
	body := r2wordingNoticeBody(t, s, colleague.ID, notify.EventRequestAssigned)
	mustContain(t, "assigned notice", body, "is assigned to you to pay")
	mustNotContain(t, "assigned notice", body, "reviewed")
}

// r2a-L07: the reverse panel says where the reversal sends the request, as
// the confirm does, for a verbal pay-out too.
func TestR2WordingReversePanelFollowsTheOutcome(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Reverse words")
	s.loginAdmin()
	_, payID := s.settleOneRequest(1, headID, 100000, "1000.00", "settled", currentMonthForTest()+"-01")
	s.accountsR3LoginPayer() // whoever recorded a payment may not reverse it
	page := s.get(fmt.Sprintf("/payments/%d", payID))
	mustContain(t, "reverse panel", page, "PR-2026-000001 will be approved and back with Accounts to be paid again.")
	mustNotContain(t, "reverse panel", page, "goes back to the queue as approved")
}

// br3-B02: an empty approve amount asks for the amount approved.
func TestR2WordingApproveAmountPrompt(t *testing.T) {
	if got := amountInWordsAsk("Enter the amount you are approving", ""); got != "Enter the amount you are approving" {
		t.Fatalf("empty = %q", got)
	}
	if got := amountInWordsAsk("Enter the amount you are approving", "₹ "); got != "Enter the amount you are approving" {
		t.Fatalf("rupee sign only = %q", got)
	}
	if got := amountInWordsAsk("x", "100"); got != amountInWords("100") {
		t.Fatalf("filled = %q", got)
	}
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Prompt words")
	id := s.seedPendingRequest(1, s.accountsR3Raiser(), admin.ID, headID, 100000)
	s.loginAdmin()
	page := responseBody(t, s.submitScreen(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {""}}))
	mustContain(t, "approve sheet", page, `data-empty-words="Enter the amount you are approving">Enter the amount you are approving</span>`)
}

// br3-B03: a request opened from a vendor's Requests tab links back to it.
func TestR2WordingBackToVendorTab(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Back words")
	id, vendorID := s.seedVendorRequest(1, admin.ID, s.accountsR3Approver(), headID, 100000, "Acme Traders")
	s.loginAdmin()
	for _, tab := range []string{"", "/requests", "/payments"} {
		back := fmt.Sprintf("/vendors/%d%s", vendorID, tab)
		mustContain(t, "back link "+tab, s.get(fmt.Sprintf("/requests/%d?return_to=%s", id, back)), `href="`+back+`"`, "Back to vendor")
	}
	mustNotContain(t, "unknown tab", s.get(fmt.Sprintf("/requests/%d?return_to=/vendors/%d/evil", id, vendorID)), "Back to vendor")
}

// br3-B04: purpose and the other free text drop NUL and bidi overrides on
// save, keeping ZWJ; the request page shows the cleaned text.
func TestR2WordingPurposeDropsControlCharacters(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Clean words")
	id, err := s.st.CreateRequest(s.ctx, admin, store.RequestInput{
		Treatment: "budget", Type: "reimbursement", ProjectID: projectOf(t, s, headID), HeadID: headID,
		ShortTitle: "Cabs", Amount: 100000, ExpenseDate: "2026-07-01", ManagerID: s.accountsR3Approver(),
		Purpose: "NUL:\x00:‮evil‬ ക്‍ക end",
	})
	if err != nil {
		t.Fatal(err)
	}
	var purpose string
	if err := s.st.DB().QueryRow(`SELECT purpose FROM payment_requests WHERE id=?`, id).Scan(&purpose); err != nil {
		t.Fatal(err)
	}
	if purpose != "NUL::evil ക്‍ക end" {
		t.Fatalf("stored purpose = %q", purpose)
	}
	s.loginAdmin()
	mustContain(t, "request page", s.get(fmt.Sprintf("/requests/%d", id)), "NUL::evil ക്‍ക end")
}

// br3-B05: the grid CSV says the grid's words for a status.
func TestR2WordingGridCSVStatusLabels(t *testing.T) {
	s := newAppTestServer(t)
	s.seedHead("CSV words")
	s.loginAdmin()
	csv := s.get("/export.csv?month=" + currentMonthForTest())
	mustContain(t, "grid CSV", csv, ",No activity")
	mustNotContain(t, "grid CSV", csv, ",no-activity", ",not-paid")
}

// br3-U: the return comment's length refusal names its field.
func TestR2WordingReturnLengthNamesTheField(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Return words")
	id := s.seedPendingRequest(1, s.accountsR3Raiser(), admin.ID, headID, 100000)
	s.loginAdmin()
	page := responseBody(t, s.submitScreen(fmt.Sprintf("/requests/%d/return", id), url.Values{"comment": {strings.Repeat("x", 2001)}}))
	mustContain(t, "return sheet", page, "Keep what needs correcting within 2000 characters.")
	mustNotContain(t, "return sheet", page, "Keep the reason within")
}

// br3-U: an administrator on the empty Help videos page is told where the
// videos go; anyone else is told to ask.
func TestR2WordingEmptyHelpVideosForAdmin(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	page := s.get("/help/tutorials")
	if !strings.Contains(page, "No help videos yet.") {
		t.Skip("this test server has help videos")
	}
	mustContain(t, "admin help page", page, "FERVID_TUTORIALS_DIR")
	mustNotContain(t, "admin help page", page, "Ask whoever runs DOSA")
	s.seedRequester("help.words@example.test", "Help Words", "HelpPass123456")
	s.login("help.words@example.test", "HelpPass123456")
	page = s.get("/help/tutorials")
	mustContain(t, "requester help page", page, "Ask whoever runs DOSA")
	mustNotContain(t, "requester help page", page, "FERVID_TUTORIALS_DIR")
}
