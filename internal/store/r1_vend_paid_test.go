package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// R1-11: the vendor list's "Paid this year" and the vendor's Payments tab
// decide which payments are the vendor's by one rule: the stored link
// (payments.vendor_id). A payment whose payee text names the vendor but
// carries no link is the vendor's on neither screen (leak fix d-L04), so the
// two screens show the same total and the same rows.
func TestR1VendPaidThisYearEqualsThePaymentsTab(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	actor, headID := seedActorAndHead(t, s)
	today := time.Now().Format("2006-01-02")

	vendorID := seedVendorNamed(t, s, "Coastal Power Systems")
	otherID := seedVendorNamed(t, s, "Coastal Power")
	insert := func(vendor any, payee, paidOn string, amount int64) int64 {
		t.Helper()
		res, err := s.DB().ExecContext(ctx, `INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,entered_by)
			VALUES(?,?,?,?,?,?)`, headID, vendor, paidOn, amount, payee, actor.ID)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	linked := insert(vendorID, "Coastal Power", today, 300000)               // the id decides, not the snapshot
	byName := insert(nil, "  coastal power systems ", today, 120000)         // payee text alone: not the vendor's
	insert(otherID, "Coastal Power Systems", today, 555555)                  // another vendor's linked payment
	prior := insert(vendorID, "Coastal Power Systems", "2019-04-15", 111111) // a different year
	voided := insert(vendorID, "Coastal Power Systems", today, 777777)       // voided
	if _, err := s.DB().ExecContext(ctx, `UPDATE payments SET voided_at=CURRENT_TIMESTAMP, voided_by=?, void_reason='dup' WHERE id=?`, actor.ID, voided); err != nil {
		t.Fatal(err)
	}

	rows, err := s.ListVendors(ctx, VendorListOptions{}, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	listTotal := vendorByName(t, rows, "Coastal Power Systems").PaidThisYear

	vendor, err := s.Vendor(ctx, vendorID, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	tab, err := s.VendorPayments(ctx, vendor, ScopeAll, ScopeAll, actor.ID, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var tabTotal int64
	seen := map[int64]bool{}
	for _, p := range tab {
		seen[p.ID] = true
		if p.VoidedAt == nil && p.PaidOn[:4] == today[:4] {
			tabTotal += p.Amount
		}
	}
	if !seen[linked] || !seen[prior] || !seen[voided] || seen[byName] || len(tab) != 3 {
		t.Fatalf("Payments tab rows %v: want the linked %d, prior-year %d and voided %d payments, never the payee-text payment %d", seen, linked, prior, voided, byName)
	}
	if listTotal != 300000 || tabTotal != listTotal {
		t.Fatalf("list PaidThisYear = %d, Payments tab this-year total = %d; want both 300000", listTotal, tabTotal)
	}
}

// The Payments tab keeps the viewer's payment data scope: "own" sees only the
// payments they entered, and no scope sees nothing.
func TestR1VendPaymentsTabKeepsTheDataScope(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	actor, headID := seedActorAndHead(t, s)
	other := seedUser(t, s, "other@example.com", "Other", "data_entry")
	today := time.Now().Format("2006-01-02")
	vendorID := seedVendorNamed(t, s, "Coastal Power Systems")
	for _, by := range []int64{actor.ID, other.ID} {
		if _, err := s.DB().ExecContext(ctx, `INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,entered_by)
			VALUES(?,?,?,?,?,?)`, headID, vendorID, today, 1000, "x", by); err != nil {
			t.Fatal(err)
		}
	}
	vendor, err := s.Vendor(ctx, vendorID, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		scope string
		want  int
	}{{ScopeAll, 2}, {"own", 1}, {"assigned", 1}, {"", 0}} {
		got, err := s.VendorPayments(ctx, vendor, tc.scope, ScopeAll, other.ID, 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != tc.want {
			t.Fatalf("scope %q: %d rows, want %d", tc.scope, len(got), tc.want)
		}
		for _, p := range got {
			if tc.scope != ScopeAll && p.EnteredBy != other.ID {
				t.Fatalf("scope %q leaked payment %d entered by %d", tc.scope, p.ID, p.EnteredBy)
			}
		}
	}
}

// seedLargeLedger plants vendors and payments in bulk: two thirds linked by
// vendor_id, one third carrying only a payee name (which no vendor total
// counts), spread over two years.
func seedLargeLedger(tb *testing.T, s *Store, vendors, payments int) {
	tb.Helper()
	ctx := context.Background()
	actor := seedUser(tb, s, "bulk@example.com", "Bulk", "admin")
	headID := seedHead(tb, s, "Operations", "Rent")
	tx, err := s.DB().BeginTx(ctx, nil)
	if err != nil {
		tb.Fatal(err)
	}
	defer tx.Rollback()
	// The financial-limit trigger re-totals the table on every insert; like the
	// load-test seed, the bulk load runs without it.
	if _, err := tx.Exec(`DROP TRIGGER IF EXISTS security_limit_payments_INSERT`); err != nil {
		tb.Fatal(err)
	}
	for i := 1; i <= vendors; i++ {
		if _, err := tx.Exec(`INSERT INTO vendors(id,name,vendor_type,status) VALUES(?,?,'company','active')`, i, fmt.Sprintf("Bulk Vendor %04d", i)); err != nil {
			tb.Fatal(err)
		}
	}
	year := time.Now().Year()
	stmt, err := tx.Prepare(`INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?,?)`)
	if err != nil {
		tb.Fatal(err)
	}
	defer stmt.Close()
	for i := 0; i < payments; i++ {
		v := i%vendors + 1
		var vendor any = v
		if i%3 == 0 {
			vendor = nil
		}
		paidOn := fmt.Sprintf("%d-01-%02d", year-i%2, i%28+1)
		if _, err := stmt.Exec(headID, vendor, paidOn, 1000+int64(i%97), fmt.Sprintf("Bulk Vendor %04d", v), actor.ID); err != nil {
			tb.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}
}

// queryPlan returns the EXPLAIN QUERY PLAN detail lines of query.
func vendQueryPlan(t *testing.T, s *Store, query string, args ...any) []string {
	t.Helper()
	rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, detail)
	}
	return out
}

// planShape counts the correlated subqueries and the materialisations of
// vendor_paid in a plan.
func planShape(plan []string) (correlated, materialized int) {
	for _, line := range plan {
		if strings.Contains(line, "CORRELATED SCALAR SUBQUERY") {
			correlated++
		}
		if strings.Contains(line, "MATERIALIZE vendor_paid") {
			materialized++
		}
	}
	return correlated, materialized
}

// PERF-01, by shape rather than by clock: "Paid this year" must be totalled
// once (vendor_paid materialised once), never as a subquery run per vendor
// row. The viewer sees payments but not requests, so the open-requests count
// (vendor_open, grouped once) is not in the plan. The old
// per-vendor query is checked as a control, so the test is known to tell the
// two shapes apart on any machine.
func TestR1VendListVendorsPlanTotalsPaymentsOnce(t *testing.T) {
	s := newTestStore(t)
	paymentsOnly := NewPermissionSet([]Grant{{"vendor", "view"}, {"payment", "view"}}, []ScopeGrant{{"payment", "all"}})
	for _, opt := range []VendorListOptions{{}, {Query: "infra"}, {Status: "all"}} {
		query, args := vendorListQuery(opt, paymentsOnly, nil)
		plan := vendQueryPlan(t, s, query, args...)
		if correlated, materialized := planShape(plan); correlated != 0 || materialized != 1 {
			t.Fatalf("opt %+v: %d correlated subqueries, vendor_paid materialised %d times; want 0 and 1. Plan:\n%s",
				opt, correlated, materialized, strings.Join(plan, "\n"))
		}
	}

	old := `SELECT v.id, COALESCE((SELECT SUM(py.amount) FROM payments py WHERE py.voided_at IS NULL
		AND (py.vendor_id = v.id OR (py.vendor_id IS NULL AND lower(trim(COALESCE(py.vendor_payee,''))) = lower(trim(v.name))))
		AND substr(py.paid_on,1,4) = ?), 0) FROM vendors v WHERE status='active' ORDER BY name COLLATE NOCASE LIMIT 300`
	if correlated, materialized := planShape(vendQueryPlan(t, s, old, "2026")); correlated == 0 || materialized != 0 {
		t.Fatalf("control: the old per-vendor query shows %d correlated subqueries, %d materialisations", correlated, materialized)
	}
}

// PERF-01: the list computes "Paid this year" by aggregating the payments
// once, so 300 vendors over a large ledger is quick — with and without
// ANALYZE statistics (the per-vendor OR subquery took ~20 s on the load seed).
func TestR1VendListVendorsIsQuickOnALargeLedger(t *testing.T) {
	if testing.Short() {
		t.Skip("large ledger")
	}
	s := newTestStore(t)
	ctx := context.Background()
	seedLargeLedger(t, s, 300, 60000)

	var want int64
	// Only linked payments count (leak fix d-L04); the third of the ledger
	// carrying payee text alone stays out of every vendor's total.
	if err := s.DB().QueryRow(`SELECT COALESCE(SUM(amount),0) FROM payments WHERE vendor_id IS NOT NULL AND substr(paid_on,1,4)=?`, time.Now().Format("2006")).Scan(&want); err != nil {
		t.Fatal(err)
	}
	for _, analyze := range []bool{false, true} {
		if analyze {
			if _, err := s.DB().Exec(`ANALYZE`); err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		rows, err := s.ListVendors(ctx, VendorListOptions{}, bankBlind())
		elapsed := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		var got int64
		for _, v := range rows {
			got += v.PaidThisYear
		}
		t.Logf("ANALYZE=%v: %d vendors in %v", analyze, len(rows), elapsed)
		if len(rows) != 300 || got != want {
			t.Fatalf("ANALYZE=%v: %d vendors totalling %d, want 300 totalling %d", analyze, len(rows), got, want)
		}
		if elapsed > 3*time.Second {
			t.Fatalf("ANALYZE=%v: ListVendors took %v on 300 vendors / 60k payments, want well under 3s", analyze, elapsed)
		}

		// The Payments tab applies the same rule to one vendor: Bulk Vendor
		// 0002, whose payments are all linked (every payment of vendor 0001
		// carries payee text only, so its tab is empty).
		start = time.Now()
		tab, err := s.VendorPayments(ctx, rows[1], ScopeAll, ScopeAll, 0, 51, 0)
		elapsed = time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("ANALYZE=%v: Payments tab, %d rows in %v", analyze, len(tab), elapsed)
		if len(tab) != 51 || elapsed > 3*time.Second {
			t.Fatalf("ANALYZE=%v: Payments tab gave %d rows in %v, want 51 well under 3s", analyze, len(tab), elapsed)
		}
	}
}
