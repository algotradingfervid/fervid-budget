package store

import (
	"fmt"
	"testing"
)

// r4PerfqBigDeductionMonth plants September 2026 TDS on direct payments:
// "Bulk Co" with 150 lines of ₹10,000, and 260 more vendors with one smaller
// line each, so there are 261 groups and 410 lines.
func r4PerfqBigDeductionMonth(t *testing.T, p *stRepParty) {
	t.Helper()
	tx, err := p.s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	line := func(vendor string, day int, amount int64) {
		res, err := tx.Exec(`INSERT INTO payments(head_id,paid_on,amount,deductions_total,vendor_payee,entered_by) VALUES(?,?,?,?,?,?)`,
			p.headA, fmt.Sprintf("2026-09-%02d", day), amount*50, amount, vendor, p.manager.ID)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if _, err := tx.Exec(`INSERT INTO payment_deductions(payment_id,kind,section,rate,amount) VALUES(?,?,?,?,?)`, id, "tds", "194C", "2", amount); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 150 {
		line("Bulk Co", i%28+1, 1000000)
	}
	for i := range 260 {
		line(fmt.Sprintf("Vendor %03d", i), i%28+1, int64(1000+i))
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// R4 PERF-03 (R4-9): the drill-down shows at most DeductionDrillCap groups,
// the largest first, and at most DeductionDrillCap lines behind them, while
// its counts and totals cover every line, as DeductionDetail lists them.
func TestR4PerfqDeductionDrillDownIsCappedWithFullTotals(t *testing.T) {
	p := newStRepParty(t)
	r4PerfqBigDeductionMonth(t, p)
	drill, err := p.s.DeductionDrillDown(t.Context(), "2026-09", "tds", allPayments)
	if err != nil {
		t.Fatal(err)
	}
	all, err := p.s.DeductionDetail(t.Context(), "2026-09", "tds", allPayments)
	if err != nil {
		t.Fatal(err)
	}
	var listed int64
	for _, l := range all {
		listed += l.Amount
	}
	if len(all) != 410 || drill.LineCount != 410 || drill.Listed != listed || drill.GroupCount != 261 {
		t.Fatalf("drill counts %d lines, %d paise, %d groups; want 410, %d, 261 (detail has %d lines)", drill.LineCount, drill.Listed, drill.GroupCount, listed, len(all))
	}
	if len(drill.Groups) != DeductionDrillCap || len(drill.Lines) != DeductionDrillCap {
		t.Fatalf("drill shows %d groups and %d lines, want %d of each", len(drill.Groups), len(drill.Lines), DeductionDrillCap)
	}
	bulk := drill.Groups[0]
	if bulk.Vendor != "Bulk Co" || bulk.Lines != 150 || bulk.Payments != 150 || bulk.Amount != 150*1000000 || bulk.Section != "194C" || bulk.Rate != "2" {
		t.Fatalf("largest group = %+v", bulk)
	}
	for i := 1; i < len(drill.Groups); i++ {
		if drill.Groups[i].Amount > drill.Groups[i-1].Amount {
			t.Fatalf("group %d (%d) is larger than group %d (%d)", i, drill.Groups[i].Amount, i-1, drill.Groups[i-1].Amount)
		}
	}
	// The lines are the shown groups', group by group: Bulk Co's 150, then
	// one line for each of the next 50 groups.
	for i, l := range drill.Lines {
		want := "Bulk Co"
		if i >= 150 {
			want = drill.Groups[i-149].Vendor
		}
		if l.Vendor != want {
			t.Fatalf("line %d is %q's, want %q's", i, l.Vendor, want)
		}
	}
	if len(drill.Projects) != 1 || drill.Projects[0].Amount != listed {
		t.Fatalf("project totals = %+v, want one of %d", drill.Projects, listed)
	}
}

// Positive control: a small month shows every group and line.
func TestR4PerfqDeductionDrillDownSmallMonthShowsEverything(t *testing.T) {
	p := newStRepParty(t)
	apex := seedTestVendor(t, p.s, "Apex Consulting")
	kaveri := seedTestVendor(t, p.s, "Kaveri Transport")
	p.vendorPaymentWithTDS(t, p.headA, apex, "2026-10-10", "tds", "194J", 450000000, 4500000, false)
	p.vendorPaymentWithTDS(t, p.headB, kaveri, "2026-10-12", "tds", "194C", 62000000, 1240000, false)
	p.vendorPaymentWithTDS(t, p.headB, kaveri, "2026-10-13", "tds", "194C", 62000000, 999999, true) // voided
	drill, err := p.s.DeductionDrillDown(t.Context(), "2026-10", "tds", allPayments)
	if err != nil {
		t.Fatal(err)
	}
	if drill.GroupCount != 2 || len(drill.Groups) != 2 || drill.LineCount != 2 || len(drill.Lines) != 2 || drill.Listed != 5740000 {
		t.Fatalf("small month drill = %+v", drill)
	}
	if drill.Groups[0].Vendor != "Apex Consulting" || drill.Lines[0].Vendor != "Apex Consulting" || drill.Lines[1].Vendor != "Kaveri Transport" ||
		len(drill.Projects) != 2 || drill.Projects[0].Project != "Operations" {
		t.Fatalf("small month drill = %+v", drill)
	}
}
