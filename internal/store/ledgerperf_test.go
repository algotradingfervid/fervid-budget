package store

import (
	"context"
	"strings"
	"testing"
)

// ledgerperfPlan returns SQLite's EXPLAIN QUERY PLAN for query, one detail
// per line.
func ledgerperfPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plan, "\n")
}

// R3-8 (PERF-02): every paid_on-ranged payment query reads idx_payments_paid_on,
// never idx_payments_voided, whose NULLs cover every live payment, so a month's
// rows are read without walking the whole ledger. The app runs no ANALYZE, so
// the plan here is the plan in production. want counts the payments reads
// that must use idx_payments_paid_on (two for the vendor CTE's two branches);
// 0 marks a one-head query, which reads idx_payments_head_paid_on instead.
func TestLedgerperfMonthQueriesUseThePaidOnIndex(t *testing.T) {
	s := newTestStore(t)
	ledger := func(opts PaymentListOptions) (string, []any) {
		clause, args := paymentWhere(opts)
		return paymentSelect + clause + paymentListOrder, append(args, 300, 0)
	}
	count := func(opts PaymentListOptions) (string, []any) {
		clause, args := paymentWhere(opts)
		return paymentCountSelect + clause, args
	}
	shareCount := func(opts PaymentListOptions) (string, []any) {
		clause, args := paymentWhere(opts)
		return paymentShareCountSelect + clause, append([]any{opts.HeadID, opts.HeadID, opts.ProjectID, opts.ProjectID}, args...)
	}
	recoverScope, recoverArgs := recoverableScope(RecoverableViewer{Scope: ScopeAll})
	type query struct {
		name string
		sql  string
		args []any
		want int
	}
	var cases []query
	add := func(name string, want int, sql string, args []any) {
		cases = append(cases, query{name, sql, args, want})
	}
	month := PaymentListOptions{Month: "2026-06", Scope: ScopeAll, RequestScope: ScopeAll}
	sql, args := ledger(month)
	add("ledger month list", 1, sql, args)
	sql, args = count(month)
	add("ledger month count", 1, sql, args)
	sql, args = ledger(PaymentListOptions{Month: "2026-06", Scope: ScopeAll, RequestScope: ScopeAll, ExcludeRecoverable: true, Limit: 10})
	add("grid latest payments panel", 1, sql, args)
	drill := PaymentListOptions{Month: "2017-01", ToMonth: "2026-12", HeadID: 7, ProjectID: 3, Scope: ScopeAll, RequestScope: ScopeAll, ExcludeRecoverable: true}
	sql, args = ledger(drill)
	add("head drill-down list", 0, sql, args)
	sql, args = shareCount(drill)
	add("head drill-down count", 0, sql, args)
	add("recoverables paid this month", 1, recoverablePaidInMonthSQL+recoverScope, append([]any{"2026-11-01", "2026-12-01"}, recoverArgs...))
	add("vendor paid this year", 2, `WITH `+vendorPaidCTE("1")+`SELECT * FROM vendor_paid`, []any{"2026-01-01", "2027-01-01", "2026-01-01", "2027-01-01"})
	add("statutory deduction totals", 1, deductionTotalsSQL, []any{"2026-04-01", "2026-12-01"})
	add("statutory deduction detail", 1, deductionDetailSQL("1"), []any{"tds", "2026-06-01", "2026-07-01"})
	for _, c := range cases {
		plan := ledgerperfPlan(t, s, c.sql, c.args...)
		if strings.Contains(plan, "idx_payments_voided") || strings.Count(plan, "idx_payments_paid_on") < c.want {
			t.Errorf("%s does not read idx_payments_paid_on (want %d):\n%s", c.name, c.want, plan)
		}
		// PERF-04: a head's payments over a period are read from the head,
		// never by walking every head's payments in the period.
		if c.want == 0 && (!strings.Contains(plan, "idx_payments_head_paid_on (head_id=? AND paid_on>? AND paid_on<?)") || strings.Contains(plan, "SCAN py")) {
			t.Errorf("%s does not read idx_payments_head_paid_on:\n%s", c.name, plan)
		}
	}
}

// PERF-04: one ranged ledger query spans every month from Month to ToMonth,
// and a head-filtered page counts and totals the whole filter in SQL, a split
// payment adding only its share of the head.
func TestLedgerperfRangedHeadPageCountsTheWholeFilter(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, head := seedActorAndHead(t, s)
	var project int64
	if err := s.DB().QueryRow(`SELECT project_id FROM heads WHERE id=?`, head).Scan(&project); err != nil {
		t.Fatal(err)
	}
	other, err := s.UpsertHead(ctx, 0, project, "Power", "6", true, 2)
	if err != nil {
		t.Fatal(err)
	}
	pay := func(headID int64, paidOn string, amount int64) int64 {
		t.Helper()
		res, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`, headID, paidOn, amount, "Payee", actor.ID)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	pay(head, "2025-12-31", 1_000_000) // before the range
	pay(head, "2026-01-02", 1000)
	pay(head, "2026-02-15", 2000)
	pay(head, "2026-03-31", 3000)
	pay(head, "2026-04-01", 2_000_000)  // after the range
	pay(other, "2026-02-01", 3_000_000) // another head
	split := pay(other, "2026-02-20", 50000)
	for _, line := range [][2]int64{{head, 4000}, {other, 46000}} {
		if _, err := s.DB().Exec(`INSERT INTO payment_splits(payment_id,head_id,amount) VALUES(?,?,?)`, split, line[0], line[1]); err != nil {
			t.Fatal(err)
		}
	}
	opts := PaymentListOptions{Month: "2026-01", ToMonth: "2026-03", HeadID: head, ProjectID: project, Scope: ScopeAll, RequestScope: ScopeAll, Limit: 2}
	page, err := s.ListPaymentsPage(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 4 || page.ActiveTotal != 1000+2000+3000+4000 || len(page.Payments) != 2 || !page.Truncated {
		t.Fatalf("page = total %d, active %d, %d rows, truncated %v; want 4, 10000, 2 rows, truncated", page.Total, page.ActiveTotal, len(page.Payments), page.Truncated)
	}
	if page.Payments[0].PaidOn != "2026-03-31" || page.Payments[1].Amount != 4000 {
		t.Errorf("first page = %s/%d, %s/%d; want the newest first and the split's share", page.Payments[0].PaidOn, page.Payments[0].Amount, page.Payments[1].PaidOn, page.Payments[1].Amount)
	}
	opts.Offset = 2
	rest, err := s.ListPaymentsPage(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest.Payments) != 2 || rest.Truncated || rest.Payments[1].PaidOn != "2026-01-02" {
		t.Errorf("second page = %+v", rest)
	}
	// An offset past the end shows the last page, not an empty one.
	opts.Offset = 99
	last, err := s.ListPaymentsPage(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if last.Offset != 2 || len(last.Payments) != 2 || last.Truncated || last.Total != 4 {
		t.Errorf("offset past the end = offset %d, %d rows, truncated %v, total %d; want offset 2, 2 rows", last.Offset, len(last.Payments), last.Truncated, last.Total)
	}
	// Positive control: without ToMonth the same filter is one month.
	one, err := s.ListPaymentsPage(ctx, PaymentListOptions{Month: "2026-02", HeadID: head, ProjectID: project, Scope: ScopeAll, RequestScope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if one.Total != 2 || one.ActiveTotal != 6000 {
		t.Errorf("one month = %d payments, %d; want 2, 6000", one.Total, one.ActiveTotal)
	}
	// The unfiltered ledger still totals whole payments.
	all, err := s.ListPaymentsPage(ctx, PaymentListOptions{Month: "2026-02", Scope: ScopeAll, RequestScope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 3 || all.ActiveTotal != 2000+3_000_000+50000 {
		t.Errorf("ledger month = %d payments, %d; want 3, 3052000", all.Total, all.ActiveTotal)
	}
}
