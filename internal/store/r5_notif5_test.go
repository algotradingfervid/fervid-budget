package store

import (
	"context"
	"testing"
	"time"
)

// JOB-03 (R5-5): a reservation on hold is not due a stale-reservation
// reminder, and cannot be claimed for one; once the hold is lifted it is due
// again (positive control).
func TestNOTIF5HeldReservationIsNotDueAStaleReminder(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedReminderRequest(t, s, "PR-2026-009500", "processing")
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	th := ReminderThresholds{PendingAfterDays: 3, RepeatEveryDays: 1, StaleAfterDays: 1}
	reserved := now.AddDate(0, 0, -3)
	r2JobsExec(t, s, `UPDATE payment_requests SET processing_by=manager_id, processing_at=?, approved_by=manager_id, approved_at=?,
		approved_amount=amount, on_hold=1, hold_reason='Please send the corrected invoice' WHERE id=?`, reserved, reserved.Add(-time.Hour), id)
	due, err := s.RequestsStaleProcessing(ctx, now, th)
	if err != nil {
		t.Fatal(err)
	}
	if r2JobsDue(due, id) {
		t.Fatal("a reservation on hold is due a stale-reservation reminder")
	}
	if claimed, _, err := s.ClaimReminder(ctx, ReminderStaleReservation, id, now, th); err != nil || claimed {
		t.Fatalf("ClaimReminder on a held reservation = %t, %v; want false, nil", claimed, err)
	}
	r2JobsExec(t, s, `UPDATE payment_requests SET on_hold=0, hold_reason='' WHERE id=?`, id)
	if due, err := s.RequestsStaleProcessing(ctx, now, th); err != nil || !r2JobsDue(due, id) {
		t.Fatalf("an unheld stale reservation is not due its reminder (err %v)", err)
	}
	if claimed, _, err := s.ClaimReminder(ctx, ReminderStaleReservation, id, now, th); err != nil || !claimed {
		t.Fatalf("ClaimReminder on an unheld reservation = %t, %v; want true, nil", claimed, err)
	}
}

// JOB-02 (R5-5): MarkRemindersEmailed sets the flag only on reminder rows
// still recorded as not emailed, and refuses the whole change when any id is
// not one; the rows it may change are changed (positive control).
func TestNOTIF5MarkRemindersEmailedIsGuarded(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	a := seedReminderRequest(t, s, "PR-2026-009501", "pending")
	b := seedReminderRequest(t, s, "PR-2026-009502", "pending")
	rowA, err := s.MarkReminderSentRow(ctx, a, now, ReminderAudit{Label: "Pending-approval reminder", Recipients: []string{"Manav"}})
	if err != nil {
		t.Fatal(err)
	}
	rowB, err := s.MarkReminderSentRow(ctx, b, now, ReminderAudit{Label: "Pending-approval reminder", Recipients: []string{"Manav"}})
	if err != nil {
		t.Fatal(err)
	}
	emailed := func(id int64) bool {
		t.Helper()
		var v bool
		if err := s.DB().QueryRow(`SELECT json_extract(after_json,'$.emailed') FROM audit_log WHERE id=?`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	// An id that is not a reminder row (here, one past the last) refuses all.
	if err := s.MarkRemindersEmailed(ctx, []int64{rowA, rowB + 1000}); err == nil || emailed(rowA) {
		t.Fatalf("a batch with a stray id = %v, row A emailed %t; want refused and unchanged", err, emailed(rowA))
	}
	if err := s.MarkRemindersEmailed(ctx, []int64{rowA, rowB}); err != nil || !emailed(rowA) || !emailed(rowB) {
		t.Fatalf("marking both = %v (A %t, B %t), want both emailed", err, emailed(rowA), emailed(rowB))
	}
	// Already emailed: a second marking is refused, not counted twice.
	if err := s.MarkRemindersEmailed(ctx, []int64{rowA}); err == nil {
		t.Fatal("marking a row already emailed was accepted")
	}
}

// INT-06 (R5-5): the status label a notification shows is the screens' one.
func TestNOTIF5RequestStatusText(t *testing.T) {
	for status, want := range map[string]string{
		"accounts_review": "Accounts review",
		"partial_review":  "Partial — manager review",
		"pending":         "Awaiting approval",
		"something_new":   "something_new",
	} {
		if got := RequestStatusText(status); got != want {
			t.Errorf("RequestStatusText(%q) = %q, want %q", status, got, want)
		}
	}
}
