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
	// Sent emails are kept a month, failed ones six months so an admin can
	// still see what was lost; queued ones are never pruned.
	sentMailRetention   = 30 * 24 * time.Hour
	failedMailRetention = 180 * 24 * time.Hour
)

// MailEventPasswordReset is the outbox event of a password-reset email.
const MailEventPasswordReset = "password_reset"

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

// EnqueueMail queues m to be sent as soon as the worker next runs at or after
// now.
func (s *Store) EnqueueMail(ctx context.Context, m OutboxMail, now time.Time) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO mail_outbox(from_header,to_list,cc_list,subject,body,event,request_id,next_attempt_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		m.From, strings.Join(m.To, ","), strings.Join(m.Cc, ","), m.Subject, m.Body, m.Event, m.RequestID, now.UTC()); err != nil {
		return err
	}
	return tx.Commit()
}

// ClaimNextMail claims the oldest queued email due at due, marking it
// 'sending' as of claimedAt (the moment of the claim, which RequeueStaleMail
// measures from) under a fresh claim token, and returns it; ok is false when
// nothing is due. The claim is one UPDATE in a write transaction, and SQLite
// runs one writer at a time, so a row is claimed by exactly one caller however
// many race for it.
func (s *Store) ClaimNextMail(ctx context.Context, due, claimedAt time.Time) (m OutboxMail, ok bool, err error) {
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
		WHERE id=(SELECT id FROM mail_outbox WHERE status='queued' AND next_attempt_at <= ? ORDER BY next_attempt_at, id LIMIT 1)
		  AND status='queued'
		RETURNING id,from_header,to_list,cc_list,subject,body,event,request_id,attempts`, claimedAt.UTC(), m.ClaimToken, due.UTC()).
		Scan(&m.ID, &m.From, &to, &cc, &m.Subject, &m.Body, &m.Event, &m.RequestID, &m.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, nil
	}
	if err != nil {
		return m, false, err
	}
	m.To, m.Cc = splitAddresses(to), splitAddresses(cc)
	return m, true, tx.Commit()
}

// The three writes below act only on a row still held under m's claim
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
)

// PruneMail deletes sent emails older than 30 days and failed ones older than
// 180 days, so the outbox does not grow for ever.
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
	return tx.Commit()
}

// MsgResetNotRetryable refuses to retry a password-reset email.
const MsgResetNotRetryable = "A password-reset email cannot be sent again: its link has expired. Dismiss it; the person can ask for a new link."

// RetryFailedMail queues the failed email id again, due at now, with its
// attempts reset so it gets the full set of retries (R2-22). It answers
// ErrNotFound when id is not a failed email (already retried, dismissed or
// pruned), and refuses a password-reset email (Retryable).
func (s *Store) RetryFailedMail(ctx context.Context, actor User, id int64, now time.Time) error {
	return s.resolveFailedMail(ctx, actor, id, true, retryFailedMailSQL+` AND id=?`, now.UTC(), MailEventPasswordReset, id)
}

// DismissFailedMail deletes the failed email id: an admin has seen it and
// wants it off the list. It answers ErrNotFound when id is not a failed email.
func (s *Store) DismissFailedMail(ctx context.Context, actor User, id int64) error {
	return s.resolveFailedMail(ctx, actor, id, false, dismissFailedMailSQL+` AND id=?`, id)
}

// RetryAllFailedMail queues every failed email again, as RetryFailedMail does
// for one, except password-reset emails.
func (s *Store) RetryAllFailedMail(ctx context.Context, actor User, now time.Time) error {
	return s.resolveFailedMail(ctx, actor, 0, true, retryFailedMailSQL, now.UTC(), MailEventPasswordReset)
}

// DismissAllFailedMail deletes every failed email.
func (s *Store) DismissAllFailedMail(ctx context.Context, actor User) error {
	return s.resolveFailedMail(ctx, actor, 0, false, dismissFailedMailSQL)
}

const (
	retryFailedMailSQL   = `UPDATE mail_outbox SET status='queued', attempts=0, next_attempt_at=?, failed_at=NULL WHERE status='failed' AND event<>?`
	dismissFailedMailSQL = `DELETE FROM mail_outbox WHERE status='failed'`
)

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
// means every failed email, and when none changes nothing is audited.
func (s *Store) resolveFailedMail(ctx context.Context, actor User, id int64, retry bool, query string, args ...any) error {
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
	if n == 0 {
		return nil // nothing failed: nothing to record
	}
	action, verb := "mail_dismiss", "dismissed"
	if retry {
		action, verb = "mail_retry", "retried"
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name, Action: action,
		EntityType: "mail_outbox", EntityID: entityID, Summary: actor.Name + " " + verb + " " + failedMailCount(n), Before: before}); err != nil {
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
// of them with their recipients and last error.
func (s *Store) FailedMail(ctx context.Context, limit int) (int, []OutboxMail, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mail_outbox WHERE status='failed'`).Scan(&total); err != nil {
		return 0, nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,to_list,cc_list,subject,event,request_id,attempts,last_error,failed_at
		FROM mail_outbox WHERE status='failed' ORDER BY failed_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var out []OutboxMail
	for rows.Next() {
		var m OutboxMail
		var to, cc string
		if err := rows.Scan(&m.ID, &to, &cc, &m.Subject, &m.Event, &m.RequestID, &m.Attempts, &m.LastError, &m.FailedAt); err != nil {
			return 0, nil, err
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
