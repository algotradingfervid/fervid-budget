package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// JOB-06: the queue's stale count, banner and Resume link follow
// "Reservation goes stale after (days)". With it at 3, a reservation two days
// old is not stale; one over three days old is, and the banner says so.
func TestRemindQueueStaleFollowsTheSetting(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("RemindStale")
	young := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 4400000)
	old := s.seedApprovedRequest(2, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 7800000)
	s.loginAdmin()
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "reminder_stale_days", "3"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{young, old} {
		requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", id), url.Values{}), http.StatusSeeOther)
	}
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET processing_at=datetime('now','-2 days') WHERE id IN (?,?)`, young, old); err != nil {
		t.Fatal(err)
	}
	body := s.get("/accounts-queue?tab=processing")
	if strings.Contains(body, "/reservation/stale") || strings.Contains(body, "open over") ||
		strings.Contains(body, "been open for more than") {
		t.Fatalf("a two-day reservation is called stale with the setting at 3 days:\n%s", body)
	}
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET processing_at=datetime('now','-73 hours') WHERE id=?`, old); err != nil {
		t.Fatal(err)
	}
	body = s.get("/accounts-queue?tab=processing")
	if !strings.Contains(body, fmt.Sprintf("/requests/%d/reservation/stale", old)) {
		t.Fatalf("a reservation over 3 days old does not resume to the stale screen:\n%s", body)
	}
	if strings.Contains(body, fmt.Sprintf("/requests/%d/reservation/stale", young)) {
		t.Fatalf("the two-day reservation resumes to the stale screen:\n%s", body)
	}
	for _, want := range []string{"1 open over 3 days", "1 of them has been open for more than 3 days"} {
		if !strings.Contains(body, want) {
			t.Fatalf("queue lacks %q:\n%s", want, body)
		}
	}
}
