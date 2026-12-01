package store

import (
	"errors"
	"fmt"
	"testing"
)

// splitFixture is the cast of a statutory split payment: an Accounts user who
// pays, a requester, a manager, and two project heads the splits charge.
type splitFixture struct {
	acc, req     User
	mgrID        int64
	headA, headB int64 // Site A / Salaries, Headquarters / Salaries
}

func newSplitFixture(t *testing.T, s *Store) splitFixture {
	t.Helper()
	acc, req, mgrID, _ := seedRequestParty(t, s)
	return splitFixture{acc: acc, req: req, mgrID: mgrID,
		headA: seedHead(t, s, "Site A", "Salaries"), headB: seedHead(t, s, "Headquarters", "Staff costs")}
}

// seedStatutoryRequest plants an approved statutory request the way the
// statutory form (W1-C1) saves one: a category that counts in the budget
// carries split lines and names the first line's project and head on the row;
// one outside the budget carries no lines and no project or head.
func seedStatutoryRequest(t *testing.T, s *Store, f splitFixture, seq int, category string, amount int64, splits ...Split) int64 {
	t.Helper()
	var projectID, headID any
	if len(splits) > 0 {
		projectID, headID = splits[0].ProjectID, splits[0].HeadID
	}
	id := insertRequestRow(t, s, requestRow{
		"number": fmt.Sprintf("PR-2026-%06d", seq), "status": "approved", "treatment": "budget", "type": "statutory",
		"statutory_category": category, "statutory_period": "2026-05", "project_id": projectID, "head_id": headID,
		"amount": amount, "approved_amount": amount, "purpose": "Statutory dues", "vendor_payee": "Authority",
		"requester_id": f.req.ID, "manager_id": f.mgrID, "approved_by": f.mgrID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	for i, sp := range splits {
		if _, err := s.DB().ExecContext(t.Context(), `INSERT INTO request_splits(request_id,project_id,head_id,amount,sort_order) VALUES(?,?,?,?,?)`,
			id, sp.ProjectID, sp.HeadID, sp.Amount, i); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func (f splitFixture) line(t *testing.T, s *Store, headID, amount int64) Split {
	return Split{ProjectID: projectOfHead(t, s, headID), HeadID: headID, Amount: amount}
}

// payStatutory reserves the request and records one payment on 2026-06-15.
func payStatutory(t *testing.T, s *Store, f splitFixture, id, amount int64, settlement string) (int64, error) {
	t.Helper()
	if requestStatus(t, s, id) == "approved" {
		if err := s.ReserveRequest(t.Context(), f.acc, id); err != nil {
			t.Fatal(err)
		}
	}
	return historicalSettlement(t.Context(), s, f.acc, id, PaymentInput{PaidOn: "2026-06-15", Amount: amount, PaymentMode: "neft", ReferenceNo: "UTR-SPLIT"}, settlement, "", nil)
}

// gridActuals reads June 2026's grid as head id -> actual, plus the total.
func gridActuals(t *testing.T, s *Store) (map[int64]int64, int64) {
	t.Helper()
	g, err := s.Grid(t.Context(), "2026-06", "", "")
	if err != nil {
		t.Fatal(err)
	}
	out := map[int64]int64{}
	for _, r := range g.Rows {
		out[r.HeadID] = r.Actual
	}
	return out, g.Total.Actual
}

func TestSplitEPFChargesEachHead(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	id := seedStatutoryRequest(t, s, f, 1, "epf", 21230000, f.line(t, s, f.headA, 8200000), f.line(t, s, f.headB, 13030000))
	_, before := gridActuals(t, s)
	payID, err := payStatutory(t, s, f, id, 21230000, "settled")
	if err != nil {
		t.Fatal(err)
	}
	got, total := gridActuals(t, s)
	if got[f.headA] != 8200000 || got[f.headB] != 13030000 {
		t.Fatalf("grid charged Site A %d and Headquarters %d, want 8200000 and 13030000", got[f.headA], got[f.headB])
	}
	if total-before != 21230000 {
		t.Fatalf("company total rose by %d, want 21230000", total-before)
	}
	var lines int
	var sum int64
	if err := s.DB().QueryRow(`SELECT COUNT(*),COALESCE(SUM(amount),0) FROM payment_splits WHERE payment_id=?`, payID).Scan(&lines, &sum); err != nil {
		t.Fatal(err)
	}
	if lines != 2 || sum != 21230000 {
		t.Fatalf("payment_splits: %d lines summing %d, want 2 summing 21230000", lines, sum)
	}

	// The report drill-down for each head lists the payment.
	for _, head := range []int64{f.headA, f.headB} {
		ps, err := s.ListPayments(t.Context(), PaymentListOptions{Month: "2026-06", HeadID: head, ProjectID: projectOfHead(t, s, head), Scope: ScopeAll, RequestScope: ScopeAll})
		if err != nil {
			t.Fatal(err)
		}
		if len(ps) != 1 || ps[0].ID != payID {
			t.Fatalf("payments listed for head %d = %+v, want the split payment %d", head, ps, payID)
		}
	}

	// A retired head keeps its row in the month it was charged.
	if _, err := s.DB().Exec(`UPDATE heads SET active=0 WHERE id=?`, f.headB); err != nil {
		t.Fatal(err)
	}
	if got, _ := gridActuals(t, s); got[f.headB] != 13030000 {
		t.Fatalf("retired Headquarters head shows %d, want its 13030000 share", got[f.headB])
	}
}

func TestPartialSplitPaymentProRata(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	headC := seedHead(t, s, "Site C", "Wages")
	id := seedStatutoryRequest(t, s, f, 1, "esi", 300001,
		f.line(t, s, f.headA, 100000), f.line(t, s, f.headB, 100000), f.line(t, s, headC, 100001))

	if _, err := payStatutory(t, s, f, id, 100000, "installment"); err != nil {
		t.Fatal(err)
	}
	got, total := gridActuals(t, s)
	// 100000 × 100000/300001 = 33333.2…: the first lines take 33333 each and
	// the last takes the remainder, so the lines sum to the payment exactly.
	if got[f.headA] != 33333 || got[f.headB] != 33333 || got[headC] != 33334 || total != 100000 {
		t.Fatalf("after the first installment: %d / %d / %d (total %d), want 33333 / 33333 / 33334 (100000)", got[f.headA], got[f.headB], got[headC], total)
	}

	// The balance completes each line exactly: no rounding drift across
	// installments.
	if _, err := payStatutory(t, s, f, id, 200001, "settled"); err != nil {
		t.Fatal(err)
	}
	got, total = gridActuals(t, s)
	if got[f.headA] != 100000 || got[f.headB] != 100000 || got[headC] != 100001 || total != 300001 {
		t.Fatalf("after settling: %d / %d / %d (total %d), want 100000 / 100000 / 100001 (300001)", got[f.headA], got[f.headB], got[headC], total)
	}
}

func TestStatutoryTDSPaymentAddsNothingToGrid(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	id := seedStatutoryRequest(t, s, f, 1, "tds", 200000)
	_, before := gridActuals(t, s)
	payID, err := payStatutory(t, s, f, id, 200000, "settled")
	if err != nil {
		t.Fatalf("paying a TDS statutory request with no head: %v", err)
	}
	if _, total := gridActuals(t, s); total != before {
		t.Fatalf("company total moved from %d to %d; a TDS payment is not budget spend", before, total)
	}
	p, err := s.Payment(t.Context(), payID)
	if err != nil {
		t.Fatal(err)
	}
	if p.HeadID != 0 || p.Amount != 200000 {
		t.Fatalf("payment head %d amount %d, want no head and 200000", p.HeadID, p.Amount)
	}
	var lines int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM payment_splits WHERE payment_id=?`, payID).Scan(&lines); err != nil {
		t.Fatal(err)
	}
	if lines != 0 {
		t.Fatalf("a TDS payment wrote %d split lines, want none", lines)
	}
}

// Only a statutory request outside the budget may be paid without a head: a
// headless EPF request or vendor invoice is still refused.
func TestHeadlessPaymentOnlyForStatutoryOutsideBudget(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	epf := seedStatutoryRequest(t, s, f, 1, "epf", 50000)
	invoice := insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000002", "status": "approved", "treatment": "budget", "type": "vendor_invoice",
		"amount": 50000, "approved_amount": 50000, "purpose": "Parts", "vendor_payee": "Acme",
		"requester_id": f.req.ID, "manager_id": f.mgrID, "approved_by": f.mgrID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	for name, id := range map[string]int64{"EPF without splits": epf, "vendor invoice": invoice} {
		if _, err := payStatutory(t, s, f, id, 50000, "settled"); !errors.Is(err, ErrValidation) {
			t.Errorf("%s with no head: err = %v, want ErrValidation", name, err)
		}
	}
}

// Splits follow their payment's voided_at, so voiding the payment drops every
// share. (A payment linked to a request has no void path in the product yet;
// the row is voided directly, as a later void path would leave it.)
func TestVoidSplitPaymentDropsAllShares(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	id := seedStatutoryRequest(t, s, f, 1, "pt", 30000, f.line(t, s, f.headA, 10000), f.line(t, s, f.headB, 20000))
	payID, err := payStatutory(t, s, f, id, 30000, "settled")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payments SET voided_at=CURRENT_TIMESTAMP, voided_by=?, void_reason='test' WHERE id=?`, f.acc.ID, payID); err != nil {
		t.Fatal(err)
	}
	got, total := gridActuals(t, s)
	if got[f.headA] != 0 || got[f.headB] != 0 || total != 0 {
		t.Fatalf("after the void: %d / %d (total %d), want nothing charged", got[f.headA], got[f.headB], total)
	}
}

// Regression: a recoverable payment never counts as spend, also next to split
// payments on the same head.
func TestRecoverablesStillExcluded(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	id := seedStatutoryRequest(t, s, f, 1, "epf", 30000, f.line(t, s, f.headA, 10000), f.line(t, s, f.headB, 20000))
	if _, err := payStatutory(t, s, f, id, 30000, "settled"); err != nil {
		t.Fatal(err)
	}
	rec := insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000002", "status": "completed", "treatment": "recoverable", "type": "employee_advance",
		"recoverable_category": "emd", "recoverable_category_id": recoverableCategoryID(t, s, "emd"),
		"project_id": projectOfHead(t, s, f.headA), "head_id": nil, "amount": 250000, "approved_amount": 250000,
		"purpose": "Deposit", "counterparty": "Ridge Metro", "expected_return_date": r4TextReturnDate, "repayment_notes": "Refund on close",
		"requester_id": f.req.ID, "manager_id": f.mgrID, "submitted_at": sqlNow,
	})
	// Both shapes: today's head-less recoverable payment and a legacy one that
	// still names a head.
	for _, head := range []any{nil, f.headA} {
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,'2026-06-20',250000,'Ridge Metro',?,?,'settled')`, head, f.acc.ID, rec); err != nil {
			t.Fatal(err)
		}
	}
	got, total := gridActuals(t, s)
	if got[f.headA] != 10000 || got[f.headB] != 20000 || total != 30000 {
		t.Fatalf("grid %d / %d (total %d), want only the split shares 10000 / 20000 (30000)", got[f.headA], got[f.headB], total)
	}
}

// A head charged through split lines has financial history and cannot move
// to another project.
func TestHeadWithSplitHistoryCannotMoveProject(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	seedStatutoryRequest(t, s, f, 1, "epf", 30000, f.line(t, s, f.headA, 10000), f.line(t, s, f.headB, 20000))
	_, err := s.UpsertHead(t.Context(), f.headB, projectOfHead(t, s, f.headA), "Staff costs", "5", true, 1)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("moving a head named on a split line: err = %v, want ErrValidation", err)
	}
}
