// This file is the mail worker (bug-hunt ruling R1-2). Notify queues each
// email in the store's outbox and returns; the worker, running in the
// background for the life of the server, sends what is due. A failed send is
// retried later with a growing wait, and never holds up another message.
//
// Delivery is at-least-once. Each email is claimed before it is sent, so two
// workers — even in two processes on one database — never both send it; but
// a process that dies after the SMTP server accepted an email and before it
// was recorded as sent leaves a claim that store.RequeueStaleMail releases,
// and that email goes out a second time.

package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"fervidbudget/internal/store"
)

const (
	// maxMailAttempts is how many failed sends an email gets before it is
	// left as failed. With retryDelay's waits that is about seven hours.
	maxMailAttempts = 10
	firstRetryDelay = time.Minute
	maxRetryDelay   = time.Hour
)

// retryDelay is the wait after the failures-th failed send: one minute,
// doubling each time, never more than an hour.
func retryDelay(failures int) time.Duration {
	d := firstRetryDelay
	for i := 1; i < failures && d < maxRetryDelay; i++ {
		d *= 2
	}
	return min(d, maxRetryDelay)
}

// enqueue queues one email and wakes the worker.
func (s *Service) enqueue(ctx context.Context, event string, req store.Request, msg Message) error {
	if err := s.st.EnqueueMail(ctx, store.OutboxMail{
		From: msg.From, To: msg.To, Cc: msg.Cc, Subject: msg.Subject, Body: msg.Body,
		Event: event, RequestID: req.ID,
	}, time.Now()); err != nil {
		return err
	}
	s.WakeMailWorker()
	return nil
}

// WakeMailWorker asks the mail worker to run a pass now rather than on its
// next tick, as after an admin retries failed emails.
func (s *Service) WakeMailWorker() {
	select {
	case s.wake <- struct{}{}:
	default: // a wake-up is already pending
	}
}

// QueueMail queues an email that is about no request (a password-reset link)
// for the mail worker, so the caller never waits on the mail server.
func (s *Service) QueueMail(ctx context.Context, event string, msg Message) error {
	return s.enqueue(ctx, event, store.Request{}, msg)
}

// DeliverQueuedMail first queues again any email a crashed process left
// claimed and prunes old sent and failed emails, then claims and sends every
// queued email due at now, one at a time. Each result is recorded on that
// email alone: sent, or failed and due again after retryDelay, or failed for
// good after maxMailAttempts. The failures are returned together once the
// pass is over. If ctx ends mid-send, that email is released back to the
// queue with the attempt not counted, and the pass stops; so does a failure to
// record a result.
func (s *Service) DeliverQueuedMail(ctx context.Context, now time.Time) error {
	// A result is recorded even when shutdown arrives just after the send, so
	// a delivered email is not sent a second time after the restart.
	record := context.WithoutCancel(ctx)
	if err := s.st.RequeueStaleMail(ctx, now); err != nil {
		return err
	}
	var failures []error
	if err := s.st.PruneMail(ctx, now); err != nil {
		failures = append(failures, err)
	}
	for {
		// The claim is stamped with the real time, not the pass start: late
		// in a long pass, the pass start would already look stale to another
		// process's RequeueStaleMail.
		m, ok, err := s.st.ClaimNextMail(ctx, now, time.Now().UTC())
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		if !ok {
			return errors.Join(failures...)
		}
		sendErr := s.mailer.Send(ctx, Message{From: m.From, To: m.To, Cc: m.Cc, Subject: m.Subject, Body: m.Body})
		if sendErr != nil && ctx.Err() != nil {
			return errors.Join(append(failures, ctx.Err(), s.st.ReleaseMail(record, m))...)
		}
		if sendErr == nil {
			if err := s.st.MarkMailSent(record, m, now); err != nil {
				return errors.Join(append(failures, err)...)
			}
			continue
		}
		attempt := m.Attempts + 1
		giveUp := attempt >= maxMailAttempts
		if err := s.st.MarkMailAttemptFailed(record, m, now, now.Add(retryDelay(attempt)), giveUp, sendErr.Error()); err != nil {
			return errors.Join(append(failures, sendErr, err)...)
		}
		failures = append(failures, fmt.Errorf("email %d (%s, request %d), attempt %d of %d, gave up=%v: %w",
			m.ID, m.Event, m.RequestID, attempt, maxMailAttempts, giveUp, sendErr))
	}
}

// MailWorker delivers queued email until ctx is cancelled: once at start (so
// anything queued before a restart goes out), whenever Notify queues a new
// email, and on every interval tick (for the retries). now is injected so the
// loop is deterministic under test.
func (s *Service) MailWorker(ctx context.Context, interval time.Duration, now func() time.Time) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.DeliverQueuedMail(ctx, now()); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "mail delivery failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}
