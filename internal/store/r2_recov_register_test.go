package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// QUA-09: the register list comes a page at a time, and its count and
// outstanding total cover the whole filter, not the rows on the page.
func TestR2RecovReportPageIsBoundedWithWholeFilterTotals(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	var want int64
	for i := 1; i <= 5; i++ {
		amount := int64(i) * 10000
		code := "emd"
		if i == 5 {
			code = "pbg"
		}
		id := seedRecoverableRequestOnly(t, s, actor, headID, 0, fmt.Sprintf("PR-2026-%06d", 700+i), "completed", code, "Ridge Metro", "2027-01-15", amount, false)
		payRecoverable(t, s, actor, headID, id, "2026-07-05", amount)
		want += amount
	}
	opts := RecoverableReportOptions{AsOf: time.Date(2026, 7, 25, 0, 0, 0, 0, time.UTC), Viewer: RecoverableViewerAll(), Order: "number", Limit: 2}

	first, err := s.RecoverableReportPage(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Rows) != 2 || first.Total != 5 || first.Outstanding != want || !first.Truncated {
		t.Fatalf("first page = %d rows, total %d, outstanding %d, truncated %v; want 2 rows of 5, %d, truncated",
			len(first.Rows), first.Total, first.Outstanding, first.Truncated, want)
	}
	opts.Offset = 4
	last, err := s.RecoverableReportPage(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Rows) != 1 || last.Rows[0].Number != "PR-2026-000705" || last.Truncated || last.Outstanding != want {
		t.Fatalf("last page = %+v", last)
	}
	// The totals follow the filter.
	opts.Offset, opts.CategoryID = 0, recoverableCategoryID(t, s, "pbg")
	pbg, err := s.RecoverableReportPage(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if pbg.Total != 1 || pbg.Outstanding != 50000 || pbg.Truncated {
		t.Fatalf("filtered page = total %d, outstanding %d, truncated %v; want 1, 50000, false", pbg.Total, pbg.Outstanding, pbg.Truncated)
	}
}

// PERF-04: the detail page reads its one register row by request id, and the
// row is the one the list shows.
func TestR2RecovReportReadsOneRequestByID(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	asOf := time.Date(2026, 7, 25, 0, 0, 0, 0, time.UTC)
	// PR-2026-000801 is a prefix of PR-2026-0008011, which a search by number
	// would also match.
	want := seedRecoverableRequestOnly(t, s, actor, headID, 0, "PR-2026-000801", "completed", "emd", "Coastal Power", "2026-06-30", 200000, false)
	payRecoverable(t, s, actor, headID, want, "2026-02-12", 200000)
	other := seedRecoverableRequestOnly(t, s, actor, headID, 0, "PR-2026-0008011", "completed", "emd", "Coastal Power", "2027-06-30", 90000, false)
	payRecoverable(t, s, actor, headID, other, "2026-02-12", 90000)

	rows, err := s.RecoverableReport(ctx, RecoverableReportOptions{RequestID: want, AsOf: asOf, Viewer: RecoverableViewerAll()})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].RequestID != want || rows[0].Amount != 200000 || !rows[0].Overdue {
		t.Fatalf("rows for request %d = %+v", want, rows)
	}
	// The scope still applies: a viewer who cannot see the request gets nothing.
	none, err := s.RecoverableReport(ctx, RecoverableReportOptions{RequestID: want, AsOf: asOf, Viewer: RecoverableViewer{Scope: ScopeOwn, ViewerID: actor.ID + 1000}})
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Fatalf("a viewer outside the scope read %d rows", len(none))
	}

	q, args := recoverableReportQuery(RecoverableReportOptions{RequestID: want, AsOf: asOf, Viewer: RecoverableViewerAll()})
	if plan := queryPlan(t, s, q, args); !strings.Contains(plan, "SEARCH pr USING INTEGER PRIMARY KEY") {
		t.Errorf("the one-row read does not look the request up by id:\n%s", plan)
	}
}

// PERF-04: the dashboard tiles come from one SQL aggregate, which returns a
// single row however many recoverables match, and RecoverableDashboard reports
// exactly that row (not a Go loop over every register row). Since R4 PERF-06
// the same query also carries the roll-up rows, one per group.
func TestR2RecovTilesAreOneSQLAggregate(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	asOf := time.Date(2026, 7, 25, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= 4; i++ {
		id := seedRecoverableRequestOnly(t, s, actor, headID, 0, fmt.Sprintf("PR-2026-%06d", 950+i), "completed", "emd", "Ridge Metro", "2026-06-30", int64(i)*10000, false)
		payRecoverable(t, s, actor, headID, id, "2026-03-01", int64(i)*10000)
	}
	q, args := recoverableDashboardQuery(RecoverableViewerAll(), asOf.Format("2006-01-02"))
	rows, err := s.DB().QueryContext(ctx, q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []RecoverableMetrics
	all := 0
	for rows.Next() {
		var kind int
		var label, detail, oldest, back string
		var m RecoverableMetrics
		if err := rows.Scan(&kind, &label, &detail, &m.OutstandingCount, &m.OutstandingAmount, &m.OverdueAmount, &m.OverdueCount, &m.DueIn30Amount, &m.DueIn30Count, &oldest, &back); err != nil {
			t.Fatal(err)
		}
		all++
		if kind == 0 {
			got = append(got, m)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || all != 3 {
		t.Fatalf("the dashboard query returned %d tile rows and %d rows in all for 4 recoverables in one category and one counterparty, want one tile row and 3 rows", len(got), all)
	}
	m, err := recovTestMetrics(s.RecoverableDashboard(ctx, asOf, RecoverableViewerAll()))
	if err != nil {
		t.Fatal(err)
	}
	m.PaidThisMonthAmount, m.PaidThisMonthCount = 0, 0
	if m != got[0] || m.OutstandingCount != 4 || m.OverdueAmount != 100000 {
		t.Fatalf("RecoverableDashboard metrics = %+v, aggregate row = %+v", m, got[0])
	}
}

// PERF-04: the dashboard tiles total the register in SQL. They must still
// equal the list's whole-filter totals for every tile the list links to.
func TestR2RecovMetricsEqualTheListTheyLinkTo(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	asOf := time.Date(2026, 7, 25, 0, 0, 0, 0, time.UTC)
	seed := func(n int, expected string, amount, paid, recovered int64) {
		id := seedRecoverableRequestOnly(t, s, actor, headID, 0, fmt.Sprintf("PR-2026-%06d", 900+n), "completed", "emd", "Ridge Metro", expected, amount, false)
		if paid > 0 {
			payRecoverable(t, s, actor, headID, id, "2026-03-01", paid)
		}
		if recovered > 0 {
			if _, err := s.DB().ExecContext(ctx, `INSERT INTO recovery_events(request_id,kind,amount,occurred_on,reference,note,actor_id,actor_name,token) VALUES(?,?,?,?,?,?,?,?,?)`,
				id, "return", recovered, "2026-04-01", "UTR1", "", actor.ID, actor.Name, fmt.Sprintf("r2recov-%d", n)); err != nil {
				t.Fatal(err)
			}
		}
	}
	seed(1, "2026-06-30", 200000, 200000, 0)     // overdue
	seed(2, "2026-07-25", 100000, 100000, 40000) // due today, part recovered
	seed(3, "2026-08-24", 70000, 70000, 0)       // due in exactly 30 days
	seed(4, "2026-08-25", 50000, 50000, 0)       // due in 31 days
	seed(5, "", 30000, 30000, 0)                 // no fixed date
	seed(6, "2026-01-01", 80000, 80000, 80000)   // reconciled
	seed(7, "2026-01-01", 60000, 0, 0)           // not yet paid

	m, err := recovTestMetrics(s.RecoverableDashboard(ctx, asOf, RecoverableViewerAll()))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		ageing string
		count  int
		amount int64
	}{
		{"outstanding", m.OutstandingCount, m.OutstandingAmount},
		{"overdue", m.OverdueCount, m.OverdueAmount},
		{"due30", m.DueIn30Count, m.DueIn30Amount},
	} {
		page, err := s.RecoverableReportPage(ctx, RecoverableReportOptions{Ageing: c.ageing, AsOf: asOf, Viewer: RecoverableViewerAll()})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != c.count || page.Outstanding != c.amount {
			t.Errorf("%s tile = %d / %d, list = %d / %d", c.ageing, c.count, c.amount, page.Total, page.Outstanding)
		}
	}
	if m.OutstandingCount != 5 || m.OutstandingAmount != 410000 || m.OverdueCount != 1 || m.DueIn30Count != 2 || m.DueIn30Amount != 130000 {
		t.Fatalf("metrics = %+v", m)
	}
}
