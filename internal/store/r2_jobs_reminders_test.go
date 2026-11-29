package store

import (
	"context"
	"testing"
	"time"
)

// r2JobsDue reports whether request id is in due.
func r2JobsDue(due []Request, id int64) bool {
	for _, r := range due {
		if r.ID == id {
			return true
		}
	}
	return false
}

// r2JobsExec runs a statement or fails the test.
func r2JobsExec(t *testing.T, s *Store, q string, args ...any) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), q, args...); err != nil {
		t.Fatal(err)
	}
}

// JOB-04: a pending-approval reminder sent before the request was reserved
// must not delay the first stale-reservation reminder; once that one is sent,
// its own stamp keeps the repeat cadence (positive control).
func TestR2JobsEarlierPhaseStampDoesNotDelayFirstStaleReminder(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedReminderRequest(t, s, "PR-2026-009100", "processing")
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	th := ReminderThresholds{PendingAfterDays: 3, RepeatEveryDays: 5, StaleAfterDays: 1}
	reserved := now.AddDate(0, 0, -3)
	// Pending reminder went out 4 days ago; the request was approved and
	// reserved 3 days ago and has sat unpaid since.
	r2JobsExec(t, s, `UPDATE payment_requests SET processing_by=manager_id, processing_at=?, approved_by=manager_id, approved_at=?,
		approved_amount=amount, reminder_last_sent=? WHERE id=?`, reserved, reserved.Add(-time.Hour), now.AddDate(0, 0, -4), id)
	due, err := s.RequestsStaleProcessing(ctx, now, th)
	if err != nil {
		t.Fatal(err)
	}
	if !r2JobsDue(due, id) {
		t.Fatal("a reservation stale for 2 days was not due its first stale reminder: the earlier phase's stamp counted")
	}
	if err := s.MarkReminderSent(ctx, id, now, ReminderAudit{Label: "Stale-reservation reminder"}); err != nil {
		t.Fatal(err)
	}
	if due, _ := s.RequestsStaleProcessing(ctx, now.AddDate(0, 0, 4), th); r2JobsDue(due, id) {
		t.Fatal("the stale reminder repeated inside its 5-day repeat wait")
	}
	if due, _ := s.RequestsStaleProcessing(ctx, now.AddDate(0, 0, 5), th); !r2JobsDue(due, id) {
		t.Fatal("the stale reminder did not repeat after its 5-day repeat wait")
	}
}

// ClaimReminder (ruling R2-23) wins once per due window and refuses a
// request that is no longer due. It returns the stamp it replaced, read in
// the same transaction, and ReleaseReminder puts exactly that stamp back.
func TestR2JobsClaimReminderOnlyWhileDue(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedReminderRequest(t, s, "PR-2026-009102", "pending")
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	th := ReminderThresholds{PendingAfterDays: 3, RepeatEveryDays: 1, StaleAfterDays: 1}
	earlier := now.AddDate(0, 0, -2)
	r2JobsExec(t, s, `UPDATE payment_requests SET submitted_at=?, reminder_last_sent=? WHERE id=?`, now.AddDate(0, 0, -5), earlier, id)
	claim := func(at time.Time) (bool, *time.Time) {
		t.Helper()
		ok, prev, err := s.ClaimReminder(ctx, ReminderPending, id, at, th)
		if err != nil {
			t.Fatal(err)
		}
		return ok, prev
	}
	ok, prev := claim(now)
	if !ok {
		t.Fatal("the first claim of a due request lost")
	}
	if prev == nil || !prev.Equal(earlier) {
		t.Fatalf("claim returned the old stamp %v, want %v", prev, earlier)
	}
	if ok, _ := claim(now); ok {
		t.Fatal("a second claim in the same window won: the reminder would go out twice")
	}
	if err := s.ReleaseReminder(ctx, id, prev, now); err != nil {
		t.Fatal(err)
	}
	req, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if req.ReminderLastSent == nil || !req.ReminderLastSent.Equal(earlier) {
		t.Fatalf("stamp after release = %v, want the old stamp %v", req.ReminderLastSent, earlier)
	}
	if ok, _ := claim(now.Add(time.Minute)); !ok {
		t.Fatal("a released claim could not be claimed again")
	}
	if ok, _ := claim(now.AddDate(0, 0, 1).Add(time.Minute)); !ok {
		t.Fatal("the claim after the repeat wait lost")
	}
	r2JobsExec(t, s, `UPDATE payment_requests SET status='approved' WHERE id=?`, id)
	if ok, _ := claim(now.AddDate(0, 0, 5)); ok {
		t.Fatal("a request no longer pending was claimed for a pending reminder")
	}
}

// JOB-04, the verbal half: a pending-approval stamp from before Accounts paid
// on a verbal approval must not delay the first "record your approval"
// reminder; its own stamp keeps the cadence (positive control).
func TestR2JobsPendingStampDoesNotDelayFirstVerbalRecordReminder(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedReminderRequest(t, s, "PR-2026-009101", "approved")
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	th := ReminderThresholds{PendingAfterDays: 3, RepeatEveryDays: 5, StaleAfterDays: 1}
	paid := now.AddDate(0, 0, -3)
	r2JobsExec(t, s, `UPDATE payment_requests SET paid_on_verbal=1, urgent=1, approved_by=manager_id, approved_at=?, approved_amount=amount,
		submitted_at=?, reminder_last_sent=? WHERE id=?`, paid, now.AddDate(0, 0, -10), now.AddDate(0, 0, -4), id)
	due, err := s.RequestsApprovalToRecordReminder(ctx, now, th)
	if err != nil {
		t.Fatal(err)
	}
	if !r2JobsDue(due, id) {
		t.Fatal("a verbal payment 3 days unrecorded was not due its first reminder: the pending-phase stamp counted")
	}
	if err := s.MarkReminderSent(ctx, id, now, ReminderAudit{Label: "Record-approval reminder"}); err != nil {
		t.Fatal(err)
	}
	if due, _ := s.RequestsApprovalToRecordReminder(ctx, now.AddDate(0, 0, 4), th); r2JobsDue(due, id) {
		t.Fatal("the verbal reminder repeated inside its 5-day repeat wait")
	}
	if due, _ := s.RequestsApprovalToRecordReminder(ctx, now.AddDate(0, 0, 5), th); !r2JobsDue(due, id) {
		t.Fatal("the verbal reminder did not repeat after its 5-day repeat wait")
	}
}
