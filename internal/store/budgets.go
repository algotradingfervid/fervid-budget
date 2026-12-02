// budgets.go saves monthly budgets, creates and lists month plans, and locks
// and unlocks months. A locked month refuses every budget and payment change.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fervidbudget/internal/money"
	"fmt"
	"strings"
	"time"
)

// SetBudget saves one head's budget for a month; see SetBudgets.
func (s *Store) SetBudget(ctx context.Context, actor User, headID int64, month string, amount int64) error {
	return s.SetBudgets(ctx, actor, month, []BudgetInput{{HeadID: headID, Amount: amount}})
}

// SetBudgets saves a whole budget form in one transaction: every row is checked
// before anything is written, so a bad row saves nothing. The month must not be
// locked, a budget on an inactive head (or a head in an inactive project)
// cannot change except to be released (set to zero) in a future month, and a
// head whose budget has detailed lines is changed through the budget planner,
// not here. The month must already have a budget (Create budget makes one):
// a save never creates a month. Each changed head gets an audit row;
// unchanged ones are skipped, and a save that changes nothing writes nothing
// (R5-10).
func (s *Store) SetBudgets(ctx context.Context, actor User, month string, inputs []BudgetInput) error {
	return s.SetBudgetsAtRevision(ctx, actor, month, "", inputs)
}

// SetBudgetsAtRevision is SetBudgets from a Budgets screen drawn at revision
// (BudgetsRevision): when the month's budgets have moved since, the save is
// refused with StaleRevisionError and nothing is written, so an old page
// cannot put back an amount another admin changed (ruling R4-3). A blank
// revision is a caller that drew no form and is not checked.
func (s *Store) SetBudgetsAtRevision(ctx context.Context, actor User, month, revision string, inputs []BudgetInput) error {
	if !validMonth(month) || len(inputs) == 0 {
		return fmt.Errorf("%w: valid month and at least one budget are required", ErrValidation)
	}
	if err := checkBudgetMonth(month, time.Now()); err != nil {
		return err
	}
	seen := make(map[int64]struct{}, len(inputs))
	for _, input := range inputs {
		if input.HeadID <= 0 || input.Amount < 0 || input.Amount > money.MaxAmount {
			return fmt.Errorf("%w: valid head and non-negative amount are required", ErrValidation)
		}
		if _, exists := seen[input.HeadID]; exists {
			return fmt.Errorf("%w: duplicate budget head", ErrValidation)
		}
		seen[input.HeadID] = struct{}{}
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if locked, err := isLocked(ctx, tx, month); err != nil {
		return err
	} else if locked {
		return ErrLockedMonth
	}
	// Saving never makes a month: only Create budget does, as a Draft.
	if has, err := monthHasBudget(ctx, tx, month); err != nil {
		return err
	} else if !has {
		return NoMonthBudgetError(month)
	}
	if revision != "" {
		current, err := budgetsRevisionQ(ctx, tx, month)
		if err != nil {
			return err
		}
		if err := requireFormRevision("month's budgets", revision, current); err != nil {
			return err
		}
	}
	var actorID any
	if actor.ID != 0 {
		actorID = actor.ID
	}
	changed := false
	for _, input := range inputs {
		var before *Budget
		var b Budget
		err := tx.QueryRowContext(ctx, `SELECT id,head_id,month,amount,created_at,updated_at FROM budgets WHERE head_id=? AND month=?`, input.HeadID, month).Scan(&b.ID, &b.HeadID, &b.Month, &b.Amount, &b.CreatedAt, &b.UpdatedAt)
		if err == nil {
			before = &b
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// The head lookup comes before the skip below, so an unknown head still
		// fails the whole batch even when it arrives at ₹0 with no budget behind
		// it. The label names the head in the audit summary; detailed counts the
		// budget lines behind this month's budget.
		var label, projectName string
		var detailed int
		var headActive, projectActive bool
		if err := tx.QueryRowContext(ctx, `SELECT p.name || ' / ' || h.name, p.name,
			(SELECT COUNT(*) FROM budget_lines l JOIN budgets b ON b.id=l.budget_id WHERE b.head_id=h.id AND b.month=?),
			h.active=1, p.active=1
			FROM heads h JOIN projects p ON p.id=h.project_id WHERE h.id=?`, month, input.HeadID).Scan(&label, &projectName, &detailed, &headActive, &projectActive); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: unknown budget head", ErrValidation)
			}
			return err
		}
		// Saving the form re-submits every head on it. A budget whose amount did
		// not move is not a change and gets no audit row, or every save would
		// bury the real changes. The same holds for a head with no budget
		// submitted at ₹0: an absent budget already reads as ₹0 on every screen.
		if (before != nil && before.Amount == input.Amount) || (before == nil && input.Amount == 0) {
			continue
		}
		// A retired head's budget in a future month, or in this month while
		// nothing has been paid against it (decision 18, V-bud-06), is a plan
		// nobody can spend against, so it may be released to zero. Its lines,
		// if any, keep their descriptions and drop to zero, so they still add
		// up.
		active := headActive && projectActive
		release := false
		if !active && input.Amount == 0 && month >= s.thisMonth() {
			spent, err := headSpendInMonth(ctx, tx, input.HeadID, month)
			if err != nil {
				return err
			}
			release = spent == 0
		}
		if !active && !release {
			// Word it for whichever was retired: the head's project, or the
			// head itself (V-bud-19).
			if !projectActive {
				return fmt.Errorf("%w: %s is in the retired project %s. Reactivate the project before changing its budget.", ErrValidation, label, projectName)
			}
			return fmt.Errorf("%w: %s is inactive. Reactivate it before changing its budget.", ErrValidation, label)
		}
		if detailed > 0 && !release {
			return fmt.Errorf("%w: %s has detailed budget lines; use Edit budget lines to change its amount", ErrValidation, label)
		}
		if !changed {
			// The month has a plan, or live budgets from before plans had a
			// status; the first real change gives the latter its plan row,
			// published (newPlanStatusSQL).
			if _, err := tx.ExecContext(ctx, `INSERT INTO budget_months(month,status,created_by) VALUES(?,`+newPlanStatusSQL+`,?) ON CONFLICT(month) DO UPDATE SET updated_at=CURRENT_TIMESTAMP`, month, month, actorID); err != nil {
				return classify(err)
			}
			changed = true
		}
		var linesBefore []PlanLine
		if release && detailed > 0 {
			if linesBefore, err = budgetLinesTx(ctx, tx, before.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE budget_lines SET amount=0 WHERE budget_id=?`, before.ID); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO budgets(head_id,month,amount) VALUES(?,?,?) ON CONFLICT(head_id,month) DO UPDATE SET amount=excluded.amount, updated_at=CURRENT_TIMESTAMP`, input.HeadID, month, input.Amount)
		if err != nil {
			return classify(err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		after := Budget{ID: id, HeadID: input.HeadID, Month: month, Amount: input.Amount}
		// The summary names what changed — head, month and both amounts — because
		// it is the only column the audit screen shows without expanding the row.
		action := "create"
		summary := label + " " + month + ": set to " + money.FormatPaise(input.Amount)
		if before != nil {
			action, after.ID = "update", before.ID
			summary = label + " " + month + ": " + money.FormatPaise(before.Amount) + " → " + money.FormatPaise(input.Amount)
		}
		entry := auditBy(actor, action, "budget", &after.ID, summary).withChange(before, after)
		if release && !projectActive {
			entry.Summary += " (released: the project is retired)"
		} else if release {
			entry.Summary += " (released: the head is retired)"
		}
		if linesBefore != nil {
			linesAfter := make([]PlanLine, len(linesBefore))
			for i, l := range linesBefore {
				linesAfter[i] = PlanLine{Description: l.Description}
			}
			entry = entry.withChange(budgetRelease{*before, linesBefore}, budgetRelease{after, linesAfter})
		}
		if err := recordAuditTx(ctx, tx, entry); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	return tx.Commit()
}

// thisMonth is the current month, "YYYY-MM", on the store's clock in the
// app's local time.
func (s *Store) thisMonth() string {
	return s.now().In(time.Local).Format("2006-01")
}

// headSpendInMonth is what has been paid against headID in month, by the
// grid's spend rule (spendRowsSQL), voided payments counting nothing.
func headSpendInMonth(ctx context.Context, q rowQuerier, headID int64, month string) (int64, error) {
	from, to := monthBounds(month)
	var spent int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM (`+spendRowsSQL+`) WHERE head_id=? AND paid_on>=? AND paid_on<?`, headID, from, to).Scan(&spent)
	return spent, err
}

// IsReleaseMonth reports whether a retired head's budget in month may be
// released: this month or a later one. In this month the head must also have
// nothing paid against it, which SetBudgets checks per head (V-bud-06).
func (s *Store) IsReleaseMonth(month string) bool {
	return month >= s.thisMonth()
}

// IsFutureMonth reports whether month comes after this month (thisMonth). A
// retired head's budget in such a month is a plan, not history, so it may be
// released (set to zero) (R5-10).
func (s *Store) IsFutureMonth(month string) bool {
	return month > s.thisMonth()
}

// MonthAmount is one month's budget figure.
type MonthAmount struct {
	Month  string
	Amount int64
}

// FutureBudgets is what a head or project still has budgeted in months after
// this one: each unlocked month with its amount (oldest first), their total,
// and how many locked future months hold a budget too. A locked month's
// budget cannot be released until it is unlocked.
type FutureBudgets struct {
	Months []MonthAmount
	Total  int64
	Locked int
}

// Any reports whether there is any future budget, locked or not.
func (f FutureBudgets) Any() bool { return len(f.Months) > 0 || f.Locked > 0 }

// FutureBudgetsForHead is the head's non-zero budgets in months after this
// one: what stays in those months' totals when the head is retired.
func (s *Store) FutureBudgetsForHead(ctx context.Context, headID int64) (FutureBudgets, error) {
	return s.futureBudgets(ctx, `b.head_id=?`, headID)
}

// FutureBudgetsForProject is FutureBudgetsForHead over every head of the
// project, month by month.
func (s *Store) FutureBudgetsForProject(ctx context.Context, projectID int64) (FutureBudgets, error) {
	return s.futureBudgets(ctx, `b.head_id IN (SELECT id FROM heads WHERE project_id=?)`, projectID)
}

// futureBudgets reads the future budgets matching where (one id argument).
// Budgets are no more than five years ahead (checkBudgetMonth), so the list
// has at most about sixty months.
func (s *Store) futureBudgets(ctx context.Context, where string, id int64) (FutureBudgets, error) {
	var f FutureBudgets
	rows, err := s.db.QueryContext(ctx, `SELECT b.month, SUM(b.amount), EXISTS(SELECT 1 FROM month_locks ml WHERE ml.month=b.month)
		FROM budgets b WHERE `+where+` AND b.month>? AND b.amount>0 AND `+liveBudgetRule("b")+` GROUP BY b.month ORDER BY b.month`, id, s.thisMonth())
	if err != nil {
		return f, err
	}
	defer rows.Close()
	for rows.Next() {
		var m MonthAmount
		var locked bool
		if err := rows.Scan(&m.Month, &m.Amount, &locked); err != nil {
			return f, err
		}
		if locked {
			f.Locked++
			continue
		}
		f.Months = append(f.Months, m)
		f.Total += m.Amount
	}
	return f, rows.Err()
}

// budgetRelease is the audit snapshot of a released budget with detailed
// lines: the budget and each line's description and amount, so the row
// keeps the line amounts the release set to zero.
type budgetRelease struct {
	Budget
	Lines []PlanLine
}

// budgetLinesTx reads a budget's lines in order.
func budgetLinesTx(ctx context.Context, tx *sql.Tx, budgetID int64) ([]PlanLine, error) {
	rows, err := tx.QueryContext(ctx, `SELECT description, amount FROM budget_lines WHERE budget_id=? ORDER BY sort_order, id`, budgetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var lines []PlanLine
	for rows.Next() {
		var l PlanLine
		if err := rows.Scan(&l.Description, &l.Amount); err != nil {
			return nil, err
		}
		lines = append(lines, l)
	}
	return lines, rows.Err()
}

// Budget returns a head's budget for a month, or ErrNotFound.
func (s *Store) Budget(ctx context.Context, headID int64, month string) (Budget, error) {
	var b Budget
	err := s.db.QueryRowContext(ctx, `SELECT id,head_id,month,amount,created_at,updated_at FROM budgets WHERE head_id=? AND month=?`, headID, month).
		Scan(&b.ID, &b.HeadID, &b.Month, &b.Amount, &b.CreatedAt, &b.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// CreateMonthPlan opens targetMonth for planning, as a Draft (see
// month_draft.go) unless the month already had live budgets. With a sourceMonth it also
// copies that month's non-zero budgets (and their budget lines) for heads that
// are still active; heads that already have a budget in targetMonth keep it.
// The month must not be locked. A month that already has a plan is not
// created again: a copy into it is audited as an update, and one that copies
// nothing changes nothing.
func (s *Store) CreateMonthPlan(ctx context.Context, actor User, targetMonth, sourceMonth string) error {
	targetMonth = strings.TrimSpace(targetMonth)
	sourceMonth = strings.TrimSpace(sourceMonth)
	if !validMonth(targetMonth) {
		return fmt.Errorf("%w: target month is required", ErrValidation)
	}
	if err := checkBudgetMonth(targetMonth, time.Now()); err != nil {
		return err
	}
	if sourceMonth != "" && !validMonth(sourceMonth) {
		return fmt.Errorf("%w: source month is invalid", ErrValidation)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if locked, err := isLocked(ctx, tx, targetMonth); err != nil {
		return err
	} else if locked {
		return ErrLockedMonth
	}
	if sourceMonth != "" {
		var sourceBudgets int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM budgets WHERE month=? AND amount>0`, sourceMonth).Scan(&sourceBudgets); err != nil {
			return err
		}
		if sourceBudgets == 0 {
			return fmt.Errorf("%w: source month has no budgets to copy", ErrValidation)
		}
	}

	var existed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM budget_months WHERE month=?)`, targetMonth).Scan(&existed); err != nil {
		return err
	}
	var source any
	if sourceMonth != "" {
		source = sourceMonth
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO budget_months(month,status,source_month,created_by) VALUES(?,`+newPlanStatusSQL+`,?,?)
		ON CONFLICT(month) DO UPDATE SET updated_at=CURRENT_TIMESTAMP, source_month=COALESCE(budget_months.source_month, excluded.source_month)`,
		targetMonth, targetMonth, source, actor.ID); err != nil {
		return classify(err)
	}

	var copied int64
	if sourceMonth != "" {
		rows, err := tx.QueryContext(ctx, `INSERT INTO budgets(head_id,month,amount)
		 SELECT h.id, ?, sb.amount FROM heads h JOIN projects p ON p.id=h.project_id
		 JOIN budgets sb ON sb.head_id=h.id AND sb.month=?
		 WHERE h.active=1 AND p.active=1 AND sb.amount>0
		 ON CONFLICT(head_id,month) DO NOTHING RETURNING id`, targetMonth, sourceMonth)
		if err != nil {
			return classify(err)
		}
		var created []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			created = append(created, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		copied = int64(len(created))
		for _, id := range created {
			if _, err := tx.ExecContext(ctx, `INSERT INTO budget_lines(budget_id,description,amount,sort_order)
		 SELECT target.id,l.description,l.amount,l.sort_order FROM budgets target
		 JOIN budgets source ON source.head_id=target.head_id AND source.month=?
		 JOIN budget_lines l ON l.budget_id=source.id WHERE target.id=?`, sourceMonth, id); err != nil {
				return err
			}
		}
	}

	action, summary := "create", "Created monthly plan "+targetMonth
	switch {
	case existed && copied == 0:
		// The plan was already there and nothing was copied into it: nothing
		// changed, so nothing is written or audited (ADM-13).
		return nil
	case existed:
		word := "budgets"
		if copied == 1 {
			word = "budget"
		}
		action = "update"
		summary = fmt.Sprintf("Copied %d %s from %s into monthly plan %s", copied, word, sourceMonth, targetMonth)
	case sourceMonth != "":
		summary = fmt.Sprintf("%s from %s with %d copied budgets", summary, sourceMonth, copied)
	}
	after := map[string]any{"month": targetMonth, "source_month": sourceMonth, "copied_budgets": copied}
	if err := recordAuditTx(ctx, tx, auditBy(actor, action, "budget_month", nil, summary).withChange(nil, after)); err != nil {
		return err
	}
	return tx.Commit()
}

// MonthBudget is a month that has a budget plan, with its budget total.
type MonthBudget struct {
	Month  string
	Budget int64
	Draft  bool // the month's budget is a Draft (the planner labels it)
}

// PlannedMonths lists the months that have a budget plan (a month row or any
// budget), newest first, with each month's budget total: the months the
// budget planner can copy from. Unlike ListMonthPlans it reads no payments
// (PERF-07).
func (s *Store) PlannedMonths(ctx context.Context) ([]MonthBudget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.month, COALESCE(t.budget,0), EXISTS(SELECT 1 FROM budget_months d WHERE d.month=m.month AND d.status='draft')
		FROM (SELECT month FROM budget_months UNION SELECT month FROM budgets) m
		LEFT JOIN (SELECT month, SUM(amount) AS budget FROM budgets GROUP BY month) t ON t.month=m.month
		ORDER BY m.month DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MonthBudget
	for rows.Next() {
		var m MonthBudget
		if err := rows.Scan(&m.Month, &m.Budget, &m.Draft); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// LatestPlannedMonth is the newest month with a plan, a budget or a payment
// (the newest month ListMonthPlans lists that is not LockOnly), or "" when
// there is none. Each part is a single index lookup.
func (s *Store) LatestPlannedMonth(ctx context.Context) (string, error) {
	var month string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(m),'') FROM (
		SELECT MAX(month) AS m FROM budget_months
		UNION ALL SELECT MAX(month) FROM budgets
		UNION ALL SELECT substr(MAX(paid_on),1,7) FROM payments)`).Scan(&month)
	return month, err
}

// MonthPlanPageSize is how many months one page of the monthly plans screen
// lists: a year. The page's figures re-total every payment in its months, so
// the page size sets the cost of a view (R4 PERF-05).
const MonthPlanPageSize = 12

// plannedMonthsSQL lists the months that have a plan, a budget or a payment,
// as a budget editor sees them (Drafts included); plannedMonthsSQLFor(false)
// is the same for a reader who may not edit budgets, to whom a Draft is no
// budget at all. The payment months are found by seeking idx_payments_paid_on
// once per month (the first payment on or after the next month's first day),
// so the cost follows the number of months, not the number of payments.
var plannedMonthsSQL = plannedMonthsSQLFor(true)

// plannedMonthsSQLFor is plannedMonthsSQL with or without Drafts.
func plannedMonthsSQLFor(drafts bool) string {
	return `WITH RECURSIVE paid_month(month) AS (
			SELECT substr(MIN(paid_on),1,7) FROM payments
			UNION ALL SELECT (SELECT substr(MIN(paid_on),1,7) FROM payments WHERE paid_on >= date(pm.month||'-01','+1 month'))
			FROM paid_month pm WHERE pm.month IS NOT NULL),
		planned(month) AS (
			SELECT month FROM ` + visiblePlans(drafts) + `
			UNION SELECT month FROM ` + visibleBudgets(drafts) + `
			UNION SELECT month FROM paid_month WHERE month IS NOT NULL)`
}

// monthStatusSQL is a listed month's status on the monthly plans screen,
// over its plan row bm and its lock row ml (either may be missing): "locked"
// when it is locked, the plan's status when it has a plan, and "noplan" for a
// month listed only for its payments or budgets (R4 ADM-07).
const monthStatusSQL = `CASE WHEN ml.month IS NOT NULL THEN 'locked' ELSE COALESCE(bm.status,'noplan') END`

// openMonthsCountSQL counts the months ListMonthPlans marks Draft or
// Published (status 'draft' or 'open'): the unlocked plans, by its own status
// rule (monthStatusSQL). Only a month with a plan can be either, and every
// plan is listed, so it reads the plans alone. The Monthly plans badge is this
// count, so it equals the Draft and Published pills of the list it links to
// (R4-9).
const openMonthsCountSQL = `SELECT COUNT(*) FROM budget_months bm LEFT JOIN month_locks ml ON ml.month=bm.month
		WHERE ` + monthStatusSQL + ` IN ('open','draft')`

// readerOpenMonthsCountSQL is openMonthsCountSQL for a reader who may not
// edit budgets: their list shows no Draft, so their badge counts the
// Published pills alone.
const readerOpenMonthsCountSQL = `SELECT COUNT(*) FROM budget_months bm LEFT JOIN month_locks ml ON ml.month=bm.month
		WHERE ` + monthStatusSQL + `='open'`

// ListMonthPlans lists one page of the months that have a plan, a budget, a
// payment or a lock, newest first from offset, with their budget-versus-actual
// totals, and how many such months there are in all. The totals and the head
// count are the ones Grid shows for the month, worked out in one grouped query
// from the same spend rule (spendRowsSQL) and the same row rule (gridRowRule),
// over the page's months only, so a view's cost does not grow with all of
// history (PERF-07). LockOnly marks a month listed by its lock alone. It also
// returns the offset the page starts at: the last page's when offset is past
// the end (R5-7). It lists Drafts, as a budget editor sees them;
// ListMonthPlansAs chooses.
func (s *Store) ListMonthPlans(ctx context.Context, offset int) ([]MonthPlan, int, int, error) {
	return s.ListMonthPlansAs(ctx, offset, true)
}

// ListMonthPlansAs is ListMonthPlans for a budget editor (drafts) or for a
// reader who may not edit budgets, to whom a Draft month is no budget at all:
// it is listed only for its payments or lock, as "No plan", with no budget.
func (s *Store) ListMonthPlansAs(ctx context.Context, offset int, drafts bool) ([]MonthPlan, int, int, error) {
	var months []string
	rows, err := s.db.QueryContext(ctx, plannedMonthsSQLFor(drafts)+`
		SELECT month FROM planned UNION SELECT month FROM month_locks ORDER BY 1 DESC`)
	if err != nil {
		return nil, 0, 0, err
	}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			rows.Close()
			return nil, 0, 0, err
		}
		months = append(months, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}
	offset = PageOffset(offset, len(months), MonthPlanPageSize) // past the end: the last page (R5-7)
	if offset >= len(months) {
		return nil, len(months), offset, nil
	}
	page := months[offset:min(offset+MonthPlanPageSize, len(months))]
	// The page is a run of consecutive listed months, so it is every listed
	// month from its oldest to its newest.
	first, last := page[len(page)-1], page[0]
	from, _ := monthBounds(first)
	_, to := monthBounds(last)
	plans, err := s.monthPlans(ctx, first, last, from, to, drafts)
	return plans, len(months), offset, err
}

// monthPlansSQL is monthPlans' query for a budget editor (Drafts included).
// Its arguments are the payment range [from, to) and the first and last
// listed month.
var monthPlansSQL = monthPlansSQLFor(true)

// monthPlansSQLFor is monthPlansSQL with or without Drafts. SourceGone marks
// a plan copied from a month that no longer has a budget (a deleted Draft).
func monthPlansSQLFor(drafts bool) string {
	return plannedMonthsSQLFor(drafts) + `,
		head_month(month,head_id,actual) AS (
			SELECT substr(paid_on,1,7), head_id, SUM(amount) FROM (` + spendRowsSQL + `) WHERE paid_on>=? AND paid_on<? GROUP BY 1,2),
		months(month) AS (SELECT month FROM (SELECT month FROM planned UNION SELECT month FROM month_locks) WHERE month>=? AND month<=?),
		figures(month,budget,actual,heads,budgeted) AS (
			SELECT m.month, SUM(COALESCE(b.amount,0)), SUM(COALESCE(hs.actual,0)), COUNT(*), SUM(b.id IS NOT NULL)
			FROM months m CROSS JOIN heads h JOIN projects p ON p.id=h.project_id
			LEFT JOIN ` + visibleBudgets(drafts) + ` b ON b.head_id=h.id AND b.month=m.month
			LEFT JOIN head_month hs ON hs.head_id=h.id AND hs.month=m.month
			WHERE ` + gridRowRule + `
			GROUP BY m.month)
		SELECT m.month,` + monthStatusSQL + `,COALESCE(bm.source_month,''),COALESCE(u.name,''),bm.created_at,ml.locked_at,COALESCE(ml.reason,''),
			pl.month IS NULL,COALESCE(f.budget,0),COALESCE(f.actual,0),COALESCE(f.heads,0),COALESCE(f.budgeted,0),
			bm.source_month IS NOT NULL AND NOT EXISTS(SELECT 1 FROM budget_months sm WHERE sm.month=bm.source_month)
				AND NOT EXISTS(SELECT 1 FROM budgets sb WHERE sb.month=bm.source_month)
		FROM months m
		LEFT JOIN planned pl ON pl.month=m.month
		LEFT JOIN figures f ON f.month=m.month
		LEFT JOIN ` + visiblePlans(drafts) + ` bm ON bm.month=m.month
		LEFT JOIN users u ON u.id=bm.created_by
		LEFT JOIN month_locks ml ON ml.month=m.month
		ORDER BY m.month DESC`
}

// monthPlans is ListMonthPlans' figures for the listed months from first to
// last, whose payments are dated in [from, to).
func (s *Store) monthPlans(ctx context.Context, first, last, from, to string, drafts bool) ([]MonthPlan, error) {
	rows, err := s.db.QueryContext(ctx, monthPlansSQLFor(drafts), from, to, first, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MonthPlan
	for rows.Next() {
		var plan MonthPlan
		var createdAt, lockedAt sql.NullTime
		if err := rows.Scan(&plan.Month, &plan.Status, &plan.SourceMonth, &plan.CreatedByName, &createdAt, &lockedAt, &plan.LockReason,
			&plan.LockOnly, &plan.Budget, &plan.Actual, &plan.HeadCount, &plan.BudgetedHeads, &plan.SourceGone); err != nil {
			return nil, err
		}
		if createdAt.Valid {
			t := createdAt.Time
			plan.CreatedAt = &t
		}
		if lockedAt.Valid {
			t := lockedAt.Time
			plan.Locked = true
			plan.LockedAt = &t
		}
		plan.Variance = plan.Budget - plan.Actual
		if plan.Budget <= 0 && plan.Actual > 0 {
			plan.UsedPercent = "No budget"
		} else if plan.Budget <= 0 || plan.Actual <= 0 {
			plan.UsedPercent = "0%"
		} else {
			plan.UsedPercent = fmt.Sprintf("%.0f%%", (float64(plan.Actual)/float64(plan.Budget))*100)
		}
		out = append(out, plan)
	}
	return out, rows.Err()
}

// The refusals of a lock or unlock that the grid explains in place.
var (
	ErrLockReasonRequired = fmt.Errorf("%w: a reason is required to lock or unlock a month", ErrValidation)
	ErrMonthNotLocked     = fmt.Errorf("%w: the month is not locked", ErrValidation)
	ErrMonthAlreadyLocked = fmt.Errorf("%w: the month is already locked", ErrValidation)
	ErrLockReasonTooLong  = fmt.Errorf("%w: keep the reason within %d characters", ErrValidation, MaxReasonRunes)
)

// checkLockInput refuses a lock or unlock of an invalid month, without a
// reason, or with a reason over the reason limit.
func checkLockInput(month, reason string) error {
	if !validMonth(month) {
		return fmt.Errorf("%w: Choose a valid month, such as 2026-04.", ErrValidation)
	}
	// The same range a budget month may take (V-bud-17): a lock on 1999-12 or
	// a month years ahead is a slip in the year.
	if err := checkBudgetMonth(month, time.Now()); err != nil {
		return err
	}
	if IsBlank(reason) {
		return ErrLockReasonRequired
	}
	if checkLength("reason", reason, MaxReasonRunes) != nil {
		return ErrLockReasonTooLong
	}
	return nil
}

// LockMonth locks a month so no budget or payment in it can change. A reason
// is required, and a month that is already locked is refused
// (ErrMonthAlreadyLocked). Locking never creates a month plan: a month without one is
// listed by its lock alone.
func (s *Store) LockMonth(ctx context.Context, actor User, month, reason string) error {
	reason = CleanLine(reason)
	if err := checkLockInput(month, reason); err != nil {
		return err
	}
	// One transaction: the lock row, the month status and the audit entry are
	// written together or not at all.
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A Draft month's budget is not live yet: it is published, not locked.
	if draft, err := monthIsDraft(ctx, tx, month); err != nil {
		return err
	} else if draft {
		return ErrLockDraftMonth
	}
	// A month already locked keeps its first lock: who, when and why
	// (ADM-12). The grid names that lock in its refusal.
	res, err := tx.ExecContext(ctx, `INSERT INTO month_locks(month,locked_by,reason) VALUES(?,?,?)
		ON CONFLICT(month) DO NOTHING`, month, actor.ID, reason)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrMonthAlreadyLocked
	}
	if _, err := tx.ExecContext(ctx, `UPDATE budget_months SET status='locked', updated_at=CURRENT_TIMESTAMP WHERE month=?`, month); err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "lock", "month_lock", nil, "Locked "+month+": "+reason).withChange(nil, map[string]string{"month": month, "reason": reason})); err != nil {
		return err
	}
	return tx.Commit()
}

// UnlockMonth reopens a locked month. A reason is required, and a month that is
// not locked is refused. Like locking, it never creates a month plan.
func (s *Store) UnlockMonth(ctx context.Context, actor User, month, reason string) error {
	reason = CleanLine(reason)
	if err := checkLockInput(month, reason); err != nil {
		return err
	}
	before := map[string]string{"month": month}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM month_locks WHERE month=?`, month)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrMonthNotLocked
	}
	if _, err := tx.ExecContext(ctx, `UPDATE budget_months SET status='open', updated_at=CURRENT_TIMESTAMP WHERE month=?`, month); err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "unlock", "month_lock", nil, "Unlocked "+month+": "+reason).withChange(before, map[string]string{"reason": reason})); err != nil {
		return err
	}
	return tx.Commit()
}

// isLocked reports whether month is locked, or why it could not tell. Every
// write path uses this rather than IsLocked: a lock that fails to read is not
// an unlocked month.
func isLocked(ctx context.Context, q rowQuerier, month string) (bool, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM month_locks WHERE month=?`, month).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// IsLocked is the display-side answer, where there is nowhere to report an error
// to and a wrong answer only mis-renders a badge. Anything gating a write uses
// isLocked inside the package, or MonthIsLocked from outside it.
func (s *Store) IsLocked(ctx context.Context, month string) bool {
	locked, err := isLocked(ctx, s.db, month)
	if err != nil {
		return false
	}
	return locked
}

// MonthIsLocked is IsLocked for callers that gate a write on the answer and can
// therefore not treat "I could not find out" as "open".
func (s *Store) MonthIsLocked(ctx context.Context, month string) (bool, error) {
	return isLocked(ctx, s.db, month)
}

// MonthLock returns who locked month and why, or ErrNotFound when it is open.
func (s *Store) MonthLock(ctx context.Context, month string) (MonthLock, error) {
	var lock MonthLock
	err := s.db.QueryRowContext(ctx, `SELECT ml.month,ml.locked_by,COALESCE(u.name,''),ml.locked_at,COALESCE(ml.reason,'')
		FROM month_locks ml LEFT JOIN users u ON u.id=ml.locked_by WHERE ml.month=?`, month).
		Scan(&lock.Month, &lock.LockedBy, &lock.ActorName, &lock.LockedAt, &lock.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return lock, ErrNotFound
	}
	return lock, err
}
