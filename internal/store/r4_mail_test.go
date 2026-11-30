package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

// JOB-01 (R4-6): migration v44 marks the reset and urgent emails already
// queued as priority mail, leaves the rest alone, and the claim reads the
// rebuilt due index in claim order rather than sorting the queue. It is safe
// to run again.
func TestR4MailPriorityMigrationMarksQueuedResetAndUrgentMail(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Now().UTC()
	for _, event := range []string{"request_approved", MailEventPasswordReset, "request_urgent", "reminder_pending"} {
		if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: event, Event: event}, now); err != nil {
			t.Fatal(err)
		}
	}
	// As a database from before v44 would hold them: every row unmarked.
	if _, err := s.DB().Exec(`UPDATE mail_outbox SET priority=0`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upMailOutboxPriority(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.DB().Query(`SELECT event FROM mail_outbox WHERE priority=1 ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var marked []string
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			t.Fatal(err)
		}
		marked = append(marked, e)
	}
	rows.Close()
	if got := strings.Join(marked, ","); got != MailEventPasswordReset+",request_urgent" {
		t.Fatalf("priority rows after v44 = %s, want the reset and the urgent email only", got)
	}
	plan := r4mailPlan(t, s, `SELECT id FROM mail_outbox WHERE status='queued' AND next_attempt_at <= ? ORDER BY priority DESC, next_attempt_at, id LIMIT 1`, now)
	if !strings.Contains(plan, "idx_mail_outbox_due") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatalf("claim plan = %s, want idx_mail_outbox_due without a sort", plan)
	}
}

// JOB-01 (R4-6): toggling "Marked urgent" queues one urgent email per request
// and state while it is queued or sending. A later state, a request whose
// email has gone out, and other events still queue.
func TestR4MailUrgentToggleQueuesOneCopy(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Now().UTC()
	queue := func(event string, request int64, state string) {
		t.Helper()
		if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: event, Event: event, RequestID: request, RequestState: state}, now); err != nil {
			t.Fatal(err)
		}
	}
	count := func(event string, request int64) (n int) {
		t.Helper()
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE event=? AND request_id=?`, event, request).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for range 5 {
		queue("request_urgent", 7, "pending")
	}
	if n := count("request_urgent", 7); n != 1 {
		t.Fatalf("five toggles queued %d urgent emails, want 1", n)
	}
	m, ok, err := s.ClaimNextMail(ctx, now, now)
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	queue("request_urgent", 7, "pending") // the first is sending
	if n := count("request_urgent", 7); n != 1 {
		t.Fatalf("toggle while sending queued another: %d", n)
	}
	// Positive controls.
	queue("request_urgent", 7, "approved")
	queue("request_urgent", 8, "pending")
	queue("request_approved", 7, "")
	queue("request_approved", 7, "")
	if err := s.MarkMailSent(ctx, m, now); err != nil {
		t.Fatal(err)
	}
	queue("request_urgent", 7, "pending")
	if a, b, c := count("request_urgent", 7), count("request_urgent", 8), count("request_approved", 7); a != 3 || b != 1 || c != 2 {
		t.Fatalf("urgent for request 7 = %d (want 3: sent, approved, new), request 8 = %d (want 1), approved = %d (want 2)", a, b, c)
	}
	plan := r4mailPlan(t, s, `SELECT id FROM mail_outbox WHERE status='queued' AND next_attempt_at <= ? AND priority=0 ORDER BY priority DESC, next_attempt_at, id LIMIT 1`, now)
	if !strings.Contains(plan, "idx_mail_outbox_due") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatalf("normal-lane claim plan = %s, want idx_mail_outbox_due without a sort", plan)
	}
}

// r4mailPlan is SQLite's query plan for query, one detail per line.
func r4mailPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, detail)
	}
	return strings.Join(out, "\n")
}
