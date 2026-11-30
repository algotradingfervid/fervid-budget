// mail_outbox.go is the persistent email queue (bug-hunt ruling R1-2). A
// workflow action or the reminder job queues its email here and returns; the
// mail worker in internal/notify sends what is due, and records each attempt.
// Nothing here talks to an SMTP server.
//
// A sender claims one email at a time (queued -> sending) inside a write
// transaction, so two processes on one database — the old and the new server
// during a release swap — can never both send it. Delivery is at-least-once,
// not exactly-once: a process that dies after the SMTP server accepted an
// email but before recording it leaves the claim behind, and after
// MailClaimTimeout that email is queued and sent again.

package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// MailClaimTimeout is how long an email may stay claimed ('sending')
	// before it is assumed abandoned by a crashed process and queued again.
	// It is far longer than one send, which the transport caps at ten seconds.
	MailClaimTimeout = 10 * time.Minute
	// Sent and dropped emails are kept a month, failed ones six months so an admin can
	// still see what was lost; queued ones are never pruned.
	sentMailRetention   = 30 * 24 * time.Hour
	failedMailRetention = 180 * 24 * time.Hour
)

// MailEventPasswordReset is the outbox event of a password-reset email.
const MailEventPasswordReset = "password_reset"

// priorityMailSQL lists the events sent ahead of the rest of the queue
// (ruling R4-6): a password reset, whose link lasts 30 minutes, and an urgent
// request (notify.EventRequestUrgent). EnqueueMail and migration v44 both
// mark them with it.
const priorityMailSQL = `('` + MailEventPasswordReset + `','request_urgent')`

// OutboxMail is one queued email. To and Cc are bare addresses. Event and
// RequestID say what the email is about, for the log line when it fails.
type OutboxMail struct {
	ID        int64
	From      string
	To, Cc    []string
	Subject   string
	Body      string
	Event     string
	RequestID int64
	// Attempts is how many sends have failed so far.
	Attempts int
	// LastError and FailedAt are set on an email given up on (FailedMail).
	LastError string
	FailedAt  time.Time
	// RequestHidden is set by FailedMail on an email about a request its
	// reader may not see: Subject and RequestID are blanked (R5-6).
	RequestHidden bool
	// RequestState is the state of the request that the email asks its
	// reader to act on, as notify wrote it when the email was queued. It is
	// "" for an email that reports something that happened, which stays
	// true. The worker drops the email unsent once the request has left that
	// state (ruling R3-17).
	RequestState string
	// TokenHash is the hash of a password-reset email's token. The worker
	// drops the email unsent once that token has expired or been replaced.
	TokenHash string
	// ClaimToken identifies the claim ClaimNextMail returned the email under.
	// Marking or releasing it needs that same token, so a worker whose claim
	// went stale and was taken over cannot touch the new claimer's row.
	ClaimToken string
}

// Retryable reports whether an admin may retry m after it was given up on.
// A password-reset email may not: its one-time link expires in 30 minutes,
// long before the worker gives up, and its body is cleared when it fails.
func (m OutboxMail) Retryable() bool {
	return m.Event != MailEventPasswordReset
}

// upMailOutbox is migration v26: the outbox table, and the Accounts review
// reminder rule (R1-1). The partial index keeps the worker's "what is due"
// query to the queued rows, however many sent rows build up.
func upMailOutbox(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS mail_outbox (
  id              INTEGER PRIMARY KEY,
  from_header     TEXT NOT NULL DEFAULT '',
  to_list         TEXT NOT NULL DEFAULT '',
  cc_list         TEXT NOT NULL DEFAULT '',
  subject         TEXT NOT NULL DEFAULT '',
  body            TEXT NOT NULL DEFAULT '',
  event           TEXT NOT NULL DEFAULT '',
  request_id      INTEGER NOT NULL DEFAULT 0,
  status          TEXT NOT NULL DEFAULT 'queued' CHECK(status IN ('queued','sending','sent','failed')),
  attempts        INTEGER NOT NULL DEFAULT 0,
  next_attempt_at DATETIME NOT NULL,
  claimed_at      DATETIME,
  claim_token     TEXT NOT NULL DEFAULT '',
  last_error      TEXT NOT NULL DEFAULT '',
  created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  sent_at         DATETIME,
  failed_at       DATETIME
);
CREATE INDEX IF NOT EXISTS idx_mail_outbox_due ON mail_outbox(next_attempt_at, id) WHERE status='queued';
`); err != nil {
		return err
	}
	return seedNotificationSettings(tx, mailOutboxNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings))
}

// upMailOutboxDropped is migration v41 (ruling R3-17). It rebuilds the outbox,
// because SQLite cannot change a CHECK in place, and adds:
//   - a 'dropped' status, for an email the worker did not send because it had
//     gone stale, stamped dropped_at, with the reason in last_error;
//   - request_state and token_hash, which say when an email goes stale
//     (OutboxMail.RequestState and TokenHash);
//   - an index on (request_id, event) for Retry all's one copy per request and
//     event, and a partial index for pruning dropped emails.
//
// The v26 and v30 indexes are created again on the new table. Run again on a
// table that already has the v41 columns, it keeps their values too; on one
// that has v44's priority, it runs v44 again after the rebuild.
func upMailOutboxDropped(tx *sql.Tx) error {
	cols := "id,from_header,to_list,cc_list,subject,body,event,request_id,status,attempts,next_attempt_at,claimed_at,claim_token,last_error,created_at,sent_at,failed_at"
	var rerun, priority bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('mail_outbox') WHERE name='request_state'),
		EXISTS(SELECT 1 FROM pragma_table_info('mail_outbox') WHERE name='priority')`).Scan(&rerun, &priority); err != nil {
		return err
	}
	if rerun {
		cols += ",request_state,token_hash,dropped_at"
	}
	_, err := tx.Exec(`
DROP TABLE IF EXISTS mail_outbox_v41;
CREATE TABLE mail_outbox_v41 (
  id              INTEGER PRIMARY KEY,
  from_header     TEXT NOT NULL DEFAULT '',
  to_list         TEXT NOT NULL DEFAULT '',
  cc_list         TEXT NOT NULL DEFAULT '',
  subject         TEXT NOT NULL DEFAULT '',
  body            TEXT NOT NULL DEFAULT '',
  event           TEXT NOT NULL DEFAULT '',
  request_id      INTEGER NOT NULL DEFAULT 0,
  status          TEXT NOT NULL DEFAULT 'queued' CHECK(status IN ('queued','sending','sent','failed','dropped')),
  attempts        INTEGER NOT NULL DEFAULT 0,
  next_attempt_at DATETIME NOT NULL,
  claimed_at      DATETIME,
  claim_token     TEXT NOT NULL DEFAULT '',
  last_error      TEXT NOT NULL DEFAULT '',
  created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  sent_at         DATETIME,
  failed_at       DATETIME,
  request_state   TEXT NOT NULL DEFAULT '',
  token_hash      TEXT NOT NULL DEFAULT '',
  dropped_at      DATETIME
);
INSERT INTO mail_outbox_v41(` + cols + `) SELECT ` + cols + ` FROM mail_outbox;
DROP TABLE mail_outbox;
ALTER TABLE mail_outbox_v41 RENAME TO mail_outbox;
CREATE INDEX idx_mail_outbox_due ON mail_outbox(next_attempt_at, id) WHERE status='queued';
CREATE INDEX idx_mail_outbox_sending ON mail_outbox(claimed_at) WHERE status='sending';
CREATE INDEX idx_mail_outbox_sent ON mail_outbox(sent_at) WHERE status='sent';
CREATE INDEX idx_mail_outbox_failed ON mail_outbox(failed_at) WHERE status='failed';
CREATE INDEX idx_mail_outbox_dropped ON mail_outbox(dropped_at) WHERE status='dropped';
CREATE INDEX idx_mail_outbox_request_event ON mail_outbox(request_id, event);`)
	if err != nil || !priority {
		return err
	}
	return upMailOutboxPriority(tx)
}

// upMailOutboxPriority is migration v44 (ruling R4-6, JOB-01): a priority
// flag on each email, set for the events in priorityMailSQL, and the due index
// rebuilt in claim order (ClaimNextMail), so a reset or urgent email queued
// behind a reminder burst is claimed next. It is safe to run again.
func upMailOutboxPriority(tx *sql.Tx) error {
	var has bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('mail_outbox') WHERE name='priority')`).Scan(&has); err != nil {
		return err
	}
	if !has {
		if _, err := tx.Exec(`ALTER TABLE mail_outbox ADD COLUMN priority INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`
UPDATE mail_outbox SET priority=1 WHERE event IN ` + priorityMailSQL + `;
DROP INDEX IF EXISTS idx_mail_outbox_due;
CREATE INDEX idx_mail_outbox_due ON mail_outbox(priority DESC, next_attempt_at, id) WHERE status='queued';`)
	return err
}

// LastRequestAudit returns the id of the newest audit row on request id whose
// action is one of actions, or 0 when there is none. The mail worker uses it
// to tell one pass through a state from the next (ruling R3-17): a hold
// placed again, or a request approved and sent back, writes a new row.
func (s *Store) LastRequestAudit(ctx context.Context, id int64, actions ...string) (int64, error) {
	args := []any{id}
	for _, a := range actions {
		args = append(args, a)
	}
	var last int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM audit_log WHERE entity_type='payment_request' AND entity_id=?
		AND action IN (?`+strings.Repeat(",?", len(actions)-1)+`)`, args...).Scan(&last)
	return last, err
}

// EnqueueMail queues m to be sent as soon as the worker next runs at or after
// now, marked as priority mail when its event is one in priorityMailSQL.
//
// An urgent-request email is not queued while an earlier one about the same
// request, in the same state, is still queued or sending: that one says the
// same thing, and toggling "Marked urgent" must not flood the priority lane
// (ruling R4-6). A copy for a later state (the request was approved since) is
// queued, because the earlier one will be dropped as stale.
func (s *Store) EnqueueMail(ctx context.Context, m OutboxMail, now time.Time) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO mail_outbox(from_header,to_list,cc_list,subject,body,event,request_id,request_state,token_hash,next_attempt_at,priority)
		SELECT ?,?,?,?,?,?,?,?,?,?,? IN `+priorityMailSQL+`
		WHERE NOT EXISTS(SELECT 1 FROM mail_outbox WHERE ?='request_urgent' AND request_id=? AND event='request_urgent'
		                 AND request_state=? AND status IN ('queued','sending'))`,
		m.From, strings.Join(m.To, ","), strings.Join(m.Cc, ","), m.Subject, m.Body, m.Event, m.RequestID, m.RequestState, m.TokenHash, now.UTC(), m.Event,
		m.Event, m.RequestID, m.RequestState); err != nil {
		return err
	}
	return tx.Commit()
}

// ClaimNextMail claims the oldest queued email due at due, priority mail
// first (ruling R4-6), marking it 'sending' as of claimedAt (the moment of
// the claim, which RequeueStaleMail measures from) under a fresh claim token,
// and returns it; ok is false when nothing is due. The claim is one UPDATE in
// a write transaction, and SQLite runs one writer at a time, so a row is
// claimed by exactly one caller however many race for it.
func (s *Store) ClaimNextMail(ctx context.Context, due, claimedAt time.Time) (OutboxMail, bool, error) {
	return s.claimMail(ctx, due, claimedAt, "")
}

// ClaimNextNormalMail claims the oldest due email that is not priority mail,
// as ClaimNextMail does; ok is false when none is due. The worker takes one in
// five claims this way, so a stream of priority mail cannot hold the rest back
// for ever (ruling R4-6).
func (s *Store) ClaimNextNormalMail(ctx context.Context, due, claimedAt time.Time) (OutboxMail, bool, error) {
	return s.claimMail(ctx, due, claimedAt, "AND priority=0")
}

// claimMail claims the first queued email due at due, in claim order, among
// those lane (an extra condition, or "") allows.
func (s *Store) claimMail(ctx context.Context, due, claimedAt time.Time, lane string) (m OutboxMail, ok bool, err error) {
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return m, false, err
	}
	m.ClaimToken = hex.EncodeToString(token)
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return m, false, err
	}
	defer tx.Rollback()
	var to, cc string
	err = tx.QueryRowContext(ctx, `UPDATE mail_outbox SET status='sending', claimed_at=?, claim_token=?
		WHERE id=(SELECT id FROM mail_outbox WHERE status='queued' AND next_attempt_at <= ? `+lane+` ORDER BY priority DESC, next_attempt_at, id LIMIT 1)
		  AND status='queued'
		RETURNING id,from_header,to_list,cc_list,subject,body,event,request_id,request_state,token_hash,attempts`, claimedAt.UTC(), m.ClaimToken, due.UTC()).
		Scan(&m.ID, &m.From, &to, &cc, &m.Subject, &m.Body, &m.Event, &m.RequestID, &m.RequestState, &m.TokenHash, &m.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, nil
	}
	if err != nil {
		return m, false, err
	}
	m.To, m.Cc = splitAddresses(to), splitAddresses(cc)
	return m, true, tx.Commit()
}

// The four writes below act only on a row still held under m's claim
// (status 'sending' and m.ClaimToken). Anything else — the row was requeued
// as stale and perhaps claimed by another worker — is refused with
// ErrRequestRaced and changes nothing.

// MarkMailSent records that the claimed email m was delivered.
// A password-reset email's body is cleared once sent: it holds a live
// one-time link, and only a hash of each reset token is meant to be stored.
func (s *Store) MarkMailSent(ctx context.Context, m OutboxMail, now time.Time) error {
	return s.updateMail(ctx, `UPDATE mail_outbox SET status='sent', sent_at=?, last_error='', claim_token='',
		body=CASE WHEN event=? THEN '' ELSE body END
		WHERE id=? AND status='sending' AND claim_token=?`, now.UTC(), MailEventPasswordReset, m.ID, m.ClaimToken)
}

// MarkMailAttemptFailed counts one failed send of the claimed email m at now.
// The email is queued again for next, or, when giveUp is set, left as failed
// for good. reason is the mailer's short error, kept for the operator.
func (s *Store) MarkMailAttemptFailed(ctx context.Context, m OutboxMail, now, next time.Time, giveUp bool, reason string) error {
	if giveUp {
		// A reset email given up on drops its link, as a sent one does: it is
		// never retried (Retryable).
		return s.updateMail(ctx, `UPDATE mail_outbox SET attempts=attempts+1, status='failed', failed_at=?, last_error=?, claim_token='',
			body=CASE WHEN event=? THEN '' ELSE body END
			WHERE id=? AND status='sending' AND claim_token=?`, now.UTC(), reason, MailEventPasswordReset, m.ID, m.ClaimToken)
	}
	return s.updateMail(ctx, `UPDATE mail_outbox SET attempts=attempts+1, status='queued', next_attempt_at=?, last_error=?, claim_token=''
		WHERE id=? AND status='sending' AND claim_token=?`, next.UTC(), reason, m.ID, m.ClaimToken)
}

// DropMail records that the claimed email m was not sent and never will be,
// because it had gone stale (ruling R3-17). reason says why, for the
// operator. A dropped email is not in the failed list, so it cannot be
// retried. A dropped reset email loses its link, as a failed one does.
func (s *Store) DropMail(ctx context.Context, m OutboxMail, now time.Time, reason string) error {
	return s.updateMail(ctx, `UPDATE mail_outbox SET status='dropped', dropped_at=?, last_error=?, claim_token='',
		body=CASE WHEN event=? THEN '' ELSE body END
		WHERE id=? AND status='sending' AND claim_token=?`, now.UTC(), reason, MailEventPasswordReset, m.ID, m.ClaimToken)
}

// ReleaseMail gives back the claimed email m, not sent (the worker was
// stopping), without counting an attempt.
func (s *Store) ReleaseMail(ctx context.Context, m OutboxMail) error {
	return s.updateMail(ctx, `UPDATE mail_outbox SET status='queued', claim_token='' WHERE id=? AND status='sending' AND claim_token=?`, m.ID, m.ClaimToken)
}

// RequeueStaleMail queues again every email claimed more than
// MailClaimTimeout before now: its sender died mid-send.
func (s *Store) RequeueStaleMail(ctx context.Context, now time.Time) error {
	return s.execMail(ctx, requeueStaleMailSQL, now.Add(-MailClaimTimeout).UTC())
}

// The worker runs RequeueStaleMail and PruneMail on every pass, under the
// write lock. Each statement names one status, so it reads only that status's
// rows through v30's partial indexes instead of scanning the outbox (JOB-05).
const (
	requeueStaleMailSQL = `UPDATE mail_outbox SET status='queued', claim_token='' WHERE status='sending' AND claimed_at < ?`
	pruneSentMailSQL    = `DELETE FROM mail_outbox WHERE status='sent' AND sent_at < ?`
	pruneFailedMailSQL  = `DELETE FROM mail_outbox WHERE status='failed' AND failed_at < ?`
	pruneDroppedMailSQL = `DELETE FROM mail_outbox WHERE status='dropped' AND dropped_at < ?`
)

// PruneMail deletes sent and dropped emails older than 30 days and failed
// ones older than 180 days, so the outbox does not grow for ever.
func (s *Store) PruneMail(ctx context.Context, now time.Time) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, pruneSentMailSQL, now.Add(-sentMailRetention).UTC()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, pruneFailedMailSQL, now.Add(-failedMailRetention).UTC()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, pruneDroppedMailSQL, now.Add(-sentMailRetention).UTC()); err != nil {
		return err
	}
	return tx.Commit()
}

// MsgResetNotRetryable refuses to retry a password-reset email.
const MsgResetNotRetryable = "A password-reset email cannot be sent again: its link has expired. Dismiss it; the person can ask for a new link."

// RetryFailedMail queues the failed email id again, due at now, with its
// attempts reset so it gets the full set of retries (R2-22). It answers
// ErrNotFound when id is not a failed email (already retried, dismissed or
// pruned), and refuses a password-reset email (Retryable).
func (s *Store) RetryFailedMail(ctx context.Context, actor User, id int64, now time.Time) error {
	return s.resolveFailedMail(ctx, actor, id, true, now, retryFailedMailSQL+` AND id=?`, now.UTC(), MailEventPasswordReset, id)
}

// DismissFailedMail deletes the failed email id: an admin has seen it and
// wants it off the list. It answers ErrNotFound when id is not a failed email.
func (s *Store) DismissFailedMail(ctx context.Context, actor User, id int64) error {
	return s.resolveFailedMail(ctx, actor, id, false, time.Time{}, dismissFailedMailSQL+` AND id=?`, id)
}

// RetryAllFailedMail queues every failed email again, as RetryFailedMail does
// for one, except password-reset emails. It queues at most one copy per
// request and event (ruling R3-17): a failed email is dropped instead when a
// newer copy of it failed too, or a copy is already queued or sending. A
// reminder given up on each day of an outage goes out once, not once a day.
func (s *Store) RetryAllFailedMail(ctx context.Context, actor User, now time.Time) error {
	return s.resolveFailedMail(ctx, actor, 0, true, now, retryFailedMailSQL, now.UTC(), MailEventPasswordReset)
}

// DismissAllFailedMail deletes every failed email.
func (s *Store) DismissAllFailedMail(ctx context.Context, actor User) error {
	return s.resolveFailedMail(ctx, actor, 0, false, time.Time{}, dismissFailedMailSQL)
}

const (
	retryFailedMailSQL   = `UPDATE mail_outbox SET status='queued', attempts=0, next_attempt_at=?, failed_at=NULL WHERE status='failed' AND event<>?`
	dismissFailedMailSQL = `DELETE FROM mail_outbox WHERE status='failed'`
	// dropMailCopiesSQL drops the failed emails Retry all would queue a second
	// copy of. Each EXISTS reads idx_mail_outbox_request_event; an email about
	// no request (request_id 0) has no copies.
	dropMailCopiesSQL = `UPDATE mail_outbox SET status='dropped', dropped_at=?, last_error=?
		WHERE status='failed' AND event<>? AND request_id<>0
		  AND (EXISTS(SELECT 1 FROM mail_outbox n WHERE n.request_id=mail_outbox.request_id AND n.event=mail_outbox.event
		              AND n.status='failed' AND n.id>mail_outbox.id)
		    OR EXISTS(SELECT 1 FROM mail_outbox n WHERE n.request_id=mail_outbox.request_id AND n.event=mail_outbox.event
		              AND n.status IN ('queued','sending')))`
	// dropDigestCopiesSQL drops the failed reminder digests Retry all would
	// queue a second copy of (R3-17 for digests, R4-6). A digest lists several
	// requests, in request_state (a JSON array of {"id",...} lines), and goes
	// to one address, its To line. An older failed digest is a copy only when
	// every request it lists is also on a newer failed digest, or one queued
	// or sending, to the same address; otherwise it still carries a request
	// nothing else will remind about, and both are kept. Both lookups read
	// idx_mail_outbox_request_event (a digest's request_id is 0).
	dropDigestCopiesSQL = `UPDATE mail_outbox SET status='dropped', dropped_at=?, last_error=?
		WHERE status='failed' AND request_id=0 AND event=?
		  AND NOT EXISTS(SELECT 1 FROM json_each(mail_outbox.request_state) o
		    WHERE NOT EXISTS(SELECT 1 FROM mail_outbox n, json_each(n.request_state) ni
		      WHERE n.request_id=0 AND n.event=mail_outbox.event AND n.to_list=mail_outbox.to_list
		        AND (n.status IN ('queued','sending') OR (n.status='failed' AND n.id>mail_outbox.id))
		        AND json_extract(ni.value,'$.id')=json_extract(o.value,'$.id')))`
)

// MsgMailCopyDropped is the last error of a failed email Retry all dropped.
const MsgMailCopyDropped = "Not sent: Retry all sends one copy of an email per request, and another copy of this one was queued."

// MsgDigestCopyDropped is the last error of a failed reminder digest Retry
// all dropped.
const MsgDigestCopyDropped = "Not sent: Retry all sends one reminder digest per address, and every request on this one is on a newer one to this address."

// failedMailAudit is what the audit row keeps about one retried or dismissed
// email.
type failedMailAudit struct {
	To, Cc, Subject, Event, LastError string
	RequestID                         int64
}

// resolveFailedMail runs one retry (retry set) or dismiss statement and
// audits it, after re-reading inside the transaction that the actor may edit
// notification rules. id is the one failed email it acts on, which must
// still be failed (ErrNotFound otherwise) and, for a retry, Retryable; 0
// means every failed email, and when none changes nothing is audited. now is
// when a retry happens; Retry all stamps the copies it drops with it, and a
// dismiss does not use it.
func (s *Store) resolveFailedMail(ctx context.Context, actor User, id int64, retry bool, now time.Time, query string, args ...any) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ps, err := effectivePermissionsQ(ctx, tx, actor.ID)
	if err != nil {
		return err
	}
	if !ps.Can("notification", "edit") {
		return fmt.Errorf("%w: retrying or dismissing failed emails needs the Notification rules: edit permission", ErrForbidden)
	}
	var before any
	var entityID *int64
	if id != 0 {
		var m failedMailAudit
		err := tx.QueryRowContext(ctx, `SELECT to_list,cc_list,subject,event,last_error,request_id FROM mail_outbox WHERE id=? AND status='failed'`, id).
			Scan(&m.To, &m.Cc, &m.Subject, &m.Event, &m.LastError, &m.RequestID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if retry && !(OutboxMail{Event: m.Event}).Retryable() {
			return fmt.Errorf("%w: %s", ErrValidation, MsgResetNotRetryable)
		}
		before, entityID = m, &id
	}
	var copies int64
	if retry && id == 0 {
		// Retry all sends one copy per request and event (ruling R3-17).
		res, err := tx.ExecContext(ctx, dropMailCopiesSQL, now.UTC(), MsgMailCopyDropped, MailEventPasswordReset)
		if err != nil {
			return err
		}
		if copies, err = res.RowsAffected(); err != nil {
			return err
		}
		res, err = tx.ExecContext(ctx, dropDigestCopiesSQL, now.UTC(), MsgDigestCopyDropped, MailEventReminderDigest)
		if err != nil {
			return err
		}
		digests, err := res.RowsAffected()
		if err != nil {
			return err
		}
		copies += digests
	}
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if id != 0 {
		if err := affectedOne(res); err != nil {
			return err
		}
	}
	if n == 0 && copies == 0 {
		return nil // nothing failed: nothing to record
	}
	action, verb := "mail_dismiss", "dismissed"
	if retry {
		action, verb = "mail_retry", "retried"
	}
	summary := actor.Name + " " + verb + " " + failedMailCount(n)
	if copies > 0 {
		summary += " and dropped " + strconv.FormatInt(copies, 10) + " more as copies"
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name, Action: action,
		EntityType: "mail_outbox", EntityID: entityID, Summary: summary, Before: before}); err != nil {
		return err
	}
	return tx.Commit()
}

// failedMailCount is "1 failed email" or "3 failed emails".
func failedMailCount(n int64) string {
	if n == 1 {
		return "1 failed email"
	}
	return strconv.FormatInt(n, 10) + " failed emails"
}

// FailedMail returns how many emails were given up on, and the newest limit
// of them with their recipients and last error. An email about a request
// reader may not see (the request half of AuditReader, CanViewRequest) is
// listed with its subject and request blanked and RequestHidden set: the
// subject names the request, its amount and payee (R5-6). A nil reader sees
// every request.
func (s *Store) FailedMail(ctx context.Context, reader *AuditReader, limit int) (int, []OutboxMail, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mail_outbox WHERE status='failed'`).Scan(&total); err != nil {
		return 0, nil, err
	}
	seen, args := `1`, []any(nil)
	if reader != nil {
		seen, args = requestSeenSQL(*reader, `mail_outbox.request_id`)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,to_list,cc_list,subject,event,request_id,attempts,last_error,failed_at,
		request_id<>0 AND NOT `+seen+`
		FROM mail_outbox WHERE status='failed' ORDER BY failed_at DESC, id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var out []OutboxMail
	for rows.Next() {
		var m OutboxMail
		var to, cc string
		if err := rows.Scan(&m.ID, &to, &cc, &m.Subject, &m.Event, &m.RequestID, &m.Attempts, &m.LastError, &m.FailedAt, &m.RequestHidden); err != nil {
			return 0, nil, err
		}
		if m.RequestHidden {
			m.Subject, m.RequestID = "", 0
		}
		m.To, m.Cc = splitAddresses(to), splitAddresses(cc)
		out = append(out, m)
	}
	return total, out, rows.Err()
}

// updateMail runs one guarded UPDATE that must change exactly one row.
func (s *Store) updateMail(ctx context.Context, query string, args ...any) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	return tx.Commit()
}

// execMail runs one statement that may change any number of rows.
func (s *Store) execMail(ctx context.Context, query string, args ...any) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return err
	}
	return tx.Commit()
}

// splitAddresses reverses the comma join EnqueueMail stores a list as.
func splitAddresses(list string) []string {
	if list == "" {
		return nil
	}
	return strings.Split(list, ",")
}
