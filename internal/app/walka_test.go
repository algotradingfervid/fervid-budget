package app

// Walk fixes F7, F1, F8 and F2 (final walk, 2026-12-02), through the real
// HTTP app. Each test checks surfaces other than the one acted on: the
// verbal tab, the review list, the notices and the requests export.

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// walkAStopApprover makes user uid unable to approve through the Users
// screen, confirming the stranded-work warning: how "role" swaps their
// Manager role for Requester, "deactivated" deactivates them.
func walkAStopApprover(t *testing.T, s *appTestServer, uid int64, how string) {
	t.Helper()
	u, err := s.st.UserByID(s.ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	form := strandUserForm(u, true, s.roleIDByName(t, "Requester"))
	if how == "deactivated" {
		form = strandUserForm(u, false, s.roleIDByName(t, "Manager"))
	}
	s.loginAdmin()
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
}

// walkALiveNotices counts uid's notices of event on request id that are
// neither retired nor resolved: what still asks something of them.
func walkALiveNotices(t *testing.T, s *appTestServer, uid int64, event string, id int64) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=? AND request_id=? AND superseded_at IS NULL AND resolved_at IS NULL`,
		uid, event, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// walkANoticeBody is the body of uid's latest notice of event on id.
func walkANoticeBody(t *testing.T, s *appTestServer, uid int64, event string, id int64) string {
	t.Helper()
	var title, body string
	if err := s.st.DB().QueryRow(`SELECT title, body FROM notifications WHERE user_id=? AND event=? AND request_id=? ORDER BY id DESC LIMIT 1`,
		uid, event, id).Scan(&title, &body); err != nil {
		t.Fatalf("no %s notice for user %d: %v", event, uid, err)
	}
	return title + "\n" + body
}

// walkASetReview switches Accounts review on or off.
func walkASetReview(t *testing.T, s *appTestServer, on bool) {
	t.Helper()
	v := "0"
	if on {
		v = "1"
	}
	if _, err := s.st.DB().Exec(`UPDATE app_settings SET value=? WHERE key='accounts_review_enabled'`, v); err != nil {
		t.Fatal(err)
	}
}

// F7: a verbal approval from an approver who can no longer approve (lost the
// role, or deactivated) is refused everywhere with a sentence: the AM's
// review list and Approve & assign, the verbal tab, pay-verbal and recording
// another verbal approval. Those told they may pay hear it no longer stands,
// and the request page says it waits for reassignment.
func TestWalkAVerbalFromApproverWhoCannotActIsRefusedEverywhere(t *testing.T) {
	for i, how := range []string{"role", "deactivated"} {
		t.Run(how, func(t *testing.T) {
			f := newReviewAppFixture(t)
			s := f.s
			seq := 701 + i
			id := lfVerbalMarked(t, f, seq)
			num := requestNumber(seq)
			path := fmt.Sprintf("/requests/%d", id)

			s.login(f.am.Email, amPassword)
			mustContain(t, "AM's review list before", s.get("/accounts-review"), num)
			review := s.get(path + "/accounts-review")
			revision := requestRevisionFromPage(t, review)

			walkAStopApprover(t, s, f.approverID, how)

			// Notices: the AM told "you may pay it" hears it no longer stands.
			if n := noticeCount(t, s, f.am.ID, notify.EventVerbalLapsed, id); n != 1 {
				t.Fatalf("AM's no-longer-stands notices after the approver stopped = %d, want 1", n)
			}
			if n := lfVerbalOpenNotices(t, s, f.am.ID, id); n != 0 {
				t.Fatalf("AM's \"can be paid\" notice still open (%d)", n)
			}

			s.login(f.am.Email, amPassword)
			mustNotContain(t, "AM's review list", s.get("/accounts-review"), num)
			mustNotContain(t, "AM's verbal tab", s.get("/accounts-queue?tab=verbal"), num)
			// The page opened before the change: Approve & assign is refused.
			resp := s.postForm(path+"/accounts-approve", url.Values{"checked": {"on"}, "assignee_id": {fmt.Sprint(f.acc.ID)},
				"deductions": {"none"}, "revision": {revision}})
			requireStatus(t, resp, http.StatusConflict)
			mustContain(t, "refused Approve & assign", responseBody(t, resp), "Kavita Rao can no longer approve requests, so a verbal approval from them does not count")
			if got := requestStatusApp(t, s, id); got != "pending" {
				t.Fatalf("status after a refused Approve & assign = %q, want pending", got)
			}

			// The requester cannot record another verbal approval from them.
			s.login(f.requester.Email, "RequesterPass123")
			mustContain(t, "mark-urgent window", s.get(path+"/mark-urgent"), "Kavita Rao can no longer approve requests")
			resp = s.postForm(path+"/mark-urgent", url.Values{"urgency_reason": {"Generator down again"}, "verbal": {"on"},
				"verbal_how": {"phone"}, "verbal_on": {time.Now().Format("2006-01-02")}})
			requireStatus(t, resp, http.StatusBadRequest)
			mustContain(t, "refused verbal approval", responseBody(t, resp), "Kavita Rao can no longer approve requests, so a verbal approval from them does not count")
			mustContain(t, "requester's page", s.get(path), "Ask an administrator to reassign it")

			// Review off: Accounts' pay-verbal says why and refuses.
			walkASetReview(t, s, false)
			s.login(f.acc.Email, accPassword)
			mustNotContain(t, "Accounts' verbal tab", s.get("/accounts-queue?tab=verbal"), num)
			window := s.get(path + "/pay-verbal")
			mustContain(t, "pay-verbal window", window, "It waits for an administrator to reassign it")
			resp = s.postForm(path+"/pay-verbal", url.Values{"checked": {"on"}, "revision": {requestRevisionFromPage(t, window)}})
			requireStatus(t, resp, http.StatusBadRequest)
			mustContain(t, "refused pay-verbal", responseBody(t, resp), "can no longer approve requests")
			if got := requestStatusApp(t, s, id); got != "pending" {
				t.Fatalf("status after a refused pay-out = %q, want pending", got)
			}
		})
	}
}

// F7: reassigning the request forgets the verbal approval the stopped
// approver gave, so it does not count as the new approver's.
func TestWalkAReassignForgetsTheStoppedApproversVerbalApproval(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := lfVerbalMarked(t, f, 711)
	walkAStopApprover(t, s, f.approverID, "role")
	rakesh := seedThirdApprover(t, s)
	s.loginAdmin()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reassign-approver", id),
		url.Values{"manager_id": {fmt.Sprint(rakesh)}, "reason": {"Kavita moved teams"}}), http.StatusSeeOther)
	r, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.ManagerID != rakesh || r.VerbalOn != "" || r.VerbalHow != "" || r.VerbalApproverID != nil {
		t.Fatalf("after reassignment: approver %d verbal %q/%q giver %v; want Rakesh and no verbal approval", r.ManagerID, r.VerbalHow, r.VerbalOn, r.VerbalApproverID)
	}
	s.login(f.am.Email, amPassword)
	mustNotContain(t, "AM's review list", s.get("/accounts-review"), requestNumber(711))
}

// walkAPaidOnVerbal is an urgent request the requester recorded a verbal
// approval on and Accounts (review off) took to pay on it: the approver now
// holds a "record your approval" notice.
func walkAPaidOnVerbal(t *testing.T, f reviewAppFixture, seq int) int64 {
	t.Helper()
	s := f.s
	id := lfVerbalMarked(t, f, seq)
	walkASetReview(t, s, false)
	s.login(f.acc.Email, accPassword)
	path := fmt.Sprintf("/requests/%d/pay-verbal", id)
	requireStatus(t, s.postForm(path, url.Values{"checked": {"on"}, "revision": {requestRevisionFromPage(t, s.get(path))}}), http.StatusSeeOther)
	if n := walkALiveNotices(t, s, f.approverID, notify.EventApprovalToRecord, id); n != 1 {
		t.Fatalf("approver's live record-your-approval notices = %d, want 1", n)
	}
	return id
}

// F1 + F8: a dispute of a reserved, unpaid request sends it back to the
// approver with a fresh live ask; "record your approval" is retired; the
// notice to Accounts says nothing was paid. Then the approver approves and
// Accounts pays: the CSV keeps the dispute as the page shows it (F2).
func TestWalkADisputeOfAReservationAsksAgainAndSaysNothingWasPaid(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := walkAPaidOnVerbal(t, f, 721)
	path := fmt.Sprintf("/requests/%d", id)
	if n := walkALiveNotices(t, s, f.approverID, notify.EventRequestSubmitted, id); n != 0 {
		t.Fatalf("approver already had a live ask (%d)", n)
	}

	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.postForm(path+"/dispute-verbal", url.Values{"note": {"Nobody called me."}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, id); got != "pending" {
		t.Fatalf("status after the dispute = %q, want pending", got)
	}
	if n := walkALiveNotices(t, s, f.approverID, notify.EventRequestSubmitted, id); n != 1 {
		t.Fatalf("approver's live \"needs your approval\" asks after the dispute = %d, want 1", n)
	}
	if n := walkALiveNotices(t, s, f.approverID, notify.EventApprovalToRecord, id); n != 0 {
		t.Fatalf("approver's \"record your approval\" still live after the dispute (%d)", n)
	}
	got := walkANoticeBody(t, s, f.acc.ID, notify.EventVerbalDisputed, id)
	mustContain(t, "dispute notice to Accounts", got, "Nothing was paid on it", "back with Kavita Rao to approve in the app")
	mustNotContain(t, "dispute notice to Accounts", got, "it was paid on", "Check what was paid")
	// The notification centre agrees: the ask is live, not greyed.
	centre := s.get("/notifications")
	mustContain(t, "approver's centre", centre, requestNumber(721)+" needs your approval")

	// Approved in the app and paid in full: the CSV still shows the dispute.
	page := s.get(path)
	requireStatus(t, s.postForm(path+"/approve", url.Values{"approved_amount": {"2,500"}, "revision": {requestRevisionFromPage(t, page)}}), http.StatusSeeOther)
	if n := walkALiveNotices(t, s, f.approverID, notify.EventRequestSubmitted, id); n != 0 {
		t.Fatalf("approver's ask still live after approving (%d)", n)
	}
	walkAPayInFull(t, f, id)
	walkACheckCSVDispute(t, s, id, requestNumber(721), "Nobody called me.")
}

// walkAPayInFull records a settled payment of the approved amount on id.
func walkAPayInFull(t *testing.T, f reviewAppFixture, id int64) {
	t.Helper()
	r, err := f.s.st.Request(f.s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	acc, err := f.s.st.UserByID(f.s.ctx, f.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status == "approved" {
		if err := f.s.st.ReserveRequest(f.s.ctx, acc, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.s.st.RecordPaymentForRequest(f.s.ctx, acc, id, store.PaymentInput{PaidOn: time.Now().Format("2006-01-02"),
		Amount: *r.ApprovedAmount, PaymentMode: "neft", ReferenceNo: "UTR-WALKA"}, "settled", "", nil); err != nil {
		t.Fatal(err)
	}
}

// walkACheckCSVDispute checks the requests export's dispute columns for
// number against the request page's dispute banner.
func walkACheckCSVDispute(t *testing.T, s *appTestServer, id int64, number, note string) {
	t.Helper()
	s.loginAdmin()
	r, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	d := r.VerbalDispute()
	if d.At == nil {
		t.Fatal("the request has no standing dispute")
	}
	day := d.At.Local().Format("2006-01-02")
	mustContain(t, "request page", s.get(fmt.Sprintf("/requests/%d", id)), "disputed a verbal approval on this request", note)
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(s.get("/requests/export.csv?bucket=all"), "\uFEFF"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[h] = i
	}
	for _, row := range rows[1:] {
		if !strings.Contains(strings.Join(row, ","), number) {
			continue
		}
		if row[col["Verbal approval disputed"]] != day || row[col["Dispute note"]] != note {
			t.Fatalf("CSV dispute cells = %q / %q, want %q / %q", row[col["Verbal approval disputed"]], row[col["Dispute note"]], day, note)
		}
		return
	}
	t.Fatalf("%s is not in the export", number)
}

// F1: a dispute with money still paid keeps the request where it is, sends
// no new ask, and the notice says what is paid.
func TestWalkADisputeWithMoneyPaidSaysWhatIsPaid(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 731, true)
	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/dispute-verbal", id), url.Values{"note": {"Not me."}}), http.StatusSeeOther)
	if n := noticeCount(t, s, f.approverID, notify.EventRequestSubmitted, id); n != 0 {
		t.Fatalf("an ask went out although the request stayed with Accounts (%d)", n)
	}
	got := walkANoticeBody(t, s, f.acc.ID, notify.EventVerbalDisputed, id)
	mustContain(t, "dispute notice", got, "₹4,000.00 is paid on it. Check what was paid")
}

// F8: "asked to cancel" is retired once the cancellation is declined, for
// the approver and the accountant alike; their unread count drops.
func TestWalkACancellationAskIsRetiredOnceDecided(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := s.seedApprovedRequest(741, f.requester.ID, f.approverID, f.headID, 90000)
	s.login(f.requester.Email, "RequesterPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/cancel-request", id), url.Values{"reason": {"Ordered twice"}}), http.StatusSeeOther)
	if n := walkALiveNotices(t, s, f.approverID, notify.EventCancellationRequested, id); n != 1 {
		t.Fatalf("approver's live cancellation asks = %d, want 1", n)
	}
	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/cancellation", id), url.Values{"decision": {"decline"}, "note": {"Still needed"}}), http.StatusSeeOther)
	if n := walkALiveNotices(t, s, f.approverID, notify.EventCancellationRequested, id); n != 0 {
		t.Fatalf("approver's cancellation ask still live after the decline (%d)", n)
	}
	var unread int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND request_id=? AND read_at IS NULL AND superseded_at IS NULL AND event='request_cancellation_requested'`,
		f.approverID, id).Scan(&unread); err != nil {
		t.Fatal(err)
	}
	if unread != 0 {
		t.Fatalf("unread cancellation asks = %d, want 0", unread)
	}
}

// Coordinator item: releasing a reservation taken on an unrecorded verbal
// approval sends the request back to awaiting approval, so the release
// page's warning says so instead of "back in the open queue"; an ordinary
// reservation keeps the open-queue sentence.
func TestWalkAReleasePageSaysWhereAVerbalReservationGoes(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 751, false)
	s.loginAdmin()
	page := s.get(fmt.Sprintf("/requests/%d/reservation", id))
	mustContain(t, "verbal release page", page, "Releasing sends the request back to Awaiting approval, not to the open queue")
	mustNotContain(t, "verbal release page", page, "Releasing puts the request back in the open queue")
	// Released, it is where the page said: awaiting approval.
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/release", id), url.Values{"reason": {"Wrong request"}, "confirm": {"on"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, id); got != "pending" {
		t.Fatalf("status after release = %q, want pending", got)
	}
	plain := s.seedApprovedRequest(752, f.requester.ID, f.approverID, f.headID, 90000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, f.acc.ID, plain); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "plain release page", s.get(fmt.Sprintf("/requests/%d/reservation", plain)), "Releasing puts the request back in the open queue")
}
