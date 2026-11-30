package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// recovTestMetrics keeps the tiles of a RecoverableDashboard result.
func recovTestMetrics(d RecoverableSummary, err error) (RecoverableMetrics, error) {
	return d.Metrics, err
}

// recovTestRollups reads one roll-up ("category" or "counterparty") from
// RecoverableDashboard.
func recovTestRollups(ctx context.Context, s *Store, by string, asOf time.Time, v RecoverableViewer) ([]RecoverableRollup, error) {
	d, err := s.RecoverableDashboard(ctx, asOf, v)
	if by == "category" {
		return d.ByCategory, err
	}
	return d.ByCounterparty, err
}

// QUA-04: the counterparty is free text, and the list's counterparty filter
// ignores ASCII case. The roll-up must group the same way, so one row stands for
// every request its link lists, with the same count and total.
func TestR4RecovCounterpartyRollupIgnoresCase(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	asOf := time.Date(2026, 7, 25, 0, 0, 0, 0, time.UTC)
	for i, cp := range []string{"Pune Municipal Corp", "PUNE MUNICIPAL CORP", "PUNE MUNICIPAL CORP"} {
		amount := int64(i+1) * 100000
		id := seedRecoverableRequestOnly(t, s, actor, headID, 0, fmt.Sprintf("PR-2026-%06d", 901+i), "completed", "emd", cp, "2026-12-31", amount, false)
		payRecoverable(t, s, actor, headID, id, "2026-03-01", amount)
	}
	// A different counterparty stays its own row.
	other := seedRecoverableRequestOnly(t, s, actor, headID, 0, "PR-2026-000909", "completed", "emd", "Ridge Metro", "2026-12-31", 50000, false)
	payRecoverable(t, s, actor, headID, other, "2026-03-01", 50000)

	d, err := s.RecoverableDashboard(ctx, asOf, RecoverableViewerAll())
	if err != nil {
		t.Fatal(err)
	}
	if len(d.ByCounterparty) != 2 {
		t.Fatalf("counterparty rows = %+v, want 2 (one for Pune Municipal Corp in any case, one for Ridge Metro)", d.ByCounterparty)
	}
	pune := d.ByCounterparty[0]
	if !strings.EqualFold(pune.Label, "Pune Municipal Corp") || pune.Count != 3 || pune.Outstanding != 600000 {
		t.Fatalf("Pune row = %+v, want 3 items totalling 600000", pune)
	}
	page, err := s.RecoverableReportPage(ctx, RecoverableReportOptions{Counterparty: pune.Label, Ageing: "outstanding", AsOf: asOf, Viewer: RecoverableViewerAll(), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != pune.Count || page.Outstanding != pune.Outstanding {
		t.Fatalf("the row's link lists %d items totalling %d, the row says %d totalling %d", page.Total, page.Outstanding, pune.Count, pune.Outstanding)
	}
	if ridge := d.ByCounterparty[1]; ridge.Label != "Ridge Metro" || ridge.Count != 1 || ridge.Outstanding != 50000 {
		t.Fatalf("Ridge Metro row = %+v, want 1 item of 50000", ridge)
	}
	// The tiles and the category roll-up cover the same four rows.
	if d.Metrics.OutstandingCount != 4 || d.Metrics.OutstandingAmount != 650000 {
		t.Fatalf("tiles = %+v, want 4 rows totalling 650000", d.Metrics)
	}
	if len(d.ByCategory) != 1 || d.ByCategory[0].Count != 4 || d.ByCategory[0].Outstanding != 650000 {
		t.Fatalf("category rows = %+v, want one EMD row of 4 totalling 650000", d.ByCategory)
	}
}

// PERF-06: the dashboard works out each request's balance once. The plan
// materialises the per-request rows a single time and reads them for the
// tiles and both roll-ups, rather than summing the payments three times.
func TestR4RecovDashboardSumsPaymentsOnce(t *testing.T) {
	s := newTestStore(t)
	q, args := recoverableDashboardQuery(RecoverableViewerAll(), "2026-07-25")
	if n := strings.Count(q, "FROM payment_requests rq CROSS JOIN payments pay"); n != 1 {
		t.Fatalf("the dashboard query sums the payments %d times, want once", n)
	}
	plan := queryPlan(t, s, q, args)
	if n := strings.Count(plan, "MATERIALIZE b"); n != 1 {
		t.Fatalf("the per-request rows are materialised %d times, want once:\n%s", n, plan)
	}
	if n := strings.Count(plan, "SCAN b"); n != 3 {
		t.Fatalf("the tiles and two roll-ups read the per-request rows %d times, want 3:\n%s", n, plan)
	}
}
