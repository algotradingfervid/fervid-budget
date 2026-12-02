package store

import (
	"context"
	"strings"
	"time"
)

// Retiring notices that no longer need their reader (a-L07, b-L07).
//
// Some notices ask their reader to do something: approve, correct, review,
// pay, decide a shortfall, lift a hold. Once the request moves on (withdrawn,
// reassigned, decided by someone else, handed to another accountant) that
// notice would still sit unread in the bell, with the old amount and payee.
// RetireNotices is the one place that stamps such a notice superseded_at; the
// centre then draws it greyed as "No longer needs you" and the unread count
// leaves it out. A retired notice is never brought back: the newer notice
// about the request is the live one.

// actionNotice is one kind of actionable notice: the events that ask for the
// action, and the SQL condition, over the request r and the notice row
// notifications, under which the action still applies to that reader.
type actionNotice struct {
	events []string
	live   string
}

// approvalAskEvents ask the reader, as the request's approver, to decide it.
var approvalAskEvents = []string{"request_submitted", "request_edited", "request_reraised", "approval_reassigned", "reminder_pending"}

// pendingAskEvents are approvalAskEvents but approval_reassigned, which may
// also hand over a verbal approval still to record (decision 3).
var pendingAskEvents = []string{"request_submitted", "request_edited", "request_reraised", "reminder_pending"}

// readerCan is true while the notice's reader can act on a step (the one
// can-act test, store/stranded_requests.go): active, with the grant or scope
// for it. A reader who lost it, or was deactivated, is no longer asked.
func readerCan(step string) string {
	return `EXISTS(SELECT 1 FROM users u WHERE u.id=notifications.user_id AND ` + step + `)`
}

// readerIsRequester is true for the requester's own copy of a notice whose
// other copies ask for an action: for them it reports what happened, so it
// is never retired here.
const readerIsRequester = `(notifications.user_id=r.requester_id AND notifications.user_id<>r.manager_id)`

// actionNotices is the whole rule. A notice whose event is listed here is
// live while its condition holds and retired once it does not; every other
// notice reports something that happened and is never retired here. Each
// condition includes that the reader can still act (readerCan), so a role
// change or a deactivation retires the asks it made moot once RetireNotices
// runs for that reader (RetireNoticesForUsers).
var actionNotices = []actionNotice{
	{pendingAskEvents, `r.status='pending' AND r.manager_id=notifications.user_id AND ` + readerCan(canApproveSQL)},
	{[]string{"approval_reassigned"}, `(r.status='pending' OR (` + approvalToRecordSQLFor("r") + `)) AND r.manager_id=notifications.user_id AND ` + readerCan(canApproveSQL)},
	// "Sent back from Accounts review" asks the approver to decide again
	// (br2-B03); the requester's copy is a report.
	{[]string{"request_sent_back"}, readerIsRequester + ` OR (r.status='pending' AND r.manager_id=notifications.user_id AND ` + readerCan(canApproveSQL) + `)`},
	{[]string{"request_returned"}, `r.status='returned' AND r.requester_id=notifications.user_id AND ` + readerCan(canCorrectSQL)},
	{[]string{"accounts_review_needed", "accounts_review_balance", "reminder_accounts_review"}, `r.status='accounts_review' AND ` + readerCan(canReviewSQL)},
	{[]string{"request_assigned"}, `r.status='processing' AND r.processing_by=notifications.user_id AND ` + readerCan(canPaySQL)},
	// The stale reminder also goes to Accounts Managers, who are not the
	// holder, so it is tied to the reservation rather than the reader: a
	// reassignment restarts processing_at, which ends every earlier reminder.
	{[]string{"reminder_stale_reservation"}, `r.status='processing' AND r.processing_at IS NOT NULL AND notifications.created_at > r.processing_at
		AND EXISTS(SELECT 1 FROM users u WHERE u.id=notifications.user_id AND u.active=1)`},
	{[]string{"payment_partial_review"}, `r.status='partial_review' AND r.manager_id=notifications.user_id AND ` + readerCan(canApproveSQL)},
	// "Concern raised" asks Accounts to answer it: live while it is open
	// (br2-U1).
	{[]string{"payment_partial_concern"}, `r.status='partial_review' AND COALESCE(r.concern_open,0)=1 AND ` + readerCan(canPaySQL)},
	{[]string{"request_hold_answered"}, `COALESCE(r.on_hold,0)=1 AND ` + readerCan(canUnholdSQL)},
	// "Put on hold" asks the requester to answer: live until they have, or
	// the hold is lifted (r2a-L10a).
	{[]string{"request_on_hold"}, `COALESCE(r.on_hold,0)=1 AND NOT ` + holdAnsweredSQL + ` AND r.requester_id=notifications.user_id AND ` + readerCan(canAnswerSQL)},
	// "Approved" asks Accounts to pay (br3-U): live while it waits for
	// payment, for a reader who can still pay or review it; the requester's
	// copy is a report (r2a-L10b).
	{[]string{"request_approved"}, readerIsRequester + ` OR (r.status IN ('approved','accounts_review') AND (` + readerCan(canPaySQL) + ` OR ` + readerCan(canReviewSQL) + `))`},
	// "Accounts may pay it now" (r2a-L10c): live while the request may be
	// paid on its verbal approval (verbalPayableSQL, so nobody has taken it
	// yet). Retiring it here leaves resolved_at alone, so the lapse
	// follow-up (app verbalLapse, ResolveVerbalNotices) still goes out.
	{[]string{"request_verbal_approval"}, verbalPayableSQL + ` AND (r.manager_id=notifications.user_id OR ` + readerCan(canPayVerbalSQL) + `)`},
	// "Record your approval" (F8): live while a verbal approval Accounts paid
	// or took the request on still waits for its approver to record it
	// (ApprovalToRecord); recorded, disputed, reversed back to awaiting
	// approval, withdrawn, rejected, cancelled or moved to another approver
	// ends it. The reminder also reaches stand-ins, who are not the approver,
	// so it is tied to the state only.
	{[]string{"approval_to_record"}, approvalToRecordSQLFor("r") + ` AND r.manager_id=notifications.user_id AND ` + readerCan(canApproveSQL)},
	{[]string{"reminder_approval_to_record"}, approvalToRecordSQLFor("r")},
	// "Asked to cancel" (F8): live until the cancellation is accepted or
	// declined, and for the approver only while they can decide it.
	{[]string{"request_cancellation_requested"}, `r.status='cancellation_requested' AND (r.manager_id<>notifications.user_id OR ` + readerCan(canApproveSQL) + `)`},
}

// retireNoticesWhere marks every live actionable notice matching head (a
// condition over notifications, with its own placeholders after the time)
// whose action no longer applies; built once from actionNotices.
func retireNoticesWhere(head string) string {
	var all []string
	var cases strings.Builder
	for _, a := range actionNotices {
		in := sqlStringList(a.events)
		all = append(all, a.events...)
		cases.WriteString(` WHEN notifications.event IN (` + in + `) THEN (` + a.live + `)`)
	}
	return `UPDATE notifications SET superseded_at=? WHERE ` + head + ` AND superseded_at IS NULL
		AND event IN (` + sqlStringList(all) + `)
		AND NOT EXISTS (SELECT 1 FROM payment_requests r WHERE r.id=notifications.request_id
			AND CASE` + cases.String() + ` ELSE 0 END)`
}

// retireNoticesSQL is retireNoticesWhere for one request's notices.
var retireNoticesSQL = retireNoticesWhere(`request_id=?`)

// retireUserNoticesSQL is retireNoticesWhere for the notices of a set of
// readers (a JSON array of user ids).
var retireUserNoticesSQL = retireNoticesWhere(`request_id IS NOT NULL AND user_id IN (SELECT value FROM json_each(?))`)

// retireApprovalAsksSQL marks every approval ask about one request, whatever
// the request's state: used when an edit changed the figures they quote.
var retireApprovalAsksSQL = `UPDATE notifications SET superseded_at=? WHERE request_id=? AND superseded_at IS NULL
	AND event IN (` + sqlStringList(approvalAskEvents) + `)`

// sqlStringList writes literal event names as a quoted SQL list. The names
// are constants from this file, never input.
func sqlStringList(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = "'" + x + "'"
	}
	return strings.Join(q, ",")
}

// RetireNotices retires request requestID's actionable notices whose action
// no longer applies to their reader (actionNotices). With quoteChanged (an
// edit changed the amount or the payee) every approval ask written so far is
// retired as well, because it quotes the old figures; call it before the
// "edited and re-sent" notice is written, which is then the live one.
func (s *Store) RetireNotices(ctx context.Context, requestID int64, quoteChanged bool, now time.Time) error {
	if requestID == 0 {
		return nil
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := noticeTime(now)
	if quoteChanged {
		if _, err := tx.ExecContext(ctx, retireApprovalAsksSQL, at, requestID); err != nil {
			return classify(err)
		}
	}
	if _, err := tx.ExecContext(ctx, retireNoticesSQL, at, requestID); err != nil {
		return classify(err)
	}
	return tx.Commit()
}

// RetireNoticesForUsers runs the same rule (actionNotices) over every live
// actionable notice held by userIDs, whatever request it is about: after a
// user save, a role save or a deactivation, which change who can still act
// without touching any request (r2d-L01).
func (s *Store) RetireNoticesForUsers(ctx context.Context, userIDs []int64, now time.Time) error {
	if len(userIDs) == 0 {
		return nil
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, retireUserNoticesSQL, noticeTime(now), idsJSONList(userIDs)); err != nil {
		return classify(err)
	}
	return tx.Commit()
}

// RoleMemberIDs lists the users who hold role id.
func (s *Store) RoleMemberIDs(ctx context.Context, id int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id FROM user_roles WHERE role_id=? ORDER BY user_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}

// noticeTime writes a retirement time in SQLite's CURRENT_TIMESTAMP format
// (UTC, "2006-01-02 15:04:05"), as every other notice time is stored
// (r2b-U1).
func noticeTime(now time.Time) string {
	return now.UTC().Format(time.DateTime)
}
