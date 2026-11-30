// statutory_splits.go charges a split statutory payment (EPF, ESI,
// professional tax) to each project head on the request's split lines, and
// lets a statutory payment outside the budget (TDS, TCS, GST, income tax) be
// recorded with no head (CR-03/05, D6, D7, C12, C16).

package store

import (
	"context"
	"database/sql"
	"fmt"
	"math/bits"
	"sort"

	"fervidbudget/internal/money"
)

// validateRequestPaymentTx validates a payment against a request inside the
// request's transaction. A recoverable request, or a statutory request whose
// category sits outside the budget, is paid with no head; every other request
// needs its active head.
func validateRequestPaymentTx(ctx context.Context, tx *sql.Tx, in PaymentInput, requestID int64, treatment string) error {
	headOptional, err := requestHeadOptionalTx(ctx, tx, requestID, treatment)
	if err != nil {
		return err
	}
	return validatePaymentTx(ctx, tx, in, headOptional)
}

// requestHeadOptionalTx reports whether a payment on the request is made with
// no head: a recoverable, or a statutory payment outside the budget.
func requestHeadOptionalTx(ctx context.Context, tx *sql.Tx, requestID int64, treatment string) (bool, error) {
	if treatment == "recoverable" {
		return true, nil
	}
	var outside bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payment_requests r
		JOIN statutory_categories c ON c.code=r.statutory_category
		WHERE r.id=? AND r.type='statutory' AND c.budget_scope='outside')`, requestID).Scan(&outside)
	return outside, err
}

// splitLine is one head's line on a split request while a payment is being
// allocated: its amount, what the request's earlier live payments already
// charged it, and this payment's share.
type splitLine struct{ head, amount, charged, share int64 }

// writePaymentSplitsTx writes payment_splits for a payment against a request
// with split lines, and does nothing for a request without them. A line on a
// retired head or project is refused, as a payment to one would be, naming
// the line: the payment screen shows only the request's own head (R2-20).
//
// The payment is allocated across the lines in proportion to their amounts,
// cumulatively over the request's live payments (allocateSplit), so each
// payment's shares sum exactly to the payment, no share is negative, no line
// is ever charged more than its amount, and a request paid in full charges
// each head exactly its line (R6).
//
// payment_splits records heads, not lines, so two lines on the same head are
// allocated as one line of their combined amount; that keeps "already
// charged" exact when it is read back by head.
func writePaymentSplitsTx(ctx context.Context, tx *sql.Tx, requestID, paymentID, paymentAmount int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT rs.head_id,rs.amount,COALESCE(h.active=1 AND p.active=1,0),COALESCE(p.name,''),COALESCE(h.name,'')
		FROM request_splits rs LEFT JOIN heads h ON h.id=rs.head_id LEFT JOIN projects p ON p.id=h.project_id
		WHERE rs.request_id=? ORDER BY rs.sort_order,rs.id`, requestID)
	if err != nil {
		return err
	}
	var lines []splitLine
	index := map[int64]int{} // head id -> its position in lines
	for n := 1; rows.Next(); n++ {
		var head, amount int64
		var active bool
		var project, headName string
		if err := rows.Scan(&head, &amount, &active, &project, &headName); err != nil {
			rows.Close()
			return err
		}
		if !active {
			rows.Close()
			return fmt.Errorf("%w: Split line %d (%s / %s) is on an inactive project or head. Reactivate it to pay this request.", ErrValidation, n, project, headName)
		}
		if i, ok := index[head]; ok {
			lines[i].amount += amount
			continue
		}
		index[head] = len(lines)
		lines = append(lines, splitLine{head: head, amount: amount})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(lines) == 0 {
		return nil
	}

	// What the request's earlier live payments charged each head. Reading the
	// stored shares, rather than recomputing them, keeps this payment exact
	// even if an earlier one was allocated under different rules.
	charged, err := tx.QueryContext(ctx, `SELECT ps.head_id,SUM(ps.amount) FROM payment_splits ps JOIN payments py ON py.id=ps.payment_id
		WHERE py.request_id=? AND py.id<>? AND py.voided_at IS NULL GROUP BY ps.head_id`, requestID, paymentID)
	if err != nil {
		return err
	}
	for charged.Next() {
		var head, amount int64
		if err := charged.Scan(&head, &amount); err != nil {
			charged.Close()
			return err
		}
		if i, ok := index[head]; ok {
			lines[i].charged = amount
		}
	}
	charged.Close()
	if err := charged.Err(); err != nil {
		return err
	}

	if !allocateSplit(lines, paymentAmount) {
		return fmt.Errorf("%w: %s is more than the split lines still have to be paid", ErrValidation, money.FormatPaise(paymentAmount))
	}
	for _, l := range lines {
		if _, err := tx.ExecContext(ctx, `INSERT INTO payment_splits(payment_id,head_id,amount) VALUES(?,?,?)`, paymentID, l.head, l.share); err != nil {
			return classify(err)
		}
	}
	return nil
}

// allocateSplit sets each line's share of a payment. It reports false, with
// the shares unusable, when the payment is more than the lines still owe:
// then no allocation can keep every line within its amount.
//
// Each line first takes its pro-rata target for everything paid so far,
// floored, less what it was already charged, held between zero and what the
// line still owes. The floors leave a few paise over (or, after an earlier
// payment rounded a line up, a few short); that remainder goes to the
// largest line, the first of equal lines, and spills to the next largest
// only when a line is full or, for a shortfall, empty. Working against the
// cumulative target means installments do not drift: the rounding of one
// payment is corrected by the next.
func allocateSplit(lines []splitLine, payment int64) bool {
	var total, before int64
	for _, l := range lines {
		total += l.amount
		before += l.charged
	}
	after := before + payment
	rest := payment
	for i := range lines {
		l := &lines[i]
		l.share = min(max(proRata(l.amount, after, total)-l.charged, 0), l.amount-l.charged)
		rest -= l.share
	}
	order := make([]int, len(lines))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return lines[order[a]].amount > lines[order[b]].amount })
	for _, i := range order {
		l := &lines[i]
		if rest > 0 {
			add := min(rest, l.amount-l.charged-l.share)
			l.share += add
			rest -= add
		} else {
			take := min(-rest, l.share)
			l.share -= take
			rest += take
		}
	}
	return rest == 0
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
