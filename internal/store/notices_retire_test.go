package store

import (
	"testing"
	"time"
)

// noticesAdd writes one notice of event about request id to uid, created at
// created (SQLite's CURRENT_TIMESTAMP text form).
func noticesAdd(t *testing.T, s *Store, uid, id int64, event, created string) int64 {
	t.Helper()
	res, err := s.DB().Exec(`INSERT INTO notifications(user_id,event,kind,request_id,title,body,href,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		uid, event, notificationKind(event), id, event, "", "/requests/1", created)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := res.LastInsertId()
	return n
}

func noticesRetired(t *testing.T, s *Store, nid int64) bool {
	t.Helper()
	var at *time.Time
	if err := s.DB().QueryRow(`SELECT superseded_at FROM notifications WHERE id=?`, nid).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at != nil
}

// Each kind of actionable notice is live while its action applies to its
// reader and retired once it does not; a notice that only reports something
// is never retired (a-L07, b-L07).
func TestNoticesRetireFollowsTheRequestsState(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	acc, requester, manager, head := seedRequestParty(t, s)
	other := seedUser(t, s, "other@example.com", "Other", "admin")
	id := seedApprovedRequest(t, s, 1, requester.ID, manager, head, 100000, 100000)
	set := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.DB().Exec(sql, append(args, id)...); err != nil {
			t.Fatal(err)
		}
	}
	retire := func(quote bool) {
		t.Helper()
		if err := s.RetireNotices(ctx, id, quote, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	const old = "2026-01-01 09:00:00"
	const later = "2026-01-02 09:00:00"

	// Pending with the manager: their ask is live, a report to them is not touched.
	set(`UPDATE payment_requests SET status='pending', approved_amount=NULL, approved_by=NULL, approved_at=NULL WHERE id=?`)
	ask := noticesAdd(t, s, manager, id, "request_submitted", old)
	report := noticesAdd(t, s, manager, id, "request_rejected", old)
	retire(false)
	if noticesRetired(t, s, ask) {
		t.Fatal("a live approval ask was retired")
	}
	// The quote changed: every ask so far is retired.
	retire(true)
	if !noticesRetired(t, s, ask) {
		t.Fatal("an ask quoting the old figures was not retired after the quote changed")
	}
	ask2 := noticesAdd(t, s, manager, id, "request_edited", old)
	// Moved to another approver: the old one's ask ends.
	set(`UPDATE payment_requests SET manager_id=? WHERE id=?`, other.ID)
	retire(false)
	if !noticesRetired(t, s, ask2) {
		t.Fatal("the old approver's ask is live after the request moved away")
	}

	// Accounts review: every Accounts Manager's ask ends when one assigns it.
	set(`UPDATE payment_requests SET status='accounts_review' WHERE id=?`)
	review := noticesAdd(t, s, other.ID, id, "accounts_review_needed", old)
	retire(false)
	if noticesRetired(t, s, review) {
		t.Fatal("a live review ask was retired")
	}
	set(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=? WHERE id=?`, acc.ID, old)
	assigned := noticesAdd(t, s, acc.ID, id, "request_assigned", old)
	stale := noticesAdd(t, s, other.ID, id, "reminder_stale_reservation", later) // an Accounts Manager's copy
	retire(false)
	if !noticesRetired(t, s, review) {
		t.Fatal("the review ask is live after the request was assigned")
	}
	if noticesRetired(t, s, assigned) || noticesRetired(t, s, stale) {
		t.Fatal("the holder's assignment or the stale reminder was retired while the reservation stands")
	}
	// Reassigned: the old holder's assignment and every earlier stale reminder end.
	set(`UPDATE payment_requests SET processing_by=?, processing_at='2026-01-03 09:00:00' WHERE id=?`, other.ID)
	retire(false)
	if !noticesRetired(t, s, assigned) || !noticesRetired(t, s, stale) {
		t.Fatal("the previous holder's assignment or the earlier stale reminder is live after the reassignment")
	}

	// Hold answered: live while the hold stands, for a reader who may lift
	// it (MayUnhold: on a request in processing, its holder).
	set(`UPDATE payment_requests SET on_hold=1, processing_by=? WHERE id=?`, acc.ID)
	answered := noticesAdd(t, s, acc.ID, id, "request_hold_answered", later)
	retire(false)
	if noticesRetired(t, s, answered) {
		t.Fatal("the hold-answered notice was retired while the request is on hold")
	}
	set(`UPDATE payment_requests SET on_hold=0 WHERE id=?`)
	retire(false)
	if !noticesRetired(t, s, answered) {
		t.Fatal("the hold-answered notice is live after the hold was lifted")
	}

	if noticesRetired(t, s, report) {
		t.Fatal("a notice that only reports something was retired")
	}
	// Retired notices leave the unread count.
	n, err := s.UnreadNotificationCount(ctx, manager)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("manager's unread = %d, want 1 (the report)", n)
	}
}
