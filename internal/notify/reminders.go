// This file is the reminder job. Every hour it reminds approvers about
// requests that have waited too long for a decision, Accounts Managers about
// requests waiting in Accounts review, and accountants about reservations they
// have held too long without paying. The waits are admin settings; each
// request is stamped when reminded so it is not reminded again until the wait
// has passed once more.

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
// then Accounts review reminders, then stale-reservation reminders. It reads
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
		s.runReminderBatch(ctx, now, th, EventReminderPending, s.st.RequestsPendingReminder),
		s.runReminderBatch(ctx, now, th, EventReminderAccountsReview, s.st.RequestsAccountsReviewReminder),
		s.runReminderBatch(ctx, now, th, EventReminderStaleReservation, s.st.RequestsStaleProcessing),
	)
}

// runReminderBatch sends one kind of reminder (event) for every request load
// returns as due, and stamps each request as reminded, recording who was told
// on its history — or, when nobody could be told, that the reminder was not
// delivered (ruling R1-3). If the event has no rule row it does nothing.
//
// Each request stands alone. The email is only queued here (the mail worker
// sends it), so a mail outage cannot stop the stamp; a request whose in-app
// reminder was written is always stamped, so it is not written again on the
// next hourly tick. Only a request where nothing at all was written is left
// unstamped, to be tried again next pass.
func (s *Service) runReminderBatch(ctx context.Context, now time.Time, th store.ReminderThresholds, event string,
	load func(context.Context, time.Time, store.ReminderThresholds) ([]store.Request, error)) error {
	// There is deliberately no EmailEnabled short-circuit: the in-app reminder
	// always fires, and Notify decides on its own whether an email follows.
	if _, err := s.st.NotificationSetting(ctx, event); errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	reqs, err := load(ctx, now, th)
	if err != nil {
		return err
	}
	var failures []error
	for _, req := range reqs {
		told, emailed, err := s.notify(ctx, event, req)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s for %s: %w", event, req.Number, err))
			// The in-app rows are written before the email is queued, so a
			// failed enqueue (or a broken template) still stamps a reminder
			// whose in-app row went out: re-sending it every hour would be
			// worse than losing that one email. The error is reported.
			if len(told) == 0 {
				continue
			}
		}
		// Stamping is what stops the next tick repeating the reminder inside
		// the configured wait. It also puts the reminder on the request's own
		// history, so the stale-reservation screen's "a reminder went out" can
		// be checked against the history shown beneath it.
		if err := s.st.MarkReminderSent(ctx, req.ID, now, store.ReminderAudit{
			Label: reminderLabel(event), Recipients: told, Emailed: emailed,
		}); err != nil {
			failures = append(failures, fmt.Errorf("%s for %s: %w", event, req.Number, err))
		}
	}
	return errors.Join(failures...)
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
