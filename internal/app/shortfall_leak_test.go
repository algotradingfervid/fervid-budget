package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/notify"
)

// Leak fix group shortfall (b-L04, b-L05): a reversal on a request whose
// shortfall was accepted sends it back to its approver, and every message
// says so; with nothing left paid the approver cannot "accept" a shortfall.

// shortfallNotice is one notice a user holds: its event, title and body.
type shortfallNotice struct{ event, title, body string }

// shortfallNotices lists userID's notices about reqID, oldest first.
func shortfallNotices(t *testing.T, s *appTestServer, userID, reqID int64) []shortfallNotice {
	t.Helper()
	rows, err := s.st.DB().Query(`SELECT event,title,body FROM notifications WHERE user_id=? AND request_id=? ORDER BY id`, userID, reqID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []shortfallNotice
	for rows.Next() {
		var n shortfallNotice
		if err := rows.Scan(&n.event, &n.title, &n.body); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// shortfallAcceptedThenReversed pays ₹4,000 of ₹10,000 as a genuine
// shortfall, has the approver accept it, then has a second administrator
// reverse the only payment. It returns the request, the payment, the
// reverser's client and the approver's client, and the reverse response.
func shortfallAcceptedThenReversed(t *testing.T) (s *appTestServer, reqID, payID int64, rev, approver *appTestServer, reversed *http.Response) {
	t.Helper()
	s = newAppTestServer(t)
	s.loginAdmin()
	_, headID := s.seedHead("ShortfallLeak")
	reqID, payID = s.settleOneRequest(1, headID, 1000000, "4000.00", "partial", reverseToday())
	approver = newAppTestClient(t, s)
	approver.accountsR3LoginApprover()
	requireStatus(t, approver.postForm(fmt.Sprintf("/requests/%d/accept-partial", reqID), url.Values{"note": {"Vendor short-shipped"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, reqID); got != "completed_partial" {
		t.Fatalf("status after accepting = %q, want completed_partial", got)
	}
	rev, _ = reverseAdminClient(t, s)
	reversed = rev.postForm(fmt.Sprintf("/payments/%d/reverse", payID), url.Values{"reason": {"Paid to the wrong account"}})
	requireStatus(t, reversed, http.StatusSeeOther)
	_ = responseBody(t, reversed)
	if got := requestStatusApp(t, s, reqID); got != "partial_review" {
		t.Fatalf("status after the reversal = %q, want partial_review", got)
	}
	return s, reqID, payID, rev, approver, reversed
}

// shortfallWaitsOnApprover checks the approver's partial-review tab, its
// count and Home all show PR-2026-000001 waiting on them.
func shortfallWaitsOnApprover(t *testing.T, approver *appTestServer) {
	t.Helper()
	mustContain(t, "approver's partial-review tab", approver.get("/approvals?bucket=partial-review"), "PR-2026-000001", "Partial — manager review", "Waiting on you")
	mustContain(t, "approver's approvals", approver.get("/approvals"), "Partial review <span class=\"n\">1</span>")
	mustContain(t, "approver's home", approver.get("/"), "Partial payments to review", "PR-2026-000001")
}

// b-L04: the banner, the requester's, the payer's and the approver's notices
// all name the approver, and the approver gets exactly one notice.
func TestShortfallReversalNamesWhereTheRequestWent(t *testing.T) {
	s, reqID, payID, rev, approver, _ := shortfallAcceptedThenReversed(t)
	approverID := s.accountsR3Approver()
	const where = "back with Stand-in Approver to decide again"

	page := rev.get(fmt.Sprintf("/payments/%d?outcome=reversed", payID))
	mustContain(t, "reverser's banner", page, "Payment reversed.", where)
	mustNotContain(t, "reverser's banner", page, "back in the queue to be paid again", "back in Accounts review to be paid again")

	// The approver: the reversal's one notice, saying it is back with them.
	var afterReversal []shortfallNotice
	for _, n := range shortfallNotices(t, s, approverID, reqID) {
		if n.event == notify.EventPaymentReversed || n.event == notify.EventPaymentReversedReview ||
			(n.event == notify.EventPaymentPartialReview && len(afterReversal) > 0) {
			afterReversal = append(afterReversal, n)
		}
	}
	if len(afterReversal) != 1 || afterReversal[0].event != notify.EventPaymentReversedReview {
		t.Fatalf("approver's notices about the reversal = %+v, want one %s", afterReversal, notify.EventPaymentReversedReview)
	}
	if got := afterReversal[0].title + " " + afterReversal[0].body; !strings.Contains(got, "back with you to decide again") || strings.Contains(got, "Accounts to be paid") {
		t.Fatalf("approver's notice = %q, want it to say the request is back with them", got)
	}

	// The requester and the payer: where it went, never "back with Accounts".
	for name, who := range map[string]int64{"requester": s.accountsR3Raiser(), "payer": s.admin().ID} {
		var said string
		for _, n := range shortfallNotices(t, s, who, reqID) {
			if n.event == notify.EventPaymentReversed || n.event == notify.EventPaymentReversedAccounts {
				said += n.title + " " + n.body
			}
		}
		if !strings.Contains(said, where) || strings.Contains(said, "back with Accounts") || strings.Contains(said, "back to be paid again") {
			t.Fatalf("%s's reversal notice = %q, want it to say %q", name, said, where)
		}
	}

	// Other surfaces: the approver's partial-review tab, its count and Home.
	shortfallWaitsOnApprover(t, approver)
}

// b-L05: with ₹0 left paid the approver is not offered Accept and close, a
// posted accept is refused with a sentence, and the request stays owed.
func TestShortfallAcceptRefusedWithNothingPaid(t *testing.T) {
	s, reqID, _, _, approver, _ := shortfallAcceptedThenReversed(t)
	review := approver.get(fmt.Sprintf("/requests/%d/partial-review", reqID))
	mustContain(t, "partial review with nothing paid", review, "Keep balance payable")
	mustNotContain(t, "partial review with nothing paid", review, `id="close-sheet"`, ">Accept and close</button>")

	before := len(shortfallNotices(t, s, s.accountsR3Raiser(), reqID))
	resp := approver.postForm(fmt.Sprintf("/requests/%d/accept-partial", reqID), url.Values{"note": {"close it"}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "refused accept", body, "Nothing has been paid on this request yet, so there is no shortfall to accept. Choose Keep balance payable to send it back to Accounts.")
	if got := requestStatusApp(t, s, reqID); got != "partial_review" {
		t.Fatalf("status after a refused accept = %q, want partial_review", got)
	}
	// Other surfaces: nobody is told it closed, and it still waits on the approver.
	for _, n := range shortfallNotices(t, s, s.accountsR3Raiser(), reqID)[before:] {
		if n.event == notify.EventPaymentPartialAccepted {
			t.Fatalf("the requester was told a refused accept closed the request: %+v", n)
		}
	}
	detail := approver.get(fmt.Sprintf("/requests/%d", reqID))
	mustNotContain(t, "request page after a refused accept", detail, "Completed — partly paid")
	shortfallWaitsOnApprover(t, approver)

	// Keeping the balance payable still works.
	requireStatus(t, approver.postForm(fmt.Sprintf("/requests/%d/accept-partial", reqID), url.Values{"decision": {"continue"}, "note": {"Pay it to the right account"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, reqID); got == "partial_review" || got == "completed_partial" {
		t.Fatalf("status after keeping the balance payable = %q", got)
	}
}
