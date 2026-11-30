package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// r2MailQueue queues one email for event and claims it at at.
func r2MailQueue(t *testing.T, s *Store, event, body string, at time.Time) OutboxMail {
	t.Helper()
	ctx := context.Background()
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: event, Body: body, Event: event}, at); err != nil {
		t.Fatal(err)
	}
	m, ok, err := s.ClaimNextMail(ctx, at, at)
	if err != nil || !ok {
		t.Fatalf("claim %s: %v %v", event, ok, err)
	}
	return m
}

// r2MailBody reads the stored body of email id.
func r2MailBody(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var body string
	if err := s.DB().QueryRow(`SELECT body FROM mail_outbox WHERE id=?`, id).Scan(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

// A password-reset email given up on drops its link too, as a sent one does;
// one still to be retried keeps it, and other emails keep their body.
func TestR2MailGivenUpResetEmailDropsItsLink(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	retried := r2MailQueue(t, s, MailEventPasswordReset, "link-1", now)
	if err := s.MarkMailAttemptFailed(ctx, retried, now, now.Add(time.Hour), false, "SMTP connection failed"); err != nil {
		t.Fatal(err)
	}
	if got := r2MailBody(t, s, retried.ID); got != "link-1" {
		t.Fatalf("reset email to be retried lost its body: %q", got)
	}
	reset := r2MailQueue(t, s, MailEventPasswordReset, "link-2", now)
	if err := s.MarkMailAttemptFailed(ctx, reset, now, now, true, "SMTP connection failed"); err != nil {
		t.Fatal(err)
	}
	if got := r2MailBody(t, s, reset.ID); got != "" {
		t.Fatalf("given-up reset email still holds %q", got)
	}
	other := r2MailQueue(t, s, "request_submitted", "keep me", now)
	if err := s.MarkMailAttemptFailed(ctx, other, now, now, true, "SMTP connection failed"); err != nil {
		t.Fatal(err)
	}
	if got := r2MailBody(t, s, other.ID); got != "keep me" {
		t.Fatalf("other given-up email body = %q, want it kept", got)
	}
}

// A password-reset email is never retried: its link has expired by the time
// it is given up on. Dismissing it still works.
func TestR2MailResetEmailIsNeverRetried(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	reset := r2MailQueue(t, s, MailEventPasswordReset, "link", now)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.MarkMailAttemptFailed(ctx, reset, now, now, true, "SMTP connection failed"))
	other := r2MailQueue(t, s, "request_submitted", "b", now)
	must(s.MarkMailAttemptFailed(ctx, other, now, now, true, "SMTP connection failed"))
	if reset.Retryable() || !other.Retryable() {
		t.Fatalf("Retryable: reset %v, other %v", reset.Retryable(), other.Retryable())
	}

	if err := s.RetryFailedMail(ctx, actor, reset.ID, now); !errors.Is(err, ErrValidation) {
		t.Fatalf("retry of a reset email = %v, want a validation refusal", err)
	}
	must(s.RetryAllFailedMail(ctx, actor, now))
	var resetStatus, otherStatus string
	must(s.DB().QueryRow(`SELECT status FROM mail_outbox WHERE id=?`, reset.ID).Scan(&resetStatus))
	must(s.DB().QueryRow(`SELECT status FROM mail_outbox WHERE id=?`, other.ID).Scan(&otherStatus))
	if resetStatus != "failed" || otherStatus != "queued" {
		t.Fatalf("after retry all: reset %s, other %s; want failed and queued", resetStatus, otherStatus)
	}
	// Positive control: it can be dismissed.
	must(s.DismissFailedMail(ctx, actor, reset.ID))
	if total, _, _ := s.FailedMail(ctx, nil, 5); total != 0 {
		t.Fatalf("failed count = %d after dismissing the reset email", total)
	}
}

// The failed-mail actions re-read the notification edit permission inside
// their transaction.
func TestR2MailFailedMailActionsNeedNotificationEdit(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin, _ := seedActorAndHead(t, s)
	clerk := seedUser(t, s, "clerk@example.com", "Clerk", "data_entry")
	ps, err := s.EffectivePermissions(ctx, clerk.ID)
	if err != nil || ps.Can("notification", "edit") {
		t.Fatalf("fixture: clerk can edit notifications (%v)", err)
	}
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	id := r2MailFail(t, s, "lost", now)
	for name, act := range map[string]func() error{
		"retry":       func() error { return s.RetryFailedMail(ctx, clerk, id, now) },
		"dismiss":     func() error { return s.DismissFailedMail(ctx, clerk, id) },
		"retry all":   func() error { return s.RetryAllFailedMail(ctx, clerk, now) },
		"dismiss all": func() error { return s.DismissAllFailedMail(ctx, clerk) },
	} {
		if err := act(); !errors.Is(err, ErrForbidden) {
			t.Fatalf("%s by a clerk = %v, want ErrForbidden", name, err)
		}
	}
	if total, _, _ := s.FailedMail(ctx, nil, 5); total != 1 {
		t.Fatalf("a refused action changed the failed list: %d", total)
	}
	// Positive control: the admin may.
	if err := s.RetryFailedMail(ctx, admin, id, now); err != nil {
		t.Fatal(err)
	}
}

// Retry all and Dismiss all with nothing failed write no audit row.
func TestR2MailEmptyBulkActionWritesNoAudit(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	if err := s.RetryAllFailedMail(ctx, actor, now); err != nil {
		t.Fatal(err)
	}
	if err := s.DismissAllFailedMail(ctx, actor); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='mail_outbox'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(); n != 0 {
		t.Fatalf("audit rows for empty bulk actions = %d, want 0", n)
	}
	// Positive control: a bulk action that changes something is audited.
	r2MailFail(t, s, "lost", now)
	if err := s.DismissAllFailedMail(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("audit rows after dismissing one = %d, want 1", n)
	}
}

// A stored port that is not a number reads as invalid (-1), which the mailer
// refuses, instead of quietly becoming 587. A blank one still means 587 (0).
func TestR2MailStoredPortThatIsNotANumberIsInvalid(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	for raw, want := range map[string]int{"abc": -1, "": 0, "465": 465} {
		if err := s.SetAppSettings(ctx, actor, map[string]string{"smtp_port": raw}); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetMailSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.SMTPPort != want {
			t.Fatalf("stored port %q reads as %d, want %d", raw, got.SMTPPort, want)
		}
	}
}
