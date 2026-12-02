package app

// Leak fixes, group verbal, through the real HTTP app: the follow-up to
// "can be paid on a verbal approval" (a-L06, user decision 4), urgency
// switched off (d-L06), the dispute on the pay and request screens (a-L02)
// and the release wording after a dispute (a-L03).

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"fervidbudget/internal/notify"
)

// lfVerbalMarked is an urgent request the requester marked with a verbal
// approval through the Mark as urgent window, so those who may pay it were
// told "Accounts may pay it now".
func lfVerbalMarked(t *testing.T, f reviewAppFixture, seq int) int64 {
	t.Helper()
	s := f.s
	id := s.seedPendingRequest(seq, f.requester.ID, f.approverID, f.headID, 250000)
	s.login(f.requester.Email, "RequesterPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/mark-urgent", id), url.Values{
		"urgency_reason": {"Generator down"}, "verbal": {"on"}, "verbal_how": {"phone"},
		"verbal_on": {time.Now().Format("2006-01-02")}, "verbal_note": {"on call"}}), http.StatusSeeOther)
	if noticeCount(t, s, f.am.ID, notify.EventRequestVerbalApproval, id) != 1 {
		t.Fatal("the Accounts Manager was not told they may pay it")
	}
	return id
}

// lfVerbalToldMayPay plants the "can be paid on a verbal approval" notice
// the Mark as urgent window sends, for each of uids, on a request whose
// verbal approval a test wrote directly.
func lfVerbalToldMayPay(t *testing.T, s *appTestServer, id int64, uids ...int64) {
	t.Helper()
	for _, uid := range uids {
		if _, err := s.st.DB().Exec(`INSERT INTO notifications(user_id,event,kind,request_id,title,body,href) VALUES(?,'request_verbal_approval','activity',?,'can be paid','', '')`, uid, id); err != nil {
			t.Fatal(err)
		}
	}
}

// lfVerbalOpenNotices counts uid's unresolved "can be paid" notices on id.
func lfVerbalOpenNotices(t *testing.T, s *appTestServer, uid, id int64) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND request_id=? AND event='request_verbal_approval' AND resolved_at IS NULL`, uid, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// a-L06: a return ends the verbal approval; whoever was told they may pay it
// is told it no longer stands, once, and their first notice is resolved. The
// approver, who cannot pay it, and a colleague never told hear nothing of it.
func TestLFVerbalReturnTellsThoseToldTheyMayPay(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := lfVerbalMarked(t, f, 601)

	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/return", id), url.Values{"comment": {"Attach the fuel bill"}}), http.StatusSeeOther)

	if n := noticeCount(t, s, f.am.ID, notify.EventVerbalLapsed, id); n != 1 {
		t.Fatalf("Accounts Manager's no-longer-stands notices = %d, want 1", n)
	}
	for who, uid := range map[string]int64{"Accounts colleague": f.acc.ID, "approver": f.approverID, "requester": f.requester.ID} {
		if n := noticeCount(t, s, uid, notify.EventVerbalLapsed, id); n != 0 {
			t.Errorf("the %s was told it no longer stands (%d)", who, n)
		}
	}
	if n := lfVerbalOpenNotices(t, s, f.am.ID, id); n != 0 {
		t.Fatalf("the Accounts Manager's \"can be paid\" notice is still open (%d)", n)
	}
	// A later action on the request does not tell them again.
	s.login(f.requester.Email, "RequesterPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/withdraw", id), url.Values{}), http.StatusSeeOther)
	if n := noticeCount(t, s, f.am.ID, notify.EventVerbalLapsed, id) + noticeCount(t, s, f.am.ID, notify.EventVerbalWithdrawn, id); n != 1 {
		t.Fatalf("follow-ups after a second action = %d, want still 1", n)
	}
	// The Accounts Manager's own screens agree: the verbal tab no longer has it.
	s.login(f.am.Email, amPassword)
	mustNotContain(t, "AM's verbal tab", s.get("/accounts-queue?tab=verbal"), requestNumber(601))
}

// d-L06 with decision 4: switching urgency off tells those told they may
// pay; the pay-verbal window says why it cannot be paid; the requester's
// page still shows the urgent request.
func TestLFVerbalUrgencyOffTellsThoseToldTheyMayPay(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := lfVerbalMarked(t, f, 602)

	s.loginAdmin()
	requireStatus(t, s.postForm("/configuration", url.Values{"urgency_mode": {"disabled"}, "number_prefix": {"LF"}}), http.StatusSeeOther)
	if n := noticeCount(t, s, f.am.ID, notify.EventVerbalLapsed, id); n != 1 {
		t.Fatalf("Accounts Manager's no-longer-stands notices after urgency off = %d, want 1", n)
	}
	s.login(f.am.Email, amPassword)
	mustContain(t, "pay-verbal window", s.get(fmt.Sprintf("/requests/%d/pay-verbal", id)),
		"Marking a request urgent is switched off in Configuration, so this request cannot be paid on a verbal approval.")
	mustNotContain(t, "AM's verbal tab", s.get("/accounts-queue?tab=verbal"), requestNumber(602))
	mustNotContain(t, "AM's review list", s.get("/accounts-review"), requestNumber(602))
}

// a-L02: the giver disputes; the request is back with them, the request page
// and the pay-verbal window say so, and a typed-in verbal approval is
// refused with a sentence.
func TestLFVerbalDisputeIsShownAndRefused(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 603, false)
	path := fmt.Sprintf("/requests/%d", id)
	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.postForm(path+"/dispute-verbal", url.Values{"note": {"Nobody called me."}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, id); got != "pending" {
		t.Fatalf("status after the dispute = %q, want pending", got)
	}
	mustContain(t, "approver's page", s.get(path), `id="verbal-bar"`, "Kavita Rao disputed a verbal approval on this request", "Nobody called me.")

	s.loginAdmin()
	if _, err := s.st.DB().Exec(`UPDATE app_settings SET value='0' WHERE key='accounts_review_enabled'`); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "pay-verbal window", s.get(path+"/pay-verbal"), `id="pay-verbal-blocked"`, "so it can never be paid on a verbal approval")
	resp := s.postForm(path+"/pay-verbal", url.Values{"checked": {"on"}, "verbal_how": {"phone"}, "verbal_on": {time.Now().Format("2006-01-02")}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "refused pay-verbal", responseBody(t, resp), "can never be paid on a verbal approval")
	if got := requestStatusApp(t, s, id); got != "pending" {
		t.Fatalf("status after a refused pay-out = %q, want pending", got)
	}
}

// a-L03: a reservation whose verbal approval was disputed (as left by a
// build before v66) is not offered back "to pay on the verbal approval again".
func TestLFVerbalReleaseWordingAfterADispute(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 604, false)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET verbal_disputed_at=CURRENT_TIMESTAMP, verbal_dispute_note='not me' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	page := s.get(fmt.Sprintf("/requests/%d/reservation", id))
	mustContain(t, "release option", page, "disputed the verbal approval, so it needs an approval in the app")
	mustNotContain(t, "release option", page, "Accounts can pay it on the verbal approval again")
}
