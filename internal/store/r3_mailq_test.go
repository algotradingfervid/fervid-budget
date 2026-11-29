package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

// r3mailqFail queues an email about request reqID for event and gives up on
// it at at.
func r3mailqFail(t *testing.T, s *Store, event string, reqID int64, at time.Time) int64 {
	t.Helper()
	ctx := context.Background()
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: event, Event: event, RequestID: reqID}, at); err != nil {
		t.Fatal(err)
	}
	m, ok, err := s.ClaimNextMail(ctx, at, at)
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if err := s.MarkMailAttemptFailed(ctx, m, at, at, true, "SMTP connection failed"); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func r3mailqStatus(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var status string
	if err := s.DB().QueryRow(`SELECT status FROM mail_outbox WHERE id=?`, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

// Retry all leaves a failed email alone when a copy of it (same request and
// event) is already queued, and still retries a different event or request
// (positive control). The audit row says how many were dropped as copies.
func TestR3MailqRetryAllSkipsAnEmailAlreadyQueued(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	copied := r3mailqFail(t, s, "reminder_pending", 7, now)
	otherEvent := r3mailqFail(t, s, "request_submitted", 7, now)
	otherRequest := r3mailqFail(t, s, "reminder_pending", 8, now)
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: "today", Event: "reminder_pending", RequestID: 7}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.RetryAllFailedMail(ctx, actor, now); err != nil {
		t.Fatal(err)
	}
	got := []string{r3mailqStatus(t, s, copied), r3mailqStatus(t, s, otherEvent), r3mailqStatus(t, s, otherRequest)}
	if strings.Join(got, ",") != "dropped,queued,queued" {
		t.Fatalf("after Retry all = %v, want dropped (a copy is queued), queued, queued", got)
	}
	var summary string
	if err := s.DB().QueryRow(`SELECT summary FROM audit_log WHERE action='mail_retry'`).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "retried 2 failed emails and dropped 1 more as copies") {
		t.Fatalf("audit summary = %q", summary)
	}
}

// Retry all's copy check reads the (request_id, event) index rather than
// scanning the outbox once per failed email.
func TestR3MailqRetryAllCopyCheckUsesIndex(t *testing.T) {
	s := newTestStore(t)
	rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+dropMailCopiesSQL, time.Now(), "x", MailEventPasswordReset)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	joined := strings.Join(plan, "\n")
	if strings.Count(joined, "idx_mail_outbox_request_event") != 2 {
		t.Fatalf("copy check does not read idx_mail_outbox_request_event twice:\n%s", joined)
	}
}

// Migration v41 run again on an outbox that already has its columns keeps
// request_state, token_hash and dropped_at.
func TestR3MailqMigrationRerunKeepsNewColumns(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: "s", Event: "request_submitted", RequestID: 3,
		RequestState: "status pending", TokenHash: "abc"}, now); err != nil {
		t.Fatal(err)
	}
	m, ok, err := s.ClaimNextMail(ctx, now, now)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.DropMail(ctx, m, now, "stale"); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upMailOutboxDropped(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var state, hash string
	var dropped *time.Time
	if err := s.DB().QueryRow(`SELECT request_state, token_hash, dropped_at FROM mail_outbox WHERE id=?`, m.ID).Scan(&state, &hash, &dropped); err != nil {
		t.Fatal(err)
	}
	if state != "status pending" || hash != "abc" || dropped == nil || !dropped.Equal(now) {
		t.Fatalf("after a re-run: request_state %q, token_hash %q, dropped_at %v", state, hash, dropped)
	}
}

// Retry all stamps the copies it drops with the time it is given.
func TestR3MailqRetryAllStampsCopiesWithItsNow(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	older := r3mailqFail(t, s, "reminder_pending", 7, now)
	r3mailqFail(t, s, "reminder_pending", 7, now)
	if err := s.RetryAllFailedMail(ctx, actor, now); err != nil {
		t.Fatal(err)
	}
	var dropped time.Time
	if err := s.DB().QueryRow(`SELECT dropped_at FROM mail_outbox WHERE id=? AND status='dropped'`, older).Scan(&dropped); err != nil {
		t.Fatal(err)
	}
	if !dropped.Equal(now) {
		t.Fatalf("dropped_at = %v, want Retry all's now %v", dropped, now)
	}
}

// Migration v41 keeps every outbox row, and the rebuilt table takes the new
// 'dropped' status.
func TestR3MailqMigrationKeepsOutboxRows(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	failed := r3mailqFail(t, s, "request_submitted", 3, now)
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"a@test", "b@test"}, Subject: "queued", Body: "body", Event: "request_approved", RequestID: 4}, now); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upMailOutboxDropped(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := r3mailqStatus(t, s, failed); got != "failed" {
		t.Fatalf("failed email after the rebuild = %s", got)
	}
	m, ok, err := s.ClaimNextMail(ctx, now, now)
	if err != nil || !ok || m.Subject != "queued" || m.Body != "body" || len(m.To) != 2 || m.RequestID != 4 {
		t.Fatalf("queued email after the rebuild = %+v (%v, %v)", m, ok, err)
	}
	if err := s.DropMail(ctx, m, now, "stale"); err != nil {
		t.Fatalf("the rebuilt table refuses 'dropped': %v", err)
	}
}
