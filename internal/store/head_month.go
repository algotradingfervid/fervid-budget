package store

import "context"

// HeadMonthFigures is one head's budget and actual spend in month
// ("YYYY-MM"), counted exactly as Grid counts them: voided and recoverable
// payments charge nothing, and a split statutory payment charges its lines
// to their heads in place of its own head. A head with no budget row has a
// budget of 0.
func (s *Store) HeadMonthFigures(ctx context.Context, headID int64, month string) (budget, actual int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT amount FROM budgets WHERE head_id=? AND month=?), 0),
		COALESCE((SELECT SUM(py.amount) FROM payments py LEFT JOIN payment_requests pr ON pr.id=py.request_id
			WHERE py.head_id=? AND substr(py.paid_on,1,7)=? AND py.voided_at IS NULL AND COALESCE(pr.treatment,'') <> 'recoverable'
				AND NOT EXISTS(SELECT 1 FROM payment_splits sx WHERE sx.payment_id=py.id)), 0)
		+ COALESCE((SELECT SUM(ps.amount) FROM payment_splits ps JOIN payments py ON py.id=ps.payment_id LEFT JOIN payment_requests pr ON pr.id=py.request_id
			WHERE ps.head_id=? AND substr(py.paid_on,1,7)=? AND py.voided_at IS NULL AND COALESCE(pr.treatment,'') <> 'recoverable'), 0)`,
		headID, month, headID, month, headID, month).Scan(&budget, &actual)
	return budget, actual, err
}
