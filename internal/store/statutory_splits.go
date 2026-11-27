// statutory_splits.go charges a split statutory payment (EPF, ESI,
// professional tax) to each project head on the request's split lines, and
// lets a statutory payment outside the budget (TDS, TCS, GST, income tax) be
// recorded with no head (CR-03/05, D6, D7, C12, C16).

package store

import (
	"context"
	"database/sql"
	"math/bits"
)

// validateRequestPaymentTx validates a payment against a request inside the
// request's transaction. A recoverable request, or a statutory request whose
// category sits outside the budget, is paid with no head; every other request
// needs its active head.
func validateRequestPaymentTx(ctx context.Context, tx *sql.Tx, in PaymentInput, requestID int64, treatment string) error {
	headOptional := treatment == "recoverable"
	if !headOptional {
		var outside bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payment_requests r
			JOIN statutory_categories c ON c.code=r.statutory_category
			WHERE r.id=? AND r.type='statutory' AND c.budget_scope='outside')`, requestID).Scan(&outside)
		if err != nil {
			return err
		}
		headOptional = outside
	}
	return validatePaymentTx(ctx, tx, in, headOptional)
}

// writePaymentSplitsTx writes payment_splits for a payment against a request
// with split lines, and does nothing for a request without them. The payment
// is allocated across the lines in proportion to their amounts. Allocation is
// cumulative over the request's live payments, and the last line takes the
// rounding remainder, so each payment's lines sum exactly to the payment and
// a request paid in full charges each head exactly its line. A line on a
// retired head or project is refused, as a payment to one would be.
func writePaymentSplitsTx(ctx context.Context, tx *sql.Tx, requestID, paymentID, paymentAmount int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT rs.head_id,rs.amount,COALESCE(h.active=1 AND p.active=1,0)
		FROM request_splits rs LEFT JOIN heads h ON h.id=rs.head_id LEFT JOIN projects p ON p.id=h.project_id
		WHERE rs.request_id=? ORDER BY rs.sort_order,rs.id`, requestID)
	if err != nil {
		return err
	}
	type line struct{ head, amount int64 }
	var lines []line
	var total int64
	for rows.Next() {
		var l line
		var active bool
		if err := rows.Scan(&l.head, &l.amount, &active); err != nil {
			rows.Close()
			return err
		}
		if !active {
			rows.Close()
			return ErrInactiveHead
		}
		lines = append(lines, l)
		total += l.amount
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(lines) == 0 || total <= 0 {
		return nil
	}
	var before int64 // paid on this request before this payment
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM payments WHERE request_id=? AND id<>? AND voided_at IS NULL`,
		requestID, paymentID).Scan(&before); err != nil {
		return err
	}
	after := before + paymentAmount
	var allocated int64
	for i, l := range lines {
		share := paymentAmount - allocated
		if i < len(lines)-1 {
			share = proRata(l.amount, after, total) - proRata(l.amount, before, total)
		}
		allocated += share
		if _, err := tx.ExecContext(ctx, `INSERT INTO payment_splits(payment_id,head_id,amount) VALUES(?,?,?)`, paymentID, l.head, share); err != nil {
			return classify(err)
		}
	}
	return nil
}

// proRata is floor(part × paid / total) for non-negative amounts, computed in
// 128 bits because two amounts of up to 100 crore overflow an int64 product.
// Both are capped at total, so the quotient always fits.
func proRata(part, paid, total int64) int64 {
	paid, part = min(paid, total), min(part, total)
	if part <= 0 || paid <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(part), uint64(paid))
	q, _ := bits.Div64(hi, lo, uint64(total))
	return int64(q)
}
