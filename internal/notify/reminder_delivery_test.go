package notify

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/smtp"
	"strings"
	"sync"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// reminderSMTPFixture sets up one overdue pending request whose reminder
// emails its manager, with SMTP settings pointing at smtp.example.test.
func reminderSMTPFixture(t *testing.T) (*store.Store, int64, time.Time) {
	t.Helper()
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "rd-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "rd-mgr@test", "Manav", "admin")
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	reqID := insertRequest(t, st, "PR-2026-000701", "pending", requester, manager, now.AddDate(0, 0, -4), nil)
	enableEvent(t, st, actor, store.NotificationSetting{
		Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "pending since {{submitted_on}}",
	})
	must(t, st.SetMailSettings(ctx, actor, store.MailSettings{
		SMTPHost: "smtp.example.test", SMTPPort: 587,
		SMTPFromName: "Fervid", SMTPFromAddr: "noreply@example.test",
	}))
	return st, reqID, now
}

func reminderLastSent(t *testing.T, st *store.Store, reqID int64) sql.NullTime {
	t.Helper()
	var sent sql.NullTime
	must(t, st.DB().QueryRow(`SELECT reminder_last_sent FROM payment_requests WHERE id=?`, reqID).Scan(&sent))
	return sent
}

// A reminder sent through the real SMTP transport, with the configured host on
// the operator allowlist, goes out once and the request is stamped as
// reminded, so the next tick does not send it again.
func TestReminderThroughAllowlistedSMTPSendsOnceAndIsMarkedSent(t *testing.T) {
	ctx := context.Background()
	st, reqID, now := reminderSMTPFixture(t)

	var mu sync.Mutex
	var sent []string
	mailer := NewSMTPMailer(st, "", []string{"smtp.example.test"})
	mailer.sendMail = func(addr string, _ smtp.Auth, _ string, to []string, msg []byte) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, addr+" "+strings.Join(to, ",")+"\n"+string(msg))
		return nil
	}
	svc := NewService(st, mailer)

	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)
	must(t, svc.RunReminders(ctx, now.Add(time.Hour)))
	deliver(t, svc)

	if len(sent) != 1 {
		t.Fatalf("reminder emails sent = %d, want exactly 1", len(sent))
	}
	contains(t, sent[0], "smtp.example.test:587 rd-mgr@test")
	contains(t, sent[0], "PR-2026-000701")
	if got := reminderLastSent(t, st, reqID); !got.Valid {
		t.Fatal("reminder was sent but the request was not marked as reminded")
	}
	if n := remindRowCount(t, st, reqID); n != 1 {
		t.Fatalf("remind audit rows = %d, want 1", n)
	}
}

// When delivery fails (here: the allowlisted server refuses the recipient)
// the reminder is still recorded once — its in-app row is written and the
// request stamped, so the next tick does not repeat it (R1-2) — and the mail
// worker logs the failure and keeps the email queued for a retry instead of
// dropping it. (A host off the allowlist no longer fails a send: while mail
// is not set up nothing is queued at all, TestEmailOff*.)
func TestSchedulerLogsAFailedReminderRun(t *testing.T) {
	st, reqID, now := reminderSMTPFixture(t)
	mailer := NewSMTPMailer(st, "", []string{"smtp.example.test"})
	mailer.sendMail = func(string, smtp.Auth, string, []string, []byte) error {
		return errors.New("SMTP recipient refused")
	}
	svc := NewService(st, mailer)

	var buf bytes.Buffer
	var mu sync.Mutex
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{mu: &mu, w: &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 2)
	go func() {
		svc.Scheduler(ctx, time.Hour, func() time.Time { return now })
		done <- struct{}{}
	}()
	go func() {
		svc.MailWorker(ctx, time.Hour, func() time.Time { return time.Now().UTC() })
		done <- struct{}{}
	}()
	deadline := time.After(2 * time.Second)
	for {
		mu.Lock()
		logged := buf.String()
		mu.Unlock()
		if strings.Contains(logged, "mail delivery failed") {
			contains(t, logged, "SMTP recipient refused")
			break
		}
		select {
		case <-deadline:
			cancel()
			t.Fatalf("the mail worker did not log the failed reminder email; log so far: %q", logged)
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	cancel()
	<-done
	<-done
	if got := reminderLastSent(t, st, reqID); !got.Valid {
		t.Fatal("the reminder was not recorded, so the next tick would write its in-app row again")
	}
	var status string
	var attempts int
	must(t, st.DB().QueryRow(`SELECT status, attempts FROM mail_outbox`).Scan(&status, &attempts))
	if status != "queued" || attempts != 1 {
		t.Fatalf("refused reminder email: status=%s attempts=%d, want queued for a retry after 1 attempt", status, attempts)
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
