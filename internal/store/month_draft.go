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
	ErrPublishEmptyBudget = fmt.Errorf("%w: Enter at least one budget on an active head before publishing.", ErrValidation)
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

// visiblePlans is budget_months as a reader sees it: every plan for a budget
// editor (drafts), published and locked plans alone for a reader who may not
// edit budgets, to whom a Draft month is a month with no budget.
func visiblePlans(drafts bool) string {
	if drafts {
		return "budget_months"
	}
	return "(SELECT * FROM budget_months WHERE status<>'draft')"
}

// visibleBudgets is budgets as a reader sees it: every row for a budget
// editor, the live ones (liveBudgetRule) for a reader who may not edit them.
func visibleBudgets(drafts bool) string {
	if drafts {
		return "budgets"
	}
	return "(SELECT * FROM budgets WHERE " + liveBudgetRule("budgets") + ")"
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
// with no Draft, one already published, and one with no budget above ₹0 on an
// active head (and project). The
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
	// A budget only on retired heads is no budget anyone can spend against,
	// and one on a retired head would go live where nobody can spend it. The
	// Draft's own new masters (draft-only) count as open.
	var live int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM budgets b JOIN heads h ON h.id=b.head_id JOIN projects p ON p.id=h.project_id
		WHERE b.month=? AND b.amount>0 AND `+openMasterSQL("h")+` AND `+openMasterSQL("p"), month).Scan(&live); err != nil {
		return err
	}
	if live == 0 {
		return ErrPublishEmptyBudget
	}
	if err := retiredDraftBudgetTx(ctx, tx, month); err != nil {
		return err
	}
	if err := publishDraftMastersTx(ctx, tx, actor, month); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE budget_months SET status='open', published_at=CURRENT_TIMESTAMP, published_by=?, updated_at=CURRENT_TIMESTAMP WHERE month=?`, actor.ID, month); err != nil {
		return err
	}
	summary := fmt.Sprintf("Published the %s budget: %s across %d %s", MonthName(month), money.FormatPaise(total), count, pluralWord(count, "head", "heads"))
	if err := recordAuditTx(ctx, tx, auditBy(actor, "publish", "budget_month", MonthKey(month), summary).
		withChange(map[string]any{"month": month, "status": "draft"}, map[string]any{"month": month, "status": "published", "budget": total})); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteDraftMonth deletes a Draft month's plan with its budgets and budget
// lines, that month's only. The draft-only projects and heads it owns move to
// another Draft that includes them, or are removed (draftMasterFates). Payments and requests
// are never touched. A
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
	// The masters' fates are planned while this Draft's budgets still exist,
	// and only from other Drafts' budgets.
	fates, err := draftMasterFates(ctx, tx, month)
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
	if err := applyDraftMasterFatesTx(ctx, tx, actor, month, fates); err != nil {
		return err
	}
	summary := fmt.Sprintf("Deleted the draft %s budget: %s across %d %s", MonthName(month), money.FormatPaise(total), count, pluralWord(count, "head", "heads"))
	if err := recordAuditTx(ctx, tx, auditBy(actor, "delete", "budget_month", MonthKey(month), summary).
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
	for _, col := range [][3]string{
		{"budget_months", "published_at", "DATETIME"},
		{"budget_months", "published_by", "INTEGER REFERENCES users(id)"},
	} {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, col[0], col[1]).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err := tx.Exec(`ALTER TABLE ` + col[0] + ` ADD COLUMN ` + col[1] + ` ` + col[2]); err != nil {
			return err
		}
	}
	return nil
}
