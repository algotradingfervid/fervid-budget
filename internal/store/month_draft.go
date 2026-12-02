// month_draft.go keeps a month's budget a Draft until it is published.
//
// Creating a month, or saving the first budget of a month with no plan, makes
// the month a Draft (budget_months.status='draft'). A Draft is seen and edited
// only on the budget editors' screens (Budgets and the budget planner); every
// other reader treats the month as having no budget (liveBudgetRule). Publish
// makes it live ('open'); a Draft may be deleted, a published month may not.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"fervidbudget/internal/money"
)

// The refusals of the Draft rules, as sentences.
var (
	ErrMonthPublished     = fmt.Errorf("%w: This month's budget is published. It can be edited, but not deleted.", ErrValidation)
	ErrMonthAlreadyLive   = fmt.Errorf("%w: This month's budget is already published.", ErrValidation)
	ErrNoDraftMonth       = fmt.Errorf("%w: This month has no draft budget.", ErrValidation)
	ErrPublishEmptyBudget = fmt.Errorf("%w: Enter at least one budget before publishing.", ErrValidation)
	ErrLockDraftMonth     = fmt.Errorf("%w: Publish this month's budget before locking it.", ErrValidation)
)

// liveBudgetRule is the one published-only rule: the budgets row aliased b is
// a live budget unless its month's plan is still a Draft. Every reader outside
// the budget editors' screens (the grid, reports and exports, Home, the
// approver's head figures) joins budgets through it, so a Draft month reads as
// having no budget. A month with budgets but no plan row predates drafts and
// is live. The lookup is one budget_months primary-key seek.
func liveBudgetRule(b string) string {
	return `NOT EXISTS(SELECT 1 FROM budget_months dm WHERE dm.month=` + b + `.month AND dm.status='draft')`
}

// newPlanStatusSQL is the status a new plan row takes, with the month as its
// one argument: a Draft, unless the month already has budgets, which were
// live before the plan row existed (a month budgeted before plans had a
// status) and stay live.
const newPlanStatusSQL = `CASE WHEN EXISTS(SELECT 1 FROM budgets WHERE month=?) THEN 'open' ELSE 'draft' END`

// MonthName is "January 2027" for "2027-01", or month itself when it is not a
// valid month.
func MonthName(month string) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return month
	}
	return t.Format("January 2006")
}

// NoMonthBudgetError refuses a budget save into a month that has no budget: only
// Create budget makes a month (as a Draft), never a save.
func NoMonthBudgetError(month string) error {
	return fmt.Errorf("%w: There is no budget for %s. Create it first.", ErrValidation, MonthName(month))
}

// MonthHasBudget reports whether month has a budget to show and edit: a plan
// row (Draft, published or locked), or budgets saved before plans had a status.
func (s *Store) MonthHasBudget(ctx context.Context, month string) (bool, error) {
	return monthHasBudget(ctx, s.db, month)
}

// monthHasBudget is MonthHasBudget through q.
func monthHasBudget(ctx context.Context, q rowQuerier, month string) (bool, error) {
	var has bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM budget_months WHERE month=?) OR EXISTS(SELECT 1 FROM budgets WHERE month=?)`, month, month).Scan(&has)
	return has, err
}

// MonthIsDraft reports whether month's budget is a Draft, not yet published.
func (s *Store) MonthIsDraft(ctx context.Context, month string) (bool, error) {
	return monthIsDraft(ctx, s.db, month)
}

// monthIsDraft is MonthIsDraft through q.
func monthIsDraft(ctx context.Context, q rowQuerier, month string) (bool, error) {
	var draft bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM budget_months WHERE month=? AND status='draft')`, month).Scan(&draft)
	return draft, err
}

// draftStatusTx reads month's plan status inside tx and refuses anything but
// a Draft: ErrNoDraftMonth when there is no plan, published when it is live.
func draftStatusTx(ctx context.Context, tx *sql.Tx, month string, published error) error {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM budget_months WHERE month=?`, month).Scan(&status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNoDraftMonth
	case err != nil:
		return err
	case status != "draft":
		return published
	}
	return nil
}

// monthBudgetTotals is a month's budget count and total, for the audit rows.
func monthBudgetTotals(ctx context.Context, q rowQuerier, month string) (count, total int64, err error) {
	err = q.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(amount),0) FROM budgets WHERE month=? AND amount>0`, month).Scan(&count, &total)
	return count, total, err
}

// PublishMonth makes a Draft month's budget live. It is refused for a month
// with no Draft, one already published, and one with no budget above ₹0. The
// status is read inside the write transaction, so a publish racing a delete
// of the same Draft cannot both succeed.
func (s *Store) PublishMonth(ctx context.Context, actor User, month string) error {
	if !validMonth(month) {
		return fmt.Errorf("%w: Choose a valid month, such as 2026-04.", ErrValidation)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := draftStatusTx(ctx, tx, month, ErrMonthAlreadyLive); err != nil {
		return err
	}
	count, total, err := monthBudgetTotals(ctx, tx, month)
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrPublishEmptyBudget
	}
	if _, err := tx.ExecContext(ctx, `UPDATE budget_months SET status='open', published_at=CURRENT_TIMESTAMP, published_by=?, updated_at=CURRENT_TIMESTAMP WHERE month=?`, actor.ID, month); err != nil {
		return err
	}
	summary := fmt.Sprintf("Published the %s budget: %s across %d %s", MonthName(month), money.FormatPaise(total), count, pluralWord(count, "head", "heads"))
	if err := recordAuditTx(ctx, tx, auditBy(actor, "publish", "budget_month", nil, summary).
		withChange(map[string]any{"month": month, "status": "draft"}, map[string]any{"month": month, "status": "published", "budget": total})); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteDraftMonth deletes a Draft month's plan with its budgets and budget
// lines, that month's only. Payments and requests are never touched. A
// published month is refused (ErrMonthPublished); the status is re-read
// inside the write transaction, so a Publish that lands first wins.
func (s *Store) DeleteDraftMonth(ctx context.Context, actor User, month string) error {
	if !validMonth(month) {
		return fmt.Errorf("%w: Choose a valid month, such as 2026-04.", ErrValidation)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := draftStatusTx(ctx, tx, month, ErrMonthPublished); err != nil {
		return err
	}
	count, total, err := monthBudgetTotals(ctx, tx, month)
	if err != nil {
		return err
	}
	for _, q := range []string{
		`DELETE FROM budget_lines WHERE budget_id IN (SELECT id FROM budgets WHERE month=?)`,
		`DELETE FROM budgets WHERE month=?`,
		`DELETE FROM budget_months WHERE month=?`,
	} {
		if _, err := tx.ExecContext(ctx, q, month); err != nil {
			return err
		}
	}
	summary := fmt.Sprintf("Deleted the draft %s budget: %s across %d %s", MonthName(month), money.FormatPaise(total), count, pluralWord(count, "head", "heads"))
	if err := recordAuditTx(ctx, tx, auditBy(actor, "delete", "budget_month", nil, summary).
		withChange(map[string]any{"month": month, "status": "draft", "budget": total, "budgets": count}, nil)); err != nil {
		return err
	}
	return tx.Commit()
}

// pluralWord picks one or many by n.
func pluralWord(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// upMonthDraft is migration v64: a plan row records who published it and
// when. Existing plans keep their status ('open' or 'locked'), so every month
// live before drafts existed stays published.
func upMonthDraft(tx *sql.Tx) error {
	for _, col := range [][2]string{{"published_at", "DATETIME"}, {"published_by", "INTEGER REFERENCES users(id)"}} {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('budget_months') WHERE name=?`, col[0]).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err := tx.Exec(`ALTER TABLE budget_months ADD COLUMN ` + col[0] + ` ` + col[1]); err != nil {
			return err
		}
	}
	return nil
}
