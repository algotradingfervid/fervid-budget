package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// PERF-07: /months lists a page of months, and works out the figures for
// those months only. Every page's figures are the ones Grid shows, the pages
// together list exactly the months the old unpaged query listed (oldMonths),
// and the totals count every month.
func TestPerf2MonthPlansPageMatchesGridAndOldMonths(t *testing.T) {
	s := figuresFixture(t)
	ctx := context.Background()
	u := seedUser(t, s, "perf2-months@example.com", "Perf2 Months", "admin")
	head := seedHead(t, s, "History", "Old rent")
	// 30 more months of payments, so there are two pages.
	for i := 0; i < 30; i++ {
		month := fmt.Sprintf("%04d-%02d", 2022+i/12, i%12+1)
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`,
			head, month+"-15", int64(100*(i+1)), "Payee", u.ID); err != nil {
			t.Fatal(err)
		}
	}
	want := oldMonths(t, s)
	if len(want) <= MonthPlanPageSize {
		t.Fatalf("fixture lists %d months, want more than a page", len(want))
	}
	var listed []string
	for offset := 0; offset < len(want); offset += MonthPlanPageSize {
		plans, total, _, err := s.ListMonthPlans(ctx, offset)
		if err != nil {
			t.Fatal(err)
		}
		if total != len(want) || len(plans) != min(MonthPlanPageSize, len(want)-offset) {
			t.Fatalf("offset %d: %d plans of %d, want %d of %d", offset, len(plans), total, min(MonthPlanPageSize, len(want)-offset), len(want))
		}
		for _, p := range plans {
			listed = append(listed, p.Month)
			grid, err := s.Grid(ctx, p.Month, "", "")
			if err != nil {
				t.Fatal(err)
			}
			if p.Budget != grid.Total.Budget || p.Actual != grid.Total.Actual || p.HeadCount != len(grid.Rows) {
				t.Errorf("%s plan %d %d heads %d; grid %d %d heads %d", p.Month, p.Budget, p.Actual, p.HeadCount, grid.Total.Budget, grid.Total.Actual, len(grid.Rows))
			}
		}
	}
	if strings.Join(listed, " ") != strings.Join(want, " ") {
		t.Fatalf("pages list\n%v\nwant\n%v", listed, want)
	}
	// Past the end: the last page (ruling R5-7), the total still right.
	lastPage := (len(want) - 1) / MonthPlanPageSize * MonthPlanPageSize
	if plans, total, _, err := s.ListMonthPlans(ctx, len(want)); err != nil || len(plans) != len(want)-lastPage || total != len(want) ||
		plans[0].Month != want[lastPage] {
		t.Fatalf("past the end: %d plans, total %d, %v; want the last page's %d from %s", len(plans), total, err, len(want)-lastPage, want[lastPage])
	}
}

// The figures query (monthPlansSQL, as ListMonthPlans runs it) reads
// payments through idx_payments_paid_on over the page's range, never every
// payment; the month list seeks the index.
func TestPerf2MonthPlansReadOnlyThePagesPayments(t *testing.T) {
	s := figuresFixture(t)
	for name, q := range map[string]struct {
		sql  string
		args []any
	}{
		"month list": {plannedMonthsSQL + ` SELECT month FROM planned`, nil},
		"figures":    {monthPlansSQL, []any{"2026-01", "2026-03", "2026-01", "2026-02"}},
	} {
		plan := strings.Join(vendQueryPlan(t, s, q.sql, q.args...), "\n")
		if strings.Contains(plan, "SCAN py") || strings.Contains(plan, "SCAN payments") ||
			(name == "figures" && strings.Count(plan, "idx_payments_paid_on (paid_on>? AND paid_on<?)") < 2) {
			t.Errorf("%s reads more than the page's payments:\n%s", name, plan)
		}
	}
}
