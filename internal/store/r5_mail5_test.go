package store

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// mail5SeedOutage fills the outbox the way a five-day SMTP outage does
// (JOB-01): addrs addresses each given up on one reminder digest a day, every
// digest listing the same lines requests, plus other failed request emails,
// four copies each of copies/4 requests. All rows are written in one
// statement each, so seeding stays quick at thousands of rows.
func mail5SeedOutage(t *testing.T, s *Store, addrs, days, lines, copies int, at time.Time) {
	t.Helper()
	if _, err := s.DB().Exec(`WITH RECURSIVE
		a(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM a WHERE i<?),
		d(j) AS (SELECT 1 UNION ALL SELECT j+1 FROM d WHERE j<?),
		l(k) AS (SELECT 1 UNION ALL SELECT k+1 FROM l WHERE k<?)
		INSERT INTO mail_outbox(to_list,subject,body,event,request_id,request_state,next_attempt_at,status,attempts,failed_at,last_error)
		SELECT 'user'||a.i||'@test', 'digest '||a.i||' day '||d.j, 'b', ?, 0,
		       (SELECT json_group_array(json_object('id', a.i*100+l.k, 'event','reminder_pending','state','x','line','- r')) FROM l),
		       ?, 'failed', 10, ?, 'SMTP connection failed'
		FROM d, a ORDER BY d.j, a.i`, addrs, days, lines, MailEventReminderDigest, at.UTC(), at.UTC()); err != nil {
		t.Fatal(err)
	}
	if copies == 0 {
		return
	}
	if _, err := s.DB().Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<?)
		INSERT INTO mail_outbox(to_list,subject,body,event,request_id,next_attempt_at,status,attempts,failed_at,last_error)
		SELECT 'x@test', 'approved '||c.i, 'b', 'request_approved', 1+c.i%(?/4), ?, 'failed', 10, ?, 'SMTP connection failed' FROM c`,
		copies, copies, at.UTC(), at.UTC()); err != nil {
		t.Fatal(err)
	}
}

// mail5Statuses counts the outbox rows per status.
func mail5Statuses(t *testing.T, s *Store) map[string]int {
	t.Helper()
	rows, err := s.DB().Query(`SELECT status, COUNT(*) FROM mail_outbox GROUP BY status`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			t.Fatal(err)
		}
		out[status] = n
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// mail5Hook sets retryAllHook for the test, and clears it after.
func mail5Hook(t *testing.T, hook func(step string, rows int64)) {
	t.Helper()
	retryAllHook = hook
	t.Cleanup(func() { retryAllHook = nil })
}

// mail5RetryAllSummaries are the audit summaries Retry all wrote.
func mail5RetryAllSummaries(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT summary FROM audit_log WHERE action='mail_retry' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var summary string
		if err := rows.Scan(&summary); err != nil {
			t.Fatal(err)
		}
		out = append(out, summary)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// JOB-01 (R5-4): after a five-day outage, about 6,000 failed emails, Retry
// all never holds the write lock over more than mailRetryBatch rows, and
// releases it between batches, so another user's write gets in at once
// instead of failing after the 5 s busy timeout. Each digest's copies
// collapse to the newest one per address.
func TestMAIL5RetryAllIsQuickAtSixThousandFailed(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	mail5SeedOutage(t, s, 1000, 5, 6, 1000, now)
	if got := mail5Statuses(t, s)["failed"]; got != 6000 {
		t.Fatalf("seeded %d failed emails, want 6000", got)
	}
	var batches []int64
	var between []time.Duration
	mail5Hook(t, func(step string, rows int64) {
		switch step {
		case "batch":
			batches = append(batches, rows)
		case "committed":
			// Between two batches another connection writes without waiting.
			start := time.Now()
			if _, err := s.DB().ExecContext(ctx, `UPDATE users SET name=name WHERE id=?`, actor.ID); err != nil {
				t.Errorf("a write between batches failed: %v", err)
			}
			between = append(between, time.Since(start))
		}
	})
	start := time.Now()
	if err := s.RetryAllFailedMail(ctx, actor, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	t.Logf("Retry all over 6000 failed emails took %v in %d batches %v; writes between batches took %v", took, len(batches), batches, between)
	if len(batches) < 6 || slices.Max(batches) > 1000 {
		t.Fatalf("batches = %v, want 6 or more of at most 1000 rows each", batches)
	}
	if len(between) != len(batches) {
		t.Fatalf("%d writes got in between %d batches", len(between), len(batches))
	}
	if !mail5RaceEnabled && took > 3*time.Second {
		t.Fatalf("Retry all took %v, want well under a second", took)
	}
	got := mail5Statuses(t, s)
	// 1,000 digests (the newest per address) and 250 request emails (the
	// newest per request) are queued; the rest are dropped as copies.
	if got["queued"] != 1250 || got["dropped"] != 4750 || got["failed"] != 0 {
		t.Fatalf("after Retry all: %v, want 1250 queued, 4750 dropped, 0 failed", got)
	}
}

// Retry all re-queues every failed email even when there are more than one
// batch of them, and records them all on one audit row.
func TestMAIL5RetryAllCoversEveryBatch(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	n := 2*mailRetryBatch + 7              // more than two batches
	mail5SeedOutage(t, s, n, 1, 1, 4, now) // n digests, one per address, and 4 copies of one request email
	if err := s.RetryAllFailedMail(ctx, actor, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got := mail5Statuses(t, s)
	if got["queued"] != n+1 || got["dropped"] != 3 || got["failed"] != 0 {
		t.Fatalf("after Retry all: %v, want %d queued, 3 dropped, 0 failed", got, n+1)
	}
	summaries := mail5RetryAllSummaries(t, s)
	if len(summaries) != 1 || !strings.Contains(summaries[0], "retried "+strconv.Itoa(n+1)+" failed emails and dropped 3 more as copies") {
		t.Fatalf("audit summaries = %q, want one row counting every batch", summaries)
	}
}

// MINOR (review): a batch whose commit fails is not counted. The second of
// three batches is cancelled just before its commit; the audit row counts
// only the first.
func TestMAIL5RetryAllCountsOnlyCommittedBatches(t *testing.T) {
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	mail5SeedOutage(t, s, 2*mailRetryBatch+7, 1, 1, 0, now) // no copies: three retry batches
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen := 0
	mail5Hook(t, func(step string, rows int64) {
		if step == "batch" {
			if seen++; seen == 2 {
				cancel()
			}
		}
	})
	if err := s.RetryAllFailedMail(ctx, actor, now.Add(time.Hour)); err == nil {
		t.Fatal("Retry all reported success although a batch's commit failed")
	}
	if got := mail5Statuses(t, s); got["queued"] != mailRetryBatch || got["failed"] != mailRetryBatch+7 {
		t.Fatalf("after the failed commit: %v, want %d queued and %d still failed", got, mailRetryBatch, mailRetryBatch+7)
	}
	summaries := mail5RetryAllSummaries(t, s)
	if len(summaries) != 1 || !strings.Contains(summaries[0], "retried "+strconv.Itoa(mailRetryBatch)+" failed emails") ||
		strings.Contains(summaries[0], "more as copies") {
		t.Fatalf("audit summaries = %q, want one row counting only the committed batch", summaries)
	}
}

// mail5Digest adds a reminder digest to to listing the request ids in ids
// (a JSON array), with status.
func mail5Digest(t *testing.T, s *Store, to, status, ids string) int64 {
	t.Helper()
	res, err := s.DB().Exec(`INSERT INTO mail_outbox(to_list,subject,body,event,request_id,request_state,next_attempt_at,status,attempts,last_error)
		SELECT ?, 's', 'b', ?, 0, (SELECT json_group_array(json_object('id', value, 'event','reminder_pending','state','x','line','- r')) FROM json_each(?)), ?, ?, 10, 'e'`,
		to, MailEventReminderDigest, ids, time.Now().UTC(), status)
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// mail5Approved adds a failed request_approved email about request reqID.
func mail5Approved(t *testing.T, s *Store, reqID int64) int64 {
	t.Helper()
	res, err := s.DB().Exec(`INSERT INTO mail_outbox(to_list,subject,body,event,request_id,next_attempt_at,status,attempts,last_error)
		VALUES('x@test','s','b','request_approved',?,?,'failed',10,'e')`, reqID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// mail5Status is the outbox status of email id ("gone" once deleted).
func mail5Status(t *testing.T, s *Store, id int64) string {
	t.Helper()
	status := "gone"
	if err := s.DB().QueryRow(`SELECT COALESCE((SELECT status FROM mail_outbox WHERE id=?),'gone')`, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

// R3-17 for digests, case by case (from the review): which failed digests
// Retry all queues and which it drops as copies.
func TestMAIL5RetryAllDigestCopies(t *testing.T) {
	type row struct{ to, status, ids string }
	cases := []struct {
		name string
		rows []row
		want []string
	}{
		{"share some lines", []row{{"a@t", "failed", "[1,2]"}, {"a@t", "failed", "[2,3]"}}, []string{"queued", "queued"}},
		{"older subset of newer", []row{{"a@t", "failed", "[1,2]"}, {"a@t", "failed", "[1,2,3]"}}, []string{"dropped", "queued"}},
		{"older superset of newer", []row{{"a@t", "failed", "[1,2,3]"}, {"a@t", "failed", "[1,2]"}}, []string{"queued", "queued"}},
		{"partly carried by queued", []row{{"a@t", "queued", "[1]"}, {"a@t", "failed", "[1,2]"}}, []string{"queued", "queued"}},
		{"wholly carried by queued", []row{{"a@t", "queued", "[1,2]"}, {"a@t", "failed", "[1,2]"}}, []string{"queued", "dropped"}},
		{"newer failed carried by sending", []row{{"a@t", "failed", "[1,2]"}, {"a@t", "failed", "[2]"}, {"a@t", "sending", "[1]"}}, []string{"dropped", "queued", "sending"}},
		{"other address", []row{{"a@t", "failed", "[1]"}, {"b@t", "failed", "[1]"}}, []string{"queued", "queued"}},
		{"split across two newer", []row{{"a@t", "failed", "[1,2]"}, {"a@t", "failed", "[1]"}, {"a@t", "queued", "[2]"}}, []string{"dropped", "queued", "queued"}},
		{"three-way chain", []row{{"a@t", "failed", "[1,2]"}, {"a@t", "failed", "[2,3]"}, {"a@t", "failed", "[3,1]"}}, []string{"dropped", "queued", "queued"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newTestStore(t)
			actor, _ := seedActorAndHead(t, s)
			var ids []int64
			for _, r := range c.rows {
				ids = append(ids, mail5Digest(t, s, r.to, r.status, r.ids))
			}
			if err := s.RetryAllFailedMail(context.Background(), actor, time.Now()); err != nil {
				t.Fatal(err)
			}
			for i, id := range ids {
				if got := mail5Status(t, s, id); got != c.want[i] {
					t.Errorf("row %d %v = %s, want %s", i, c.rows[i], got, c.want[i])
				}
			}
		})
	}
}

// mail5RaceRetryAll runs Retry all with change applied once, right after it
// first reads its plan: what an admin does in another tab at that moment.
func mail5RaceRetryAll(t *testing.T, s *Store, actor User, change func()) {
	t.Helper()
	done := false
	mail5Hook(t, func(step string, _ int64) {
		if step == "planned" && !done {
			done = true
			change()
		}
	})
	if err := s.RetryAllFailedMail(context.Background(), actor, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !done {
		t.Fatal("the change never ran")
	}
}

// MAJOR 1 (review): the older digest D1 is retried on its own after Retry
// all read its plan. Retry all then drops D2 as its copy rather than queueing
// both: one reminder per address and request.
func TestMAIL5SingleRetryDuringRetryAllQueuesOneDigest(t *testing.T) {
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	d1 := mail5Digest(t, s, "a@t", "failed", "[1]")
	d2 := mail5Digest(t, s, "a@t", "failed", "[1]")
	mail5RaceRetryAll(t, s, actor, func() {
		if err := s.RetryFailedMail(context.Background(), actor, d1, time.Now()); err != nil {
			t.Fatal(err)
		}
	})
	if got := mail5Status(t, s, d1) + "," + mail5Status(t, s, d2); got != "queued,dropped" {
		t.Fatalf("d1,d2 = %s, want queued,dropped (one copy queued)", got)
	}
}

// MAJOR 1 for request emails: the older copy retried on its own after the
// plan was read leaves the newer one dropped, not queued beside it.
func TestMAIL5SingleRetryDuringRetryAllQueuesOneEmail(t *testing.T) {
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	m1 := mail5Approved(t, s, 7)
	m2 := mail5Approved(t, s, 7)
	mail5RaceRetryAll(t, s, actor, func() {
		if err := s.RetryFailedMail(context.Background(), actor, m1, time.Now()); err != nil {
			t.Fatal(err)
		}
	})
	if got := mail5Status(t, s, m1) + "," + mail5Status(t, s, m2); got != "queued,dropped" {
		t.Fatalf("m1,m2 = %s, want queued,dropped (one copy queued)", got)
	}
}

// MAJOR 2 (review): the newer digest D2 is dismissed after Retry all read its
// plan. D1, no longer anyone's copy, is queued, not dropped: the reminder is
// not lost.
func TestMAIL5DismissDuringRetryAllKeepsTheOnlyDigest(t *testing.T) {
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	d1 := mail5Digest(t, s, "a@t", "failed", "[1]")
	d2 := mail5Digest(t, s, "a@t", "failed", "[1]")
	mail5RaceRetryAll(t, s, actor, func() {
		if err := s.DismissFailedMail(context.Background(), actor, d2); err != nil {
			t.Fatal(err)
		}
	})
	if got := mail5Status(t, s, d1) + "," + mail5Status(t, s, d2); got != "queued,gone" {
		t.Fatalf("d1,d2 = %s, want queued,gone (the only copy left is queued)", got)
	}
}

// MAJOR 2 for request emails.
func TestMAIL5DismissDuringRetryAllKeepsTheOnlyEmail(t *testing.T) {
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	m1 := mail5Approved(t, s, 7)
	m2 := mail5Approved(t, s, 7)
	mail5RaceRetryAll(t, s, actor, func() {
		if err := s.DismissFailedMail(context.Background(), actor, m2); err != nil {
			t.Fatal(err)
		}
	})
	if got := mail5Status(t, s, m1) + "," + mail5Status(t, s, m2); got != "queued,gone" {
		t.Fatalf("m1,m2 = %s, want queued,gone (the only copy left is queued)", got)
	}
}

// Positive control: with nothing changed meanwhile, the plan is read once.
func TestMAIL5RetryAllReadsItsPlanOnceWhenUndisturbed(t *testing.T) {
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	mail5Digest(t, s, "a@t", "failed", "[1]")
	mail5Digest(t, s, "a@t", "failed", "[1]")
	plans := 0
	mail5Hook(t, func(step string, _ int64) {
		if step == "planned" {
			plans++
		}
	})
	if err := s.RetryAllFailedMail(context.Background(), actor, time.Now()); err != nil {
		t.Fatal(err)
	}
	if plans != 1 {
		t.Fatalf("Retry all read its plan %d times, want once", plans)
	}
}

// Every write that changes the failed list moves the generation Retry all
// checks: a single retry, a dismiss, Dismiss all, a give-up and the prune.
func TestMAIL5FailedListChangesMoveTheGeneration(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Now().UTC()
	moved := func(name string, change func() error) {
		t.Helper()
		before, err := failedMailGeneration(ctx, s.DB())
		if err != nil {
			t.Fatal(err)
		}
		if err := change(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		after, err := failedMailGeneration(ctx, s.DB())
		if err != nil {
			t.Fatal(err)
		}
		if after == before {
			t.Errorf("%s left the failed-mail generation at %d", name, before)
		}
	}
	moved("retry", func() error { return s.RetryFailedMail(ctx, actor, mail5Approved(t, s, 1), now) })
	moved("dismiss", func() error { return s.DismissFailedMail(ctx, actor, mail5Approved(t, s, 2)) })
	mail5Approved(t, s, 3)
	moved("dismiss all", func() error { return s.DismissAllFailedMail(ctx, actor) })
	moved("give up", func() error {
		if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Event: "request_approved", RequestID: 4}, now); err != nil {
			return err
		}
		m, ok, err := s.ClaimNextMail(ctx, now, now)
		if err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
		return s.MarkMailAttemptFailed(ctx, m, now, now, true, "down")
	})
	if _, err := s.DB().Exec(`UPDATE mail_outbox SET failed_at=? WHERE status='failed'`, now.Add(-200*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	moved("prune", func() error { return s.PruneMail(ctx, now) })
}

// Each Retry all statement reads only the failed emails
// (idx_mail_outbox_failed) or the ids it was given, never the whole outbox.
func TestMAIL5RetryAllBatchesUseIndexes(t *testing.T) {
	s := newTestStore(t)
	for query, args := range map[string][]any{
		retryableFailedMailSQL:  {MailEventPasswordReset, 1},
		retryFailedMailBatchSQL: {time.Now(), "[1,2]"},
		dropFailedMailSQL:       {time.Now(), "x", "[1,2]"},
	} {
		plan := r4notifPlan(t, s, query, args...)
		t.Logf("plan:\n%s", plan)
		// A scan of the failed rows' partial index is fine; a scan of the table
		// or a rowid range is not.
		if slices.Contains(strings.Split(plan, "\n"), "SCAN mail_outbox") || strings.Contains(plan, "rowid<") ||
			query == retryableFailedMailSQL && !strings.Contains(plan, "idx_mail_outbox_failed") {
			t.Fatalf("batch scans the outbox:\n%s", plan)
		}
	}
}

// MINOR (second review): the worker gives up on an email every couple of
// milliseconds, as in an SMTP outage, all through a Retry all. Each give-up
// moves the failed-mail generation, so every plan read without the lock is
// out of date by the time its batch runs; after maxRetryAllReplans such reads
// a batch reads its plan inside its own transaction, and Retry all finishes
// while the burst is still going. No digest is queued twice or lost: the
// newest per address is queued and the rest dropped. The burst stops on its
// own after 10 s, so with the bound removed the test fails rather than hangs.
func TestMAIL5RetryAllFinishesDuringABurstOfGiveUps(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	start := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	mail5SeedOutage(t, s, 600, 5, 6, 0, start) // 3,000 failed digests
	var upTo int64
	if err := s.DB().QueryRow(`SELECT MAX(id) FROM mail_outbox`).Scan(&upTo); err != nil {
		t.Fatal(err)
	}

	// The burst: queue, claim and give up on one email about another request
	// every 2 ms. Its emails are due at start, Retry all's at start+1h, so the
	// burst only ever claims its own.
	stop := make(chan struct{})
	burstDone := make(chan int)
	go func() {
		n := 0
		defer func() { burstDone <- n }()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case <-stop:
				return
			case <-deadline:
				return
			case <-time.After(2 * time.Millisecond):
			}
			if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"burst@test"}, Event: "request_approved", RequestID: int64(900000 + n)}, start); err != nil {
				t.Error(err)
				return
			}
			m, ok, err := s.ClaimNextMail(ctx, start, start)
			if err != nil || !ok {
				t.Errorf("burst claim: %v %v", ok, err)
				return
			}
			if err := s.MarkMailAttemptFailed(ctx, m, start, start, true, "SMTP connection failed"); err != nil {
				t.Error(err)
				return
			}
			n++
		}
	}()
	time.Sleep(20 * time.Millisecond) // the burst is under way
	err := s.RetryAllFailedMail(ctx, actor, start.Add(time.Hour))
	var stillGoing bool
	select {
	case n := <-burstDone: // the burst ran out first
		t.Logf("the burst ended (%d give-ups) before Retry all finished", n)
	default:
		stillGoing = true
		close(stop)
		t.Logf("Retry all finished during the burst (%d give-ups)", <-burstDone)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !stillGoing {
		t.Fatal("Retry all only finished once the changes stopped")
	}
	var queued, dropped, failed int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FILTER (WHERE status='queued'), COUNT(*) FILTER (WHERE status='dropped'),
		COUNT(*) FILTER (WHERE status='failed') FROM mail_outbox WHERE id<=?`, upTo).Scan(&queued, &dropped, &failed); err != nil {
		t.Fatal(err)
	}
	if queued != 600 || dropped != 2400 || failed != 0 {
		t.Fatalf("seeded digests after Retry all: %d queued, %d dropped, %d failed; want 600, 2400, 0", queued, dropped, failed)
	}
	var twice int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM (SELECT to_list FROM mail_outbox WHERE id<=? AND status='queued'
		GROUP BY to_list HAVING COUNT(*)>1)`, upTo).Scan(&twice); err != nil {
		t.Fatal(err)
	}
	if twice != 0 {
		t.Fatalf("%d addresses have two digests queued", twice)
	}
}
