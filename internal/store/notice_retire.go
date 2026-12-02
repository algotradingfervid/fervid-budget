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

// actionNotices is the whole rule. A notice whose event is listed here is
// live while its condition holds and retired once it does not; every other
// notice reports something that happened and is never retired here. The one
// exception is request_verbal_approval ("Accounts may pay it now"): it is
// retired only by ResolveVerbalNotices, after its lapse follow-up is sent
// (app verbalLapse), so it is deliberately not listed.
var actionNotices = []actionNotice{
	{approvalAskEvents, `r.status='pending' AND r.manager_id=notifications.user_id`},
	{[]string{"request_returned"}, `r.status='returned' AND r.requester_id=notifications.user_id`},
	{[]string{"accounts_review_needed", "accounts_review_balance", "reminder_accounts_review"}, `r.status='accounts_review'`},
	{[]string{"request_assigned"}, `r.status='processing' AND r.processing_by=notifications.user_id`},
	// The stale reminder also goes to Accounts Managers, who are not the
	// holder, so it is tied to the reservation rather than the reader: a
	// reassignment restarts processing_at, which ends every earlier reminder.
	{[]string{"reminder_stale_reservation"}, `r.status='processing' AND r.processing_at IS NOT NULL AND notifications.created_at > r.processing_at`},
	{[]string{"payment_partial_review"}, `r.status='partial_review' AND r.manager_id=notifications.user_id`},
	{[]string{"request_hold_answered"}, `COALESCE(r.on_hold,0)=1`},
	// "Record your approval" (F8): live while a verbal approval Accounts paid
	// or took the request on still waits for its approver to record it
	// (ApprovalToRecord); recorded, disputed, reversed back to awaiting
	// approval, withdrawn, rejected, cancelled or moved to another approver
	// ends it. The reminder also reaches stand-ins, who are not the approver,
	// so it is tied to the state only.
	{[]string{"approval_to_record"}, approvalToRecordSQLFor("r") + ` AND r.manager_id=notifications.user_id`},
	{[]string{"reminder_approval_to_record"}, approvalToRecordSQLFor("r")},
	// "Asked to cancel" (F8): live until the cancellation is accepted or
	// declined.
	{[]string{"request_cancellation_requested"}, `r.status='cancellation_requested'`},
}

// retireNoticesSQL marks every live actionable notice about one request
// whose action no longer applies; built once from actionNotices.
var retireNoticesSQL = func() string {
	var all []string
	var cases strings.Builder
	for _, a := range actionNotices {
		in := sqlStringList(a.events)
		all = append(all, a.events...)
		cases.WriteString(` WHEN notifications.event IN (` + in + `) THEN (` + a.live + `)`)
	}
	return `UPDATE notifications SET superseded_at=? WHERE request_id=? AND superseded_at IS NULL
		AND event IN (` + sqlStringList(all) + `)
		AND NOT EXISTS (SELECT 1 FROM payment_requests r WHERE r.id=notifications.request_id
			AND CASE` + cases.String() + ` ELSE 0 END)`
}()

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
	at := now.UTC()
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
