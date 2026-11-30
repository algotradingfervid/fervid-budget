// verbal_record.go is the approver's side of a payment made on their verbal
// approval (CR-01, rule B5): recording the approval in the app once they are
// back.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"fervidbudget/internal/money"
)

// MsgRecordChanged refuses a recording whose sheet showed an older version of
// the request.
const MsgRecordChanged = "This request changed after you opened it. Your approval was not recorded. Look at it again before recording it."

// RecordApproval records the approver's own approval of a request Accounts paid
// on their verbal approval. Only the request's current approver may do it,
// never its requester nor anyone who recorded a payment on it (ruling R4-1),
// and only while the approval is still to be recorded on a
// request that is not cancelled. It stamps approval_recorded_at and makes the
// approver the one who approved (Accounts' stand-in named them already, but a
// reassignment may have changed who that is). The audit row says how many local
// days after the first payment it was recorded.
//
// authorized is the handler-resolved approval:approve grant; the store fails
// closed without it. revision is the request's revision as the approver's
// sheet showed it; a blank or out-of-date one is refused. The note is held to
// MaxReasonRunes.
func (s *Store) RecordApproval(ctx context.Context, actor User, id int64, note, revision string, authorized bool) error {
	if !authorized {
		return fmt.Errorf("%w: recording an approval needs the approve permission", ErrForbidden)
	}
	note = strings.TrimSpace(note)
	if err := checkLength("note", note, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.ManagerID != actor.ID || before.RequesterID == actor.ID {
		return ErrForbidden
	}
	// Whoever paid on the verbal approval never records it (ruling R4-1).
	if err := refuseDecideOwnPaymentTx(ctx, tx, before, actor.ID); err != nil {
		return err
	}
	if before.PaidOnVerbal && before.ApprovalRecordedAt != nil {
		return fmt.Errorf("%w: your approval of this request is already recorded", ErrValidation)
	}
	if before.Status == "cancelled" {
		return fmt.Errorf("%w: %s cannot have an approval recorded", ErrValidation, statusPhrase(before.Status))
	}
	if !before.ApprovalToRecord() {
		return fmt.Errorf("%w: there is no verbal approval waiting to be recorded on this request", ErrValidation)
	}
	// The approver records what their sheet showed (ruling R2-5).
	if err := requireRevision(ctx, tx, before, revision, MsgRecordChanged); err != nil {
		return err
	}
	var firstPaidOn sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT MIN(paid_on) FROM payments WHERE request_id=? AND voided_at IS NULL`, id).Scan(&firstPaidOn); err != nil {
		return err
	}
	gap := "Recorded before payment"
	if firstPaidOn.Valid {
		days, err := approvalGapDays(time.Now(), time.Local, firstPaidOn.String)
		if err != nil {
			return err
		}
		gap = "Recorded " + gapDaysText(days)
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET approval_recorded_at=CURRENT_TIMESTAMP, approved_by=?, updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND paid_on_verbal=1 AND approval_recorded_at IS NULL AND manager_id=?`, actor.ID, id, actor.ID)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	amount := before.Amount
	if before.ApprovedAmount != nil {
		amount = *before.ApprovedAmount
	}
	summary := actor.Name + " recorded their approval for " + money.FormatPaise(amount) + ". " + gap
	if before.VerbalOn != "" {
		summary += "; verbal approval given " + longDay(before.VerbalOn)
	}
	summary += "."
	if note != "" {
		summary += " Note: “" + note + "”"
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "record_approval", EntityType: "payment_request", EntityID: &id,
		Summary: summary, Before: before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// approvalGapDays is the number of calendar days from firstPaidOn (a
// YYYY-MM-DD day) to the day now falls on in loc. A payment dated after that
// day counts as 0.
func approvalGapDays(now time.Time, loc *time.Location, firstPaidOn string) (int, error) {
	paid, err := time.Parse(time.DateOnly, firstPaidOn)
	if err != nil {
		return 0, fmt.Errorf("payment day %q: %w", firstPaidOn, err)
	}
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	// Both are UTC midnights, so the difference is a whole number of days.
	days := int(today.Sub(paid).Hours() / 24)
	return max(days, 0), nil
}

// ApprovalGapDays is approvalGapDays on the server's local clock: the local
// calendar days from firstPaidOn to the day recorded falls on, 0 when the
// payment is dated later. Screens and the export use it for the gap.
func ApprovalGapDays(recorded time.Time, firstPaidOn string) (int, error) {
	return approvalGapDays(recorded, time.Local, firstPaidOn)
}

// gapDaysText is the tail of "Recorded … after payment".
func gapDaysText(days int) string {
	switch days {
	case 0:
		return "on the day of payment"
	case 1:
		return "1 day after payment"
	}
	return strconv.Itoa(days) + " days after payment"
}

// longDay writes a YYYY-MM-DD day as "18 Nov 2026"; anything else is returned
// as it is. It is the one day format of the verbal-approval audit summaries.
func longDay(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.Format("2 Jan 2006")
}

// FirstPaidOn maps each of ids to the earliest day it was paid, counting only
// payments that are not voided. Requests with no payment are absent.
func (s *Store) FirstPaidOn(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT request_id, MIN(paid_on) FROM payments
 WHERE voided_at IS NULL AND request_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)
 GROUP BY request_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var day string
		if err := rows.Scan(&id, &day); err != nil {
			return nil, err
		}
		out[id] = day
	}
	return out, rows.Err()
}

// ReassignableRequest reports whether ReassignRequest would move r: a status
// waiting on its approver, or a verbal approval still to be recorded whatever
// the status. Screens use it to withhold the control where the POST would
// refuse.
func ReassignableRequest(r Request) bool {
	return reassignableStatuses[r.Status] || r.ApprovalToRecord()
}
