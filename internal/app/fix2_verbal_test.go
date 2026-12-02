package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"fervidbudget/internal/notify"
)

// fix2VerbalNumber reads request id's number.
func fix2VerbalNumber(t *testing.T, s *appTestServer, id int64) string {
	t.Helper()
	var n string
	if err := s.st.DB().QueryRow(`SELECT number FROM payment_requests WHERE id=?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// fix2VerbalUndo undoes how: urgency back on, or the approver back as an
// active Manager.
func fix2VerbalUndo(t *testing.T, f reviewAppFixture, how string) {
	t.Helper()
	s := f.s
	s.loginAdmin()
	if how == "urgency" {
		requireStatus(t, s.postForm("/configuration", url.Values{"urgency_mode": {"reason"}, "number_prefix": {"LF"}}), http.StatusSeeOther)
		return
	}
	u, err := s.st.UserByID(s.ctx, f.approverID)
	if err != nil {
		t.Fatal(err)
	}
	form := strandUserForm(u, true, s.roleIDByName(t, "Manager"))
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
}

// r2a-L02, r2a-L06, r2d-L02 (user decision 2): urgency switched off, the
// approver deactivated or stripped of Manager: the "do not pay" follow-up
// goes once, the request's history names the real reason, and undoing the
// cause leaves it out of the AM's review list and the verbal tab, refused on
// pay-verbal, with no second notice of any kind to the Accounts Manager.
func TestFix2VerbalLapseStaysLapsedOnEverySurface(t *testing.T) {
	for i, how := range []string{"urgency", "deactivated", "role"} {
		t.Run(how, func(t *testing.T) {
			f := newReviewAppFixture(t)
			s := f.s
			seq := 801 + i
			id := lfVerbalMarked(t, f, seq)
			num := requestNumber(seq)
			path := fmt.Sprintf("/requests/%d", id)
			reason := map[string]string{"urgency": "switched off in Configuration",
				"deactivated": "account was deactivated", "role": "can no longer approve this request"}[how]

			if how == "urgency" {
				s.loginAdmin()
				requireStatus(t, s.postForm("/configuration", url.Values{"urgency_mode": {"disabled"}, "number_prefix": {"LF"}}), http.StatusSeeOther)
			} else {
				walkAStopApprover(t, s, f.approverID, how)
			}
			if n := noticeCount(t, s, f.am.ID, notify.EventVerbalLapsed, id); n != 1 {
				t.Fatalf("AM's lapse notices = %d, want 1", n)
			}
			// The history says why, for the requester too.
			s.login(f.requester.Email, "RequesterPass123")
			mustContain(t, "requester's history", s.get(path), "stopped counting", reason)

			fix2VerbalUndo(t, f, how)

			s.login(f.am.Email, amPassword)
			mustNotContain(t, "AM's review list after undo", s.get("/accounts-review"), num)
			if got := requestStatusApp(t, s, id); got != "pending" {
				t.Fatalf("status = %q", got)
			}
			// Review off: Accounts' verbal tab and pay-verbal.
			walkASetReview(t, s, false)
			s.login(f.acc.Email, accPassword)
			mustNotContain(t, "Accounts' verbal tab after undo", s.get("/accounts-queue?tab=verbal"), num)
			window := s.get(path + "/pay-verbal")
			mustContain(t, "pay-verbal after undo", window, "can never be paid on a verbal approval")
			resp := s.postForm(path+"/pay-verbal", url.Values{"checked": {"on"}, "verbal_how": {"phone"},
				"verbal_on": {time.Now().Format("2006-01-02")}, "revision": {requestRevisionFromPage(t, window)}})
			requireStatus(t, resp, http.StatusBadRequest)
			if got := requestStatusApp(t, s, id); got != "pending" {
				t.Fatalf("status after a refused pay-out = %q", got)
			}
			// No "can be paid again" notice, and no second lapse notice.
			for _, ev := range []string{notify.EventRequestVerbalApproval, notify.EventVerbalLapsed} {
				if n := noticeCount(t, s, f.am.ID, ev, id); n != 1 {
					t.Fatalf("AM's %s notices after undo = %d, want still 1", ev, n)
				}
			}
		})
	}
}

// r2a-L01 (user decision 1): a disputed request rejected and raised again:
// the copy is not in the verbal tab, pay-verbal refuses it, and its page
// shows the dispute.
func TestFix2VerbalReraisedCopyOfADisputedRequest(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 811, false)
	path := fmt.Sprintf("/requests/%d", id)
	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.postForm(path+"/dispute-verbal", url.Values{"note": {"Nobody called me."}}), http.StatusSeeOther)
	requireStatus(t, s.submitScreen(path+"/reject", url.Values{"reason": {"Not approved"}}), http.StatusSeeOther)
	s.login(f.requester.Email, "RequesterPass123")
	requireStatus(t, s.postForm(path+"/reraise", url.Values{}), http.StatusSeeOther)
	var copyID int64
	if err := s.st.DB().QueryRow(`SELECT id FROM payment_requests WHERE reraised_from_id=?`, id).Scan(&copyID); err != nil {
		t.Fatal(err)
	}
	copyPath := fmt.Sprintf("/requests/%d", copyID)
	mustContain(t, "copy's page", s.get(copyPath), `id="verbal-bar"`, "Nobody called me.")

	walkASetReview(t, s, false)
	s.login(f.acc.Email, accPassword)
	mustNotContain(t, "Accounts' verbal tab", s.get("/accounts-queue?tab=verbal"), fix2VerbalNumber(t, s, copyID))
	mustContain(t, "copy's pay-verbal", s.get(copyPath+"/pay-verbal"), `id="pay-verbal-blocked"`, "can never be paid on a verbal approval")
}

// r2b-L02 and r2e-L02: a part-paid verbal pay-out in review, then disputed.
// The AM's review list lists it apart, its review page sends the reader to
// the request, the request page offers no review and says an administrator
// reverses it, a send-back from a stale page names that way out, and the
// ledger row says disputed rather than "to be recorded".
func TestFix2VerbalDisputedInReviewAndOnTheLedger(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := verbalGiverPayOut(t, f, 821, true)
	path := fmt.Sprintf("/requests/%d", id)
	s.login(f.am.Email, amPassword)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='accounts_review', processing_by=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	review := s.get(path + "/accounts-review")
	revision := requestRevisionFromPage(t, review)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET verbal_disputed_at=CURRENT_TIMESTAMP, verbal_dispute_note='Not me' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	list := s.get("/accounts-review")
	mustContain(t, "AM's review list", list, `id="review-disputed"`, requestNumber(821))
	mustNotContain(t, "AM's review list", list, fmt.Sprintf(`href="/requests/%d/accounts-review"`, id))
	requireStatus(t, s.request(http.MethodGet, path+"/accounts-review", nil, ""), http.StatusSeeOther)
	page := s.get(path)
	mustNotContain(t, "request page", page, "Review and assign")
	mustContain(t, "request page", page, `id="verbal-needs-reversal"`)
	resp := s.postForm(path+"/accounts-send-back", url.Values{"comment": {"Please look at this again"}, "revision": {revision}})
	mustContain(t, "stale send-back", responseBody(t, resp), "An administrator reverses its payments")
	if got := requestStatusApp(t, s, id); got != "accounts_review" {
		t.Fatalf("status = %q", got)
	}

	s.loginAdmin()
	ledger := s.get("/payments?month=" + time.Now().Format("2006-01") + "&show=verbal")
	mustContain(t, "ledger", ledger, "Verbal approval disputed")
	mustNotContain(t, "ledger", ledger, "Paid on verbal approval · to be recorded")
}

// br1-B02: the payment entry offers "Paid earlier on verbal approval" for an
// approved urgent request only while urgency is on.
func TestFix2VerbalPaidEarlierHiddenWhileUrgencyIsOff(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	walkASetReview(t, s, false)
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(831), "status": "processing", "treatment": "budget", "type": "reimbursement",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(300000),
		"purpose": "Taxi", "short_title": "Taxi", "expense_date": "2026-07-01", "vendor_payee": "Sneha Pillai",
		"requester_id": f.requester.ID, "manager_id": f.approverID, "urgent": 1, "urgency_reason": "Today",
		"approved_amount": int64(300000), "approved_by": f.approverID, "approved_at": sqlNow,
		"processing_by": f.acc.ID, "processing_at": sqlNow, "submitted_at": sqlNow,
	})
	entry := fmt.Sprintf("/payments/new?request=%d", id)
	s.login(f.acc.Email, accPassword)
	mustContain(t, "entry with urgency on", s.get(entry), `id="verbal_paid_earlier"`)
	s.loginAdmin()
	requireStatus(t, s.postForm("/configuration", url.Values{"urgency_mode": {"disabled"}, "number_prefix": {"LF"}}), http.StatusSeeOther)
	s.login(f.acc.Email, accPassword)
	mustNotContain(t, "entry with urgency off", s.get(entry), `id="verbal_paid_earlier"`)
}
