package store

// The budget events an administrator sees on Home (decision 21, V-bud-26):
// months left unlocked, a month with no plan or only a Draft, heads over
// budget, and recent locks, unlocks and publishes. Information only: no
// notification rule sends them.

import (
	"context"
	"time"
)

// BudgetEvents is what the Home tile lists.
type BudgetEvents struct {
	// UnlockedMonths are past months (within the last year) that have a
	// plan or a budget and are still unlocked, newest first, at most three.
	UnlockedMonths []string
	// NoPlan is true when this month has neither a plan nor a budget.
	NoPlan bool
	// NoPlanLocked is NoPlan for a month that is locked: no budget can be
	// created until it is unlocked (r2c-L04).
	NoPlanLocked bool
	// DraftMonths are the Draft (unpublished) months from this month to two
	// months ahead, oldest first, so this month comes first: a draft
	// forgotten there leaves the month with no live budget.
	DraftMonths []string
	// PastDraftMonths are Draft months before this month (within the last
	// year), newest first, at most three: their spending has no budget.
	PastDraftMonths []string
	// OverBudget is how many heads are over budget this month (the grid's
	// "Over budget" count).
	OverBudget int
	// Locks are the most recent lock, unlock and publish audit rows of the
	// last 14 days, newest first, at most three.
	Locks []AuditEntry
	// Month is this month, the one NoPlan and OverBudget describe.
	Month string
}

// Any reports whether there is anything to show.
func (e BudgetEvents) Any() bool {
	return len(e.UnlockedMonths) > 0 || e.NoPlan || len(e.DraftMonths) > 0 || len(e.PastDraftMonths) > 0 || e.OverBudget > 0 || len(e.Locks) > 0
}

// BudgetEvents reads the Home tile's events as of the store's clock.
func (s *Store) BudgetEvents(ctx context.Context) (BudgetEvents, error) {
	now := s.now().In(time.Local)
	e := BudgetEvents{Month: now.Format("2006-01")}
	yearAgo := now.AddDate(-1, 0, 0).Format("2006-01")
	rows, err := s.db.QueryContext(ctx, `SELECT month FROM (SELECT month FROM budget_months UNION SELECT month FROM budgets)
		WHERE month < ? AND month >= ? AND month NOT IN (SELECT month FROM month_locks)
			AND month NOT IN (SELECT month FROM budget_months WHERE status='draft')
		ORDER BY month DESC LIMIT 3`, e.Month, yearAgo)
	if err != nil {
		return e, err
	}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			rows.Close()
			return e, err
		}
		e.UnlockedMonths = append(e.UnlockedMonths, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return e, err
	}
	var planned bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM budget_months WHERE month=?) OR EXISTS(SELECT 1 FROM budgets WHERE month=?)`, e.Month, e.Month).Scan(&planned); err != nil {
		return e, err
	}
	e.NoPlan = !planned
	if e.NoPlan {
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM month_locks WHERE month=?)`, e.Month).Scan(&e.NoPlanLocked); err != nil {
			return e, err
		}
	}
	// At most three months, read through the budget_months primary key.
	draftRows, err := s.db.QueryContext(ctx, `SELECT month FROM budget_months WHERE status='draft' AND month>=? AND month<=? ORDER BY month`,
		e.Month, now.AddDate(0, 2, 1-now.Day()).Format("2006-01"))
	if err != nil {
		return e, err
	}
	for draftRows.Next() {
		var m string
		if err := draftRows.Scan(&m); err != nil {
			draftRows.Close()
			return e, err
		}
		e.DraftMonths = append(e.DraftMonths, m)
	}
	draftRows.Close()
	if err := draftRows.Err(); err != nil {
		return e, err
	}
	// A Draft cannot be locked, so a past one is simply left behind.
	pastRows, err := s.db.QueryContext(ctx, `SELECT month FROM budget_months WHERE status='draft' AND month<? AND month>=? ORDER BY month DESC LIMIT 3`, e.Month, yearAgo)
	if err != nil {
		return e, err
	}
	for pastRows.Next() {
		var m string
		if err := pastRows.Scan(&m); err != nil {
			pastRows.Close()
			return e, err
		}
		e.PastDraftMonths = append(e.PastDraftMonths, m)
	}
	pastRows.Close()
	if err := pastRows.Err(); err != nil {
		return e, err
	}
	grid, err := s.Grid(ctx, e.Month, "", "")
	if err != nil {
		return e, err
	}
	e.OverBudget = grid.Over
	since := now.AddDate(0, 0, -14).UTC().Format("2006-01-02 15:04:05")
	lockRows, err := s.db.QueryContext(ctx, `SELECT action, actor_name, summary, created_at FROM audit_log
		WHERE (entity_type='month_lock' OR (entity_type='budget_month' AND action='publish')) AND created_at >= ? ORDER BY created_at DESC, id DESC LIMIT 3`, since)
	if err != nil {
		return e, err
	}
	defer lockRows.Close()
	for lockRows.Next() {
		var a AuditEntry
		if err := lockRows.Scan(&a.Action, &a.ActorName, &a.Summary, &a.CreatedAt); err != nil {
			return e, err
		}
		e.Locks = append(e.Locks, a)
	}
	return e, lockRows.Err()
}
