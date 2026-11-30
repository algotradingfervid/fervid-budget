package notify

import (
	"context"
	"strings"
	"testing"
	"time"
)

// JOB-07: a request paid on a verbal approval and still waiting for it to be
// recorded is reminded in its own words, under its own rule, and the
// pending-approval reminder is not sent for it.
func TestRemindApprovalToRecordWording(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	requester := mustUser(t, st, "r3v-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "r3v-mgr@test", "Manav", "admin")
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	paid := now.AddDate(0, 0, -5)
	id := insertRequest(t, st, "PR-2026-000901", "completed", requester, manager, now.AddDate(0, 0, -6), &paid)
	if _, err := st.DB().Exec(`UPDATE payment_requests SET paid_on_verbal=1, approved_amount=amount, approved_by=manager_id, approved_at=? WHERE id=?`, paid.UTC(), id); err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, &fakeMailer{})
	must(t, svc.RunReminders(ctx, now))
	if n := inAppCount(t, st, manager, EventReminderPending); n != 0 {
		t.Fatalf("pending-approval reminders = %d, want 0", n)
	}
	var title, body string
	if err := st.DB().QueryRow(`SELECT title, body FROM notifications WHERE user_id=? AND event=?`, manager, EventReminderApprovalToRecord).Scan(&title, &body); err != nil {
		t.Fatalf("no record-approval reminder: %v", err)
	}
	for _, s := range []string{title, body} {
		// Neutral wording: stand-in approvers get it too, so never "you gave".
		low := strings.ToLower(s)
		if !strings.Contains(low, "verbal approval for pr-2026-000901 has not been recorded yet") ||
			strings.Contains(low, "pending") || strings.Contains(low, "you gave") {
			t.Fatalf("reminder text %q, want the neutral not-yet-recorded wording, not pending or \"you gave\"", s)
		}
	}
	var summary string
	must(t, st.DB().QueryRow(`SELECT summary FROM audit_log WHERE action='remind' AND entity_id=?`, id).Scan(&summary))
	if !strings.HasPrefix(summary, "Record-approval reminder sent to Manav") {
		t.Fatalf("history row %q", summary)
	}
}

// JOB-01: a reassignment restarts the wait, so the new approver is not told
// the request "is still waiting on you" an hour after receiving it. Once
// the full wait has passed they are (positive control).
func TestRemindReassignedApproverWaitsTheFullWait(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	admin := testActor(t, st)
	requester := mustUser(t, st, "r3a-req@test", "Rhea", "data_entry")
	oldMgr := mustUser(t, st, "r3a-old@test", "Manav", "admin")
	newMgr := mustUser(t, st, "r3a-new@test", "Nisha", "admin")
	now := time.Now().UTC()
	id := insertRequest(t, st, "PR-2026-000905", "pending", requester, oldMgr, now.AddDate(0, 0, -10), nil)
	svc := NewService(st, &fakeMailer{})
	must(t, svc.RunReminders(ctx, now.Add(-2*time.Hour)))
	if n := inAppCount(t, st, oldMgr, EventReminderPending); n != 1 {
		t.Fatalf("old approver reminders = %d, want 1", n)
	}
	must(t, st.ReassignRequest(ctx, admin, id, newMgr, "Manav is on leave", true))
	must(t, svc.RunReminders(ctx, now.Add(time.Hour)))
	if n := inAppCount(t, st, newMgr, EventReminderPending); n != 0 {
		t.Fatalf("new approver reminders an hour after the handover = %d, want 0", n)
	}
	must(t, svc.RunReminders(ctx, now.AddDate(0, 0, 3).Add(time.Hour)))
	if n := inAppCount(t, st, newMgr, EventReminderPending); n != 1 {
		t.Fatalf("new approver reminders three days after the handover = %d, want 1", n)
	}
}

// JOB-09: with "repeat every 1 day", the pass 24 ticks later sends the
// repeat even when it starts a hair earlier in its tick than the last one.
func TestRemindDailyRepeatDoesNotSlipAnHour(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	requester := mustUser(t, st, "r3c-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "r3c-mgr@test", "Manav", "admin")
	t0 := time.Date(2026, 11, 28, 9, 0, 0, 500_000, time.UTC)
	insertRequest(t, st, "PR-2026-000902", "pending", requester, manager, t0.AddDate(0, 0, -5), nil)
	svc := NewService(st, &fakeMailer{})
	must(t, svc.RunReminders(ctx, t0))
	for h := 1; h < 24; h++ {
		must(t, svc.RunReminders(ctx, t0.Add(time.Duration(h)*time.Hour)))
	}
	if n := inAppCount(t, st, manager, EventReminderPending); n != 1 {
		t.Fatalf("reminders over the first 23 hourly passes = %d, want 1", n)
	}
	// Read, so the repeat adds a row rather than replacing an unread one (R4-6).
	must(t, st.MarkAllNotificationsRead(ctx, manager, t0))
	must(t, svc.RunReminders(ctx, t0.Add(24*time.Hour-200*time.Microsecond)))
	if n := inAppCount(t, st, manager, EventReminderPending); n != 2 {
		t.Fatalf("reminders after the 24th tick = %d, want 2", n)
	}
}
