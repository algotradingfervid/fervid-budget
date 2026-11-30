package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// QUA-02: the mailer dials only 587 (STARTTLS) or 465 (TLS), so any other
// port is refused on save instead of breaking every email later.
func TestR2MailSMTPPortOutsideTheTransportIsRefused(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	for _, port := range []int{25, 2525, 70000, -25} {
		err := s.SetMailSettings(ctx, actor, MailSettings{SMTPHost: "smtp.test", SMTPPort: port})
		if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "587") {
			t.Fatalf("port %d: err = %v, want a validation error naming 587 and 465", port, err)
		}
	}
	got, err := s.GetMailSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.SMTPPort != 0 {
		t.Fatalf("a refused port was stored: %d", got.SMTPPort)
	}
	// Positive control: 587, 465 and blank (0, the mailer's 587) save.
	for _, port := range []int{587, 465, 0} {
		if err := s.SetMailSettings(ctx, actor, MailSettings{SMTPHost: "smtp.test", SMTPPort: port}); err != nil {
			t.Fatalf("port %d refused: %v", port, err)
		}
	}
}

// r2MailFail queues one email and gives up on it at at.
func r2MailFail(t *testing.T, s *Store, subject string, at time.Time) int64 {
	t.Helper()
	ctx := context.Background()
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: subject, Event: "request_submitted"}, at); err != nil {
		t.Fatal(err)
	}
	m, ok, err := s.ClaimNextMail(ctx, at, at)
	if err != nil || !ok {
		t.Fatalf("claim %s: %v %v", subject, ok, err)
	}
	if err := s.MarkMailAttemptFailed(ctx, m, at, at, true, "SMTP connection failed"); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

// INT-10 / R2-22: an admin can retry a failed email (queued again, due now,
// with a fresh set of attempts) or dismiss it (gone from the banner). Both
// are audited, and each acts only on a failed email.
func TestR2MailFailedEmailCanBeRetriedOrDismissed(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	retry := r2MailFail(t, s, "retry me", now)
	dismiss := r2MailFail(t, s, "dismiss me", now)

	if err := s.RetryFailedMail(ctx, actor, retry, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var status string
	var attempts int
	if err := s.DB().QueryRow(`SELECT status, attempts FROM mail_outbox WHERE id=?`, retry).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != "queued" || attempts != 0 {
		t.Fatalf("after retry: status %s attempts %d, want queued 0", status, attempts)
	}
	if m, ok, err := s.ClaimNextMail(ctx, now.Add(time.Hour), now.Add(time.Hour)); err != nil || !ok || m.ID != retry {
		t.Fatalf("retried email not due now: %v %v %+v", ok, err, m)
	}
	if err := s.DismissFailedMail(ctx, actor, dismiss); err != nil {
		t.Fatal(err)
	}
	total, _, err := s.FailedMail(ctx, nil, 5)
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Fatalf("failed count after retry and dismiss = %d, want 0", total)
	}
	var audits int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='mail_outbox' AND action IN ('mail_retry','mail_dismiss')`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 2 {
		t.Fatalf("audit rows = %d, want 2", audits)
	}
	// Refused: the retried email is no longer failed, so neither can act on it.
	if err := s.RetryFailedMail(ctx, actor, retry, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("retry of an email that is not failed = %v, want ErrNotFound", err)
	}
	if err := s.DismissFailedMail(ctx, actor, retry); !errors.Is(err, ErrNotFound) {
		t.Fatalf("dismiss of an email that is not failed = %v, want ErrNotFound", err)
	}
}

// "Retry all" and "Dismiss all" act on every failed email and nothing else.
func TestR2MailRetryAndDismissAll(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: "still queued"}, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	r2MailFail(t, s, "a", now)
	r2MailFail(t, s, "b", now)
	if err := s.DismissAllFailedMail(ctx, actor); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if total, _, _ := s.FailedMail(ctx, nil, 5); total != 0 || left != 1 {
		t.Fatalf("after dismiss all: failed %d, rows %d, want 0 failed and the queued email kept", total, left)
	}
	r2MailFail(t, s, "c", now)
	r2MailFail(t, s, "d", now)
	if err := s.RetryAllFailedMail(ctx, actor, now); err != nil {
		t.Fatal(err)
	}
	var due int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE status='queued' AND next_attempt_at <= ?`, now.UTC()).Scan(&due); err != nil {
		t.Fatal(err)
	}
	if due != 2 {
		t.Fatalf("due after retry all = %d, want 2 (the future email untouched)", due)
	}
}

// QUA-01: a sent password-reset email does not keep its one-time link in the
// outbox; other sent emails keep their body as before.
func TestR2MailSentResetEmailDropsItsLink(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	for _, ev := range []string{"password_reset", "request_submitted"} {
		if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: ev, Body: "token-" + ev, Event: ev}, now); err != nil {
			t.Fatal(err)
		}
		m, ok, err := s.ClaimNextMail(ctx, now, now)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		if err := s.MarkMailSent(ctx, m, now); err != nil {
			t.Fatal(err)
		}
	}
	var reset, other string
	if err := s.DB().QueryRow(`SELECT body FROM mail_outbox WHERE event='password_reset'`).Scan(&reset); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT body FROM mail_outbox WHERE event='request_submitted'`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if reset != "" {
		t.Fatalf("sent reset email still holds %q", reset)
	}
	if other != "token-request_submitted" {
		t.Fatalf("other sent email body = %q, want it kept", other)
	}
}

// JOB-05: the worker's per-pass housekeeping reads only the rows it changes,
// through partial indexes, not the whole outbox.
func TestR2MailHousekeepingUsesIndexes(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().UTC()
	for _, q := range []string{requeueStaleMailSQL, pruneSentMailSQL, pruneFailedMailSQL} {
		plan := queryPlan(t, s, q, []any{now})
		if !strings.Contains(plan, "USING INDEX") || strings.Contains(plan, "SCAN mail_outbox") {
			t.Fatalf("plan for %q:\n%s\nwant an index search, not a scan", q, plan)
		}
	}
}

// USR-14: PaidDeductions totals each deduction kind over the request's
// payments that are not voided.
func TestR2MailPaidDeductionsSkipVoidedPayments(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	reqID := seedApprovedRequest(t, s, 1, actor.ID, actor.ID, headID, 10000000, 10000000)
	pay := func(amount int64, voided bool, ded map[string]int64) {
		var voidedAt any
		if voided {
			voidedAt = "2026-11-02 10:00:00"
		}
		res, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,entered_by,request_id,settlement,voided_at) VALUES(?,?,?,?,?,'settled',?)`,
			headID, "2026-11-01", amount, actor.ID, reqID, voidedAt)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		for kind, amt := range ded {
			if _, err := s.DB().Exec(`INSERT INTO payment_deductions(payment_id,kind,amount) VALUES(?,?,?)`, id, kind, amt); err != nil {
				t.Fatal(err)
			}
		}
	}
	pay(5000000, false, map[string]int64{"tds": 100000})
	pay(5000000, false, map[string]int64{"tds": 100000})
	pay(5000000, true, map[string]int64{"gst": 900000})
	got, err := s.PaidDeductions(ctx, reqID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Kind != "tds" || got[0].Amount != 200000 {
		t.Fatalf("PaidDeductions = %+v, want one TDS line of 200000", got)
	}
}
