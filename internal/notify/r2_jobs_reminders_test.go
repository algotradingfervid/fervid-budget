package notify

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r2JobsCounts returns the in-app reminders for userID, the queued reminder
// emails and the 'remind' audit rows for event.
func r2JobsCounts(t *testing.T, st *store.Store, userID int64, event string) (inApp, queued, audits int) {
	t.Helper()
	db := st.DB()
	must(t, db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=?`, userID, event).Scan(&inApp))
	must(t, db.QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE event=?`, event).Scan(&queued))
	must(t, db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='remind'`).Scan(&audits))
	return inApp, queued, audits
}

// JOB-01 (ruling R2-23): two server processes on one database both run the
// reminder pass. Each request is claimed before anyone is told, so each is
// reminded once.
func TestR2JobsTwoProcessesRemindEachRequestOnce(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "two.db")
	st1, err := store.Open(path)
	must(t, err)
	defer st1.Close()
	actor := testActor(t, st1)
	requester := mustUser(t, st1, "j2-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st1, "j2-mgr@test", "Manav", "admin")
	now := time.Now().UTC()
	const n = 40
	for i := 0; i < n; i++ {
		insertRequest(t, st1, fmt.Sprintf("PR-2026-%06d", 9000+i), "pending", requester, manager, now.AddDate(0, 0, -5), nil)
	}
	enableEvent(t, st1, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	st2, err := store.Open(path) // the second process
	must(t, err)
	defer st2.Close()

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, s := range []*Service{NewService(st1, &fakeMailer{}), NewService(st2, &fakeMailer{})} {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = s.RunReminders(ctx, now) }()
	}
	wg.Wait()
	must(t, errors.Join(errs...))

	// The audits count carries the proof. A second reminder about the same
	// request would now replace the first unread in-app row (R4-6), so the
	// in-app count alone can no longer show a double send; every send still
	// writes its own 'remind' history row, so a double send shows as more
	// than n audits.
	inApp, _, audits := r2JobsCounts(t, st1, manager, EventReminderPending)
	if inApp != n || audits != n {
		t.Fatalf("want exactly %d of each (one reminder per request); got in-app=%d audits=%d", n, inApp, audits)
	}
	// R4-6: each pass emails the approver one digest, so the emails are
	// checked by what they list: every request exactly once across both.
	var listed string
	must(t, st1.DB().QueryRow(`SELECT COALESCE(GROUP_CONCAT(subject || ' ' || body, ' '),'') FROM mail_outbox`).Scan(&listed))
	for i := 0; i < n; i++ {
		if c := strings.Count(listed, fmt.Sprintf("PR-2026-%06d", 9000+i)); c != 1 {
			t.Fatalf("PR-2026-%06d is listed in %d emails, want 1", 9000+i, c)
		}
	}
}

// Positive control for the claim: once the repeat wait has passed, the next
// pass (by either process) reminds again.
func TestR2JobsClaimStillAllowsTheRepeatReminder(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j2r-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "j2r-mgr@test", "Manav", "admin")
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	insertRequest(t, st, "PR-2026-009200", "pending", requester, manager, now.AddDate(0, 0, -5), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	svc := NewService(st, &fakeMailer{})
	must(t, svc.RunReminders(ctx, now))
	must(t, svc.RunReminders(ctx, now.Add(time.Hour)))
	if inApp, _, _ := r2JobsCounts(t, st, manager, EventReminderPending); inApp != 1 {
		t.Fatalf("in-app reminders within the repeat wait = %d, want 1", inApp)
	}
	// Read, so the repeat adds a row rather than replacing an unread one (R4-6).
	must(t, st.MarkAllNotificationsRead(ctx, manager, now))
	must(t, svc.RunReminders(ctx, now.AddDate(0, 0, 1)))
	if inApp, _, audits := r2JobsCounts(t, st, manager, EventReminderPending); inApp != 2 || audits != 2 {
		t.Fatalf("after the repeat wait: in-app=%d audits=%d, want 2 and 2", inApp, audits)
	}
}

// A shutdown (the SIGTERM context cancelled) between the claim and the
// notify must not leave the reminder claimed but unsent: the release does
// not run on the cancelled context, so the request is still due afterwards.
func TestR2JobsShutdownAfterTheClaimLeavesTheReminderDue(t *testing.T) {
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j2c-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "j2c-mgr@test", "Manav", "admin")
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	id := insertRequest(t, st, "PR-2026-009400", "pending", requester, manager, now.AddDate(0, 0, -5), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	afterReminderClaim = cancel
	t.Cleanup(func() { afterReminderClaim = nil })
	svc := NewService(st, &fakeMailer{})
	if err := svc.RunReminders(ctx, now); err == nil {
		t.Fatal("a pass cut short by shutdown reported no error")
	}
	due, err := st.RequestsPendingReminder(context.Background(), now.Add(time.Minute), store.ReminderThresholds{PendingAfterDays: 3, RepeatEveryDays: 1, StaleAfterDays: 1})
	must(t, err)
	if len(due) != 1 || due[0].ID != id {
		t.Fatalf("due after a shutdown between claim and notify = %d requests, want the unsent one", len(due))
	}
	afterReminderClaim = nil
	must(t, svc.RunReminders(context.Background(), now.Add(time.Minute)))
	if inApp, _, audits := r2JobsCounts(t, st, manager, EventReminderPending); inApp != 1 || audits != 1 {
		t.Fatalf("after restart: in-app=%d audits=%d, want 1 and 1", inApp, audits)
	}
}

// A claim whose reminder reached nobody (here the in-app write fails) is
// released, so the next pass tries again rather than waiting a whole repeat.
func TestR2JobsClaimIsReleasedWhenNothingWasWritten(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j2f-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "j2f-mgr@test", "Manav", "admin")
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	id := insertRequest(t, st, "PR-2026-009300", "pending", requester, manager, now.AddDate(0, 0, -5), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	_, err := st.DB().Exec(`CREATE TRIGGER r2jobs_block BEFORE INSERT ON notifications BEGIN SELECT RAISE(FAIL, 'blocked'); END`)
	must(t, err)
	svc := NewService(st, &fakeMailer{})
	if err := svc.RunReminders(ctx, now); err == nil {
		t.Fatal("a pass whose in-app write failed reported no error")
	}
	var stamped int
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM payment_requests WHERE id=? AND reminder_last_sent IS NOT NULL`, id).Scan(&stamped))
	if stamped != 0 {
		t.Fatal("the claim of a reminder that reached nobody was kept")
	}
	_, err = st.DB().Exec(`DROP TRIGGER r2jobs_block`)
	must(t, err)
	must(t, svc.RunReminders(ctx, now.Add(time.Hour)))
	if inApp, _, audits := r2JobsCounts(t, st, manager, EventReminderPending); inApp != 1 || audits != 1 {
		t.Fatalf("next pass: in-app=%d audits=%d, want 1 and 1", inApp, audits)
	}
}
