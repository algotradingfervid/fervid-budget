package store

import (
	"errors"
	"math"
	"strings"
	"testing"

	"fervidbudget/internal/money"
)

// CR-03/05 review workflow rules (rulings R1–R4, R7, R11): who holds a
// request when it leaves processing, when it may be sent back, what a send
// back keeps, who may hand Accounts-Manager-assigned work on, locked
// deductions, and the money caps on deduction and split lines.

// fxaHolder reads the columns R1 clears whenever a request leaves processing.
func fxaHolder(t *testing.T, s *Store, id int64) (status string, holder, assignedBy *int64, note string) {
	t.Helper()
	req, err := s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return req.Status, req.ProcessingBy, req.AssignedBy, req.AssignNote
}

// fxaAssignedWithNote is a request the Accounts Manager approved with TDS and
// assigned to acc1 with a note.
func (f *reviewFixture) fxaAssignedWithNote(t *testing.T) int64 {
	t.Helper()
	id := f.inReview(t, nil)
	if err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: reviewTDS2000,
		Note: "Pay before Friday", Revision: f.revision(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	return id
}

// fxaPayment plants a live (or voided) payment of amount on a request.
func (f *reviewFixture) fxaPayment(t *testing.T, id, amount int64, voided bool) {
	t.Helper()
	voidedAt := any(nil)
	if voided {
		voidedAt = sqlNow
	}
	if _, err := f.s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id,settlement,voided_at)
		VALUES(?,date('now'),?,'Sundaram','neft','UTR-FXA',?,?,'partial',?)`, f.headID, amount, f.acc1.ID, id, voidedAt); err != nil {
		t.Fatal(err)
	}
}

// R1: an installment with the switch on puts the balance back in Accounts
// review with no holder, no assigner and no note; with the switch off it goes
// back to 'approved' as before, still without the assigner.
func TestFxaInstallmentLeavesProcessingClean(t *testing.T) {
	for _, on := range []bool{true, false} {
		f := newReviewFixture(t)
		f.enable(t, true)
		id := f.fxaAssignedWithNote(t)
		f.enable(t, on)
		if _, err := f.s.RecordPaymentForRequest(t.Context(), f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 4800000, PaymentMode: "neft", ReferenceNo: "UTR-I1"}, "installment", "", nil); err != nil {
			t.Fatal(err)
		}
		want := "approved"
		if on {
			want = "accounts_review"
		}
		status, holder, assignedBy, note := fxaHolder(t, f.s, id)
		if status != want || holder != nil || assignedBy != nil || note != "" {
			t.Fatalf("switch on=%v: status %q holder %v assigned_by %v note %q, want %s and all cleared", on, status, holder, assignedBy, note, want)
		}
	}
}

// An installment's history line says where the balance went: back to
// Accounts review while the switch is on, "remains approved for payment" as
// today while it is off. Both the plain line and the one for a payment that
// carried deductions.
func TestFxaInstallmentHistoryWording(t *testing.T) {
	for _, on := range []bool{true, false} {
		for _, ds := range [][]Deduction{nil, reviewTDS2000} {
			f := newReviewFixture(t)
			f.enable(t, true)
			id := f.inReview(t, nil)
			if err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Deductions: ds, Revision: f.revision(t, id)}, true); err != nil {
				t.Fatal(err)
			}
			f.enable(t, on)
			if _, err := f.s.RecordPaymentForRequest(t.Context(), f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 4000000, PaymentMode: "neft", ReferenceNo: "UTR-W1"}, "installment", "", nil); err != nil {
				t.Fatal(err)
			}
			// ₹1,00,000 approved; ₹40,000 bank plus any ₹2,000 TDS settled.
			left := "₹60,000.00"
			if len(ds) > 0 {
				left = "₹58,000.00"
			}
			want := left + " remains approved for payment"
			if on {
				want = left + " remains, back to Accounts review"
			}
			sum := lastAuditSummary(t, f.s, id, "installment")
			if !strings.HasPrefix(sum, "Lakshmi Iyer recorded ") || !strings.HasSuffix(sum, want) {
				t.Errorf("switch on=%v, deductions=%d: summary %q, want it to end %q", on, len(ds), sum, want)
			}
		}
	}
}

// R1: a settled payment is not "leaving processing" for another round: the
// request completes and keeps who paid it.
func TestFxaSettledPaymentKeepsItsHolder(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.fxaAssignedWithNote(t)
	if _, err := f.s.RecordPaymentForRequest(t.Context(), f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 9800000, PaymentMode: "neft", ReferenceNo: "UTR-S1"}, "settled", "", nil); err != nil {
		t.Fatal(err)
	}
	status, holder, _, _ := fxaHolder(t, f.s, id)
	if status != "completed" || holder == nil || *holder != f.acc1.ID {
		t.Fatalf("settled: status %q holder %v", status, holder)
	}
}

// R1: a release clears the Accounts Manager's note with the assignment, on
// every release path.
func TestFxaReleaseClearsAssignNote(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.fxaAssignedWithNote(t)
	if _, err := f.s.ReleaseRequest(t.Context(), f.acc1, id, "bank amount must differ", true, false); err != nil {
		t.Fatal(err)
	}
	if status, holder, assignedBy, note := fxaHolder(t, f.s, id); status != "accounts_review" || holder != nil || assignedBy != nil || note != "" {
		t.Fatalf("released: status %q holder %v assigned_by %v note %q", status, holder, assignedBy, note)
	}
	// A verbal pay-out the Accounts Manager assigned goes back to pending.
	verbal := seedUrgentPending(t, f.s, 960, f.requester.ID, f.manager.ID, f.headID, requesterVerbal(f.requester.ID))
	if err := f.s.PayOnVerbalAndAssign(t.Context(), f.am, verbal, true, nil, AccountsDecision{AssigneeID: f.acc1.ID, Note: "Urgent: site stops otherwise"}, true); err != nil {
		t.Fatal(err)
	}
	back, err := f.s.ReleaseRequest(t.Context(), f.acc1, verbal, "approver wants to see it first", true, false)
	if err != nil || !back {
		t.Fatalf("verbal release: back=%v err=%v", back, err)
	}
	if status, holder, assignedBy, note := fxaHolder(t, f.s, verbal); status != "pending" || holder != nil || assignedBy != nil || note != "" {
		t.Fatalf("verbal released: status %q holder %v assigned_by %v note %q", status, holder, assignedBy, note)
	}
}

// R1: continue-after-partial clears the note too, with the switch on or off.
func TestFxaContinuePartialClearsAssignNote(t *testing.T) {
	for _, on := range []bool{true, false} {
		f := newReviewFixture(t)
		f.enable(t, on)
		id := f.inReview(t, requestRow{"status": "partial_review", "processing_by": f.acc1.ID, "assigned_by": f.am.ID, "assign_note": "Pay before Friday"})
		f.fxaPayment(t, id, 4000000, false)
		if err := f.s.ContinuePartial(t.Context(), f.manager, id, "pay the rest next week"); err != nil {
			t.Fatal(err)
		}
		if _, holder, assignedBy, note := fxaHolder(t, f.s, id); holder != nil || assignedBy != nil || note != "" {
			t.Fatalf("switch on=%v: holder %v assigned_by %v note %q", on, holder, assignedBy, note)
		}
	}
}

// R2: once money has gone out, the request cannot be sent back to its
// approver. A voided payment does not count, and without one it still works.
func TestFxaSendBackRefusedAfterPayment(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	paid := f.inReview(t, nil)
	f.fxaPayment(t, paid, 4000000, false)
	err := f.s.AccountsSendBack(t.Context(), f.am, paid, "Invoice is for Block D, not C", f.revision(t, paid), true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "Money has already gone out on this request. Release or reassign it instead of sending it back.") {
		t.Fatalf("send back after a payment: %v", err)
	}
	if got := requestStatus(t, f.s, paid); got != "accounts_review" {
		t.Fatalf("refused send back moved it to %q", got)
	}
	// Positive controls: a voided payment only, and no payment at all.
	voided := f.inReview(t, nil)
	f.fxaPayment(t, voided, 4000000, true)
	for _, id := range []int64{voided, f.inReview(t, nil)} {
		if err := f.s.AccountsSendBack(t.Context(), f.am, id, "Invoice is for Block D, not C", f.revision(t, id), true); err != nil {
			t.Fatalf("send back of %d: %v", id, err)
		}
	}
}

// R3: a send back drops the request's deduction lines, so the next review
// starts again from the vendor suggestion. A refused send back keeps them.
func TestFxaSendBackDropsDeductions(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	addDraft := func(id int64) {
		if _, err := f.s.DB().Exec(`INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order) VALUES(?,'tds','194C','2',200000,'',0)`, id); err != nil {
			t.Fatal(err)
		}
	}
	id := f.inReview(t, nil)
	addDraft(id)
	if err := f.s.AccountsSendBack(t.Context(), f.am, id, "Invoice is for Block D, not C", f.revision(t, id), true); err != nil {
		t.Fatal(err)
	}
	if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM request_deductions WHERE request_id=?`, id); n != 0 {
		t.Fatalf("send back kept %d deduction lines", n)
	}
	// Control: refused for a short comment, the draft stays.
	kept := f.inReview(t, nil)
	addDraft(kept)
	if err := f.s.AccountsSendBack(t.Context(), f.am, kept, "too short", f.revision(t, kept), true); !errors.Is(err, ErrValidation) {
		t.Fatalf("short comment: %v", err)
	}
	if n := cr5Count(t, f.s, `SELECT COUNT(*) FROM request_deductions WHERE request_id=?`, kept); n != 1 {
		t.Fatalf("refused send back left %d deduction lines, want 1", n)
	}
}

// fxaReviewerWithoutAssign holds every Accounts Manager grant except
// reservation:assign.
func (f *reviewFixture) fxaReviewerWithoutAssign(t *testing.T) User {
	t.Helper()
	roleID, err := f.s.CreateRole(t.Context(), f.admin, "Reviewer", "reviews but may not assign")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB().Exec(`INSERT INTO role_permissions(role_id,resource,action)
		SELECT ?, resource, action FROM role_permissions WHERE role_id=? AND NOT (resource='reservation' AND action='assign')`,
		roleID, roleIDNamed(t, f.s, "Accounts Manager")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB().Exec(`INSERT INTO role_data_scope SELECT ?, resource, scope FROM role_data_scope WHERE role_id=?`,
		roleID, roleIDNamed(t, f.s, "Accounts Manager")); err != nil {
		t.Fatal(err)
	}
	return withRole(t, f.s, f.admin, "rita@example.com", "Rita Reviewer", "Reviewer")
}

// R4: approve-and-assign also needs reservation:assign, refused by the
// handler's grant and again inside the transaction.
func TestFxaApproveNeedsAssignGrant(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	reviewer := f.fxaReviewerWithoutAssign(t)
	id := f.inReview(t, nil)
	if err := f.s.AccountsApprove(t.Context(), reviewer, id, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("approve without reservation:assign = %v, want ErrForbidden", err)
	}
	verbal := seedUrgentPending(t, f.s, 961, f.requester.ID, f.manager.ID, f.headID, requesterVerbal(f.requester.ID))
	if err := f.s.PayOnVerbalAndAssign(t.Context(), reviewer, verbal, true, nil, AccountsDecision{AssigneeID: f.acc1.ID}, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("verbal assign without reservation:assign = %v, want ErrForbidden", err)
	}
	if got := requestStatus(t, f.s, verbal); got != "pending" {
		t.Fatalf("refused verbal assign left it %q", got)
	}
	// Control: the Accounts Manager role holds it.
	if err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatalf("Accounts Manager approve: %v", err)
	}
}

// R4: handing on Accounts-Manager-assigned work applies the assignee rules
// and records the new assigner; reservation:assign alone is enough for it,
// but not for a self-reserved request.
func TestFxaReassignAssignedWork(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.fxaAssignedWithNote(t)
	for name, to := range map[string]int64{"cannot record payments": f.clerk.ID, "deactivated": f.gone.ID} {
		if err := f.s.ReassignReservation(t.Context(), f.am, id, to, "Lakshmi is on leave", true, true); !errors.Is(err, ErrValidation) {
			t.Fatalf("reassign to someone who %s = %v, want ErrValidation", name, err)
		}
	}
	if err := f.s.ReassignReservation(t.Context(), f.am, id, f.acc2.ID, "Lakshmi is on leave", false, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("reassign with neither grant = %v", err)
	}
	// Control: reservation:assign alone hands it on.
	if err := f.s.ReassignReservation(t.Context(), f.am, id, f.acc2.ID, "Lakshmi is on leave", false, true); err != nil {
		t.Fatalf("reassign with reservation:assign: %v", err)
	}
	status, holder, assignedBy, note := fxaHolder(t, f.s, id)
	if status != "processing" || holder == nil || *holder != f.acc2.ID || assignedBy == nil || *assignedBy != f.am.ID || note != "Pay before Friday" {
		t.Fatalf("after reassign: status %q holder %v assigned_by %v note %q", status, holder, assignedBy, note)
	}
	// An admin handing it on becomes its assigner.
	if err := f.s.ReassignReservation(t.Context(), f.admin, id, f.acc1.ID, "back from leave", true, false); err != nil {
		t.Fatalf("admin reassign: %v", err)
	}
	if _, _, assignedBy, _ := fxaHolder(t, f.s, id); assignedBy == nil || *assignedBy != f.admin.ID {
		t.Fatalf("assigned_by after admin reassign = %v, want %d", assignedBy, f.admin.ID)
	}
	// A self-reserved in-flight request still needs reservation:reassign.
	old := seedApprovedRequest(t, f.s, 902, f.requester.ID, f.manager.ID, f.headID, 500000, 500000)
	if err := f.s.ReserveRequest(t.Context(), f.acc1, old); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReassignReservation(t.Context(), f.am, old, f.acc2.ID, "Lakshmi is on leave", false, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("reassign a self-reserved request with assign only = %v, want ErrForbidden", err)
	}
	if err := f.s.ReassignReservation(t.Context(), f.am, old, f.acc2.ID, "Lakshmi is on leave", true, false); err != nil {
		t.Fatalf("reassign a self-reserved request with reassign: %v", err)
	}
	if _, _, assignedBy, _ := fxaHolder(t, f.s, old); assignedBy != nil {
		t.Fatalf("self-reserved request gained an assigner: %v", assignedBy)
	}
}

// ReassignReservation reads the actor's grants inside the transaction: a
// grant removed between the form loading and the POST is refused even though
// the handler's (stale) flags still say yes.
func TestFxaReassignRereadsGrantsInTx(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	roleID, err := f.s.CreateRole(t.Context(), f.admin, "Deputy", "Accounts Manager stand-in")
	if err != nil {
		t.Fatal(err)
	}
	amRole := roleIDNamed(t, f.s, "Accounts Manager")
	if _, err := f.s.DB().Exec(`INSERT INTO role_permissions(role_id,resource,action) SELECT ?, resource, action FROM role_permissions WHERE role_id=?`, roleID, amRole); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB().Exec(`INSERT INTO role_data_scope SELECT ?, resource, scope FROM role_data_scope WHERE role_id=?`, roleID, amRole); err != nil {
		t.Fatal(err)
	}
	deputy := withRole(t, f.s, f.admin, "dev@example.com", "Dev Deputy", "Deputy")
	first, second := f.fxaAssignedWithNote(t), f.fxaAssignedWithNote(t)
	// Control: with both grants held, the deputy hands it on.
	if err := f.s.ReassignReservation(t.Context(), deputy, first, f.acc2.ID, "Lakshmi is on leave", true, true); err != nil {
		t.Fatalf("reassign with the grants held: %v", err)
	}
	if _, err := f.s.DB().Exec(`DELETE FROM role_permissions WHERE role_id=? AND resource='reservation' AND action IN ('reassign','assign')`, roleID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReassignReservation(t.Context(), deputy, second, f.acc2.ID, "Lakshmi is on leave", true, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("reassign after the grants were removed = %v, want ErrForbidden", err)
	}
	if _, holder, _, _ := fxaHolder(t, f.s, second); holder == nil || *holder != f.acc1.ID {
		t.Fatalf("refused reassign moved the holder to %v", holder)
	}
}

// addLine's total-overflow guard is a backstop the per-line cap makes
// unreachable from real input, so it is exercised directly.
func TestFxaAddLineOverflowBackstop(t *testing.T) {
	if got, err := addLine(math.MaxInt64-10, 10); err != nil || got != math.MaxInt64 {
		t.Fatalf("a total that just fits = %d, %v", got, err)
	}
	if _, err := addLine(math.MaxInt64-5, 10); !errors.Is(err, ErrValidation) {
		t.Fatalf("a total that overflows = %v, want ErrValidation", err)
	}
}

// R7: once a payment exists, a later review may post no deductions at all;
// the lines that travelled on the first payment stay. A changed line is
// still refused.
func TestFxaLockedReviewAcceptsNoDeductions(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.fxaAssignedWithNote(t)
	if _, err := f.s.RecordPaymentForRequest(t.Context(), f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 4800000, PaymentMode: "neft", ReferenceNo: "UTR-I2"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	changed := []Deduction{{Kind: "tds", Section: "194C", Rate: "2", Amount: 300000}}
	if err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Deductions: changed, Revision: f.revision(t, id)}, true); !errors.Is(err, ErrValidation) {
		t.Fatalf("changed deductions on a locked request = %v, want ErrValidation", err)
	}
	if err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatalf("no deductions on a locked request: %v", err)
	}
	if ds, _ := f.s.RequestDeductions(t.Context(), id); len(ds) != 1 || ds[0].Amount != 200000 {
		t.Fatalf("locked lines after the second review = %+v", ds)
	}
}

// R11: a deduction line above the 100-crore entry cap is refused on its own;
// a line at the cap is accepted.
func TestFxaDeductionLineCap(t *testing.T) {
	gross := 3 * money.MaxAmount
	if err := ValidateDeductions(gross, []Deduction{{Kind: "tds", Amount: money.MaxAmount}}); err != nil {
		t.Fatalf("a line at the cap: %v", err)
	}
	err := ValidateDeductions(gross, []Deduction{{Kind: "tds", Amount: money.MaxAmount + 1}})
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "100 crore") {
		t.Fatalf("a line over the cap = %v", err)
	}
	if _, err := CleanDeductions(math.MaxInt64, []Deduction{{Kind: "tds", Amount: money.MaxAmount + 1}}); !errors.Is(err, ErrValidation) {
		t.Fatalf("CleanDeductions over the cap = %v", err)
	}
}

// R11: a split line above the cap is refused on its own; a line at the cap
// is accepted.
func TestFxaSplitLineCap(t *testing.T) {
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	in := p.epfInput()
	in.Amount = money.MaxAmount
	in.Splits = []Split{{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: money.MaxAmount}}
	if _, err := s.CreateRequest(t.Context(), p.am, in); err != nil {
		t.Fatalf("a split line at the cap: %v", err)
	}
	in.Splits = []Split{
		{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: money.MaxAmount + 1},
		{ProjectID: p.metProject, HeadID: p.metHead, Amount: 1},
	}
	_, err := s.CreateRequest(t.Context(), p.am, in)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "100 crore") {
		t.Fatalf("a split line over the cap = %v", err)
	}
}
