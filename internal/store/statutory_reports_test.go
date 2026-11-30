package store

import (
	"fmt"
	"testing"
	"time"
)

// Fixtures for the statutory reports. They write rows straight into the
// tables, so these tests do not depend on how a statutory request is raised,
// reviewed or paid.

// stRepParty is the people and heads the statutory report tests post against.
type stRepParty struct {
	s                  *Store
	requester, manager User
	headA, headB       int64
	projectA, projectB int64
	seq                int
}

func newStRepParty(t *testing.T) *stRepParty {
	t.Helper()
	s := newTestStore(t)
	requester, manager, headA := seedRequestActors(t, s)
	headB := seedHead(t, s, "Ridge Metro", "Salaries")
	return &stRepParty{s: s, requester: requester, manager: manager, headA: headA, headB: headB,
		projectA: projectOfHead(t, s, headA), projectB: projectOfHead(t, s, headB)}
}

// statutory plants a statutory request in the given status. dueOn may be "".
func (p *stRepParty) statutory(t *testing.T, status, category, period, dueOn string, amount, penalty int64, challan string) int64 {
	t.Helper()
	p.seq++
	row := requestRow{
		"number": fmt.Sprintf("PR-2026-%06d", 500+p.seq), "status": status, "treatment": "budget", "type": "statutory",
		"amount": amount, "purpose": "Statutory dues", "vendor_payee": "Income Tax Department (TDS)",
		"requester_id": p.requester.ID, "manager_id": p.manager.ID,
		"statutory_category": category, "statutory_period": period, "penalty_amount": penalty, "challan_ref": challan,
	}
	if dueOn != "" {
		row["needed_by"] = dueOn
	}
	if status != "pending" {
		row["approved_amount"], row["approved_by"], row["approved_at"] = amount, p.manager.ID, sqlNow
	}
	return insertRequestRow(t, p.s, row)
}

// vendorRequest plants a completed vendor-invoice request on head.
func (p *stRepParty) vendorRequest(t *testing.T, headID, vendorID, amount int64) int64 {
	t.Helper()
	p.seq++
	return insertRequestRow(t, p.s, requestRow{
		"number": fmt.Sprintf("PR-2026-%06d", 500+p.seq), "status": "completed", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, p.s, headID), "head_id": headID, "vendor_id": vendorID, "amount": amount,
		"purpose": "Works", "requester_id": p.requester.ID, "manager_id": p.manager.ID,
		"approved_amount": amount, "approved_by": p.manager.ID, "approved_at": sqlNow,
	})
}

// payment writes a payment row for a request. headID 0 stores NULL.
func (p *stRepParty) payment(t *testing.T, requestID, headID int64, paidOn string, amount, deductions int64, ref string, voided bool) int64 {
	t.Helper()
	var head any
	if headID > 0 {
		head = headID
	}
	var voidedAt any
	if voided {
		voidedAt = "2026-11-20 10:00:00"
	}
	res, err := p.s.DB().ExecContext(t.Context(), `INSERT INTO payments(head_id,paid_on,amount,deductions_total,reference_no,entered_by,request_id,voided_at,voided_by,void_reason)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, head, paidOn, amount, deductions, ref, p.manager.ID, requestID, voidedAt,
		map[bool]any{true: p.manager.ID, false: nil}[voided], map[bool]any{true: "Entered twice", false: nil}[voided])
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (p *stRepParty) deduction(t *testing.T, paymentID int64, kind, section, rate string, amount int64) {
	t.Helper()
	if _, err := p.s.DB().ExecContext(t.Context(), `INSERT INTO payment_deductions(payment_id,kind,section,rate,amount) VALUES(?,?,?,?,?)`,
		paymentID, kind, section, rate, amount); err != nil {
		t.Fatal(err)
	}
}

func (p *stRepParty) split(t *testing.T, requestID, projectID, headID, amount int64) {
	t.Helper()
	if _, err := p.s.DB().ExecContext(t.Context(), `INSERT INTO request_splits(request_id,project_id,head_id,amount) VALUES(?,?,?,?)`,
		requestID, projectID, headID, amount); err != nil {
		t.Fatal(err)
	}
}

// vendorPaymentWithTDS records a vendor payment of gross paise on paidOn that
// carried one deduction line of the given kind.
func (p *stRepParty) vendorPaymentWithTDS(t *testing.T, headID, vendorID int64, paidOn, kind, section string, gross, deducted int64, voided bool) int64 {
	t.Helper()
	req := p.vendorRequest(t, headID, vendorID, gross)
	pay := p.payment(t, req, headID, paidOn, gross, deducted, "UTR"+paidOn, voided)
	p.deduction(t, pay, kind, section, "2", deducted)
	return pay
}

func comparisonByKey(rows []ComparisonRow) map[string]ComparisonRow {
	out := map[string]ComparisonRow{}
	for _, r := range rows {
		out[r.Period+"/"+r.Kind] = r
	}
	return out
}

func TestDeductionComparisonByPeriod(t *testing.T) {
	p := newStRepParty(t)
	vendor := seedTestVendor(t, p.s, "Sundaram Electricals")
	// October: ₹1,00,000 + ₹42,300 of TDS = ₹1,42,300; a TCS line and a GST
	// line beside it.
	p.vendorPaymentWithTDS(t, p.headA, vendor, "2026-10-10", "tds", "194C", 500000000, 10000000, false)
	p.vendorPaymentWithTDS(t, p.headB, vendor, "2026-10-28", "tds", "194J", 200000000, 4230000, false)
	p.vendorPaymentWithTDS(t, p.headA, vendor, "2026-10-12", "tcs", "206C", 42000000, 420000, false)
	p.vendorPaymentWithTDS(t, p.headA, vendor, "2026-10-12", "gst", "", 42000000, 84000, false)
	// November: ₹5,000 deducted, nothing paid yet.
	p.vendorPaymentWithTDS(t, p.headA, vendor, "2026-11-03", "tds", "194C", 25000000, 500000, false)
	// October's TDS of ₹1,40,100, paid on 6 November.
	tds := p.statutory(t, "completed", "tds", "2026-10", "2026-11-07", 14010000, 0, "")
	p.payment(t, tds, 0, "2026-11-06", 14010000, 0, "ITNS281-0611", false)

	rows, err := p.s.DeductionComparison(t.Context(), "2026-09", "2026-11", allPayments)
	if err != nil {
		t.Fatal(err)
	}
	got := comparisonByKey(rows)
	oct := got["2026-10/tds"]
	if oct.Deducted != 14230000 || oct.Paid != 14010000 || oct.Difference != 220000 {
		t.Fatalf("October TDS = %+v, want deducted 14230000, paid 14010000, difference 220000", oct)
	}
	if oct.DeductionPayments != 2 || oct.PaidBy != "PR-2026-000506" {
		t.Fatalf("October TDS payments=%d paid by %q", oct.DeductionPayments, oct.PaidBy)
	}
	if tcs := got["2026-10/tcs"]; tcs.Deducted != 420000 || tcs.Paid != 0 || tcs.Difference != 420000 {
		t.Fatalf("October TCS = %+v", tcs)
	}
	nov := got["2026-11/tds"]
	if nov.Deducted != 500000 || nov.Paid != 0 || nov.DueOn != "2026-12-07" {
		t.Fatalf("November TDS = %+v, want ₹5,000 deducted, nothing paid, due 2026-12-07", nov)
	}
	if _, ok := got["2026-10/gst"]; ok {
		t.Fatal("GST is listed, not compared (D8)")
	}
	if _, ok := got["2026-09/tds"]; ok {
		t.Fatal("a month with nothing deducted or paid has no row")
	}
	// Newest first, TDS before TCS.
	order := ""
	for _, r := range rows {
		order += r.Period + "/" + r.Kind + " "
	}
	if order != "2026-11/tds 2026-10/tds 2026-10/tcs " {
		t.Fatalf("row order = %q", order)
	}
	// The range is honoured.
	rows, err = p.s.DeductionComparison(t.Context(), "2026-11", "2026-11", allPayments)
	if err != nil || len(rows) != 1 || rows[0].Period != "2026-11" {
		t.Fatalf("November only = %+v, %v", rows, err)
	}
}

func TestComparisonExcludesPenalty(t *testing.T) {
	p := newStRepParty(t)
	vendor := seedTestVendor(t, p.s, "Nova Security")
	p.vendorPaymentWithTDS(t, p.headA, vendor, "2026-09-15", "tds", "194C", 655000000, 13120000, false)
	tds := p.statutory(t, "completed", "tds", "2026-09", "2026-10-07", 13265000, 145000, "")
	p.payment(t, tds, 0, "2026-10-09", 13265000, 0, "ITNS281-0910", false)

	rows, err := p.s.DeductionComparison(t.Context(), "2026-09", "2026-09", allPayments)
	if err != nil {
		t.Fatal(err)
	}
	sep := comparisonByKey(rows)["2026-09/tds"]
	if sep.Paid != 13120000 || sep.Penalty != 145000 || sep.Difference != 0 {
		t.Fatalf("September TDS = %+v, want paid 13120000 (penalty 145000 left out), difference 0", sep)
	}
}

func TestComparisonIgnoresVoided(t *testing.T) {
	p := newStRepParty(t)
	vendor := seedTestVendor(t, p.s, "Kaveri Transport")
	p.vendorPaymentWithTDS(t, p.headA, vendor, "2026-10-05", "tds", "194C", 100000000, 1000000, false)
	p.vendorPaymentWithTDS(t, p.headA, vendor, "2026-10-06", "tds", "194C", 100000000, 2000000, true)
	tds := p.statutory(t, "processing", "tds", "2026-10", "2026-11-07", 1000000, 0, "")
	p.payment(t, tds, 0, "2026-11-05", 1000000, 0, "VOIDED", true)

	rows, err := p.s.DeductionComparison(t.Context(), "2026-10", "2026-10", allPayments)
	if err != nil {
		t.Fatal(err)
	}
	oct := comparisonByKey(rows)["2026-10/tds"]
	if oct.Deducted != 1000000 || oct.Paid != 0 || oct.DeductionPayments != 1 {
		t.Fatalf("October TDS = %+v, want only the live ₹10,000 deduction and nothing paid", oct)
	}
}

func TestStatutoryRegisterStates(t *testing.T) {
	p := newStRepParty(t)
	future := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	onTime := p.statutory(t, "completed", "tds", "2026-10", "2026-11-07", 14860000, 0, "")
	p.payment(t, onTime, 0, "2026-11-05", 14860000, 0, "ITNS281-05112600347", false)
	late := p.statutory(t, "completed", "tds", "2026-09", "2026-10-07", 13265000, 145000, "CHALLAN-9")
	p.payment(t, late, 0, "2026-10-09", 13265000, 0, "UTR-IGNORED", false)
	due := p.statutory(t, "pending", "epf", "2026-10", future, 24600000, 0, "")
	p.split(t, due, p.projectA, p.headA, 12300000)
	p.split(t, due, p.projectB, p.headB, 12300000)
	overdue := p.statutory(t, "approved", "esi", "2026-08", "2026-09-15", 3840000, 0, "")
	p.split(t, overdue, p.projectB, p.headB, 3840000)
	p.statutory(t, "rejected", "gst", "2026-10", "2026-11-20", 100, 0, "")
	p.statutory(t, "cancelled", "gst", "2026-10", "2026-11-20", 100, 0, "")
	p.vendorRequest(t, p.headA, seedTestVendor(t, p.s, "Not statutory"), 500)

	rows, err := statrepRows(t.Context(), p.s, StatutoryRegisterOptions{Access: allPayments})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]StatutoryRow{}
	for _, r := range rows {
		byID[r.RequestID] = r
	}
	if len(rows) != 4 {
		t.Fatalf("register has %d rows, want 4 (rejected, cancelled and other types left out): %+v", len(rows), rows)
	}
	cases := []struct {
		name                         string
		id                           int64
		state, paidOn, ref, projects string
		penalty                      int64
	}{
		{"paid on time", onTime, "paid_on_time", "2026-11-05", "ITNS281-05112600347", "", 0},
		{"paid late, challan wins over the bank reference", late, "paid_late", "2026-10-09", "CHALLAN-9", "", 145000},
		{"due", due, "due", "", "", "2 projects", 0},
		{"overdue", overdue, "overdue", "", "", "Ridge Metro", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, ok := byID[c.id]
			if !ok {
				t.Fatal("row missing")
			}
			if r.State != c.state || r.PaidOn != c.paidOn || r.Reference != c.ref || r.Projects != c.projects || r.Penalty != c.penalty {
				t.Fatalf("row = %+v, want state %s paid %q ref %q projects %q penalty %d", r, c.state, c.paidOn, c.ref, c.projects, c.penalty)
			}
		})
	}
	if r := byID[onTime]; r.Category != "tds" || r.CategoryName == "" || r.Period != "2026-10" || r.DueOn != "2026-11-07" || r.Amount != 14860000 || r.Number == "" || r.Authority == "" {
		t.Fatalf("on-time row fields = %+v", r)
	}
	// Newest period first.
	if rows[0].Period < rows[len(rows)-1].Period {
		t.Fatalf("rows not newest first: %+v", rows)
	}

	t.Run("filters", func(t *testing.T) {
		only, err := statrepRows(t.Context(), p.s, StatutoryRegisterOptions{Category: "tds", Access: allPayments})
		if err != nil || len(only) != 2 {
			t.Fatalf("category filter = %d rows, %v", len(only), err)
		}
		ranged, err := statrepRows(t.Context(), p.s, StatutoryRegisterOptions{From: "2026-09", To: "2026-09", Access: allPayments})
		if err != nil || len(ranged) != 1 || ranged[0].RequestID != late {
			t.Fatalf("period filter = %+v, %v", ranged, err)
		}
		// A project filter keeps the split requests on that project and
		// leaves out those outside the budget (C13).
		proj, err := statrepRows(t.Context(), p.s, StatutoryRegisterOptions{ProjectID: p.projectB, Access: allPayments})
		if err != nil || len(proj) != 2 {
			t.Fatalf("project filter = %+v, %v", proj, err)
		}
		projA, err := statrepRows(t.Context(), p.s, StatutoryRegisterOptions{ProjectID: p.projectA, Access: allPayments})
		if err != nil || len(projA) != 1 || projA[0].RequestID != due {
			t.Fatalf("project A filter = %+v, %v", projA, err)
		}
	})
}

func TestStatutoryRegisterFinancialYearPeriods(t *testing.T) {
	p := newStRepParty(t)
	q3 := p.statutory(t, "pending", "income_tax", "FY2026-27-Q3", "2026-12-15", 100000, 0, "")
	fy := p.statutory(t, "pending", "income_tax", "FY2025-26", "2026-07-31", 100000, 0, "")
	// A quarter counts in its last month, a financial year in March.
	rows, err := statrepRows(t.Context(), p.s, StatutoryRegisterOptions{From: "2026-12", To: "2026-12", Access: allPayments})
	if err != nil || len(rows) != 1 || rows[0].RequestID != q3 {
		t.Fatalf("December = %+v, %v", rows, err)
	}
	rows, err = statrepRows(t.Context(), p.s, StatutoryRegisterOptions{From: "2026-03", To: "2026-03", Access: allPayments})
	if err != nil || len(rows) != 1 || rows[0].RequestID != fy {
		t.Fatalf("March 2026 = %+v, %v", rows, err)
	}
}

func TestDeductionDetail(t *testing.T) {
	p := newStRepParty(t)
	apex := seedTestVendor(t, p.s, "Apex Consulting")
	kaveri := seedTestVendor(t, p.s, "Kaveri Transport")
	a := p.vendorPaymentWithTDS(t, p.headA, apex, "2026-10-10", "tds", "194J", 450000000, 4500000, false)
	p.vendorPaymentWithTDS(t, p.headB, kaveri, "2026-10-12", "tds", "194C", 62000000, 1240000, false)
	p.vendorPaymentWithTDS(t, p.headB, kaveri, "2026-10-13", "tds", "194C", 62000000, 999999, true) // voided
	p.vendorPaymentWithTDS(t, p.headB, kaveri, "2026-10-14", "tcs", "206C", 62000000, 77700, false) // other kind
	p.vendorPaymentWithTDS(t, p.headB, kaveri, "2026-11-01", "tds", "194C", 62000000, 88800, false) // other month

	rows, err := p.s.DeductionDetail(t.Context(), "2026-10", "tds", allPayments)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("detail = %+v, want 2 rows", rows)
	}
	first := rows[0]
	if first.PaymentID != a || first.Vendor != "Apex Consulting" || first.Project != "Operations" || first.Section != "194J" ||
		first.Rate != "2" || first.PaidOn != "2026-10-10" || first.Amount != 4500000 || first.Number == "" || first.RequestID == 0 {
		t.Fatalf("first detail row = %+v", first)
	}
	if rows[1].Vendor != "Kaveri Transport" || rows[1].Project != "Ridge Metro" || rows[1].Amount != 1240000 {
		t.Fatalf("second detail row = %+v", rows[1])
	}
}
