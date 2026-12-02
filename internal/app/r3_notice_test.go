package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// Round 3, task NOTICE (ruling R3-16), through the real HTTP app.

// noticeCount is how many notification rows user uid has for event on
// request id.
func noticeCount(t *testing.T, s *appTestServer, uid int64, event string, id int64) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=? AND request_id=?`, uid, event, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// noticeUrgentPending is an urgent reimbursement awaiting the fixture's
// approver, with or without a verbal approval recorded by the requester.
func noticeUrgentPending(t *testing.T, f reviewAppFixture, seq int, verbal bool) int64 {
	t.Helper()
	cols := map[string]any{
		"number": requestNumber(seq), "status": "pending", "treatment": "budget", "type": "reimbursement",
		"project_id": projectOf(t, f.s, f.headID), "head_id": f.headID, "amount": int64(250000),
		"purpose": "Generator fuel", "short_title": "Generator fuel", "expense_date": "2026-07-01", "vendor_payee": "Fuel Depot",
		"requester_id": f.requester.ID, "manager_id": f.approverID, "urgent": 1, "urgency_reason": "Generator down",
		"submitted_at": sqlNow,
	}
	if verbal {
		cols["verbal_how"], cols["verbal_on"], cols["verbal_note"], cols["verbal_recorded_by"] = "phone", time.Now().Format("2006-01-02"), "on call", f.requester.ID
	}
	return f.s.insertRequest(t, cols)
}

// INT-02: with Accounts review on, an urgent request's urgency reaches the
// Accounts Managers when it enters review, and the assignee when it is
// assigned. Plain Accounts colleagues are not told before it is theirs.
func TestNoticeR3UrgentUnderReviewReachesTheAccountsManagersAndTheAssignee(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := noticeUrgentPending(t, f, 160, false)

	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"2,500"}, "revision": {requestRevisionFromPage(t, page)}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, id); got != "accounts_review" {
		t.Fatalf("status = %q, want accounts_review", got)
	}
	if n := noticeCount(t, s, f.am.ID, notify.EventRequestUrgent, id); n != 1 {
		t.Errorf("Accounts Manager's urgent notices on entering review = %d, want 1", n)
	}
	if n := noticeCount(t, s, f.acc.ID, notify.EventRequestUrgent, id); n != 0 {
		t.Errorf("an Accounts colleague was told of an urgent request still in review (%d rows)", n)
	}

	s.login(f.am.Email, amPassword)
	review := s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/accounts-approve", id), url.Values{
		"revision": {requestRevisionFromPage(t, review)}, "assignee_id": {fmt.Sprint(f.acc.ID)}, "deductions": {"none"},
		"ded_kind": {"tds"}, "ded_section": {""}, "ded_rate": {""}, "ded_amount": {""}, "ded_note": {""}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, id); got != "processing" {
		t.Fatalf("status after assignment = %q, want processing", got)
	}
	// The assignee is told through their own assignment notice, marked
	// urgent; the urgent event is not sent again (review ruling on R3-16).
	if title := noticeTitle(t, s, f.acc.ID, notify.EventRequestAssigned, id); !strings.HasPrefix(title, "URGENT: ") {
		t.Errorf("assignee's assignment notice = %q, want it marked URGENT", title)
	}
	if n := noticeCount(t, s, f.acc.ID, notify.EventRequestUrgent, id); n != 0 {
		t.Errorf("the urgent event was sent again at assignment (%d rows)", n)
	}
	if n := noticeCount(t, s, f.am.ID, notify.EventRequestUrgent, id); n != 1 {
		t.Errorf("Accounts Manager's urgent notices after assigning = %d, want still 1", n)
	}
}

// Control: a request that is not urgent raises no urgent notice on the same
// path.
func TestNoticeR3NotUrgentUnderReviewRaisesNoUrgentNotice(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := s.seedPendingRequest(161, f.requester.ID, f.approverID, f.headID, 250000)
	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"2,500"}, "revision": {requestRevisionFromPage(t, page)}}), http.StatusSeeOther)
	if n := noticeCount(t, s, f.am.ID, notify.EventRequestUrgent, id); n != 0 {
		t.Errorf("urgent notices for a request that is not urgent = %d", n)
	}
	if n := noticeCount(t, s, f.am.ID, notify.EventAccountsReviewNeeded, id); n != 1 {
		t.Errorf("review notices = %d, want 1", n)
	}
}

// INT-03: while Accounts review is on, the verbal-approval notice goes to the
// Accounts Managers, who can pay it, and not to the Accounts colleagues, who
// can't. With review off it goes to those holding payment:pay_verbal, and
// not to someone who only processes payments.
func TestNoticeR3VerbalApprovalNoticeGoesOnlyToThoseWhoCanPay(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	processOnly := s.seedProbeUser("noverbal@example.test", "No Verbal", "NoVerbalPass123", "Accounts without verbal",
		[]store.Grant{{Resource: "payment", Action: "process"}}, []store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}})
	markVerbal := func(seq int) int64 {
		id := s.seedPendingRequest(seq, f.requester.ID, f.approverID, f.headID, 250000)
		s.login(f.requester.Email, "RequesterPass123")
		requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/mark-urgent", id), url.Values{
			"urgency_reason": {"Generator down"}, "verbal": {"on"}, "verbal_how": {"phone"},
			"verbal_on": {time.Now().Format("2006-01-02")}, "verbal_note": {"on call"}}), http.StatusSeeOther)
		return id
	}

	on := markVerbal(162)
	for who, uid := range map[string]int64{"approver": f.approverID, "Accounts Manager": f.am.ID} {
		if noticeCount(t, s, uid, notify.EventRequestVerbalApproval, on) != 1 {
			t.Errorf("review on: the %s was not told", who)
		}
	}
	for who, uid := range map[string]int64{"Accounts colleague": f.acc.ID, "process-only user": processOnly.ID} {
		if n := noticeCount(t, s, uid, notify.EventRequestVerbalApproval, on); n != 0 {
			t.Errorf("review on: the %s, who can't pay it, was told (%d rows)", who, n)
		}
	}

	if err := s.st.SetAppSetting(s.ctx, s.admin(), store.SettingAccountsReview, "0"); err != nil {
		t.Fatal(err)
	}
	off := markVerbal(163)
	for who, uid := range map[string]int64{"approver": f.approverID, "Accounts colleague": f.acc.ID} {
		if noticeCount(t, s, uid, notify.EventRequestVerbalApproval, off) != 1 {
			t.Errorf("review off: the %s was not told", who)
		}
	}
	if n := noticeCount(t, s, processOnly.ID, notify.EventRequestVerbalApproval, off); n != 0 {
		t.Errorf("review off: a user without payment:pay_verbal was told (%d rows)", n)
	}
}

// USR-12: under review, an Accounts colleague's old link to the verbal tab,
// or to the pay-verbal window, lands on a tab they can use with a sentence,
// never on a 403.
func TestNoticeR3VerbalTabRedirectsThoseWhoCannotPay(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := noticeUrgentPending(t, f, 164, true)

	s.login(f.acc.Email, accPassword)
	for _, path := range []string{"/accounts-queue?tab=verbal", fmt.Sprintf("/requests/%d/pay-verbal", id)} {
		resp := s.request(http.MethodGet, path, nil, "")
		requireStatus(t, resp, http.StatusSeeOther)
		resp.Body.Close()
		loc := resp.Header.Get("Location")
		if !strings.HasPrefix(loc, "/accounts-queue") || strings.Contains(loc, "tab=verbal") {
			t.Fatalf("%s redirects to %q, want another queue tab", path, loc)
		}
		page := s.get(loc)
		if !strings.Contains(strings.ToLower(page), "only an accounts manager pays on a verbal approval") {
			t.Errorf("%s: the queue does not say why it moved:\n%s", path, firstLines(page))
		}
		mustNotContain(t, "redirected queue", page, fmt.Sprintf("/requests/%d/pay-verbal", id))
	}

	// Positive control: the Accounts Manager is answered the tab, with the
	// button.
	s.login(f.am.Email, amPassword)
	mustContain(t, "Accounts Manager's verbal tab", s.get("/accounts-queue?tab=verbal"), requestNumber(164), fmt.Sprintf("/requests/%d/pay-verbal", id))
}

// The grant itself: someone who processes payments but may not pay on a
// verbal approval is moved off the tab with a sentence too.
func TestNoticeR3VerbalTabRedirectsWithoutTheGrant(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	s.seedProbeUser("noverbal@example.test", "No Verbal", "NoVerbalPass123", "Accounts without verbal",
		[]store.Grant{{Resource: "payment", Action: "process"}}, []store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}})
	s.login("noverbal@example.test", "NoVerbalPass123")
	resp := s.request(http.MethodGet, "/accounts-queue?tab=verbal", nil, "")
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	page := s.get(resp.Header.Get("Location"))
	if !strings.Contains(strings.ToLower(page), "you do not have permission to pay on a verbal approval") {
		t.Errorf("the queue does not say why it moved:\n%s", firstLines(page))
	}
	mustNotContain(t, "redirected queue", page, requestNumber(26))
}

// USR-02: under review, an urgent request with no verbal approval recorded
// is not offered for verbal pay; its card says what must happen first, and
// the window's address explains instead of bouncing silently.
func TestNoticeR3PayVerbalOfferedOnlyWhenItCanWork(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	none := noticeUrgentPending(t, f, 165, false)
	recorded := noticeUrgentPending(t, f, 166, true)

	s.login(f.am.Email, amPassword)
	tab := s.get("/accounts-queue?tab=verbal")
	card := between(t, tab, requestNumber(165), "</div>\n  </div>")
	mustNotContain(t, "card without a verbal approval", card, "Pay on verbal approval")
	mustContain(t, "card without a verbal approval", card, "Sneha Pillai must record the verbal approval before it can be paid")
	mustContain(t, "card with a verbal approval", tab, fmt.Sprintf(`href="/requests/%d/pay-verbal">Pay on verbal approval`, recorded))

	resp := s.request(http.MethodGet, fmt.Sprintf("/requests/%d/pay-verbal", none), nil, "")
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "/accounts-queue?tab=verbal") {
		t.Fatalf("pay-verbal without a verbal approval redirects to %q, want the verbal tab", loc)
	}
	page := s.get(loc)
	if !strings.Contains(strings.ToLower(page), strings.ToLower(requestNumber(165)+" has no verbal approval recorded yet")) {
		t.Errorf("the tab does not say why:\n%s", firstLines(page))
	}

	// Positive control: with a verbal approval, the window leads to the
	// review page.
	resp = s.request(http.MethodGet, fmt.Sprintf("/requests/%d/pay-verbal", recorded), nil, "")
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); loc != fmt.Sprintf("/requests/%d/accounts-review", recorded) {
		t.Fatalf("pay-verbal with a verbal approval redirects to %q, want the review page", loc)
	}
}

// USR-02, the approver: the approver of a request is never offered to pay it
// (batch 1: nobody pays a request they approve).
func TestNoticeR3PayVerbalNotOfferedToTheApprover(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET manager_id=? WHERE id=?`, f.accountant.ID, f.id); err != nil {
		t.Fatal(err)
	}
	// The accountant approves too: a verbal approval counts only from an
	// approver who may approve the request (F7).
	if _, err := s.st.DB().Exec(`INSERT INTO user_roles(user_id, role_id) SELECT ?, id FROM roles WHERE name='Manager'`, f.accountant.ID); err != nil {
		t.Fatal(err)
	}
	// Positive control: another urgent request the accountant neither raised
	// nor approves has the button.
	other := s.insertRequest(t, map[string]any{
		"number": requestNumber(27), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(500000),
		"purpose": "Pump repair", "short_title": "Pump repair", "vendor_payee": "Shakti Power Systems",
		"requester_id": f.requester.ID, "manager_id": f.approverID, "urgent": 1, "urgency_reason": "Pump down",
		"submitted_at": sqlNow, "verbal_how": "phone", "verbal_on": time.Now().Format("2006-01-02"), "verbal_recorded_by": f.requester.ID,
	})
	s.login(f.accountant.Email, verbalAccountantPassword)
	tab := s.get("/accounts-queue?tab=verbal")
	mustContain(t, "approver's verbal tab", tab, requestNumber(26), "You approve this request")
	mustNotContain(t, "approver's verbal tab", tab, fmt.Sprintf("/requests/%d/pay-verbal", f.id))
	mustContain(t, "positive control card", tab, fmt.Sprintf(`href="/requests/%d/pay-verbal">Pay on verbal approval`, other))
}

// The review page's verbal pay-and-assign follows the one rule: an
// Accounts reviewer who may assign but holds no payment:pay_verbal is
// refused, and the request stays pending (positive control:
// TestNoticeR3VerbalPayAndAssignCopiesManagementOnce).
func TestNoticeR3VerbalPayAndAssignNeedsThePayVerbalGrant(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.seedProbeUser("nopay@example.test", "Nina NoPay", "NoPayPass12345", "Reviewer without pay_verbal",
		[]store.Grant{{Resource: "request", Action: "view"}, {Resource: "payment", Action: "process"},
			{Resource: "accounts_review", Action: "approve"}, {Resource: "reservation", Action: "assign"}},
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}})
	id := noticeUrgentPending(t, f, 178, true)
	s.login("nopay@example.test", "NoPayPass12345")
	page := s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	resp := s.postForm(fmt.Sprintf("/requests/%d/accounts-approve", id), url.Values{
		"revision": {requestRevisionFromPage(t, page)}, "assignee_id": {fmt.Sprint(f.acc.ID)}, "deductions": {"none"}, "checked": {"on"},
		"ded_kind": {"tds"}, "ded_section": {""}, "ded_rate": {""}, "ded_amount": {""}, "ded_note": {""}})
	requireStatus(t, resp, http.StatusForbidden)
	resp.Body.Close()
	if got := requestStatusApp(t, s, id); got != "pending" {
		t.Fatalf("status = %q, want pending", got)
	}
}

// DAT-05: the approver's "continue" on a partial payment sends the balance
// back to Accounts review, and the Accounts Manager is told.
func TestNoticeR3ContinuePartialTellsTheAccountsManager(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='partial_review' WHERE id=?`, f.id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id,settlement)
		VALUES(?,date('now'),4000000,'Sundaram Electricals Pvt Ltd','neft','UTR-N1',?,?,'partial')`, f.headID, f.acc.ID, f.id); err != nil {
		t.Fatal(err)
	}
	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/accept-partial", f.id), url.Values{"decision": {"continue"}, "note": {"Pay the rest next week"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("status = %q, want accounts_review", got)
	}
	if n := noticeCount(t, s, f.am.ID, notify.EventAccountsReviewNeeded, f.id); n != 1 {
		t.Errorf("Accounts Manager's review notices = %d, want 1", n)
	}
}

// ACCOUNTS-Q3: closing a partly paid request's balance tells the requester
// and the approver, but never the person who closed it.
func TestNoticeR3BalanceClosedTellsRequesterAndApproverNotTheCloser(t *testing.T) {
	s, kavita, id := accountsR3PartlyPaid(t)
	riya, err := s.st.UserByEmail(s.ctx, "r3-riya@example.test")
	if err != nil {
		t.Fatal(err)
	}
	acc := s.seedRoleUser("r3-acc@example.test", "Asha Accounts", "AccountsPass123", "Accounts")
	s.login("r3-acc@example.test", "AccountsPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/close-balance", id), url.Values{"reason": {"Vendor cancelled the rest of the order"}}), http.StatusSeeOther)
	for who, uid := range map[string]int64{"requester": riya.ID, "approver": kavita.ID} {
		if n := noticeCount(t, s, uid, notify.EventBalanceClosed, id); n != 1 {
			t.Errorf("closed by Accounts: the %s's notices = %d, want 1", who, n)
		}
	}
	if n := noticeCount(t, s, acc.ID, notify.EventBalanceClosed, id); n != 0 {
		t.Errorf("the accountant who closed it was told (%d rows)", n)
	}
	rows, err := s.st.ListNotifications(s.ctx, store.NotificationFilter{UserID: riya.ID, Scope: "all"})
	if err != nil {
		t.Fatal(err)
	}
	var body string
	for _, n := range rows {
		if n.Event == notify.EventBalanceClosed {
			body = n.Title + "\n" + n.Body
		}
	}
	mustContain(t, "balance-closed notice", body, requestNumber(301), "₹4,000.00", "₹10,000.00", "will not be paid")

	// The approver closing it is not told; the requester is.
	two := s.seedApprovedRequest(302, riya.ID, kavita.ID, projectHeadOf(t, s, id), 1000000)
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id,settlement)
		VALUES(?,date('now'),400000,'Acme Landlord','neft','UTR-R3B',?,?,'partial')`, projectHeadOf(t, s, id), acc.ID, two); err != nil {
		t.Fatal(err)
	}
	s.login("r3-kavita@example.test", "ApproverPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/close-balance", two), url.Values{"reason": {"Vendor cancelled the rest of the order"}}), http.StatusSeeOther)
	if n := noticeCount(t, s, riya.ID, notify.EventBalanceClosed, two); n != 1 {
		t.Errorf("closed by the approver: the requester's notices = %d, want 1", n)
	}
	if n := noticeCount(t, s, kavita.ID, notify.EventBalanceClosed, two); n != 0 {
		t.Errorf("the approver who closed it was told (%d rows)", n)
	}
}

// projectHeadOf is the budget head request id is booked to.
func projectHeadOf(t *testing.T, s *appTestServer, id int64) int64 {
	t.Helper()
	var head int64
	if err := s.st.DB().QueryRow(`SELECT head_id FROM payment_requests WHERE id=?`, id).Scan(&head); err != nil {
		t.Fatal(err)
	}
	return head
}

// INT-12: the form's urgent hint promises only what the rules do: a notice,
// which always goes in-app, not an email, which is off by default.
func TestNoticeR3UrgentHintSaysNotified(t *testing.T) {
	s := newAppTestServer(t)
	s.seedHead("Hint")
	s.seedRequester("hint@example.test", "Hina Requester", "RequesterPass123")
	s.login("hint@example.test", "RequesterPass123")
	form := s.get("/requests/new?type=reimbursement")
	mustNotContain(t, "urgent hint", form, "immediate email")
	mustContain(t, "urgent hint", form, "Your approver is notified at once, and Accounts once it is approved.")
}
