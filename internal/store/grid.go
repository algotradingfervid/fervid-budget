// grid.go builds the budget-versus-actual grid for a month and the budget
// report over a range of months.

package store

import (
	"context"
	"errors"
	"fervidbudget/internal/money"
	"fmt"
	"strings"
	"time"
)

// spendRowsSQL is the one spend rule behind every budget-versus-actual figure
// (Grid, ListMonthPlans, HeadMonthFigures): one row (paid_on, head_id, amount)
// per charge to a head, for every month. Callers filter or group it.
//
// A recoverable payment is a deposit, not an expense: it never counts as
// budget actuals. The COALESCE keeps payments with no linked request counting
// as spend. A split statutory payment (CR-03/05) charges its payment_splits
// lines to their heads in place of its own head_id; a statutory payment
// outside the budget has no head and no lines, so it counts nowhere. A voided
// payment charges 0 but still yields a row, which keeps a retired head's row
// in that month's grid.
//
// Filtering the rows by paid_on range (paid_on >= ? AND paid_on < ?) lets
// SQLite push the range into both branches and use idx_payments_paid_on.
const spendRowsSQL = `SELECT py.paid_on AS paid_on, py.head_id AS head_id, CASE WHEN py.voided_at IS NULL THEN py.amount ELSE 0 END AS amount
		FROM payments py LEFT JOIN payment_requests pr ON pr.id=py.request_id
		WHERE py.head_id IS NOT NULL AND COALESCE(pr.treatment,'') <> 'recoverable'
			AND NOT EXISTS(SELECT 1 FROM payment_splits sx WHERE sx.payment_id=py.id)
		UNION ALL
		SELECT py.paid_on, ps.head_id, CASE WHEN py.voided_at IS NULL THEN ps.amount ELSE 0 END
		FROM payment_splits ps JOIN payments py ON py.id=ps.payment_id LEFT JOIN payment_requests pr ON pr.id=py.request_id
		WHERE COALESCE(pr.treatment,'') <> 'recoverable'`

// gridRowRule is which heads get a row in a month's grid, and so count in its
// head total: every open head (head and project both active), plus a retired
// one with a budget or a spend row that month. A locked month's books are
// closed (decision 6, r2c-L05): its open heads are only those that were live
// before it was locked (heads.live_at, set when publishing made a Draft's new
// head live, else created_at); a head made later shows there only with a
// budget or spend in it. It needs heads as h, projects as p, the month's
// budgets row as b, the head's spend that month as hs and the month's lock
// (month_locks, LEFT JOINed) as ml. The grid, its CSV, the reports and the
// Monthly plans figures all read it. datetime() compares the two times in
// UTC however each was written.
//
// A head counts as live at the lock only if it went live strictly before it
// (N7): both times are kept to the second, so a publish in the same second
// as the lock is after it, and the tie always falls the same way.
const gridRowRule = `((h.active=1 AND p.active=1 AND (ml.locked_at IS NULL OR datetime(COALESCE(h.live_at,h.created_at))<datetime(ml.locked_at)))
	OR b.id IS NOT NULL OR hs.head_id IS NOT NULL)`

// Grid builds the budget-versus-actual table for one month ("YYYY-MM"; an
// invalid month means this month): one row per head, grouped by project, with
// totals. Inactive heads appear only when they have a budget or spend that
// month. status and q (a project/head name search) filter the rows and the
// totals. Payments that settle recoverable requests never count as spend. A
// Draft month's budgets are not live, so they read as no budget
// (liveBudgetRule); Draft says so.
func (s *Store) Grid(ctx context.Context, month, status, q string) (GridData, error) {
	return s.grid(ctx, month, status, q, false)
}

// BudgetsGrid is Grid for the Budgets sheet: the month's plan alone, every
// head with a budget row in month (a Draft's too, so it can be edited before
// publishing), and no head outside the plan. The variance grid (Grid) keeps
// every head, since spend can land anywhere.
func (s *Store) BudgetsGrid(ctx context.Context, month string) (GridData, error) {
	return s.grid(ctx, month, "", "", true)
}

// grid is Grid, or with plan set BudgetsGrid: a Draft month's budgets count
// and only the heads in the month's plan are listed.
func (s *Store) grid(ctx context.Context, month, status, q string, plan bool) (GridData, error) {
	if !validMonth(month) {
		month = time.Now().Format("2006-01")
	}
	from, to := monthBounds(month)
	budgetRule, rowRule := liveBudgetRule("b"), gridRowRule
	if plan {
		budgetRule, rowRule = "1", "b.id IS NOT NULL"
	}
	rows, err := s.db.QueryContext(ctx, `WITH spend AS (`+spendRowsSQL+`),
		head_spend AS (SELECT head_id, SUM(amount) AS actual FROM spend WHERE paid_on>=? AND paid_on<? GROUP BY head_id)
		SELECT p.id,p.name,h.id,h.name,`+openMasterSQL("h")+`,`+openMasterSQL("p")+`,COALESCE(h.due_day,''),COALESCE(b.amount,0),COALESCE(hs.actual,0)
		FROM heads h JOIN projects p ON p.id=h.project_id
		LEFT JOIN budgets b ON b.head_id=h.id AND b.month=? AND `+budgetRule+`
		LEFT JOIN head_spend hs ON hs.head_id=h.id
		LEFT JOIN month_locks ml ON ml.month=?
		WHERE `+rowRule+`
		ORDER BY p.sort_order,p.name,h.sort_order,h.name`, from, to, month, month)
	if err != nil {
		return GridData{}, err
	}
	defer rows.Close()
	g := GridData{Month: month, Filtered: strings.TrimSpace(q) != "" || (status != "" && status != "all"), ScopeLabel: "Company total"}
	if g.Filtered {
		g.ScopeLabel = "Filtered subtotal"
	}
	// A lock that fails to read is an error, not an open month: the grid's
	// lock badge and its lock and unlock buttons follow this answer.
	lock, err := s.MonthLock(ctx, month)
	switch {
	case err == nil:
		g.Locked, g.Lock = true, lock
	case !errors.Is(err, ErrNotFound):
		return g, err
	}
	if g.Draft, err = monthIsDraft(ctx, s.db, month); err != nil {
		return g, err
	}
	groupAt := map[int64]int{} // project id -> index in g.Groups
	// The search collapses runs of spaces, and matches the "Project / Head"
	// label as the screens print it as well as "Project Head" (V-bud-21).
	q = strings.Join(strings.Fields(strings.ToLower(q)), " ")
	for rows.Next() {
		var r GridRow
		var headActive, projectActive int
		if err := rows.Scan(&r.ProjectID, &r.Project, &r.HeadID, &r.Head, &headActive, &projectActive, &r.DueDay, &r.Budget, &r.Actual); err != nil {
			return g, err
		}
		r.Active = headActive == 1 && projectActive == 1
		r.Variance = r.Budget - r.Actual
		r.VariancePercent = money.Percent(r.Variance, r.Budget)
		r.Status = statusFor(r.Budget, r.Actual)
		if status != "" && status != "all" && r.Status != status {
			continue
		}
		if q != "" {
			project, head := strings.Join(strings.Fields(strings.ToLower(r.Project)), " "), strings.Join(strings.Fields(strings.ToLower(r.Head)), " ")
			if !strings.Contains(project+" "+head, q) && !strings.Contains(project+" / "+head, q) {
				continue
			}
		}
		g.Rows = append(g.Rows, r)
		switch r.Status {
		case "over":
			g.Over++
		case "unbudgeted":
			g.Unbudgeted++
		case "under":
			g.Under++
		case "on-track":
			g.OnTrack++
		case "not-paid":
			g.NotPaid++
		case "no-activity":
			g.NoActivity++
		}
		i, ok := groupAt[r.ProjectID]
		if !ok {
			i = len(g.Groups)
			groupAt[r.ProjectID] = i
			g.Groups = append(g.Groups, GridGroup{ProjectID: r.ProjectID, Project: r.Project, Total: ProjectTotal{ProjectID: r.ProjectID, Project: r.Project}})
		}
		g.Groups[i].Rows = append(g.Groups[i].Rows, r)
		g.Groups[i].Total.add(r.Budget, r.Actual)
		g.Total.add(r.Budget, r.Actual)
	}
	// Projects lists each group's total, in the same order, for the report.
	for _, grp := range g.Groups {
		g.Projects = append(g.Projects, grp.Total)
	}
	g.Total.Project = g.ScopeLabel
	g.Total.add(0, 0) // fills Variance for an empty grid too
	return g, rows.Err()
}

// Report returns the budget report from fromMonth to toMonth (at most 120
// months). mode "projects" gives one row per project per month, "monthly" one
// row per month, and anything else one row per head per month.
func (s *Store) Report(ctx context.Context, fromMonth, toMonth, mode string) ([]ReportRow, error) {
	if !validMonth(fromMonth) {
		fromMonth = time.Now().Format("2006-01")
	}
	if !validMonth(toMonth) {
		toMonth = fromMonth
	}
	months, err := monthRange(fromMonth, toMonth)
	if err != nil {
		return nil, err
	}
	var out []ReportRow
	for _, month := range months {
		grid, err := s.Grid(ctx, month, "", "")
		if err != nil {
			return nil, err
		}
		switch mode {
		case "projects":
			for _, pt := range grid.Projects {
				out = append(out, ReportRow{Period: month, ProjectID: pt.ProjectID, Project: pt.Project, Budget: pt.Budget, Actual: pt.Actual, Variance: pt.Variance, VariancePercent: pt.VariancePercent})
			}
		case "monthly":
			out = append(out, ReportRow{Period: month, Budget: grid.Total.Budget, Actual: grid.Total.Actual, Variance: grid.Total.Variance, VariancePercent: grid.Total.VariancePercent})
		default:
			for _, row := range grid.Rows {
				out = append(out, ReportRow{Period: month, ProjectID: row.ProjectID, HeadID: row.HeadID, Project: row.Project, Head: row.Head, Budget: row.Budget, Actual: row.Actual, Variance: row.Variance, VariancePercent: row.VariancePercent})
			}
		}
	}
	return out, nil
}

// monthBounds returns the paid_on range [from, to) that holds the dates of
// month ("YYYY-MM"): from is the month itself and to the month after it. Every
// "YYYY-MM-DD" date in the month sorts inside the range and no other does.
func monthBounds(month string) (from, to string) {
	start, err := time.Parse("2006-01", month)
	if err != nil {
		return month, month
	}
	return month, start.AddDate(0, 1, 0).Format("2006-01")
}

// monthRange lists the months from one "YYYY-MM" to another, inclusive, in
// either order.
func monthRange(from, to string) ([]string, error) {
	start, err := time.Parse("2006-01", from)
	if err != nil {
		return nil, err
	}
	end, err := time.Parse("2006-01", to)
	if err != nil {
		return nil, err
	}
	if end.Before(start) {
		start, end = end, start
	}
	if (end.Year()-start.Year())*12+int(end.Month()-start.Month()) >= 120 {
		return nil, fmt.Errorf("%w: Choose a report range of 120 months or fewer.", ErrValidation)
	}
	var months []string
	for cur := start; !cur.After(end); cur = cur.AddDate(0, 1, 0) {
		months = append(months, cur.Format("2006-01"))
	}
	return months, nil
}

// add counts one more row's budget and actual into the total and keeps the
// variance in step.
func (t *ProjectTotal) add(budget, actual int64) {
	t.Budget += budget
	t.Actual += actual
	t.Variance = t.Budget - t.Actual
	t.VariancePercent = money.Percent(t.Variance, t.Budget)
}

// statusFor names a grid row's state from its budget and actual.
func statusFor(budget, actual int64) string {
	switch {
	case budget == 0 && actual == 0:
		return "no-activity"
	case actual == 0:
		return "not-paid"
	case budget == 0 && actual > 0:
		return "unbudgeted"
	case budget > 0 && actual > budget:
		return "over"
	case budget > 0 && actual == budget:
		return "on-track"
	default:
		return "under"
	}
}
