// separation.go keeps the people who handled a request's money away from
// deciding it afterwards (ruling R4-1), the other half of R3-5: whoever raised
// or approved a request may not pay it, and whoever paid it may not then be
// its approver, accept its shortfall, close its balance or record its
// approval.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// The refusals of a person who handled a request's money deciding it.
var (
	ErrReassignToPayer  = fmt.Errorf("%w: that person recorded, reserved or checked a payment on this request, so they cannot be its approver. Choose someone else", ErrValidation)
	ErrDecideOwnPayment = fmt.Errorf("%w: you recorded, reserved or checked a payment on this request, so someone else must make this decision", ErrValidation)
)

// The refusals of the person who raised or approved a request keeping its
// Accounts controls (ruling R5-1): a hold asks them a question, so lifting it
// is someone else's, and choosing who pays it would undo R3-5.
var (
	ErrHoldOwn     = fmt.Errorf("%w: you raised or approved this request, so someone else in Accounts must put it on hold or lift its hold. Answer the question in a comment or a document", ErrForbidden)
	ErrReassignOwn = fmt.Errorf("%w: you raised or approved this request, so someone else must choose who pays it", ErrForbidden)
	ErrReleaseOwn  = fmt.Errorf("%w: you raised or approved this request, so someone else must release its reservation", ErrForbidden)
	// ErrSendBackHeldOwn: a send-back would clear the hold they may not lift.
	// A validation error, so the review page redraws with the comment kept.
	ErrSendBackHeldOwn = fmt.Errorf("%w: this request is on hold and you raised or approved it, so an Accounts colleague must lift the hold before it can be sent back", ErrValidation)
)

// paymentHandlersQ is everyone who handled r's money: who recorded any of its
// payments (voided ones too), who holds its reservation, and who checked its
// verbal pay-out.
func paymentHandlersQ(ctx context.Context, q querier, r Request) (map[int64]bool, error) {
	out := map[int64]bool{}
	for _, id := range []*int64{r.ProcessingBy, r.VerbalCheckedBy} {
		if id != nil {
			out[*id] = true
		}
	}
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT entered_by FROM payments WHERE request_id=?`, r.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// PaymentHandlers is paymentHandlersQ on the store: the people the approval
// reassignment picker leaves out, and who are not offered a decision on r
// (MayCloseBalance).
func (s *Store) PaymentHandlers(ctx context.Context, r Request) (map[int64]bool, error) {
	return paymentHandlersQ(ctx, s.db, r)
}

// refuseDecideOwnPaymentTx refuses, with ErrDecideOwnPayment, a decision on
// request r by uid when uid handled its money (paymentHandlersQ, ruling
// R5-1): accepting a shortfall, closing the balance, recording a verbal
// approval or accepting a cancellation.
func refuseDecideOwnPaymentTx(ctx context.Context, q querier, r Request, uid int64) error {
	handlers, err := paymentHandlersQ(ctx, q, r)
	if err != nil {
		return err
	}
	if handlers[uid] {
		return ErrDecideOwnPayment
	}
	return nil
}

// writtenOffBySQL is writtenOffByQ's query, read through one request's
// history rows (idx_audit_entity_id_created).
const writtenOffBySQL = `SELECT COALESCE(actor_name,''),action FROM audit_log
	WHERE entity_type='payment_request' AND entity_id=? AND action IN ('accept_partial','close_balance')
	ORDER BY created_at DESC, id DESC LIMIT 1`

// writtenOffByQ names who wrote off request id's balance, from its latest
// accept_partial or close_balance history row, or "" when there is none
// (ruling R5-1: screens name who decided, not the current approver).
// It also says how ("accept_partial" or "close_balance"), so a screen can
// tell an accepted shortfall from a closed balance.
func writtenOffByQ(ctx context.Context, q rowQuerier, id int64) (name, how string, err error) {
	err = q.QueryRowContext(ctx, writtenOffBySQL, id).Scan(&name, &how)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return name, how, err
}

// ErrPayAfterReversing refuses the person who reversed a payment on a request
// taking, being given or recording its payment again: reversing and paying
// again alone would let one person change a payment's amount, date and
// destination (ruling R4-1). They may reverse; someone else pays again, as
// the payer may not reverse their own payment.
var ErrPayAfterReversing = fmt.Errorf("%w: you reversed a payment on this request, so someone else must pay it again", ErrForbidden)

// reversedOnRequestQ reports whether uid reversed a payment on request id.
func reversedOnRequestQ(ctx context.Context, q rowQuerier, id, uid int64) (bool, error) {
	var yes bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payments WHERE request_id=? AND voided_by=?)`, id, uid).Scan(&yes)
	return yes, err
}

// refuseReverserPayQ is ErrPayAfterReversing when uid reversed a payment on
// request id, else nil.
func refuseReverserPayQ(ctx context.Context, q rowQuerier, id, uid int64) error {
	if reversed, err := reversedOnRequestQ(ctx, q, id, uid); err != nil {
		return err
	} else if reversed {
		return ErrPayAfterReversing
	}
	return nil
}

// ReversedOnRequest is reversedOnRequestQ on the store: the request page
// hides "Record payment" from whoever reversed one of its payments.
func (s *Store) ReversedOnRequest(ctx context.Context, id, uid int64) (bool, error) {
	return reversedOnRequestQ(ctx, s.db, id, uid)
}
