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
	"strings"
	"time"

	"fervidbudget/internal/store"
)

const (
	// maxMailAttempts is how many failed sends an email gets before it is
	// left as failed. With retryDelay's waits that is about seven hours.
	maxMailAttempts = 10
	firstRetryDelay = time.Minute
	maxRetryDelay   = time.Hour
	// mailPassBatch is how many emails a pass claims before it looks again
	// for mail queued since it started (ruling R4-6), so a password reset or
	// urgent email asked for during a long burst is claimed within that many
	// sends rather than at the end of the burst.
	mailPassBatch = 100
	// normalMailEvery is how often a claim takes the oldest due normal email
	// even while priority mail waits: one claim in five (ruling R4-6), so a
	// stream of urgent mail cannot starve the rest.
	normalMailEvery = 5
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

// enqueue queues one email about req, with the request state it is tied to
// (mailState), and wakes the worker.
func (s *Service) enqueue(ctx context.Context, event string, req store.Request, msg Message) error {
	state, err := s.mailState(ctx, event, req)
	if err != nil {
		return err
	}
	return s.queue(ctx, store.OutboxMail{
		From: msg.From, To: msg.To, Cc: msg.Cc, Subject: msg.Subject, Body: msg.Body,
		Event: event, RequestID: req.ID, RequestState: state,
	})
}

// queue stores m in the outbox, due now, and wakes the worker.
func (s *Service) queue(ctx context.Context, m store.OutboxMail) error {
	if err := s.st.EnqueueMail(ctx, m, time.Now()); err != nil {
		return err
	}
	s.WakeMailWorker()
	return nil
}

// mailState is the state of req that an email about event asks its reader to
// act on, or "" when the email reports something that happened, which stays
// true whatever the request does next (ruling R3-17). The worker recomputes
// it from the request just before sending and drops the email when it
// differs: the request has left the state the email is about.
//
// Each state carries a marker of when the request entered it, so a request
// that left the state and came back (returned and resubmitted, approved and
// sent back, a hold lifted and placed again) does not match an email queued
// on the earlier pass. The markers are stored data: the newest audit row of
// the transitions that enter the state, or the request's own timestamp of it.
//
//   - request_submitted, request_edited, request_reraised,
//     approval_reassigned, request_sent_back: pending with this approver,
//     since the last submit, approval, reassignment or verbal reservation.
//   - request_urgent: as above, pending with this approver, or (sent to
//     Accounts) approved.
//   - reminder_pending: as above and not on hold; for a request paid on a
//     verbal approval, its approval not yet recorded.
//   - approval_to_record: its approval not yet recorded by this approver.
//   - request_verbal_approval: still pending, as above (Accounts may pay).
//   - accounts_review_needed: in Accounts review since this approval
//     (approved_at).
//   - reminder_accounts_review: as above and not on hold.
//   - request_assigned: reserved by this holder since processing_at.
//   - reminder_stale_reservation: as above and not on hold (R5-5).
//   - payment_partial_review: in partial review.
//   - payment_partial_concern: in partial review with the concern open.
//   - request_cancellation_requested: this cancellation request still to be
//     decided.
//   - request_returned: still returned, since this return.
//   - request_on_hold, request_hold_answered: still on this hold.
//
// An email about no stored request (ID 0) has no state.
func (s *Service) mailState(ctx context.Context, event string, req store.Request) (string, error) {
	if req.ID == 0 {
		return "", nil
	}
	since := func(actions ...string) (string, error) {
		id, err := s.st.LastRequestAudit(ctx, req.ID, actions...)
		return fmt.Sprintf("since audit %d", id), err
	}
	approver := func(extra string) (string, error) {
		mark, err := since("submit", "approve", "approval_reassign", "reserve_verbal")
		return fmt.Sprintf("status %s, approver %d%s, %s", req.Status, req.ManagerID, extra, mark), err
	}
	switch event {
	case EventRequestSubmitted, EventRequestEdited, EventRequestReraised, EventApproverReassigned, EventRequestSentBack, EventRequestUrgent, EventRequestVerbalApproval:
		return approver("")
	case EventReminderPending:
		if req.PaidOnVerbal {
			return fmt.Sprintf("approver %d, approval recorded %t", req.ManagerID, req.ApprovalRecordedAt != nil), nil
		}
		return approver(fmt.Sprintf(", on hold %t", req.OnHold))
	case EventApprovalToRecord, EventReminderApprovalToRecord:
		return fmt.Sprintf("approver %d, approval recorded %t", req.ManagerID, req.ApprovalRecordedAt != nil), nil
	case EventAccountsReviewNeeded:
		return fmt.Sprintf("status %s, since %s", req.Status, stamp(req.ApprovedAt)), nil
	case EventReminderAccountsReview:
		return fmt.Sprintf("status %s, on hold %t, since %s", req.Status, req.OnHold, stamp(req.ApprovedAt)), nil
	case EventRequestAssigned, EventReminderStaleReservation:
		holder := int64(0)
		if req.ProcessingBy != nil {
			holder = *req.ProcessingBy
		}
		state := fmt.Sprintf("status %s, held by %d, since %s", req.Status, holder, stamp(req.ProcessingAt))
		if event == EventReminderStaleReservation {
			state += fmt.Sprintf(", on hold %t", req.OnHold)
		}
		return state, nil
	case EventPaymentPartialReview:
		return "status " + req.Status, nil
	case EventPaymentPartialConcern:
		return fmt.Sprintf("status %s, concern open %t", req.Status, req.ConcernOpen), nil
	case EventCancellationRequested:
		mark, err := since("cancel_request")
		return "status " + req.Status + ", " + mark, err
	case EventRequestReturned:
		mark, err := since("return")
		return "status " + req.Status + ", " + mark, err
	case EventRequestOnHold, EventHoldAnswered:
		mark, err := since("hold")
		return fmt.Sprintf("on hold %t, %s", req.OnHold, mark), err
	}
	return "", nil
}

// storedMailState is a stored mail state as mailState writes it now. A
// stale-reservation reminder queued before R5-5 has no hold in its state; it
// was queued only for a reservation that was not on hold, so it reads as
// such.
func storedMailState(event, state string) string {
	if event == EventReminderStaleReservation && state != "" && !strings.Contains(state, ", on hold ") {
		return state + ", on hold false"
	}
	return state
}

// stamp writes a stored time for a state marker, "none" when unset.
func stamp(t *time.Time) string {
	if t == nil {
		return "none"
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// staleReason says why the claimed email m must not be sent, or "" when it
// may be: its request has left the state it was queued for (or is gone), or
// it is a reset email whose link has expired or been replaced (ruling R3-17).
// A reset email without a token hash cannot be checked, so it is dropped too.
// A reminder digest is rewritten in m to list only its live requests.
func (s *Service) staleReason(ctx context.Context, m *store.OutboxMail, now time.Time) (string, error) {
	if m.Event == store.MailEventPasswordReset {
		live, err := s.st.ValidPasswordReset(ctx, m.TokenHash, now)
		if err != nil || live {
			return "", err
		}
		return "Not sent: its reset link had expired or been replaced by a newer one.", nil
	}
	if m.Event == mailEventReminderDigest {
		return s.digestStaleReason(ctx, m)
	}
	if m.RequestState == "" {
		return "", nil
	}
	req, err := s.st.Request(ctx, m.RequestID)
	if errors.Is(err, store.ErrNotFound) {
		return "Not sent: the request it is about no longer exists.", nil
	}
	if err != nil {
		return "", err
	}
	current, err := s.mailState(ctx, m.Event, req)
	if err != nil {
		return "", err
	}
	if current != storedMailState(m.Event, m.RequestState) {
		return fmt.Sprintf("Not sent: %s is no longer in the state this email is about (queued at %q, now %q).", req.Number, m.RequestState, current), nil
	}
	return "", nil
}

// WakeMailWorker asks the mail worker to run a pass now rather than on its
// next tick, as after an admin retries failed emails.
func (s *Service) WakeMailWorker() {
	select {
	case s.wake <- struct{}{}:
	default: // a wake-up is already pending
	}
}

// QueueResetMail queues the password-reset email for the token whose hash is
// tokenHash, so the caller never waits on the mail server. The worker drops
// it unsent once that token has expired or been replaced.
func (s *Service) QueueResetMail(ctx context.Context, tokenHash string, msg Message) error {
	return s.queue(ctx, store.OutboxMail{
		From: msg.From, To: msg.To, Cc: msg.Cc, Subject: msg.Subject, Body: msg.Body,
		Event: store.MailEventPasswordReset, TokenHash: tokenHash,
	})
}

// DeliverQueuedMail first queues again any email a crashed process left
// claimed and prunes old sent and failed emails, then claims and sends every
// queued email due at now, one at a time, password resets and urgent mail
// first except that every normalMailEvery-th claim takes the oldest normal
// email (claim). Every mailPassBatch claims it looks again,
// counting as due what was queued up to that moment, so priority mail queued
// mid-pass is sent next (ruling R4-6). An email gone stale (staleReason) is
// dropped unsent. Each result is recorded on that email alone: dropped, sent,
// or failed and due again retryDelay after the failure (never earlier than
// the pass's own clock allows), or failed for good after maxMailAttempts. The
// failures are returned together once the pass is over. If ctx ends mid-send,
// that email is released back to the queue with the attempt not counted, and
// the pass stops; so does a failure to record a result.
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
	due := now
	for claims := 1; ; claims++ {
		if claims > 1 && claims%mailPassBatch == 1 {
			due = notBefore(time.Now().UTC(), due)
		}
		m, ok, err := s.claim(ctx, due, claims%normalMailEvery == 0)
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		if !ok {
			return errors.Join(failures...)
		}
		reason, err := s.staleReason(ctx, &m, now)
		if err != nil { // not checked, so not sent: it waits for the next pass
			return errors.Join(append(failures, err, s.st.ReleaseMail(record, m))...)
		}
		if reason != "" {
			if err := s.st.DropMail(record, m, now, reason); err != nil {
				return errors.Join(append(failures, err)...)
			}
			continue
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
		// Measured from the failure, not the pass start: a later batch of a
		// long pass must not find it due again at once.
		next := notBefore(time.Now().UTC(), due).Add(retryDelay(attempt))
		if err := s.st.MarkMailAttemptFailed(record, m, now, next, giveUp, sendErr.Error()); err != nil {
			return errors.Join(append(failures, sendErr, err)...)
		}
		failures = append(failures, fmt.Errorf("email %d (%s, request %d), attempt %d of %d, gave up=%v: %w",
			m.ID, m.Event, m.RequestID, attempt, maxMailAttempts, giveUp, sendErr))
	}
}

// claim claims the next email due at due: priority mail first, or, when
// normal is set, the oldest normal email if one is due. The claim is stamped
// with the real time, not the pass start: late in a long pass, the pass start
// would already look stale to another process's RequeueStaleMail.
func (s *Service) claim(ctx context.Context, due time.Time, normal bool) (store.OutboxMail, bool, error) {
	if normal {
		m, ok, err := s.st.ClaimNextNormalMail(ctx, due, time.Now().UTC())
		if err != nil || ok {
			return m, ok, err
		}
	}
	return s.st.ClaimNextMail(ctx, due, time.Now().UTC())
}

// notBefore is t, or floor when t is earlier.
func notBefore(t, floor time.Time) time.Time {
	if t.Before(floor) {
		return floor
	}
	return t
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
