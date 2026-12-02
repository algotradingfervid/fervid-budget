package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"fervidbudget/internal/notify"
)

// looseNoticesAbout counts uid's in-app notifications, of any event, about
// request id.
func looseNoticesAbout(t *testing.T, s *appTestServer, uid, id int64) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND request_id=?`, uid, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// V-req-27: "…is being paid on your verbal approval — record your approval"
// goes to the approver who gave it, never the requester, even when the
// stored rule still has the requester switched on (the seeded default).
func TestLooseApprovalToRecordTellsOnlyTheApprover(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	if _, err := s.st.DB().Exec(`UPDATE notification_settings SET include_requester=1 WHERE event='approval_to_record'`); err != nil {
		t.Fatal(err)
	}
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(170), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(18500000),
		"purpose": "Generator repair", "short_title": "Generator alternator repair", "vendor_payee": "Shakti Power Systems",
		"requester_id": f.requester.ID, "manager_id": f.approverID, "urgent": 1, "urgency_reason": "Generator down",
		"submitted_at": sqlNow, "verbal_how": "phone", "verbal_on": time.Now().Format("2006-01-02"), "verbal_note": "on call", "verbal_recorded_by": f.requester.ID,
	})
	s.login(f.am.Email, amPassword)
	page := s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	form := url.Values{"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)}, "checked": {"on"},
		"deductions": {"none"}}
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/accounts-approve", id), form), http.StatusSeeOther)
	if n := reqflowNotices(t, s, f.approverID, notify.EventApprovalToRecord, id); n != 1 {
		t.Fatalf("the approver got %d approval-to-record notices, want 1", n)
	}
	if n := reqflowNotices(t, s, f.requester.ID, notify.EventApprovalToRecord, id); n != 0 {
		t.Fatalf("the requester was told to record an approval (%d notices)", n)
	}
	rule, err := s.st.NotificationSetting(s.ctx, notify.EventApprovalToRecord)
	if err != nil {
		t.Fatal(err)
	}
	if rule.IncludeRequester {
		t.Fatal("the approval-to-record rule still reads as telling the requester")
	}
}

// One action tells each person at most once (fix round 2): the requester's
// answer to a hold tells the accountant holding it "hold answered", not that
// and "comment added" as well.
func TestLooseHoldAnswerTellsTheHolderOnce(t *testing.T) {
	p := newReqflowParty(t)
	s := p.s
	id := s.seedApprovedRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	if err := s.st.HoldRequest(s.ctx, p.accountant, id, "Please upload the stamped invoice copy."); err != nil {
		t.Fatal(err)
	}
	// The accountant holding it (as an assignee keeps a hold under Accounts
	// review).
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, p.accountant.ID, id); err != nil {
		t.Fatal(err)
	}
	before := looseNoticesAbout(t, s, p.accountant.ID, id)
	p.asRita()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {"Uploaded the stamped copy."}}), http.StatusSeeOther)
	if n := reqflowNotices(t, s, p.accountant.ID, notify.EventHoldAnswered, id); n != 1 {
		t.Fatalf("the holder got %d hold-answered notices, want 1", n)
	}
	if n := looseNoticesAbout(t, s, p.accountant.ID, id) - before; n != 1 {
		t.Fatalf("the holder got %d notices for one answer, want 1", n)
	}
	// The approver, who is not told of the hold answer, still hears of the
	// comment.
	if n := reqflowNotices(t, s, p.kavita, notify.EventRequestComment, id); n != 1 {
		t.Fatalf("the approver got %d comment notices, want 1", n)
	}
	// A later comment is not an answer to the hold: the holder hears of it as
	// a comment.
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {"Also sent it by courier."}}), http.StatusSeeOther)
	if n := reqflowNotices(t, s, p.accountant.ID, notify.EventRequestComment, id); n != 1 {
		t.Fatalf("the holder got %d comment notices for the second comment, want 1", n)
	}
}

// One action tells each person at most once: withdrawing a request with a
// verbal approval tells someone who qualifies for both "withdrawn" and
// "withdrawn after a verbal approval" only the second, more specific, one.
func TestLooseVerbalWithdrawalTellsEachPersonOnce(t *testing.T) {
	p := newReqflowParty(t)
	s := p.s
	admin, err := s.st.UserByEmail(s.ctx, "admin@example.test")
	if err != nil {
		t.Fatal(err)
	}
	// The administrator chose to tell Accounts of every withdrawal too.
	rule, err := s.st.NotificationSetting(s.ctx, notify.EventRequestWithdrawn)
	if err != nil {
		t.Fatal(err)
	}
	rule.IncludeAccounts = true
	if err := s.st.SetNotificationSetting(s.ctx, admin, rule); err != nil {
		t.Fatal(err)
	}
	id := s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET urgent=1, urgency_reason='Pump down', verbal_how='phone',
		verbal_on=date('now','localtime'), verbal_note='yes on call', verbal_recorded_by=?, verbal_approver_id=? WHERE id=?`, p.rita.ID, p.kavita, id); err != nil {
		t.Fatal(err)
	}
	// Recording it told the accountant they may pay it (a-L06: the
	// do-not-pay notice goes to those told).
	lfVerbalToldMayPay(t, s, id, p.accountant.ID)
	p.asRita()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/withdraw", id), url.Values{}), http.StatusSeeOther)
	if n := reqflowNotices(t, s, p.accountant.ID, notify.EventVerbalWithdrawn, id); n != 1 {
		t.Fatalf("the accountant got %d do-not-pay notices, want 1", n)
	}
	if n := looseNoticesAbout(t, s, p.accountant.ID, id) - 1; n != 1 {
		t.Fatalf("the accountant got %d notices for one withdrawal, want 1", n)
	}
	// The approver, who may not pay it, still gets the plain withdrawal.
	if n := reqflowNotices(t, s, p.kavita, notify.EventRequestWithdrawn, id); n != 1 {
		t.Fatalf("the approver got %d withdrawn notices, want 1", n)
	}
}
