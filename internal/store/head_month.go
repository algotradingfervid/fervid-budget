package store

import "context"

// HeadMonthFigures is one head's budget and actual spend in month
// ("YYYY-MM"), counted exactly as Grid counts them (spendRowsSQL): voided and
// recoverable payments charge nothing, and a split statutory payment charges
// its lines to their heads in place of its own head. A head with no budget
// row has a budget of 0.
func (s *Store) HeadMonthFigures(ctx context.Context, headID int64, month string) (budget, actual int64, err error) {
	from, to := monthBounds(month)
	err = s.db.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT amount FROM budgets WHERE head_id=? AND month=?), 0),
		COALESCE((SELECT SUM(amount) FROM (`+spendRowsSQL+`) WHERE head_id=? AND paid_on>=? AND paid_on<?), 0)`,
		headID, month, headID, from, to).Scan(&budget, &actual)
	return budget, actual, err
}
