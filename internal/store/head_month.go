package store

import (
	"context"
	"time"
)

// HeadMonthFigures is one head's budget and actual spend in month
// ("YYYY-MM"), counted exactly as Grid counts them (spendRowsSQL): voided and
// recoverable payments charge nothing, and a split statutory payment charges
// its lines to their heads in place of its own head. A head with no budget
// row, or whose month is a Draft (liveBudgetRule), has a budget of 0.
func (s *Store) HeadMonthFigures(ctx context.Context, headID int64, month string) (budget, actual int64, err error) {
	from, to := monthBounds(month)
	err = s.db.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT b.amount FROM budgets b WHERE b.head_id=? AND b.month=? AND `+liveBudgetRule("b")+`), 0),
		COALESCE((SELECT SUM(amount) FROM (`+spendRowsSQL+`) WHERE head_id=? AND paid_on>=? AND paid_on<?), 0)`,
		headID, month, headID, from, to).Scan(&budget, &actual)
	return budget, actual, err
}

// awaitingPaymentStatuses are the request statuses that come after approval
// and before the money is fully paid: the approved-but-unpaid commitment. A
// request whose cancellation is still undecided (cancellation_requested) is
// frozen, not gone: it can only be asked from approved, accounts_review or
// processing with nothing paid, and a decline puts it straight back, so it
// still counts (a-L01).
const awaitingPaymentStatuses = `('approved','accounts_review','processing','partial_review','cancellation_requested')`

// ApprovedUnpaid is what is approved against a head and not yet paid, split
// by when it was approved: ThisMonth since the start of the current local
// month, Earlier before it. Frozen is the part of the two whose cancellation
// is still undecided. All amounts are paise.
type ApprovedUnpaid struct {
	ThisMonth, Earlier, Frozen int64
}

// HeadApprovedUnpaid is what is approved against headID and not yet paid:
// for each request waiting for payment, the approved amount less what has
// been paid on it. A split statutory request counts, for this head's line,
// that line's share of the approved amount, allocated across the lines
// exactly as a payment of the approved amount would be (allocateSplit, the
// payment rule), less what its payments charged that line (br1-B01): an
// approval lower than the request is not counted at the lines' full amounts.
// Recoverable requests are deposits, not budget spend, so they count nothing,
// as in spendRowsSQL. It is information for approvers (decision 20,
// V-bud-11), never a limit.
//
// An approval has no budget month (unpaid work lands in whichever month it
// is paid), so the figure is split at monthStart, the start of the current
// local month: approved_at is stored in UTC and compared as an instant.
func (s *Store) HeadApprovedUnpaid(ctx context.Context, headID int64, monthStart time.Time) (ApprovedUnpaid, error) {
	var out ApprovedUnpaid
	since := monthStart.UTC().Format("2006-01-02 15:04:05")
	err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN datetime(at) >= ? THEN MAX(x,0) ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN datetime(at) >= ? THEN 0 ELSE MAX(x,0) END),0),
		COALESCE(SUM(CASE WHEN st='cancellation_requested' THEN MAX(x,0) ELSE 0 END),0) FROM (
		SELECT COALESCE(r.approved_amount,r.amount) - (SELECT COALESCE(SUM(py.amount),0) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL) AS x,
			COALESCE(r.approved_at, r.submitted_at, r.created_at) AS at, r.status AS st
		FROM payment_requests r
		WHERE r.head_id=? AND r.status IN `+awaitingPaymentStatuses+` AND COALESCE(r.treatment,'')<>'recoverable'
			AND NOT EXISTS(SELECT 1 FROM request_splits rs WHERE rs.request_id=r.id))`,
		since, since, headID).Scan(&out.ThisMonth, &out.Earlier, &out.Frozen)
	if err != nil {
		return out, err
	}

	// The split requests with a line on this head: every line of each (the
	// share of one depends on all of them), the approved amount, and what
	// was paid on this head's line.
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, COALESCE(r.approved_amount,r.amount), datetime(COALESCE(r.approved_at, r.submitted_at, r.created_at)) >= ?,
			r.status='cancellation_requested', l.head_id, l.amount,
			(SELECT COALESCE(SUM(ps.amount),0) FROM payment_splits ps JOIN payments py ON py.id=ps.payment_id
				WHERE py.request_id=r.id AND py.voided_at IS NULL AND ps.head_id=l.head_id)
		FROM payment_requests r JOIN request_splits l ON l.request_id=r.id
		WHERE r.id IN (SELECT rs.request_id FROM request_splits rs WHERE rs.head_id=?)
			AND r.status IN `+awaitingPaymentStatuses+` AND COALESCE(r.treatment,'')<>'recoverable'
		ORDER BY r.id, l.sort_order, l.id`, since, headID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	type splitReq struct {
		approved          int64
		thisMonth, frozen bool
		lines             []splitLine
		paid              []int64
	}
	var reqs []*splitReq
	byID := map[int64]*splitReq{}
	for rows.Next() {
		var id, approved, head, amount, paid int64
		var thisMonth, frozen bool
		if err := rows.Scan(&id, &approved, &thisMonth, &frozen, &head, &amount, &paid); err != nil {
			return out, err
		}
		r := byID[id]
		if r == nil {
			r = &splitReq{approved: approved, thisMonth: thisMonth, frozen: frozen}
			byID[id] = r
			reqs = append(reqs, r)
		}
		r.lines = append(r.lines, splitLine{head: head, amount: amount})
		r.paid = append(r.paid, paid)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	for _, r := range reqs {
		var total int64
		for _, l := range r.lines {
			total += l.amount
		}
		approved := min(max(r.approved, 0), total)
		if !allocateSplit(r.lines, approved) {
			continue // cannot happen: the approval is held within the lines
		}
		for i, l := range r.lines {
			if l.head != headID {
				continue
			}
			x := max(l.share-r.paid[i], 0)
			if r.thisMonth {
				out.ThisMonth += x
			} else {
				out.Earlier += x
			}
			if r.frozen {
				out.Frozen += x
			}
		}
	}
	return out, nil
}

// AwaitingPaymentCount is how many requests are approved and still waiting
// for payment, company-wide: the count the lock warning for a running month
// gives (decision 19, V-bud-10), and how many of them wait on a cancellation
// decision (frozen). Recoverable requests count too; they are payments
// Accounts must still make.
func (s *Store) AwaitingPaymentCount(ctx context.Context) (n, frozen int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(status='cancellation_requested'),0) FROM payment_requests WHERE status IN `+awaitingPaymentStatuses).Scan(&n, &frozen)
	return n, frozen, err
}
