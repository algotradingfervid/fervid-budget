// separation.go keeps the people who handled a request's money away from
// deciding it afterwards (ruling R4-1), the other half of R3-5: whoever raised
// or approved a request may not pay it, and whoever paid it may not then be
// its approver, accept its shortfall, close its balance or record its
// approval.
package store

import (
	"context"
	"fmt"
)

// The refusals of a person who handled a request's money deciding it.
var (
	ErrReassignToPayer  = fmt.Errorf("%w: that person recorded, reserved or checked a payment on this request, so they cannot be its approver. Choose someone else", ErrValidation)
	ErrDecideOwnPayment = fmt.Errorf("%w: you recorded a payment on this request, so someone else must make this decision", ErrValidation)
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
// reassignment picker leaves out.
func (s *Store) PaymentHandlers(ctx context.Context, r Request) (map[int64]bool, error) {
	return paymentHandlersQ(ctx, s.db, r)
}

// recordedPaymentQ reports whether uid recorded any payment on request id,
// voided ones too.
func recordedPaymentQ(ctx context.Context, q rowQuerier, id, uid int64) (bool, error) {
	var paid bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payments WHERE request_id=? AND entered_by=?)`, id, uid).Scan(&paid)
	return paid, err
}

// RecordedPayment is recordedPaymentQ on the store, for screens deciding
// whether to offer uid a decision on request id (MayCloseBalance).
func (s *Store) RecordedPayment(ctx context.Context, id, uid int64) (bool, error) {
	return recordedPaymentQ(ctx, s.db, id, uid)
}

// refuseDecideOwnPaymentTx refuses, with ErrDecideOwnPayment, a decision on
// request id by uid when uid recorded a payment on it: accepting a
// shortfall, closing the balance, recording a verbal approval or accepting a
// cancellation.
func refuseDecideOwnPaymentTx(ctx context.Context, q rowQuerier, id, uid int64) error {
	paid, err := recordedPaymentQ(ctx, q, id, uid)
	if err != nil {
		return err
	}
	if paid {
		return ErrDecideOwnPayment
	}
	return nil
}
