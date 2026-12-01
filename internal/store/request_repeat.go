package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// repeatWindow is how far back a new request is compared with the
// requester's own recent ones (V-req-07).
const repeatWindow = 10 * time.Minute

// RecentRepeatError refuses a request that repeats one the same requester
// raised a few minutes ago: same type, amount, project, head and short
// title. Pressing Back after Submit and submitting again does exactly this
// (the browser restores what was typed but the page carries a new one-time
// key), and a reimbursement or advance has no other duplicate check to catch
// it. The requester confirms a deliberate second request
// (RequestInput.RepeatConfirmed).
type RecentRepeatError struct {
	ID     int64
	Number string
}

func (e *RecentRepeatError) Error() string {
	return ErrValidation.Error() + ": you raised this same request as " + e.Number +
		" a few minutes ago, so it was not raised again. If you really need a second one, tick “This is a separate request” and submit again"
}

func (e *RecentRepeatError) Unwrap() error { return ErrValidation }

// recentRepeatSQL finds the requester's live request matching a new one,
// raised within repeatWindow. It reads through idx_requests_requester_created
// (requester_id, created_at), the index the create throttle uses.
const recentRepeatSQL = `SELECT id, number FROM payment_requests
 WHERE requester_id=? AND created_at>=? AND type=? AND amount=?
   AND project_id IS ? AND head_id IS ? AND lower(trim(short_title))=lower(?)
   AND status NOT IN ('withdrawn','rejected','cancelled')
 ORDER BY created_at DESC, id DESC LIMIT 1`

// refuseRecentRepeatTx returns a *RecentRepeatError when in repeats a live
// request actorID raised within repeatWindow, unless the requester confirmed
// it. It guards the new-request form, so it applies only to a post carrying
// the form's one-time key: Back restores the typed values but the page
// carries a fresh key, so the key check alone cannot see the repeat. A
// statutory payment has its own same-period check, so it is not compared
// here. It runs inside the create transaction, after the one-time key check,
// so a double press is still "already submitted".
func refuseRecentRepeatTx(ctx context.Context, tx *sql.Tx, actorID int64, in RequestInput) error {
	if in.SubmissionKey == "" || in.RepeatConfirmed || in.Type == "statutory" {
		return nil
	}
	since := time.Now().UTC().Add(-repeatWindow).Format(time.DateTime)
	var e RecentRepeatError
	err := tx.QueryRowContext(ctx, recentRepeatSQL, actorID, since, in.Type, in.Amount,
		nullableID(in.ProjectID), nullableID(in.HeadID), strings.TrimSpace(in.ShortTitle)).Scan(&e.ID, &e.Number)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return &e
}
