package store

import (
	"errors"
	"testing"
	"time"
)

// R3-4 (DAT-04, ADM-02): approval does not depend on the lock of the
// needed-by month. A late statutory payment, whose due date is in a month whose
// books are closed, is approved and paid in the current month. A payment's
// month is its paid_on, and that lock is unchanged: the positive control below
// locks the payment's own month and sees it refused, then reopens only that
// month and sees it accepted while the due month stays locked.
func TestLOCKOverdueStatutoryApprovedAndPaidWhileItsDueMonthIsLocked(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	accountant := seedUser(t, s, "lock-acc@example.com", "Lock Accountant", "admin")

	now := time.Now()
	lastMonth := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.Local)
	in := p.tdsInput()
	in.StatutoryPeriod = lastMonth.AddDate(0, -1, 0).Format("2006-01")
	in.NeededBy = lastMonth.AddDate(0, 0, 6).Format("2006-01-02") // due on the 7th of last month
	id, err := s.CreateRequest(ctx, p.am, in)
	if err != nil {
		t.Fatalf("an overdue statutory request was refused: %v", err)
	}
	dueMonth := lastMonth.Format("2006-01")
	if err := s.LockMonth(ctx, accountant, dueMonth, "Books closed"); err != nil {
		t.Fatal(err)
	}

	if err := s.ApproveRequest(ctx, p.approver, id, in.Amount, ""); err != nil {
		t.Fatalf("approving an overdue statutory request whose due month is locked: %v", err)
	}
	if got := requestStatus(t, s, id); got != "approved" {
		t.Fatalf("status = %q after approval, want approved", got)
	}

	if err := s.ReserveRequest(ctx, accountant, id); err != nil {
		t.Fatal(err)
	}
	pay := PaymentInput{PaidOn: todayISO(), Amount: in.Amount, PaymentMode: "neft", ReferenceNo: "UTR-LOCK-1"}
	thisMonth := now.Format("2006-01")
	if err := s.LockMonth(ctx, accountant, thisMonth, "Audit"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, accountant, id, pay, "settled", "", nil); !errors.Is(err, ErrLockedMonth) {
		t.Fatalf("a payment dated in a locked month: err = %v, want ErrLockedMonth", err)
	}
	if err := s.UnlockMonth(ctx, accountant, thisMonth, "Audit done"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, accountant, id, pay, "settled", "", nil); err != nil {
		t.Fatalf("a payment dated in an open month, due month still locked: %v", err)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status = %q after the payment, want completed", got)
	}
}

// R3-4 on the Accounts-review path: with Accounts review on, the Accounts
// Manager pays on a verbal approval and assigns it while the request's needed-by
// month is locked. The positive control locks the payment's own month and sees
// the payment refused, then reopens it and sees it saved.
func TestLOCKPayOnVerbalAndAssignIgnoresTheNeededByMonthLock(t *testing.T) {
	ctx := t.Context()
	f := newReviewFixture(t)
	f.enable(t, true)
	now := time.Now()
	lastMonth := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.Local)
	extra := requesterVerbal(f.requester.ID)
	extra["needed_by"] = lastMonth.AddDate(0, 0, 14).Format("2006-01-02")
	id := seedUrgentPending(t, f.s, 970, f.requester.ID, f.manager.ID, f.headID, extra)
	if err := f.s.LockMonth(ctx, f.admin, lastMonth.Format("2006-01"), "Books closed"); err != nil {
		t.Fatal(err)
	}

	if err := f.s.PayOnVerbalAndAssign(ctx, f.am, id, true, nil, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatalf("pay on verbal and assign with the needed-by month locked: %v", err)
	}
	if req, _ := f.s.Request(ctx, id); req.Status != "processing" || req.ProcessingBy == nil || *req.ProcessingBy != f.acc1.ID {
		t.Fatalf("after verbal assign: status %q holder %v, want processing by %d", req.Status, req.ProcessingBy, f.acc1.ID)
	}

	thisMonth := now.Format("2006-01")
	if err := f.s.LockMonth(ctx, f.admin, thisMonth, "Audit"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, verbalPayment(todayISO()), "settled", "", nil); !errors.Is(err, ErrLockedMonth) {
		t.Fatalf("a payment dated in a locked month: err = %v, want ErrLockedMonth", err)
	}
	if err := f.s.UnlockMonth(ctx, f.admin, thisMonth, "Audit done"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, verbalPayment(todayISO()), "settled", "", nil); err != nil {
		t.Fatalf("a payment dated in an open month, needed-by month still locked: %v", err)
	}
}

// R3-4: recording a verbal approval afterwards does not check the needed-by
// month either.
func TestLOCKRecordApprovalIgnoresTheNeededByMonthLock(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	p := seedVerbalParty(t, s)
	id := plantVerbalPaid(t, s, p, 1, "")
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET needed_by='2026-10-15' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := s.LockMonth(ctx, p.accountant, "2026-10", "Books closed"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordApproval(ctx, p.manager, id, "", r2VerbalRevision(t, s, id), true); err != nil {
		t.Fatalf("recording an approval whose needed-by month is locked: %v", err)
	}
	if action, _ := lastAudit(t, s, id); action != "record_approval" {
		t.Fatalf("last audit action = %q, want record_approval", action)
	}
}
