package notify

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// countingMailer records how often each subject was sent, taking a moment per
// send so two workers overlap.
type countingMailer struct {
	mu   sync.Mutex
	sent map[string]int
}

// SetUp is true: this fake stands in for a mail server that is set up.
func (*countingMailer) SetUp(store.MailSettings) bool { return true }

func (c *countingMailer) Send(_ context.Context, m Message) error {
	time.Sleep(time.Millisecond)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent[m.Subject]++
	return nil
}

// Two workers on two connections to one database — the old and the new
// process during a release swap — never both send one email.
func TestR1MailTwoWorkersNeverSendOneEmailTwice(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "two-workers.db")
	open := func() *store.Store {
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	first, second := open(), open()
	now := time.Now().UTC()
	const n = 30
	for i := 0; i < n; i++ {
		must(t, first.EnqueueMail(ctx, store.OutboxMail{To: []string{"x@test"}, Subject: fmt.Sprintf("mail %02d", i)}, now))
	}
	mailer := &countingMailer{sent: map[string]int{}}
	var wg sync.WaitGroup
	for _, st := range []*store.Store{first, second} {
		svc := NewService(st, mailer)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := svc.DeliverQueuedMail(ctx, now); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(mailer.sent) != n {
		t.Fatalf("sent %d distinct emails, want %d", len(mailer.sent), n)
	}
	for subject, c := range mailer.sent {
		if c != 1 {
			t.Fatalf("%s sent %d times", subject, c)
		}
	}
}

// The worker's pass applies retention: a sent email older than 30 days is
// deleted, a recent one kept.
func TestR1MailWorkerPassPrunesOldSentEmail(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().UTC()
	old := now.AddDate(0, 0, -40)
	must(t, st.EnqueueMail(ctx, store.OutboxMail{To: []string{"x@test"}, Subject: "old"}, old))
	svc := NewService(st, &fakeMailer{})
	must(t, svc.DeliverQueuedMail(ctx, old))
	must(t, st.EnqueueMail(ctx, store.OutboxMail{To: []string{"x@test"}, Subject: "new"}, now))
	must(t, svc.DeliverQueuedMail(ctx, now))
	var subjects []string
	rows, err := st.DB().Query(`SELECT subject FROM mail_outbox`)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var s string
		must(t, rows.Scan(&s))
		subjects = append(subjects, s)
	}
	if len(subjects) != 1 || subjects[0] != "new" {
		t.Fatalf("outbox after the pass = %v, want only the recent email", subjects)
	}
}

// claimProbe reads the claimed_at of the email being sent, from inside Send.
type claimProbe struct {
	st      *store.Store
	claimed time.Time
}

// SetUp is true: this fake stands in for a mail server that is set up.
func (*claimProbe) SetUp(store.MailSettings) bool { return true }

func (p *claimProbe) Send(ctx context.Context, m Message) error {
	return p.st.DB().QueryRowContext(ctx, `SELECT claimed_at FROM mail_outbox WHERE status='sending'`).Scan(&p.claimed)
}

// An email is stamped with the time it was actually claimed, not the time
// the pass started: late in a long pass, a pass-start stamp would already
// look stale to another process's RequeueStaleMail.
func TestR1MailClaimIsStampedWithTheClaimTime(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	passStart := time.Now().UTC().Add(-time.Hour) // a pass that began an hour ago
	must(t, st.EnqueueMail(ctx, store.OutboxMail{To: []string{"x@test"}, Subject: "late in the pass"}, passStart))
	probe := &claimProbe{st: st}
	must(t, NewService(st, probe).DeliverQueuedMail(ctx, passStart))
	if age := time.Since(probe.claimed); age < 0 || age > time.Minute {
		t.Fatalf("claimed_at = %v (%v ago), want the moment of the claim, not the pass start %v", probe.claimed, age, passStart)
	}
}
