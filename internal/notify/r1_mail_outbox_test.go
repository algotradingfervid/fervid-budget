package notify

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// blockingMailer holds every Send until release is closed, the way an SMTP
// server that never answers holds a connection open.
type blockingMailer struct {
	fakeMailer
	release chan struct{}
}

// SetUp is true: this fake stands in for a mail server that is set up.
func (*blockingMailer) SetUp(store.MailSettings) bool { return true }

func (b *blockingMailer) Send(ctx context.Context, m Message) error {
	select {
	case <-b.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return b.fakeMailer.Send(ctx, m)
}

// submittedFixture is a pending request whose submitted event emails its
// approver.
func submittedFixture(t *testing.T) (*store.Store, store.Request, int64) {
	t.Helper()
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "ob-req@test", "Rhea", "data_entry")
	mgr := mustUser(t, st, "ob-mgr@test", "Manav", "admin")
	reqID := insertRequest(t, st, "PR-2026-002001", "pending", requester, mgr, time.Now().UTC(), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventRequestSubmitted, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "{{number}} needs you", BodyTemplate: "b"})
	req, err := st.Request(ctx, reqID)
	must(t, err)
	return st, req, mgr
}

func outboxRows(t *testing.T, st *store.Store) (queued, sent, failed int) {
	t.Helper()
	rows, err := st.DB().Query(`SELECT status FROM mail_outbox`)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var s string
		must(t, rows.Scan(&s))
		switch s {
		case "queued":
			queued++
		case "sent":
			sent++
		case "failed":
			failed++
		}
	}
	return
}

// INT-02 / R1-2: notifying never waits on SMTP. The email is queued and the
// in-app row written; the worker delivers it later.
func TestR1MailNotifyDoesNotWaitOnTheMailServer(t *testing.T) {
	st, req, mgr := submittedFixture(t)
	mailer := &blockingMailer{release: make(chan struct{})}
	defer close(mailer.release)
	svc := NewService(st, mailer)

	done := make(chan error, 1)
	go func() { done <- svc.Notify(context.Background(), EventRequestSubmitted, req) }()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Notify waited on the mail server")
	}
	if n := inAppCount(t, st, mgr, EventRequestSubmitted); n != 1 {
		t.Fatalf("in-app rows = %d, want 1", n)
	}
	if q, _, _ := outboxRows(t, st); q != 1 {
		t.Fatalf("queued emails = %d, want 1", q)
	}
}

// A queued email is delivered by the worker's pass and then marked sent, so the
// next pass does not send it twice.
func TestR1MailWorkerDeliversAQueuedEmailOnce(t *testing.T) {
	st, req, _ := submittedFixture(t)
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.Notify(context.Background(), EventRequestSubmitted, req))
	now := time.Now().UTC()
	must(t, svc.DeliverQueuedMail(context.Background(), now))
	must(t, svc.DeliverQueuedMail(context.Background(), now.Add(time.Minute)))
	msgs := mailer.messages()
	if len(msgs) != 1 || msgs[0].To[0] != "ob-mgr@test" || msgs[0].Subject != "PR-2026-002001 needs you" {
		t.Fatalf("delivered = %+v, want one email to the approver", msgs)
	}
	if q, s, _ := outboxRows(t, st); q != 0 || s != 1 {
		t.Fatalf("outbox queued=%d sent=%d, want 0 and 1", q, s)
	}
}

// A failed send is retried with a growing wait, and given up after
// maxMailAttempts; it never blocks a message queued after it.
func TestR1MailFailedEmailIsRetriedWithBackoffThenGivenUp(t *testing.T) {
	st, req, _ := submittedFixture(t)
	refusing := &failingFor{bad: []string{"ob-mgr@test"}}
	svc := NewService(st, refusing)
	ctx := context.Background()
	must(t, svc.Notify(ctx, EventRequestSubmitted, req))
	// A second, deliverable email queued after the failing one.
	must(t, st.EnqueueMail(ctx, store.OutboxMail{To: []string{"someone@test"}, Subject: "other", Body: "b"}, time.Now().UTC()))

	now := time.Now().UTC().Add(time.Second)
	if err := svc.DeliverQueuedMail(ctx, now); err == nil {
		t.Fatal("a refused email was not reported")
	}
	if msgs := refusing.messages(); len(msgs) != 1 || msgs[0].Subject != "other" {
		t.Fatalf("delivered = %+v, want the second email despite the first failing", msgs)
	}
	// Not due again until the backoff has passed.
	must(t, svc.DeliverQueuedMail(ctx, now.Add(30*time.Second)))
	var attempts int
	var next time.Time
	must(t, st.DB().QueryRow(`SELECT attempts, next_attempt_at FROM mail_outbox WHERE subject LIKE 'PR-%'`).Scan(&attempts, &next))
	if attempts != 1 || !next.Equal(now.Add(retryDelay(1))) {
		t.Fatalf("after one failure attempts=%d next=%v, want 1 and %v", attempts, next, now.Add(retryDelay(1)))
	}
	at := now
	for i := 1; i < maxMailAttempts; i++ {
		at = at.Add(retryDelay(i))
		_ = svc.DeliverQueuedMail(ctx, at)
	}
	if q, s, f := outboxRows(t, st); q != 0 || s != 1 || f != 1 {
		t.Fatalf("outbox queued=%d sent=%d failed=%d after %d attempts, want 0/1/1", q, s, f, maxMailAttempts)
	}
	must(t, st.DB().QueryRow(`SELECT attempts FROM mail_outbox WHERE subject LIKE 'PR-%'`).Scan(&attempts))
	if attempts != maxMailAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, maxMailAttempts)
	}
}

func TestR1MailRetryDelayGrowsAndIsCapped(t *testing.T) {
	if retryDelay(1) != time.Minute || retryDelay(2) != 2*time.Minute || retryDelay(3) != 4*time.Minute {
		t.Fatalf("retry delays = %v %v %v", retryDelay(1), retryDelay(2), retryDelay(3))
	}
	if retryDelay(20) != time.Hour {
		t.Fatalf("retry delay after many failures = %v, want capped at an hour", retryDelay(20))
	}
}

// PERF-09: the email is queued with no tie to the caller's context, so a
// cancelled web request still gets its email delivered later.
func TestR1MailCancelledCallerContextStillDeliversTheEmail(t *testing.T) {
	st, req, _ := submittedFixture(t)
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	ctx, cancel := context.WithCancel(context.Background())
	must(t, svc.Notify(context.WithoutCancel(ctx), EventRequestSubmitted, req))
	cancel()
	must(t, svc.DeliverQueuedMail(context.Background(), time.Now().UTC()))
	if len(mailer.messages()) != 1 {
		t.Fatal("the email queued for a cancelled request was not delivered")
	}
}

// Shutting down mid-send leaves the message queued, with the attempt not
// counted, so it goes out after the restart.
func TestR1MailShutdownMidSendLeavesTheEmailQueued(t *testing.T) {
	st, req, _ := submittedFixture(t)
	mailer := &blockingMailer{release: make(chan struct{})}
	svc := NewService(st, mailer)
	must(t, svc.Notify(context.Background(), EventRequestSubmitted, req))
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	_ = svc.DeliverQueuedMail(ctx, time.Now().UTC())
	var attempts int
	var status string
	must(t, st.DB().QueryRow(`SELECT attempts, status FROM mail_outbox`).Scan(&attempts, &status))
	if status != "queued" || attempts != 0 {
		t.Fatalf("after shutdown mid-send status=%s attempts=%d, want queued and 0", status, attempts)
	}
}

// The worker sends a newly queued email promptly (it is woken, not left for
// the next tick), logs a failed delivery, and stops when its context ends.
func TestR1MailWorkerWakesOnEnqueueLogsFailuresAndStops(t *testing.T) {
	st, req, _ := submittedFixture(t)
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)

	var buf bytes.Buffer
	var mu sync.Mutex
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{mu: &mu, w: &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		svc.MailWorker(ctx, time.Hour, func() time.Time { return time.Now().UTC() })
		close(done)
	}()
	must(t, svc.Notify(context.Background(), EventRequestSubmitted, req))
	waitFor(t, func() bool { return len(mailer.messages()) == 1 }, "the worker did not send the queued email promptly")

	mailer.mu.Lock()
	mailer.err = errors.New("SMTP connection failed")
	mailer.mu.Unlock()
	must(t, svc.Notify(context.Background(), EventRequestSubmitted, req))
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(buf.String(), "mail delivery failed")
	}, "the worker did not log the failed delivery")

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the mail worker did not stop on cancel")
	}
}

func waitFor(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(msg)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
