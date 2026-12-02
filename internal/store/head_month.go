package store

import "context"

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
// and before the money is fully paid: the approved-but-unpaid commitment.
const awaitingPaymentStatuses = `('approved','accounts_review','processing','partial_review')`

// HeadApprovedUnpaid is what is approved against headID and not yet paid:
// for each request waiting for payment, the approved amount less what has
// been paid on it (a split statutory request counts its line for this head,
// less that line's share of its payments). Recoverable requests are deposits,
// not budget spend, so they count nothing, as in spendRowsSQL. It is
// information for approvers (decision 20, V-bud-11), never a limit.
func (s *Store) HeadApprovedUnpaid(ctx context.Context, headID int64) (int64, error) {
	var total int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(MAX(x,0)),0) FROM (
		SELECT COALESCE(r.approved_amount,r.amount) - (SELECT COALESCE(SUM(py.amount),0) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL) AS x
		FROM payment_requests r
		WHERE r.head_id=? AND r.status IN `+awaitingPaymentStatuses+` AND COALESCE(r.treatment,'')<>'recoverable'
			AND NOT EXISTS(SELECT 1 FROM request_splits rs WHERE rs.request_id=r.id)
		UNION ALL
		SELECT rs.amount - (SELECT COALESCE(SUM(ps.amount),0) FROM payment_splits ps JOIN payments py ON py.id=ps.payment_id
			WHERE py.request_id=rs.request_id AND py.voided_at IS NULL AND ps.head_id=rs.head_id)
		FROM request_splits rs JOIN payment_requests r ON r.id=rs.request_id
		WHERE rs.head_id=? AND r.status IN `+awaitingPaymentStatuses+` AND COALESCE(r.treatment,'')<>'recoverable')`, headID, headID).Scan(&total)
	return total, err
}

// AwaitingPaymentCount is how many requests are approved and still waiting
// for payment, company-wide: the count the lock warning for a running month
// gives (decision 19, V-bud-10). Recoverable requests count too; they are
// payments Accounts must still make.
func (s *Store) AwaitingPaymentCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_requests WHERE status IN `+awaitingPaymentStatuses).Scan(&n)
	return n, err
}
