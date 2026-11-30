// This file is the reminder job. Every hour it reminds approvers about
// requests that have waited too long for a decision or for a verbal approval
// to be recorded, Accounts Managers about
// requests waiting in Accounts review, and accountants about reservations they
// have held too long without paying. The waits are admin settings; each
// request is claimed (stamped) before anyone is told, so it is not reminded
// again until the wait has passed once more, even by a second server process
// on the same database.
//
// The in-app reminders are written request by request, and their history
// rows in batches of up to reminderBatchSize claimed requests, so a crash
// loses at most one batch of history. The emails are queued once, at the end
// of the pass, so each address gets one email per pass whatever its size
// (R4-6, R5-5): the request's own email when the address is on only one, a
// digest listing them when it is on several. Until then the pass keeps only
// the prepared emails, not the requests.

package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"fervidbudget/internal/store"
)

// reminderBatchSize is how many claimed requests the reminder job holds
// before it queues their emails and writes their history rows.
const reminderBatchSize = 100

// RunReminders makes one reminder pass: pending-approval reminders first,
// then approvals to record, Accounts review reminders, and stale-reservation
// reminders. It reads
// the admin-set waits at the start of every pass, so a Configuration change
// takes effect on the next tick without a restart. A failure on one request
// does not stop the others; the failures are returned together at the end.
func (s *Service) RunReminders(ctx context.Context, now time.Time) error {
	now = now.UTC()
	th, err := s.st.ReminderThresholds(ctx)
	if err != nil {
		return err
	}
	var pass reminderPass
	err = errors.Join(
		s.runReminderBatch(ctx, now, th, EventReminderPending, store.ReminderPending, &pass),
		s.runReminderBatch(ctx, now, th, EventReminderApprovalToRecord, store.ReminderApprovalToRecord, &pass),
		s.runReminderBatch(ctx, now, th, EventReminderAccountsReview, store.ReminderAccountsReview, &pass),
		s.runReminderBatch(ctx, now, th, EventReminderStaleReservation, store.ReminderStaleReservation, &pass),
	)
	return errors.Join(err, s.flushReminders(ctx, now, &pass), s.finishReminderMail(ctx, &pass))
}

// reminderPass is what one reminder pass holds: the batch of claimed
// requests whose history is still to be written, and every reminder of the
// pass whose email is still to be queued.
type reminderPass struct {
	batch  []sentReminder
	mailed []sentReminder
}

// sentReminder is one claimed request whose in-app reminder was written, or
// whose email is still to be queued, waiting for its batch to be flushed or
// for the pass's mail. It keeps only what those need, not the request.
type sentReminder struct {
	event   string
	id      int64
	number  string
	state   string // the request's mail state when it was reminded (mailState)
	told    []string
	mail    *preparedMail // nil when the rule sends no email
	emailed bool          // set once an email listing it is queued
	auditID int64         // its history row, written as not emailed
	release func() error
}

// runReminderBatch writes the in-app reminders of one kind (event) for every
// request due for kind, and appends each to the pass's batch, flushing it
// (flushReminders) whenever it holds reminderBatchSize. If the event has no
// rule row it does nothing.
//
// Each request is claimed before anyone is notified (ruling R2-23): the claim
// stamps the request only while it is still due, so a second server process
// running the same pass, or a request that changed after the list was read,
// is skipped. The request is read again after the claim, so the reminder goes
// to whoever holds it now.
//
// Each request stands alone. A request whose in-app reminder was written
// keeps its stamp, so it is not written again on the next hourly tick. Only a
// request where nothing at all was written, and no email is to follow, has
// its claim released, to be tried again next pass.
func (s *Service) runReminderBatch(ctx context.Context, now time.Time, th store.ReminderThresholds, event string, kind store.ReminderKind, pass *reminderPass) error {
	// There is deliberately no EmailEnabled short-circuit: the in-app reminder
	// always fires, and deliver decides on its own whether an email follows.
	if _, err := s.st.NotificationSetting(ctx, event); errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	due, err := s.st.RemindersDue(ctx, kind, now, th)
	if err != nil {
		return err
	}
	var failures []error
	for _, listed := range due {
		fail := func(err error) { failures = append(failures, fmt.Errorf("%s for %s: %w", event, listed.Number, err)) }
		claimed, prev, err := s.st.ClaimReminder(ctx, kind, listed.ID, now, th)
		if err != nil {
			fail(err)
			continue
		}
		if !claimed {
			continue // reminded already by another pass, or no longer due
		}
		// The release must run even when shutdown has cancelled ctx, or the
		// reminder would stay claimed but unsent for a whole repeat wait. A
		// hard crash between the claim and the notify does lose that
		// reminder: a claimed reminder is sent at most once (R2-23).
		release := func() error {
			return s.st.ReleaseReminder(context.WithoutCancel(ctx), listed.ID, prev, now)
		}
		if afterReminderClaim != nil {
			afterReminderClaim()
		}
		req, err := s.st.Request(ctx, listed.ID)
		if err != nil {
			fail(errors.Join(err, release()))
			continue
		}
		told, mail, err := s.deliver(ctx, event, req, 0)
		var state string
		if err == nil && mail != nil {
			if state, err = s.mailState(ctx, event, req); err != nil {
				mail = nil // an email whose state is unknown could never be checked at send time
			}
		}
		if err != nil {
			fail(err)
			// A broken email template still keeps the claim of a reminder
			// whose in-app row went out: re-sending it every hour would be
			// worse than losing that one email.
			if len(told) == 0 {
				if err := release(); err != nil {
					fail(err)
				}
				continue
			}
		}
		pass.batch = append(pass.batch, sentReminder{event: event, id: req.ID, number: req.Number, state: state,
			told: told, mail: mail, release: release})
		if len(pass.batch) >= reminderBatchSize {
			if err := s.flushReminders(ctx, now, pass); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

// flushReminders records each reminder of the pass's batch on its request's
// history: who was told in-app, as not emailed, since its email is queued only
// at the end of the pass, when finishReminderMail sets the flag. A reminder
// that reached nobody in-app is recorded as not delivered until then (ruling
// R1-3). A reminder with an email moves on to the pass's mail list. It
// empties the batch, and runs even when shutdown has cancelled ctx, so a
// crash loses at most one batch of history.
func (s *Service) flushReminders(ctx context.Context, now time.Time, pass *reminderPass) error {
	ctx = context.WithoutCancel(ctx)
	sent := pass.batch
	pass.batch = nil
	var failures []error
	for _, r := range sent {
		id, err := s.st.MarkReminderSentRow(ctx, r.id, now, store.ReminderAudit{
			Label: reminderLabel(r.event), Recipients: r.told,
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("%s for %s: %w", r.event, r.number, err))
			continue
		}
		if r.mail != nil {
			r.auditID = id
			pass.mailed = append(pass.mailed, r)
		}
	}
	return errors.Join(failures...)
}

// finishReminderMail queues the pass's emails (queueReminderMail). Then, for
// the reminders whose email, or a digest listing them, was queued, it sets the
// emailed flag on the history rows flushReminders wrote, in one guarded
// update. A reminder that reached nobody in-app and whose email could not be
// queued is released, to be tried again next pass; its row stays not emailed,
// which is true. A pass that dies first leaves every flag false. It runs even
// when shutdown has cancelled ctx.
func (s *Service) finishReminderMail(ctx context.Context, pass *reminderPass) error {
	ctx = context.WithoutCancel(ctx)
	mailed := pass.mailed
	pass.mailed = nil
	failures := []error{s.queueReminderMail(ctx, mailed)}
	var emailed []int64
	for _, r := range mailed {
		switch {
		case r.emailed:
			emailed = append(emailed, r.auditID)
		case len(r.told) == 0:
			failures = append(failures, r.release())
		}
	}
	if err := s.st.MarkRemindersEmailed(ctx, emailed); err != nil {
		failures = append(failures, fmt.Errorf("marking %d reminders emailed: %w", len(emailed), err))
	}
	return errors.Join(failures...)
}

// queueReminderMail queues a pass's reminder emails so that each address
// gets one (R4-6). An address on one request's email keeps that email, with
// the rule's own wording, To and Cc; an address on several gets a digest
// listing them instead. Each reminder whose email, or a digest listing it,
// was queued is marked emailed.
func (s *Service) queueReminderMail(ctx context.Context, sent []sentReminder) error {
	count := map[string]int{}
	for _, r := range sent {
		if r.mail != nil {
			for _, addr := range slices.Concat(r.mail.To, r.mail.Cc) {
				count[addr]++
			}
		}
	}
	single := func(addr string) bool { return count[addr] == 1 }
	var failures []error
	var digestOrder []string
	digests := map[string][]*sentReminder{}
	for i := range sent {
		r := &sent[i]
		if r.mail == nil {
			continue
		}
		own := r.mail.Message
		own.To = slices.DeleteFunc(slices.Clone(own.To), func(a string) bool { return !single(a) })
		own.Cc = slices.DeleteFunc(slices.Clone(own.Cc), func(a string) bool { return !single(a) })
		if len(own.To) == 0 {
			own.To, own.Cc = own.Cc, nil
		}
		if len(own.To) > 0 {
			// As enqueue does, with the state read when the reminder was written.
			if err := s.queue(ctx, store.OutboxMail{From: own.From, To: own.To, Cc: own.Cc, Subject: own.Subject, Body: own.Body,
				Event: r.event, RequestID: r.id, RequestState: r.state}); err != nil {
				failures = append(failures, fmt.Errorf("%s for %s: %w", r.event, r.number, err))
			} else {
				r.emailed = true
			}
		}
		for _, addr := range slices.Concat(r.mail.To, r.mail.Cc) {
			if single(addr) {
				continue
			}
			if digests[addr] == nil {
				digestOrder = append(digestOrder, addr)
			}
			digests[addr] = append(digests[addr], r)
		}
	}
	for _, addr := range digestOrder {
		items := digests[addr]
		if err := s.queueReminderDigest(ctx, addr, items); err != nil {
			failures = append(failures, fmt.Errorf("reminder digest to %s: %w", addr, err))
			continue
		}
		for _, r := range items {
			r.emailed = true
		}
	}
	return errors.Join(failures...)
}

// digestLine is one request on a reminder digest. The digest's request state
// is the JSON list of its lines, so the worker can check each request's
// state at send time (digestStaleReason) and Retry all can tell which
// requests a digest lists.
type digestLine struct {
	ID    int64  `json:"id"`
	Event string `json:"event"`
	State string `json:"state"`
	Line  string `json:"line"`
}

// digestText is a digest's subject and body for lines.
func digestText(lines []digestLine) (subject, body string) {
	var b strings.Builder
	b.WriteString("These requests are still waiting:\n")
	for _, l := range lines {
		b.WriteString("\n" + l.Line + "\n")
	}
	subject = fmt.Sprintf("Reminder: %d requests are waiting", len(lines))
	if len(lines) == 1 {
		subject = "Reminder: 1 request is waiting"
	}
	return subject, b.String()
}

// queueReminderDigest queues one email to addr listing items, each by its
// own email's subject and a link to the request.
func (s *Service) queueReminderDigest(ctx context.Context, addr string, items []*sentReminder) error {
	lines := make([]digestLine, 0, len(items))
	for _, r := range items {
		lines = append(lines, digestLine{ID: r.id, Event: r.event, State: r.state,
			Line: fmt.Sprintf("- %s\n  %s", r.mail.Subject, r.mail.Link)})
	}
	state, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	subject, body := digestText(lines)
	return s.queue(ctx, store.OutboxMail{
		From: items[0].mail.From, To: []string{addr}, Subject: subject, Body: body,
		Event: mailEventReminderDigest, RequestState: string(state),
	})
}

// digestStaleReason is staleReason for a reminder digest. It keeps the lines
// whose request is still in the state it was reminded about (R3-17) and
// rewrites m's subject and body to list only those; when none is, it gives
// the reason the digest is dropped. A request state it cannot read drops the
// digest too.
func (s *Service) digestStaleReason(ctx context.Context, m *store.OutboxMail) (string, error) {
	var lines []digestLine
	if err := json.Unmarshal([]byte(m.RequestState), &lines); err != nil || len(lines) == 0 {
		return "Not sent: this reminder digest's list of requests could not be read.", nil
	}
	var live []digestLine
	for _, l := range lines {
		req, err := s.st.Request(ctx, l.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return "", err
		}
		current, err := s.mailState(ctx, l.Event, req)
		if err != nil {
			return "", err
		}
		if current == storedMailState(l.Event, l.State) {
			live = append(live, l)
		}
	}
	if len(live) == 0 {
		return fmt.Sprintf("Not sent: none of the %d requests in this reminder digest is still waiting; each is no longer in the state it reminded about.", len(lines)), nil
	}
	if len(live) < len(lines) {
		m.Subject, m.Body = digestText(live)
	}
	return "", nil
}

// afterReminderClaim, when set, runs right after a request is claimed. Only
// tests set it, to stop the server at that exact point.
var afterReminderClaim func()

// NotificationCleanup deletes old read notifications (store
// PruneReadNotifications) once immediately, then on every interval tick, and
// returns when ctx is cancelled (R4-6).
func (s *Service) NotificationCleanup(ctx context.Context, interval time.Duration, now func() time.Time) {
	prune := func() {
		n, err := s.st.PruneReadNotifications(ctx, now())
		switch {
		case err != nil && ctx.Err() == nil:
			slog.ErrorContext(ctx, "notification cleanup failed", "error", err)
		case n > 0:
			slog.InfoContext(ctx, "old read notifications deleted", "count", n)
		}
	}
	prune()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			prune()
		}
	}
}

// Scheduler runs reminders once immediately, then on every interval tick, and
// returns when ctx is cancelled. now is injected so the whole loop is
// deterministic under test.
func (s *Service) Scheduler(ctx context.Context, interval time.Duration, now func() time.Time) {
	s.runRemindersLogged(ctx, now())
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runRemindersLogged(ctx, now())
		}
	}
}

// runRemindersLogged runs one reminder pass and logs what failed in it. Email
// failures are not among them: the mail worker logs those as it retries.
func (s *Service) runRemindersLogged(ctx context.Context, now time.Time) {
	if err := s.RunReminders(ctx, now); err != nil && ctx.Err() == nil {
		slog.ErrorContext(ctx, "reminder run failed", "error", err)
	}
}

// mailEventReminderDigest is the outbox event of a reminder digest.
const mailEventReminderDigest = store.MailEventReminderDigest
