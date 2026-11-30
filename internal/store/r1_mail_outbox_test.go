package store

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func mailStatus(t *testing.T, s *Store, subject string) string {
	t.Helper()
	var status string
	if err := s.DB().QueryRow(`SELECT status FROM mail_outbox WHERE subject=?`, subject).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

// A queued email is claimed by exactly one sender, even when two processes'
// stores on one database file race for it; a claimed email is not due again.
// The claimers stop after n+1 claims in all, so a broken guard that hands out
// one row again and again fails here instead of looping for ever.
func TestR1MailClaimIsExclusiveAcrossProcesses(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "claim.db")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	const n = 40
	for i := 0; i < n; i++ {
		if err := a.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: "m" + string(rune('A'+i))}, now); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	claimed := map[int64]int{}
	claims := 0
	var first OutboxMail
	var wg sync.WaitGroup
	for _, st := range []*Store{a, b} {
		wg.Add(1)
		go func(st *Store) {
			defer wg.Done()
			for {
				m, ok, err := st.ClaimNextMail(ctx, now, now)
				if err != nil {
					t.Error(err)
					return
				}
				if !ok {
					return
				}
				mu.Lock()
				claimed[m.ID]++
				claims++
				if m.ID == 1 {
					first = m
				}
				stop := claims > n
				mu.Unlock()
				if stop {
					return
				}
			}
		}(st)
	}
	wg.Wait()
	if claims != n {
		t.Fatalf("%d claims for %d emails, want exactly one each", claims, n)
	}
	if len(claimed) != n {
		t.Fatalf("claimed %d distinct emails, want %d", len(claimed), n)
	}
	for id, c := range claimed {
		if c != 1 {
			t.Fatalf("email %d claimed %d times", id, c)
		}
	}
	// Positive control: a claimed email can be marked sent by its claimer.
	if err := a.MarkMailSent(ctx, first, now); err != nil {
		t.Fatalf("marking a claimed email sent: %v", err)
	}
	// A row not in 'sending' cannot be marked again.
	if err := b.MarkMailSent(ctx, first, now); !errors.Is(err, ErrRequestRaced) {
		t.Fatalf("second mark = %v, want ErrRequestRaced", err)
	}
}

// A worker whose claim went stale and was requeued cannot touch the row once
// another worker has claimed it: its mark, failure and release are refused,
// and the new claimer's mark goes through.
func TestR1MailRequeuedClaimCannotBeMarkedByItsOldWorker(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	t0 := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: "slow"}, t0); err != nil {
		t.Fatal(err)
	}
	old, ok, err := s.ClaimNextMail(ctx, t0, t0)
	if err != nil || !ok {
		t.Fatalf("first claim = %v %v", ok, err)
	}
	later := t0.Add(MailClaimTimeout + time.Minute)
	if err := s.RequeueStaleMail(ctx, later); err != nil {
		t.Fatal(err)
	}
	current, ok, err := s.ClaimNextMail(ctx, later, later)
	if err != nil || !ok || current.ID != old.ID {
		t.Fatalf("second claim = %+v %v %v", current, ok, err)
	}
	if err := s.MarkMailSent(ctx, old, later); !errors.Is(err, ErrRequestRaced) {
		t.Fatalf("old worker's mark sent = %v, want ErrRequestRaced", err)
	}
	if err := s.MarkMailAttemptFailed(ctx, old, later, later, false, "x"); !errors.Is(err, ErrRequestRaced) {
		t.Fatalf("old worker's mark failed = %v, want ErrRequestRaced", err)
	}
	if err := s.ReleaseMail(ctx, old); !errors.Is(err, ErrRequestRaced) {
		t.Fatalf("old worker's release = %v, want ErrRequestRaced", err)
	}
	if got := mailStatus(t, s, "slow"); got != "sending" {
		t.Fatalf("status after the old worker's attempts = %s, want sending", got)
	}
	if err := s.MarkMailSent(ctx, current, later); err != nil {
		t.Fatalf("current claimer's mark = %v", err)
	}
}

// A claim left behind by a crash goes back to the queue after the timeout,
// and not before.
func TestR1MailStaleClaimIsRequeued(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: "stuck"}, now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ClaimNextMail(ctx, now, now); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	if err := s.RequeueStaleMail(ctx, now.Add(MailClaimTimeout-time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := mailStatus(t, s, "stuck"); got != "sending" {
		t.Fatalf("status inside the timeout = %s, want sending", got)
	}
	if err := s.RequeueStaleMail(ctx, now.Add(MailClaimTimeout+time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := mailStatus(t, s, "stuck"); got != "queued" {
		t.Fatalf("status after the timeout = %s, want queued", got)
	}
}

// Sent emails are kept 30 days and failed ones 180 days; queued ones always.
func TestR1MailRetentionPrunesOldSentAndFailedRows(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	add := func(subject string, at time.Time, fail bool) {
		if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: subject}, at); err != nil {
			t.Fatal(err)
		}
		m, ok, err := s.ClaimNextMail(ctx, at, at)
		if err != nil || !ok {
			t.Fatalf("claim %s: %v %v", subject, ok, err)
		}
		if fail {
			err = s.MarkMailAttemptFailed(ctx, m, at, at, true, "SMTP connection failed")
		} else {
			err = s.MarkMailSent(ctx, m, at)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	add("old sent", now.AddDate(0, 0, -31), false)
	add("recent sent", now.AddDate(0, 0, -29), false)
	add("old failed", now.AddDate(0, 0, -181), true)
	add("recent failed", now.AddDate(0, 0, -179), true)
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: "ancient queued"}, now.AddDate(-1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	// An email claimed long ago and still 'sending' is not pruned either:
	// RequeueStaleMail, not retention, deals with it.
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: "ancient sending"}, now.AddDate(-1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ClaimNextMail(ctx, now.AddDate(-1, 0, 0), now.AddDate(-1, 0, 0)); err != nil || !ok {
		t.Fatalf("claim the sending row: %v %v", ok, err)
	}
	if err := s.PruneMail(ctx, now); err != nil {
		t.Fatal(err)
	}
	var subjects []string
	rows, err := s.DB().Query(`SELECT subject FROM mail_outbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var sub string
		if err := rows.Scan(&sub); err != nil {
			t.Fatal(err)
		}
		subjects = append(subjects, sub)
	}
	want := []string{"recent sent", "recent failed", "ancient queued", "ancient sending"}
	if len(subjects) != len(want) {
		t.Fatalf("kept %v, want %v", subjects, want)
	}
	for i := range want {
		if subjects[i] != want[i] {
			t.Fatalf("kept %v, want %v", subjects, want)
		}
	}
}

// FailedMail counts the emails given up on and lists the newest first, with
// each one's recipients and last error.
func TestR1MailFailedMailListsTheNewestWithTheirError(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	for i, to := range []string{"a@test", "b@test", "c@test"} {
		at := now.Add(time.Duration(i) * time.Minute)
		if err := s.EnqueueMail(ctx, OutboxMail{To: []string{to}, Subject: "s " + to, Event: "request_submitted"}, at); err != nil {
			t.Fatal(err)
		}
		m, _, err := s.ClaimNextMail(ctx, at, at)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.MarkMailAttemptFailed(ctx, m, at, at, true, "SMTP recipient refused "+to); err != nil {
			t.Fatal(err)
		}
	}
	// A queued email that failed once is not counted.
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"d@test"}, Subject: "retrying"}, now); err != nil {
		t.Fatal(err)
	}
	m, _, _ := s.ClaimNextMail(ctx, now, now)
	if err := s.MarkMailAttemptFailed(ctx, m, now, now.Add(time.Minute), false, "x"); err != nil {
		t.Fatal(err)
	}
	total, list, err := s.FailedMail(ctx, nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(list) != 2 {
		t.Fatalf("total=%d listed=%d, want 3 and 2", total, len(list))
	}
	if list[0].To[0] != "c@test" || list[0].LastError != "SMTP recipient refused c@test" || list[1].To[0] != "b@test" {
		t.Fatalf("failed list = %+v, want newest first with recipient and error", list)
	}
}
