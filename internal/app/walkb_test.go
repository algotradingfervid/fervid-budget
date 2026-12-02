package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// Final walk fixes, builder B: F4, F5, F6, F9 and F10. Each test acts on one
// screen and checks another.

// walkBApproverEmail and walkBApproverPassword sign in as Kavita Rao, the
// review fixture's approver (seedSecondApprover).
const (
	walkBApproverEmail    = "kavita@example.test"
	walkBApproverPassword = "ApproverPass123"
	walkBRequesterPass    = "RequesterPass123"
)

// walkBAssigned is the review fixture after the Accounts Manager approved the
// request and assigned it to Lakshmi (status processing, assigned_by set).
func walkBAssigned(t *testing.T) reviewAppFixture {
	t.Helper()
	f := newReviewAppFixture(t)
	f.s.login(f.am.Email, amPassword)
	requireStatus(t, f.s.postForm(f.path("accounts-approve"), f.approveForm(t, "2,000")), http.StatusSeeOther)
	return f
}

// walkBDeactivate deactivates a user directly, as "Deactivate anyway" leaves
// their reservations in place.
func walkBDeactivate(t *testing.T, s *appTestServer, id int64) {
	t.Helper()
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE users SET active=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
}

// F4 and F9: the decline sheet says the request goes back to its holder, and
// that an inactive holder means it will need reassigning, in the requester's
// cancel page's words. After the decline, the Accounts queue's Processing tab
// marks the holder inactive and the request page agrees.
func TestWalkBDeclineSheetNamesTheHolder(t *testing.T) {
	f := walkBAssigned(t)
	s := f.s
	reqPath := fmt.Sprintf("/requests/%d", f.id)

	s.login(f.requester.Email, walkBRequesterPass)
	mustContain(t, "requester's cancel page", s.get(f.path("cancel")), "If they decline, it returns to Lakshmi Iyer, who can go on paying it.")
	if err := s.st.RequestCancellation(s.ctx, f.requester, f.id, "The order was dropped"); err != nil {
		t.Fatal(err)
	}

	s.login(walkBApproverEmail, walkBApproverPassword)
	page := s.get(f.path("cancellation"))
	mustContain(t, "decline sheet, holder active", between(t, page, `id="decline-sheet"`, "</form>"),
		"The request returns to Lakshmi Iyer, who can go on paying it.")
	mustContain(t, "decision page note", page, "Declining returns it to Lakshmi Iyer, who can go on paying it.")
	mustNotContain(t, "decision page", page, "Approved — awaiting payment")

	walkBDeactivate(t, s, f.acc.ID)
	page = s.get(f.path("cancellation"))
	mustContain(t, "decline sheet, holder inactive", between(t, page, `id="decline-sheet"`, "</form>"),
		"The request returns to Lakshmi Iyer (Accounts, inactive), so it will need reassigning to someone who can pay it.")
	requireStatus(t, s.postForm(f.path("cancellation"), url.Values{"decision": {"decline"}, "note": {"Still needed"},
		"revision": {requestRevisionFromPage(t, page)}}), http.StatusSeeOther)

	// The decline did what the sheet said: back with Lakshmi, who is inactive.
	s.loginAdmin()
	tab := s.get("/accounts-queue?tab=processing")
	mustContain(t, "Processing tab", between(t, tab, requestNumber(141), "</tr>"), "Reserved by Lakshmi Iyer (inactive)")
	mustContain(t, "admin's request page", s.get(reqPath), "Waiting on Lakshmi Iyer (Accounts, inactive). Use Reassign to hand it to someone who can pay it")
	mustContain(t, "release page", s.get(f.path("reservation")), "Reserved by Lakshmi Iyer (inactive)")
	s.login(f.requester.Email, walkBRequesterPass)
	mustContain(t, "requester's request page", s.get(reqPath), "Waiting on Lakshmi Iyer (Accounts, inactive). Ask an administrator to reassign it")
}

// walkBReleaseNotice is the body of the reservation_released notice to uid.
func walkBReleaseNotice(t *testing.T, s *appTestServer, uid, reqID int64) string {
	t.Helper()
	var body string
	if err := s.st.DB().QueryRow(`SELECT body FROM notifications WHERE user_id=? AND request_id=? AND event=?`,
		uid, reqID, notify.EventReservationReleased).Scan(&body); err != nil {
		t.Fatalf("release notice to %d: %v", uid, err)
	}
	return body
}

// F5: releasing work the Accounts Manager assigned sends it back to Accounts
// review, and the requester's and approver's notices say so; the release
// page warned the same. Releasing a request someone took for themselves
// still says it is back in the open queue.
func TestWalkBReleaseNoticeFollowsTheOutcome(t *testing.T) {
	f := walkBAssigned(t)
	s := f.s
	s.loginAdmin()
	mustContain(t, "release page", s.get(f.path("reservation")),
		"Releasing sends the request back to Accounts review, where the Accounts Manager assigns it again.")
	requireStatus(t, s.postForm(f.path("release"), url.Values{"reason": {"Lakshmi is on leave"}, "confirm": {"on"}}), http.StatusSeeOther)
	var got string
	if err := s.st.DB().QueryRow(`SELECT status FROM payment_requests WHERE id=?`, f.id).Scan(&got); err != nil || got != "accounts_review" {
		t.Fatalf("status after release = %q (%v), want accounts_review", got, err)
	}
	for _, uid := range []int64{f.requester.ID, f.approverID} {
		body := walkBReleaseNotice(t, s, uid, f.id)
		mustContain(t, "release notice", body, "It is back in Accounts review for the Accounts Manager to assign again.")
		mustNotContain(t, "release notice", body, "open queue")
	}
	s.login(f.requester.Email, walkBRequesterPass)
	mustContain(t, "requester's notifications", s.get("/notifications"), "back in Accounts review for the Accounts Manager to assign again")

	// A request someone took for themselves goes back to the open queue.
	s.loginAdmin()
	_, headID := s.seedHead("Taken")
	raiser := s.accountsR3Raiser()
	taken := s.seedApprovedRequest(7, raiser, s.accountsR3Approver(), headID, 50000)
	if err := s.st.ReserveRequest(s.ctx, f.acc, taken); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "release page, taken", s.get(fmt.Sprintf("/requests/%d/reservation", taken)), "Releasing puts the request back in the open queue")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/release", taken), url.Values{"reason": {"Wrong person"}, "confirm": {"on"}}), http.StatusSeeOther)
	mustContain(t, "release notice, taken", walkBReleaseNotice(t, s, raiser, taken), "It is approved and back in the open queue for someone to pick up.")
}

// F6: searching the text a row prints, "Growth / Travel", finds it on the
// requests list (with its tab counts) and in the payments ledger (with its
// total); a word that matches nothing on the row leaves it out.
func TestWalkBSearchPrintedProjectHead(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	projectID, err := s.st.UpsertProject(s.ctx, 0, "Growth", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	headID, err := s.st.UpsertHead(s.ctx, 0, projectID, "Travel", "5", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	id := s.seedApprovedRequest(9, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 700000)
	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement,reference_no)
		VALUES(?,date('now','localtime'),700000,'Cab Co',?,?,'settled','UTR-1')`, headID, admin.ID, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	list := s.get("/requests?bucket=all&q=" + url.QueryEscape("Growth / Travel"))
	mustContain(t, "request search", list, requestNumber(9), "1 shown")
	mustContain(t, "All tab count", list, `All <span class="n">1</span>`)
	mustNotContain(t, "request search, no match", s.get("/requests?bucket=all&q="+url.QueryEscape("Growth / Salaries")), requestNumber(9))

	ledger := s.get("/payments?q=" + url.QueryEscape("Growth / Travel"))
	mustContain(t, "ledger search", ledger, "Cab Co", "₹7,000.00")
	mustNotContain(t, "ledger search, no match", s.get("/payments?q="+url.QueryEscape("Growth / Salaries")), "Cab Co")
}

// F10: the vendor Requests tab shows status labels, not raw keys.
func TestWalkBVendorRequestsTabShowsLabels(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.loginAdmin()
	tab := s.get(fmt.Sprintf("/vendors/%d/requests", f.vendorID))
	row := between(t, tab, requestNumber(141), "</tr>")
	mustContain(t, "vendor Requests tab", row, `<span class="pill`, store.RequestStatusText("accounts_review"))
	mustNotContain(t, "vendor Requests tab", row, `data-label="Status">accounts_review<`)
}

// F10: an approver who can't act. The administrator, who has Reassign
// approval, is told to use it; the requester still asks an administrator,
// on the request page and on their list.
func TestWalkBStrandedAdviceFollowsWhoMayReassign(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Advice")
	maya := s.seedManager("maya@example.test", "Maya Manager", "MayaPass12345")
	ravi := s.seedRequester("ravi@example.test", "Ravi Requester", "RaviPass12345")
	id := s.seedPendingRequest(62, ravi.ID, maya.ID, headID, 50000)
	walkBDeactivate(t, s, maya.ID)
	s.loginAdmin()
	page := s.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "admin's page", page, "Waiting on Maya Manager (inactive). Use Reassign approval to send it to another approver", "Reassign approval")
	mustNotContain(t, "admin's page", page, "Ask an administrator to reassign it")
	mustContain(t, "admin's stranded list", s.get("/requests?bucket=stranded"), "Use Reassign approval to send it to another approver")
	s.login(ravi.Email, "RaviPass12345")
	mustContain(t, "requester's page", s.get(fmt.Sprintf("/requests/%d", id)), "Waiting on Maya Manager (inactive). Ask an administrator to reassign it")
	mustContain(t, "requester's list", s.get("/requests?bucket=open&scope=own"), "Ask an administrator to reassign it")
}
