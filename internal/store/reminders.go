// reminders.go finds requests that need a reminder, records that one was sent,
// and reads the reminder thresholds. The scheduler that sends them lives in
// internal/notify.

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// collectRequests drains a requestSelect result set and closes it.
func collectRequests(rows *sql.Rows) ([]Request, error) {
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Reminder thresholds are admin-set (Configuration, Reminders and ageing) and
// the current time is passed in, so the scheduler is deterministic under test.
//
// A "day" is an elapsed 24-hour period, not a calendar day:
//   - the app has no timezone setting, and a UTC midnight boundary would fall
//     at 05:30 for users in India;
//   - "repeat every 1 day" would otherwise re-send at every midnight, even for
//     a reminder sent at 23:55;
//   - comparing stored timestamps against the passed-in time keeps the queries
//     simple and testable.

// ReminderThresholds is how long to wait before the first reminder, how often to
// repeat it, and how long a reservation may sit before it is stale. Every value
// is a count of elapsed 24-hour days — see the note above.
type ReminderThresholds struct {
	PendingAfterDays int
	RepeatEveryDays  int
	StaleAfterDays   int
}

const (
	defaultPendingAfterDays = 3
	defaultRepeatEveryDays  = 1
	defaultStaleAfterDays   = 1
)

// withDefaults replaces any value that is not positive with its default.
func (t ReminderThresholds) withDefaults() ReminderThresholds {
	if t.PendingAfterDays <= 0 {
		t.PendingAfterDays = defaultPendingAfterDays
	}
	if t.RepeatEveryDays <= 0 {
		t.RepeatEveryDays = defaultRepeatEveryDays
	}
	if t.StaleAfterDays <= 0 {
		t.StaleAfterDays = defaultStaleAfterDays
	}
	return t
}

// StaleBefore is the moment at or before which a reservation is stale at now.
// It is the one stale rule (JOB-06): the Accounts queue's counts and banner,
// the Resume link, the assignee picker and the stale-reservation reminder all
// follow it.
func (t ReminderThresholds) StaleBefore(now time.Time) time.Time {
	return now.UTC().AddDate(0, 0, -t.withDefaults().StaleAfterDays)
}

// ReservationStale reports whether a reservation made at at is stale at now.
func (t ReminderThresholds) ReservationStale(at *time.Time, now time.Time) bool {
	return at != nil && !at.After(t.StaleBefore(now))
}

// reminderRepeatSlack lets a pass that starts a little before the repeat mark
// send the repeat (JOB-09). The stamp is the previous pass's start, and the
// hourly ticker may wake a hair early, so without it "repeat every 1 day"
// would often wait for the next tick, 25 hours, and drift an hour later each
// time. It must stay well under the hourly tick, or one wait could send twice.
const reminderRepeatSlack = 5 * time.Minute

// ReminderThresholds reads the three admin-set keys, falling back to the
// defaults when a key is unset, blank or not a positive integer. Garbage must
// never silently disable reminders — a zero wait would remind on every tick and
// a negative one would never remind at all.
func (s *Store) ReminderThresholds(ctx context.Context) (ReminderThresholds, error) {
	all, err := s.AppSettings(ctx)
	if err != nil {
		return ReminderThresholds{}, err
	}
	read := func(key string, fallback int) int {
		n, err := strconv.Atoi(all[key])
		if err != nil || n <= 0 {
			return fallback
		}
		return n
	}
	return ReminderThresholds{
		PendingAfterDays: read("reminder_pending_days", defaultPendingAfterDays),
		RepeatEveryDays:  read("reminder_repeat_days", defaultRepeatEveryDays),
		StaleAfterDays:   read("reminder_stale_days", defaultStaleAfterDays),
	}, nil
}

// ReminderKind names one of the four reminders the reminder job sends.
type ReminderKind int

const (
	ReminderPending ReminderKind = iota
	ReminderAccountsReview
	ReminderStaleReservation
	ReminderApprovalToRecord
)

// reminderDue returns the condition (over payment_requests r) that makes a
// request due for kind at now, its arguments, and the order the list uses.
// The due list and ClaimReminder share it, so a request is claimed only while
// it is still due.
//
// Each wait starts from the later of the moment its phase began and
// reminder_wait_from, which an edit, a reassignment or a send-back stamps so
// the person now holding the request gets the full first wait (JOB-01). The
// repeat cadence allows reminderRepeatSlack (JOB-09).
//
// Pending (ReminderPending): pending requests that have waited longer than
// the threshold and have not been reminded within the repeat cadence. A
// pending request on hold is excluded: it is waiting on the requester by
// design, and nagging the approver about it is noise.
//
// Approval to record (ReminderApprovalToRecord): a request paid on a verbal
// approval the approver has not yet recorded (CR-01), whatever its status,
// with its own wording (JOB-07); it may be complete, so "pending" would be
// wrong. Its wait runs from when Accounts took it to pay, which is the
// stand-in approval's approved_at. processing_at would not do: an installment
// sends the request back to 'approved' and clears it. A stamp from before
// that stand-in approval, left by a pending-approval reminder, does not count
// against its cadence.
// A hold does not silence this one (JOB-04): the hold pauses the payment, but
// the approver must still record the approval Accounts already paid on.
// An unpaid reservation is left out: it is the holder's to chase, and
// RequestsStaleProcessing does that; reminding the approver too would stamp
// reminder_last_sent and starve the holder's reminder.
//
// Accounts review (ReminderAccountsReview): requests waiting in Accounts
// review (ruling R1-1) on the pending-approval schedule: first once
// PendingAfterDays have passed since the approval put them there
// (approved_at), then every RepeatEveryDays. A stamp from before that
// approval does not count. A request on hold is paused like a pending one.
//
// Stale reservation (ReminderStaleReservation): requests reserved by an
// accountant that have sat in processing past the threshold (StaleBefore)
// with no settlement recorded. A stamp from before the reservation, left by
// an earlier phase's reminder, does not count. A reservation on hold is
// paused like a pending request (R5-5): it cannot be paid until the hold is
// lifted, so "still reserved and unpaid" would be noise.
func reminderDue(kind ReminderKind, now time.Time, th ReminderThresholds) (where string, args []any, order string) {
	th = th.withDefaults()
	firstDue := now.UTC().AddDate(0, 0, -th.PendingAfterDays)
	repeatDue := now.UTC().AddDate(0, 0, -th.RepeatEveryDays).Add(reminderRepeatSlack)
	switch kind {
	case ReminderPending:
		return `r.status='pending' AND COALESCE(r.on_hold,0)=0 AND r.submitted_at IS NOT NULL
			  AND MAX(r.submitted_at, COALESCE(r.reminder_wait_from, r.submitted_at)) <= ?
			  AND (r.reminder_last_sent IS NULL OR r.reminder_last_sent <= ?)`,
			[]any{firstDue, repeatDue}, `r.submitted_at, r.id`
	case ReminderApprovalToRecord:
		return `r.paid_on_verbal=1 AND r.approval_recorded_at IS NULL AND r.verbal_disputed_at IS NULL AND r.status<>'cancelled'
			  AND r.approved_at IS NOT NULL AND MAX(r.approved_at, COALESCE(r.reminder_wait_from, r.approved_at)) <= ?
			  AND (r.reminder_last_sent IS NULL OR r.reminder_last_sent <= ? OR r.reminder_last_sent < r.approved_at)
			  AND NOT (r.status='processing'
			    AND NOT EXISTS(SELECT 1 FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL))`,
			[]any{firstDue, repeatDue}, `r.approved_at, r.id`
	case ReminderAccountsReview:
		return `r.status='accounts_review' AND COALESCE(r.on_hold,0)=0
		  AND r.approved_at IS NOT NULL AND r.approved_at <= ?
		  AND (r.reminder_last_sent IS NULL OR r.reminder_last_sent <= ? OR r.reminder_last_sent < r.approved_at)`,
			[]any{firstDue, repeatDue}, `r.approved_at, r.id`
	default: // ReminderStaleReservation
		return `r.status='processing' AND COALESCE(r.on_hold,0)=0 AND r.processing_at IS NOT NULL AND r.processing_at <= ?
		  AND (r.reminder_last_sent IS NULL OR r.reminder_last_sent <= ? OR r.reminder_last_sent < r.processing_at)
		  AND NOT EXISTS(SELECT 1 FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL)`,
			[]any{th.StaleBefore(now), repeatDue}, `r.processing_at, r.id`
	}
}

// restartReminderSQL restarts the reminder wait from now (JOB-01): the next
// reminder comes only after the full first wait, as the screens promise.
// Every write that edits a request or hands it to a new approver sets it.
const restartReminderSQL = `reminder_last_sent=NULL, reminder_wait_from=CURRENT_TIMESTAMP, `

// RemindersDue returns the requests due for kind at now.
func (s *Store) RemindersDue(ctx context.Context, kind ReminderKind, now time.Time, th ReminderThresholds) ([]Request, error) {
	where, args, order := reminderDue(kind, now, th)
	rows, err := s.db.QueryContext(ctx, requestSelect+` WHERE `+where+` ORDER BY `+order, args...)
	if err != nil {
		return nil, err
	}
	return collectRequests(rows)
}

// The Requests*Reminder wrappers below are used only by tests; the
// reminder job calls RemindersDue with a ReminderKind.

// RequestsPendingReminder returns the requests due a pending-approval
// reminder; see reminderDue.
func (s *Store) RequestsPendingReminder(ctx context.Context, now time.Time, th ReminderThresholds) ([]Request, error) {
	return s.RemindersDue(ctx, ReminderPending, now, th)
}

// RequestsApprovalToRecordReminder returns the requests due a reminder to
// record a verbal approval; see reminderDue.
func (s *Store) RequestsApprovalToRecordReminder(ctx context.Context, now time.Time, th ReminderThresholds) ([]Request, error) {
	return s.RemindersDue(ctx, ReminderApprovalToRecord, now, th)
}

// RequestsAccountsReviewReminder returns the requests due an Accounts-review
// reminder; see reminderDue.
func (s *Store) RequestsAccountsReviewReminder(ctx context.Context, now time.Time, th ReminderThresholds) ([]Request, error) {
	return s.RemindersDue(ctx, ReminderAccountsReview, now, th)
}

// RequestsStaleProcessing returns the reservations due a stale-reservation
// reminder; see reminderDue.
func (s *Store) RequestsStaleProcessing(ctx context.Context, now time.Time, th ReminderThresholds) ([]Request, error) {
	return s.RemindersDue(ctx, ReminderStaleReservation, now, th)
}

// ClaimReminder stamps reminder_last_sent with now, but only while the
// request is still due for kind (ruling R2-23). It reports whether this
// caller won the claim and, if so, the stamp it replaced (nil for none), read
// in the same transaction so ReleaseReminder can put exactly that back. The
// reminder job claims a request before notifying anyone, so two server
// processes on one database, or a request that stopped being due after the
// list was read, never produce a second reminder.
func (s *Store) ClaimReminder(ctx context.Context, kind ReminderKind, requestID int64, now time.Time, th ReminderThresholds) (claimed bool, prev *time.Time, err error) {
	where, args, _ := reminderDue(kind, now, th)
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return false, nil, err
	}
	defer tx.Rollback()
	var old sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT r.reminder_last_sent FROM payment_requests r WHERE r.id=? AND `+where,
		append([]any{requestID}, args...)...).Scan(&old)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil, nil // reminded already, or no longer due
	} else if err != nil {
		return false, nil, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests AS r SET reminder_last_sent=? WHERE r.id=? AND `+where,
		append([]any{now.UTC(), requestID}, args...)...)
	if err != nil {
		return false, nil, classify(err)
	}
	if err := affectedOne(res); err != nil {
		return false, nil, err
	}
	if err := tx.Commit(); err != nil {
		return false, nil, err
	}
	if old.Valid {
		prev = &old.Time
	}
	return true, prev, nil
}

// ReleaseReminder undoes a claim made at claimedAt when nothing was
// delivered, putting back prev, the stamp ClaimReminder returned, so the next
// pass tries again. A request whose stamp has changed since the claim is left
// alone.
func (s *Store) ReleaseReminder(ctx context.Context, requestID int64, prev *time.Time, claimedAt time.Time) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET reminder_last_sent=? WHERE id=? AND reminder_last_sent=?`,
		prev, requestID, claimedAt.UTC()); err != nil {
		return classify(err)
	}
	return tx.Commit()
}

// ReminderAudit describes a reminder for the request's audit trail, which
// the request screen shows as "Who has been told". Label names which reminder
// it was; Recipients are the people it was actually delivered to, as reported
// by the sender. Emailed says the rule's email went out (to whatever
// addresses it resolved). The reminder job writes a reminder that reached
// someone in-app as not emailed, and sets the flag with MarkRemindersEmailed
// once the pass's mail is queued (R5-5). No recipients and no email means
// nobody could receive it (ruling R1-3).
type ReminderAudit struct {
	Label      string
	Recipients []string
	Emailed    bool
}

// reminderActor is the actor_name on a reminder's audit row. actor_id stays NULL
// because no person did this — the scheduler did — and the trail renders the
// name in front of the verb, so it may not be blank.
const reminderActor = "DOSA"

// MarkReminderSent records that a reminder fell due. The timestamp stops the
// next tick repeating it inside the repeat window (the reminder job has
// already set it with ClaimReminder, so here it is rewritten unchanged); the
// audit row records who
// was told ("remind"), or, when nobody could be, that it was not delivered
// ("remind_undelivered") rather than claiming it was sent.
//
// Both writes are one transaction, and a request that is not there is refused
// rather than silently audited: an audit row asserting a reminder for a row that
// does not exist is worse than no row.
func (s *Store) MarkReminderSent(ctx context.Context, requestID int64, now time.Time, rec ReminderAudit) error {
	_, err := s.MarkReminderSentRow(ctx, requestID, now, rec)
	return err
}

// MarkReminderSentRow is MarkReminderSent, returning the id of the audit row
// it wrote, for MarkRemindersEmailed.
func (s *Store) MarkReminderSentRow(ctx context.Context, requestID int64, now time.Time, rec ReminderAudit) (auditID int64, err error) {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET reminder_last_sent=? WHERE id=?`, now.UTC(), requestID)
	if err != nil {
		return 0, classify(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, err
	} else if n == 0 {
		return 0, ErrNotFound
	}
	label := strings.TrimSpace(rec.Label)
	if label == "" {
		label = "Reminder"
	}
	action, summary := "remind", label+" sent to "+strings.Join(rec.Recipients, ", ")
	switch {
	case len(rec.Recipients) == 0 && rec.Emailed:
		// Someone was emailed (the rule's own addresses, management), but no
		// active user may see it in-app: say so, not that nobody got it.
		summary = label + reminderEmailedOnlySummary
	case len(rec.Recipients) == 0:
		action, summary = "remind_undelivered", label+" not delivered: nobody active may receive it"
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorName: reminderActor,
		Action: action, EntityType: "payment_request", EntityID: &requestID,
		Summary: summary,
		After:   map[string]any{"reminder": label, "recipients": rec.Recipients, "emailed": rec.Emailed, "sent_at": now.UTC()}}); err != nil {
		return 0, err
	}
	// The audit row was the last insert on this transaction's connection.
	if err := tx.QueryRowContext(ctx, `SELECT last_insert_rowid()`).Scan(&auditID); err != nil {
		return 0, err
	}
	return auditID, tx.Commit()
}

// reminderEmailedOnlySummary ends the history summary of a reminder that was
// emailed but reached nobody in-app, after its label.
const reminderEmailedOnlySummary = " not delivered in-app: no active user may see the request; emailed to the rule's addresses"

// MarkRemindersEmailed records, on the reminder audit rows auditIDs (written
// by MarkReminderSentRow as not emailed), that their email has now been
// queued (R5-5). A row that reached nobody in-app ("remind_undelivered")
// becomes the emailed-only reminder MarkReminderSent would have written. One
// guarded UPDATE: only reminder rows still recorded as not emailed change, and
// any other count refuses the whole change (ErrRequestRaced), so a flag is
// never set on a row it was not meant for.
func (s *Store) MarkRemindersEmailed(ctx context.Context, auditIDs []int64) error {
	if len(auditIDs) == 0 {
		return nil
	}
	ids, err := json.Marshal(auditIDs)
	if err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE audit_log SET after_json=json_set(after_json,'$.emailed',json('true')),
		  summary=CASE WHEN action='remind_undelivered' THEN json_extract(after_json,'$.reminder') || ? ELSE summary END,
		  action='remind'
		WHERE id IN (SELECT value FROM json_each(?)) AND action IN ('remind','remind_undelivered') AND entity_type='payment_request'
		  AND json_extract(after_json,'$.emailed')=0`, reminderEmailedOnlySummary, string(ids))
	if err != nil {
		return classify(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != int64(len(auditIDs)) {
		return fmt.Errorf("%w: %d of %d reminder history rows could be marked emailed", ErrRequestRaced, n, len(auditIDs))
	}
	return tx.Commit()
}

// ResetReminder clears the timer so the wait starts again. Only tests call it:
// the request writes that hand a request to a new person restart the wait
// themselves (restartReminderSQL), inside their own transaction.
func (s *Store) ResetReminder(ctx context.Context, requestID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE payment_requests SET reminder_last_sent=NULL WHERE id=?`, requestID)
	return classify(err)
}

// MailEventReminderDigest is the outbox event of a reminder digest: one email
// listing several reminders to one address (R4-6). Retry all re-queues at
// most one failed digest per address.
const MailEventReminderDigest = "reminder_digest"
