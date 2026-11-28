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
func (s *Store) MarkMailSent(ctx context.Context, m OutboxMail, now time.Time) error {
	return s.updateMail(ctx, `UPDATE mail_outbox SET status='sent', sent_at=?, last_error='', claim_token=''
		WHERE id=? AND status='sending' AND claim_token=?`, now.UTC(), m.ID, m.ClaimToken)
}

// MarkMailAttemptFailed counts one failed send of the claimed email m at now.
// The email is queued again for next, or, when giveUp is set, left as failed
// for good. reason is the mailer's short error, kept for the operator.
func (s *Store) MarkMailAttemptFailed(ctx context.Context, m OutboxMail, now, next time.Time, giveUp bool, reason string) error {
	if giveUp {
		return s.updateMail(ctx, `UPDATE mail_outbox SET attempts=attempts+1, status='failed', failed_at=?, last_error=?, claim_token=''
			WHERE id=? AND status='sending' AND claim_token=?`, now.UTC(), reason, m.ID, m.ClaimToken)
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
	return s.execMail(ctx, `UPDATE mail_outbox SET status='queued', claim_token='' WHERE status='sending' AND claimed_at < ?`, now.Add(-MailClaimTimeout).UTC())
}

// PruneMail deletes sent emails older than 30 days and failed ones older than
// 180 days, so the outbox does not grow for ever.
func (s *Store) PruneMail(ctx context.Context, now time.Time) error {
	return s.execMail(ctx, `DELETE FROM mail_outbox WHERE (status='sent' AND sent_at < ?) OR (status='failed' AND failed_at < ?)`,
		now.Add(-sentMailRetention).UTC(), now.Add(-failedMailRetention).UTC())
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
