package store

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// Leak fix group "payee" (d-L04, e-L01, e-L02, e-L03): who a payment or
// request pays follows the vendor or person record by id, never the payee
// text, on every surface: vendor list and tabs, ledger rows and search,
// request rows and search.

type lfpayeeFixture struct {
	acc, req   User
	mgrID      int64
	headID     int64
	today      string
	seq        int
	vendorAcme int64
}

func lfpayeeSetup(t *testing.T, s *Store) *lfpayeeFixture {
	t.Helper()
	acc, req, mgrID, headID := seedRequestParty(t, s)
	return &lfpayeeFixture{acc: acc, req: req, mgrID: mgrID, headID: headID,
		today: time.Now().Format("2006-01-02"), vendorAcme: seedVendorNamed(t, s, "Acme Traders")}
}

// lfpayeeRequest plants a completed request of type typ paid to vendorID (0 for
// none) or payee text, and its payment as RecordPaymentForRequest writes it
// (the request's vendor_id copied, the display payee as the snapshot).
func (f *lfpayeeFixture) lfpayeeRequest(t *testing.T, s *Store, typ string, vendorID int64, payee string, amount int64) (reqID, payID int64) {
	t.Helper()
	f.seq++
	treatment := "budget"
	row := requestRow{
		"number": fmt.Sprintf("PR-2026-%06d", f.seq), "status": "completed", "type": typ,
		"project_id": projectOfHead(t, s, f.headID), "head_id": f.headID, "amount": amount, "approved_amount": amount,
		"purpose": "Payee leak " + typ, "vendor_payee": payee, "requester_id": f.req.ID, "manager_id": f.mgrID,
		"approved_by": f.mgrID, "approved_at": sqlNow, "submitted_at": sqlNow,
	}
	if typ == "recoverable" {
		treatment = "recoverable"
		row["recoverable_category"] = "pbg"
		row["head_id"] = nil
	}
	row["treatment"] = treatment
	var vendor any
	if vendorID > 0 {
		vendor = vendorID
		row["vendor_id"] = vendorID
	}
	reqID = insertRequestRow(t, s, row)
	var head any = f.headID
	if typ == "recoverable" {
		head = nil
	}
	res, err := s.DB().Exec(`INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement,reference_no)
		VALUES(?,?,?,?,?,?,?,'settled','UTR')`, head, vendor, f.today, amount, payee, f.acc.ID, reqID)
	if err != nil {
		t.Fatal(err)
	}
	payID, _ = res.LastInsertId()
	return reqID, payID
}

func lfpayeeVendorTotals(t *testing.T, s *Store, vendorID int64, viewerID int64) (paid int64, tabIDs []int64, requestIDs []int64) {
	t.Helper()
	ctx := t.Context()
	rows, err := s.ListVendors(ctx, VendorListOptions{}, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range rows {
		if v.ID == vendorID {
			paid = v.PaidThisYear
		}
	}
	v, err := s.Vendor(ctx, vendorID, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	tab, err := s.VendorPayments(ctx, v, ScopeAll, ScopeAll, viewerID, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range tab {
		tabIDs = append(tabIDs, p.ID)
	}
	page, err := s.ListRequestsPage(ctx, RequestPageOptions{RequestListOptions: RequestListOptions{Scope: ScopeAll, ViewerID: viewerID, VendorID: vendorID, Bucket: "all"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Requests {
		requestIDs = append(requestIDs, r.ID)
	}
	return paid, tabIDs, requestIDs
}

func lfpayeeLedger(t *testing.T, s *Store, viewerID int64, q string) []Payment {
	t.Helper()
	page, err := s.ListPaymentsPage(t.Context(), PaymentListOptions{Month: time.Now().Format("2006-01"), Status: "all", Query: q,
		Scope: ScopeAll, RequestScope: ScopeAll, ViewerID: viewerID})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != len(page.Payments) {
		t.Fatalf("ledger q=%q: count %d but %d rows", q, page.Total, len(page.Payments))
	}
	return page.Payments
}

func lfpayeeIDs(ps []Payment) []int64 {
	out := []int64{}
	for _, p := range ps {
		out = append(out, p.ID)
	}
	return out
}

// d-L04: a vendor's totals and tabs follow the stored link. Renaming the
// vendor keeps them; a deposit whose payee text equals a vendor's name, an
// employee's reimbursement and a new vendor named like either never count.
func TestLfpayeeVendorTotalsFollowTheLinkNotTheName(t *testing.T) {
	s := newTestStore(t)
	f := lfpayeeSetup(t, s)
	invoice, invoicePay := f.lfpayeeRequest(t, s, "vendor_invoice", f.vendorAcme, "", 1250000)
	_, depositPay := f.lfpayeeRequest(t, s, "recoverable", 0, "Acme Traders", 2500000)
	_, reimbPay := f.lfpayeeRequest(t, s, "reimbursement", 0, f.req.Name, 180000)

	paid, tab, reqs := lfpayeeVendorTotals(t, s, f.vendorAcme, f.acc.ID)
	if paid != 1250000 || !slices.Equal(tab, []int64{invoicePay}) || !slices.Equal(reqs, []int64{invoice}) {
		t.Fatalf("Acme before rename: paid %d tab %v requests %v; want 1250000, [%d], [%d] (the deposit named Acme is not its payment)", paid, tab, reqs, invoicePay, invoice)
	}
	if _, err := s.DB().Exec(`UPDATE vendors SET name='Acme Traders Pvt Ltd' WHERE id=?`, f.vendorAcme); err != nil {
		t.Fatal(err)
	}
	paid, tab, _ = lfpayeeVendorTotals(t, s, f.vendorAcme, f.acc.ID)
	if paid != 1250000 || !slices.Equal(tab, []int64{invoicePay}) {
		t.Fatalf("Acme after rename: paid %d tab %v; want unchanged", paid, tab)
	}
	newAcme := seedVendorNamed(t, s, "Acme Traders")
	person := seedVendorNamed(t, s, f.req.Name)
	for _, id := range []int64{newAcme, person} {
		paid, tab, reqs := lfpayeeVendorTotals(t, s, id, f.acc.ID)
		if paid != 0 || len(tab) != 0 || len(reqs) != 0 {
			t.Fatalf("new vendor %d picked up history it never had: paid %d tab %v requests %v (deposit %d, reimbursement %d)", id, paid, tab, reqs, depositPay, reimbPay)
		}
	}
	// The vendor list footer counts only linked money.
	totals, err := s.VendorListTotals(t.Context(), VendorListOptions{}, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	if totals.PaidThisYear != 1250000 {
		t.Fatalf("vendor list footer = %d, want 1250000", totals.PaidThisYear)
	}
}

// e-L01, e-L02: the ledger names a payment's vendor and an employee by their
// current names and finds them by those names; the request rows, Requests
// CSV payee (Request.Vendor) agree.
func TestLfpayeeRenamesShowAndSearchEverywhere(t *testing.T) {
	s := newTestStore(t)
	f := lfpayeeSetup(t, s)
	invoice, invoicePay := f.lfpayeeRequest(t, s, "vendor_invoice", f.vendorAcme, "Acme Traders", 800000)
	advance, advancePay := f.lfpayeeRequest(t, s, "employee_advance", 0, f.req.Name, 2500000)
	_, depositPay := f.lfpayeeRequest(t, s, "recoverable", 0, "Tender Authority", 100000)
	if _, err := s.DB().Exec(`UPDATE vendors SET name='Kulkarni Associates LLP' WHERE id=?`, f.vendorAcme); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE users SET name='Rhea Kumar' WHERE id=?`, f.req.ID); err != nil {
		t.Fatal(err)
	}
	if got := lfpayeeIDs(lfpayeeLedger(t, s, f.acc.ID, "LLP")); !slices.Equal(got, []int64{invoicePay}) {
		t.Fatalf("ledger q=LLP = %v, want [%d]", got, invoicePay)
	}
	if got := lfpayeeIDs(lfpayeeLedger(t, s, f.acc.ID, "Kumar")); !slices.Equal(got, []int64{advancePay}) {
		t.Fatalf("ledger q=Kumar = %v, want [%d]", got, advancePay)
	}
	// The stored text stays the fallback for a payee with no record.
	if got := lfpayeeIDs(lfpayeeLedger(t, s, f.acc.ID, "Tender")); !slices.Equal(got, []int64{depositPay}) {
		t.Fatalf("ledger q=Tender = %v, want [%d]", got, depositPay)
	}
	// A linked payment is not found by its old name any more: nothing on
	// screen names it so.
	if got := lfpayeeLedger(t, s, f.acc.ID, "Acme"); len(got) != 0 {
		t.Fatalf("ledger q=Acme found %v by a name no screen shows", lfpayeeIDs(got))
	}
	want := map[int64]string{invoicePay: "Kulkarni Associates LLP", advancePay: "Rhea Kumar", depositPay: "Tender Authority"}
	for _, p := range lfpayeeLedger(t, s, f.acc.ID, "") {
		if p.Payee != want[p.ID] {
			t.Errorf("ledger payment %d payee %q, want %q", p.ID, p.Payee, want[p.ID])
		}
		one, err := s.Payment(t.Context(), p.ID)
		if err != nil || one.Payee != want[p.ID] {
			t.Errorf("payment detail %d payee %q (%v), want %q", p.ID, one.Payee, err, want[p.ID])
		}
	}
	for id, name := range map[int64]string{invoice: "Kulkarni Associates LLP", advance: "Rhea Kumar"} {
		r, err := s.Request(t.Context(), id)
		if err != nil || r.Vendor != name {
			t.Errorf("request %d payee %q (%v), want %q", id, r.Vendor, err, name)
		}
	}
}

// e-L02: a payment recorded after the rename stores the current name as its
// fallback text.
func TestLfpayeeRecordedPaymentSnapshotsTheCurrentName(t *testing.T) {
	s := newTestStore(t)
	f := lfpayeeSetup(t, s)
	id := insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000099", "status": "approved", "treatment": "budget", "type": "reimbursement",
		"project_id": projectOfHead(t, s, f.headID), "head_id": f.headID, "amount": 50000, "approved_amount": 50000,
		"purpose": "Taxi", "vendor_payee": f.req.Name, "expense_date": f.today, "requester_id": f.req.ID, "manager_id": f.mgrID,
		"approved_by": f.mgrID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	if _, err := s.DB().Exec(`UPDATE users SET name='Rhea Kumar' WHERE id=?`, f.req.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(t.Context(), f.acc, id); err != nil {
		t.Fatal(err)
	}
	payID, err := s.RecordPaymentForRequest(t.Context(), f.acc, id, PaymentInput{PaidOn: f.today, Amount: 50000, PaymentMode: "neft", ReferenceNo: "UTR-1"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.DB().QueryRow(`SELECT vendor_payee FROM payments WHERE id=?`, payID).Scan(&stored); err != nil || stored != "Rhea Kumar" {
		t.Fatalf("stored payee %q (%v), want the current name Rhea Kumar", stored, err)
	}
}

// e-L03: request search finds a request by the project and head it prints and
// by every split line's; the ledger finds a split payment by its other line.
func TestLfpayeeSearchesMatchProjectHeadAndEverySplitLine(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s) // Site A / Salaries, Headquarters / Staff costs
	plain := insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000001", "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, f.headA), "head_id": f.headA, "amount": 1000, "purpose": "Bill",
		"vendor_payee": "Someone", "requester_id": f.req.ID, "manager_id": f.mgrID, "submitted_at": sqlNow,
	})
	split := seedStatutoryRequest(t, s, f, 2, "epf", 10000, f.line(t, s, f.headA, 6000), f.line(t, s, f.headB, 4000))
	payID, err := payStatutory(t, s, f, split, 10000, "settled")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		q    string
		want []int64
	}{
		{"Site A", []int64{plain, split}},
		{"Salaries", []int64{plain, split}},
		{"Headquarters", []int64{split}}, // the split's second line only
		{"Staff costs", []int64{split}},
	} {
		for _, scope := range []string{ScopeAll, ScopeOwn} {
			viewer := f.acc.ID
			if scope == ScopeOwn {
				viewer = f.req.ID
			}
			page, err := s.ListRequestsPage(t.Context(), RequestPageOptions{RequestListOptions: RequestListOptions{Scope: scope, ViewerID: viewer, Query: tc.q, Bucket: "all"}})
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, r := range page.Requests {
				got = append(got, r.ID)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) || page.Total != len(tc.want) {
				t.Errorf("request search %q (%s) = %v total %d, want %v", tc.q, scope, got, page.Total, tc.want)
			}
		}
	}
	page, err := s.ListPaymentsPage(t.Context(), PaymentListOptions{Month: "2026-06", Status: "all", Query: "Headquarters", Scope: ScopeAll, RequestScope: ScopeAll, ViewerID: f.acc.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got := lfpayeeIDs(page.Payments); !slices.Equal(got, []int64{payID}) || page.Total != 1 || page.ActiveTotal != 10000 {
		t.Fatalf("ledger q=Headquarters = %v (total %d, ₹%d), want [%d]", got, page.Total, page.ActiveTotal, payID)
	}
	page, err = s.ListPaymentsPage(t.Context(), PaymentListOptions{Month: "2026-06", Status: "all", Query: "Staff costs", Scope: ScopeAll, RequestScope: ScopeAll, ViewerID: f.acc.ID})
	if err != nil || len(page.Payments) != 1 {
		t.Fatalf("ledger q=Staff costs = %v (%v), want the split payment", lfpayeeIDs(page.Payments), err)
	}
}

// A legacy ledger payment's vendor link belongs to the payee text it was made
// for: made from an exact unique name when written, kept while the payee is
// unchanged, made again when it changes, and never made from a name two
// vendors share.
func TestLfpayeeLegacyPaymentLinkFollowsItsPayeeText(t *testing.T) {
	s := newTestStore(t)
	actor, headID := seedActorAndHead(t, s)
	acme := seedVendorNamed(t, s, "Acme Traders")
	bolt := seedVendorNamed(t, s, "Bolt Electric")
	seedVendorNamed(t, s, "Twin Co")
	seedVendorNamed(t, s, "twin co ")
	today := time.Now().Format("2006-01-02")
	vendorOf := func(id int64) int64 {
		t.Helper()
		var v *int64
		if err := s.DB().QueryRow(`SELECT vendor_id FROM payments WHERE id=?`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v == nil {
			return 0
		}
		return *v
	}
	in := PaymentInput{HeadID: headID, PaidOn: today, Amount: 1000, VendorPayee: " acme traders"}
	id, err := s.CreatePayment(t.Context(), actor, in)
	if err != nil {
		t.Fatal(err)
	}
	if vendorOf(id) != acme {
		t.Fatalf("created payment linked to %d, want Acme %d", vendorOf(id), acme)
	}
	if _, err := s.DB().Exec(`UPDATE vendors SET name='Acme Renamed' WHERE id=?`, acme); err != nil {
		t.Fatal(err)
	}
	in.Remarks = "same payee"
	if err := s.UpdatePayment(t.Context(), actor, id, in); err != nil {
		t.Fatal(err)
	}
	if vendorOf(id) != acme {
		t.Fatalf("an edit with the payee unchanged moved the link to %d", vendorOf(id))
	}
	in.VendorPayee = "Bolt Electric"
	if err := s.UpdatePayment(t.Context(), actor, id, in); err != nil {
		t.Fatal(err)
	}
	if vendorOf(id) != bolt {
		t.Fatalf("payee changed to Bolt: link %d, want %d", vendorOf(id), bolt)
	}
	in.VendorPayee = "Twin Co"
	if err := s.UpdatePayment(t.Context(), actor, id, in); err != nil {
		t.Fatal(err)
	}
	if vendorOf(id) != 0 {
		t.Fatalf("a payee two vendors share linked vendor %d", vendorOf(id))
	}
}

// Migration v71 links only where the match is unambiguous today, and leaves
// deposits, statutory payments and employee payments unlinked.
func TestLfpayeeMigrationLinksOnlyUnambiguousVendorPayees(t *testing.T) {
	s := newTestStore(t)
	f := lfpayeeSetup(t, s)
	seedVendorNamed(t, s, "Twin Co")
	seedVendorNamed(t, s, "twin co ")
	seedVendorNamed(t, s, f.req.Name)
	insert := func(payee string, reqID any) int64 {
		t.Helper()
		res, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id) VALUES(?,?,?,?,?,?)`,
			f.headID, f.today, 100, payee, f.acc.ID, reqID)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	direct := insert("  acme traders ", nil)
	twin := insert("Twin Co", nil)
	nobody := insert("Nobody Ltd", nil)
	invoice, invoicePay := f.lfpayeeRequest(t, s, "vendor_invoice", f.vendorAcme, "", 100)
	_ = invoice
	if _, err := s.DB().Exec(`UPDATE payments SET vendor_id=NULL WHERE id=?`, invoicePay); err != nil {
		t.Fatal(err)
	}
	_, deposit := f.lfpayeeRequest(t, s, "recoverable", 0, "Acme Traders", 100)
	_, reimb := f.lfpayeeRequest(t, s, "reimbursement", 0, f.req.Name, 100)
	for range 2 { // safe to re-run
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upPayeeVendorLink(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	want := map[int64]any{direct: f.vendorAcme, twin: nil, nobody: nil, invoicePay: f.vendorAcme, deposit: nil, reimb: nil}
	for id, w := range want {
		var got *int64
		if err := s.DB().QueryRow(`SELECT vendor_id FROM payments WHERE id=?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if (w == nil) != (got == nil) || (got != nil && *got != w.(int64)) {
			t.Errorf("payment %d vendor_id = %v, want %v", id, got, w)
		}
	}
}
