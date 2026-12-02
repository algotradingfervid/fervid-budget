package store

// w2notices (round 2 fix): N3, an ask retired only because its reader could
// not act comes back once they can; N2's migration (v79).

import (
	"strings"
	"testing"
	"time"
)

// w2noticesPending is a pending request from requester to manager.
func w2noticesPending(t *testing.T, s *Store, seq int, requester, manager, head int64) int64 {
	t.Helper()
	id := seedApprovedRequest(t, s, seq, requester, manager, head, 100000, 100000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='pending', approved_amount=NULL, approved_by=NULL, approved_at=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

// w2noticesSetActive switches uid on or off.
func w2noticesSetActive(t *testing.T, s *Store, uid int64, on bool) {
	t.Helper()
	v := 0
	if on {
		v = 1
	}
	if _, err := s.DB().Exec(`UPDATE users SET active=? WHERE id=?`, v, uid); err != nil {
		t.Fatal(err)
	}
}

func w2noticesSweep(t *testing.T, s *Store, uids ...int64) {
	t.Helper()
	if err := s.RetireNoticesForUsers(t.Context(), uids, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// w2noticesBellAgrees fails unless the bell count equals the centre's Unread
// count and want.
func w2noticesBellAgrees(t *testing.T, s *Store, uid int64, want int) {
	t.Helper()
	bell, err := s.UnreadNotificationCount(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.NotificationCounts(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	if bell != want || c.Unread != want {
		t.Fatalf("bell = %d, Unread = %d; want both %d", bell, c.Unread, want)
	}
}

func w2noticesRows(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM notifications`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// N3: deactivating the approver retires their asks; reactivating brings the
// same rows back (nothing new written), the bell equals Unread, and a read
// ask stays read. The report they hold is untouched throughout.
func TestW2noticesReactivatedApproverAsksComeBack(t *testing.T) {
	s := newTestStore(t)
	_, requester, manager, head := seedRequestParty(t, s)
	id := w2noticesPending(t, s, 1, requester.ID, manager, head)
	const at = "2026-01-01 09:00:00"
	ask := noticesAdd(t, s, manager, id, "request_submitted", at)
	moved := noticesAdd(t, s, manager, id, "approval_reassigned", at)
	read := noticesAdd(t, s, manager, id, "reminder_pending", at)
	if _, err := s.DB().Exec(`UPDATE notifications SET read_at=CURRENT_TIMESTAMP WHERE id=?`, read); err != nil {
		t.Fatal(err)
	}
	w2noticesBellAgrees(t, s, manager, 2)

	w2noticesSetActive(t, s, manager, false)
	w2noticesSweep(t, s, manager)
	for _, n := range []int64{ask, moved, read} {
		if !noticesRetired(t, s, n) {
			t.Fatalf("notice %d still live for a deactivated approver", n)
		}
	}
	w2noticesBellAgrees(t, s, manager, 0)
	rows := w2noticesRows(t, s)

	w2noticesSetActive(t, s, manager, true)
	w2noticesSweep(t, s, manager)
	for _, n := range []int64{ask, moved, read} {
		if noticesRetired(t, s, n) {
			t.Fatalf("notice %d still retired after reactivation", n)
		}
	}
	w2noticesBellAgrees(t, s, manager, 2)
	if got := w2noticesRows(t, s); got != rows {
		t.Fatalf("notifications %d -> %d; reactivation wrote new ones", rows, got)
	}
	// Taking the role away and giving it back works the same way.
	canactSetRoles(t, s, manager, "Accounts")
	w2noticesSweep(t, s, manager)
	w2noticesBellAgrees(t, s, manager, 0)
	canactSetRoles(t, s, manager, "Manager")
	w2noticesSweep(t, s, manager)
	w2noticesBellAgrees(t, s, manager, 2)
}

// N3: a request action while the approver is away (a comment) does not end
// the reader-only retirement; reactivation still brings the ask back.
func TestW2noticesRequestActionWhileAwayKeepsTheAskComing(t *testing.T) {
	s := newTestStore(t)
	_, requester, manager, head := seedRequestParty(t, s)
	id := w2noticesPending(t, s, 1, requester.ID, manager, head)
	ask := noticesAdd(t, s, manager, id, "request_submitted", "2026-01-01 09:00:00")
	w2noticesSetActive(t, s, manager, false)
	if err := s.RetireNotices(t.Context(), id, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !noticesRetired(t, s, ask) {
		t.Fatal("control: the deactivated approver's ask is live")
	}
	w2noticesSetActive(t, s, manager, true)
	w2noticesSweep(t, s, manager)
	if noticesRetired(t, s, ask) {
		t.Fatal("the ask did not come back after reactivation")
	}
	w2noticesBellAgrees(t, s, manager, 1)
}

// N3: asks retired because the request moved on never come back: an edit
// that changed the figures, or a reassignment away and back while the
// approver could not act (the new "reassigned to you" is the live one).
func TestW2noticesRequestRetiredAsksStayRetired(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	_, requester, manager, head := seedRequestParty(t, s)
	other := seedUser(t, s, "w2other@example.com", "Omar Other", "data_entry")
	canactSetRoles(t, s, other.ID, "Manager")

	// Quote changed while the approver was away.
	id := w2noticesPending(t, s, 1, requester.ID, manager, head)
	stale := noticesAdd(t, s, manager, id, "request_submitted", "2026-01-01 09:00:00")
	w2noticesSetActive(t, s, manager, false)
	w2noticesSweep(t, s, manager)
	if err := s.RetireNotices(ctx, id, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	fresh := noticesAdd(t, s, manager, id, "request_edited", "2026-01-02 09:00:00")
	w2noticesSetActive(t, s, manager, true)
	w2noticesSweep(t, s, manager)
	if !noticesRetired(t, s, stale) || noticesRetired(t, s, fresh) {
		t.Fatalf("stale retired %v, fresh retired %v; want true, false", noticesRetired(t, s, stale), noticesRetired(t, s, fresh))
	}

	// Round trip away and back while the approver could not act.
	id2 := w2noticesPending(t, s, 2, requester.ID, manager, head)
	old := noticesAdd(t, s, manager, id2, "request_submitted", "2026-01-01 09:00:00")
	w2noticesSetActive(t, s, manager, false)
	w2noticesSweep(t, s, manager)
	setManager := func(uid int64) {
		t.Helper()
		if _, err := s.DB().Exec(`UPDATE payment_requests SET manager_id=? WHERE id=?`, uid, id2); err != nil {
			t.Fatal(err)
		}
		if err := s.RetireNotices(ctx, id2, false, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	setManager(other.ID)
	w2noticesSetActive(t, s, manager, true)
	w2noticesSweep(t, s, manager)
	setManager(manager)
	back := noticesAdd(t, s, manager, id2, "approval_reassigned", "2026-01-03 09:00:00")
	w2noticesSweep(t, s, manager)
	if !noticesRetired(t, s, old) || noticesRetired(t, s, back) {
		t.Fatalf("old ask retired %v, new ask retired %v; want true, false", noticesRetired(t, s, old), noticesRetired(t, s, back))
	}
	w2noticesBellAgrees(t, s, manager, 2) // fresh on id, back on id2
}

// N2: v79 rewrites the rejected notice to name who rejected, only on a row
// nobody edited.
func TestW2noticesMigrationRewritesTheRejectedNotice(t *testing.T) {
	s := newTestStore(t)
	body := func() string {
		t.Helper()
		var b string
		if err := s.DB().QueryRow(`SELECT body_template FROM notification_settings WHERE event='request_rejected'`).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	run := func() {
		t.Helper()
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upW2Notices(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if got := body(); !strings.HasPrefix(got, "{{actor}} rejected") {
		t.Fatalf("fresh rejected body = %q", got)
	}
	if _, err := s.DB().Exec(`UPDATE notification_settings SET body_template=? WHERE event='request_rejected'`, v79OldRejectedBody); err != nil {
		t.Fatal(err)
	}
	run()
	if got := body(); !strings.HasPrefix(got, "{{actor}} rejected") {
		t.Fatalf("rejected body after v79 = %q", got)
	}
	if _, err := s.DB().Exec(`UPDATE notification_settings SET body_template='{{approver}} said no to {{number}}' WHERE event='request_rejected'`); err != nil {
		t.Fatal(err)
	}
	run()
	if got := body(); got != "{{approver}} said no to {{number}}" {
		t.Fatalf("edited body after v79 = %q, want it kept", got)
	}
}
