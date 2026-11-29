// This file is the reminder job. Every hour it reminds approvers about
// requests that have waited too long for a decision or for a verbal approval
// to be recorded, Accounts Managers about
// requests waiting in Accounts review, and accountants about reservations they
// have held too long without paying. The waits are admin settings; each
// request is claimed (stamped) before anyone is told, so it is not reminded
// again until the wait has passed once more, even by a second server process
// on the same database.

package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"fervidbudget/internal/store"
)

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
	return errors.Join(
		s.runReminderBatch(ctx, now, th, EventReminderPending, store.ReminderPending),
		s.runReminderBatch(ctx, now, th, EventReminderApprovalToRecord, store.ReminderApprovalToRecord),
		s.runReminderBatch(ctx, now, th, EventReminderAccountsReview, store.ReminderAccountsReview),
		s.runReminderBatch(ctx, now, th, EventReminderStaleReservation, store.ReminderStaleReservation),
	)
}

// runReminderBatch sends one kind of reminder (event) for every request due
// for kind, recording who was told on its history — or, when nobody could be
// told, that the reminder was not delivered (ruling R1-3). If the event has no
// rule row it does nothing.
//
// Each request is claimed before anyone is notified (ruling R2-23): the claim
// stamps the request only while it is still due, so a second server process
// running the same pass, or a request that changed after the list was read,
// is skipped. The request is read again after the claim, so the reminder goes
// to whoever holds it now.
//
// Each request stands alone. The email is only queued here (the mail worker
// sends it), so a mail outage cannot undo the stamp; a request whose in-app
// reminder was written keeps its stamp, so it is not written again on the
// next hourly tick. Only a request where nothing at all was written has its
// claim released, to be tried again next pass.
func (s *Service) runReminderBatch(ctx context.Context, now time.Time, th store.ReminderThresholds, event string, kind store.ReminderKind) error {
	// There is deliberately no EmailEnabled short-circuit: the in-app reminder
	// always fires, and Notify decides on its own whether an email follows.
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
		told, emailed, err := s.notify(ctx, event, req)
		if err != nil {
			fail(err)
			// The in-app rows are written before the email is queued, so a
			// failed enqueue (or a broken template) still keeps the claim of a
			// reminder whose in-app row went out: re-sending it every hour
			// would be worse than losing that one email.
			if len(told) == 0 {
				if err := release(); err != nil {
					fail(err)
				}
				continue
			}
		}
		// The history row lets the stale-reservation screen's "a reminder went
		// out" be checked against the history shown beneath it.
		if err := s.st.MarkReminderSent(ctx, req.ID, now, store.ReminderAudit{
			Label: reminderLabel(event), Recipients: told, Emailed: emailed,
		}); err != nil {
			fail(err)
		}
	}
	return errors.Join(failures...)
}

// afterReminderClaim, when set, runs right after a request is claimed. Only
// tests set it, to stop the server at that exact point.
var afterReminderClaim func()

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
