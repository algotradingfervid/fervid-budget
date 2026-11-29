package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Round-1 fixes on the review side: USR-01 (R1-10), DAT-08 (R1-9) and
// INP-01 (split-line cap).

// payDeductionsTotal is what the payment_deductions rows of a request's
// payments add up to.
func payDeductionsTotal(t *testing.T, s *Store, requestID int64) int64 {
	t.Helper()
	return cr5Count(t, s, `SELECT COALESCE(SUM(pd.amount),0) FROM payment_deductions pd JOIN payments py ON py.id=pd.payment_id WHERE py.request_id=?`, requestID)
}

// USR-01 / R1-10: after an installment the request is back in review. The
// review's gross is the unpaid balance, the deductions entered now ride on
// the next payment, and those already applied stay with the earlier one.
func TestR1ReviewReReviewDeductionsApplyToNextPayment(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := f.fxaAssignedWithNote(t) // ₹1,00,000 with TDS ₹2,000
	first, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 4800000, PaymentMode: "neft", ReferenceNo: "UTR-R1"}, "installment", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a, d := paymentColumns(t, f.s, first); a != 5000000 || d != 200000 {
		t.Fatalf("first payment %d/%d, want 5000000/200000", a, d)
	}
	if got := requestStatus(t, f.s, id); got != "accounts_review" {
		t.Fatalf("after the installment status = %q, want accounts_review", got)
	}
	// The lines already applied are not the next payment's.
	if ds, err := f.s.RequestDeductions(ctx, id); err != nil || len(ds) != 0 {
		t.Errorf("lines left for the next payment = %+v, %v; want none", ds, err)
	}
	// The gross is the ₹50,000 balance: ₹60,000 of deductions leaves nothing,
	// although it is less than the ₹1,00,000 approved.
	err = f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Deductions: []Deduction{{Kind: "tds", Amount: 6000000}}, Revision: f.revision(t, id)}, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), MsgNetNotPositive) {
		t.Fatalf("deductions above the balance = %v, want the net-not-positive refusal", err)
	}
	// New deductions on the balance are accepted and kept for the next payment.
	next := []Deduction{{Kind: "tds", Section: "194C", Rate: "2", Amount: 100000}}
	if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Deductions: next, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatalf("new deductions on re-review: %v", err)
	}
	// Bank above the new net (₹49,000) is refused; the net settles it.
	if _, err := f.s.RecordPaymentForRequest(ctx, f.acc2, id, PaymentInput{PaidOn: todayISO(), Amount: 5000000, PaymentMode: "neft", ReferenceNo: "UTR-R2"}, "settled", "", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("bank above the net = %v, want ErrValidation", err)
	}
	second, err := f.s.RecordPaymentForRequest(ctx, f.acc2, id, PaymentInput{PaidOn: todayISO(), Amount: 4900000, PaymentMode: "neft", ReferenceNo: "UTR-R2"}, "settled", "", nil)
	if err != nil {
		t.Fatalf("second payment: %v", err)
	}
	if a, d := paymentColumns(t, f.s, second); a != 5000000 || d != 100000 {
		t.Fatalf("second payment %d/%d, want 5000000/100000", a, d)
	}
	if lines, _ := f.s.PaymentDeductions(ctx, second); len(lines) != 1 || lines[0] != next[0] {
		t.Fatalf("second payment lines = %+v, want %+v", lines, next)
	}
	if lines, _ := f.s.PaymentDeductions(ctx, first); len(lines) != 1 || lines[0] != reviewTDS2000[0] {
		t.Fatalf("first payment lines = %+v, want them unchanged", lines)
	}
	req, _ := f.s.Request(ctx, id)
	if req.Status != "completed" || req.PaidAmount != 10000000 {
		t.Fatalf("status %q paid %d, want completed at 10000000", req.Status, req.PaidAmount)
	}
	if got := payDeductionsTotal(t, f.s, id); got != 300000 {
		t.Fatalf("deductions across payments = %d, want 300000", got)
	}
	if got := gridActual(t, f.s, todayISO()[:7], f.headID); got != 10000000 {
		t.Fatalf("grid = %d, want the gross once", got)
	}
}

// Positive control for R1-10: a re-review with no deductions sends the
// balance with none, and the earlier payment keeps its own.
func TestR1ReviewReReviewWithoutDeductions(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := f.fxaAssignedWithNote(t)
	if _, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 4800000, PaymentMode: "neft", ReferenceNo: "UTR-N1"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	second, err := f.s.RecordPaymentForRequest(ctx, f.acc2, id, PaymentInput{PaidOn: todayISO(), Amount: 5000000, PaymentMode: "neft", ReferenceNo: "UTR-N2"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a, d := paymentColumns(t, f.s, second); a != 5000000 || d != 0 {
		t.Fatalf("second payment %d/%d, want 5000000/0", a, d)
	}
	if got := payDeductionsTotal(t, f.s, id); got != 200000 {
		t.Fatalf("deductions across payments = %d, want the first payment's 200000", got)
	}
}

// verbalPayout is an urgent ₹1,85,000 request the Accounts Manager took on
// its verbal approval with TDS ₹3,700, assigned to acc1.
func (f *reviewFixture) verbalPayout(t *testing.T, seq int) int64 {
	t.Helper()
	id := seedUrgentPending(t, f.s, seq, f.requester.ID, f.manager.ID, f.headID, requesterVerbal(f.requester.ID))
	if err := f.s.PayOnVerbalAndAssign(t.Context(), f.am, id, true, nil,
		AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id), Deductions: []Deduction{{Kind: "tds", Section: "194C", Rate: "2", Amount: 370000}}}, true); err != nil {
		t.Fatal(err)
	}
	return id
}

// DAT-08 / R1-9: releasing a verbal pay-out back to pending drops the
// deductions the pay-out set. Approved later for less than they came to, and
// with Accounts review switched off, the request is still payable in full.
func TestR1ReviewVerbalReleaseDropsPayoutDeductions(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := f.verbalPayout(t, 960)
	back, err := f.s.ReleaseRequest(ctx, f.acc1, id, "approver wants to look again", true, false)
	if err != nil || !back {
		t.Fatalf("release = %v, %v; want back to pending", back, err)
	}
	if ds, err := f.s.RequestDeductions(ctx, id); err != nil || len(ds) != 0 {
		t.Errorf("deductions after release to pending = %+v, %v; want none", ds, err)
	}
	f.enable(t, false)
	if err := f.s.ApproveRequest(ctx, f.manager, id, 300000, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReserveRequest(ctx, f.acc2, id); err != nil {
		t.Fatal(err)
	}
	pay, err := f.s.RecordPaymentForRequest(ctx, f.acc2, id, PaymentInput{PaidOn: todayISO(), Amount: 300000, PaymentMode: "neft", ReferenceNo: "UTR-V1"}, "settled", "", nil)
	if err != nil {
		t.Fatalf("payment after the release: %v", err)
	}
	if a, d := paymentColumns(t, f.s, pay); a != 300000 || d != 0 {
		t.Fatalf("payment %d/%d, want 300000/0", a, d)
	}
	if got := requestStatus(t, f.s, id); got != "completed" {
		t.Fatalf("status = %q, want completed", got)
	}
}

// R1-9 with review on: after the release the next review starts again, and
// the payment carries exactly the deductions that review set.
func TestR1ReviewVerbalReleaseThenReviewedDeductions(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := f.verbalPayout(t, 961)
	if _, err := f.s.ReleaseRequest(ctx, f.acc1, id, "approver wants to look again", true, false); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ApproveRequest(ctx, f.manager, id, 18500000, ""); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, f.s, id); got != "accounts_review" {
		t.Fatalf("status = %q, want accounts_review", got)
	}
	ds := []Deduction{{Kind: "tds", Section: "194J", Rate: "1", Amount: 185000}}
	if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc2.ID, Deductions: ds, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	pay, err := f.s.RecordPaymentForRequest(ctx, f.acc2, id, PaymentInput{PaidOn: todayISO(), Amount: 18315000, PaymentMode: "neft", ReferenceNo: "UTR-V2"}, "settled", "", nil)
	if err != nil {
		t.Fatalf("payment: %v", err)
	}
	if a, d := paymentColumns(t, f.s, pay); a != 18500000 || d != 185000 {
		t.Fatalf("payment %d/%d, want 18500000/185000", a, d)
	}
	if lines, _ := f.s.PaymentDeductions(ctx, pay); len(lines) != 1 || lines[0] != ds[0] {
		t.Fatalf("payment lines = %+v, want %+v", lines, ds)
	}
}

// Positive control for R1-9: a release of Accounts-Manager-assigned work
// that is not a verbal pay-out goes back to review with its deductions.
func TestR1ReviewReleaseToReviewKeepsDeductions(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.cr5Assigned(t, reviewTDS2000)
	if back, err := f.s.ReleaseRequest(t.Context(), f.acc1, id, "wrong account", true, false); err != nil || back {
		t.Fatalf("release = %v, %v", back, err)
	}
	if ds, _ := f.s.RequestDeductions(t.Context(), id); len(ds) != 1 || ds[0] != reviewTDS2000[0] {
		t.Fatalf("deductions after release to review = %+v, want kept", ds)
	}
}

// INP-01: a statutory request is split across at most MaxSplitLines lines.
func TestR1ReviewStatutorySplitLineLimit(t *testing.T) {
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	lines := func(n int) RequestInput {
		in := p.epfInput()
		in.Splits = nil
		for i := 0; i < n; i++ {
			in.Splits = append(in.Splits, Split{ProjectID: p.hqProject, HeadID: p.hqHead, Amount: 100})
		}
		in.Amount = int64(n) * 100
		return in
	}
	if _, err := s.CreateRequest(t.Context(), p.am, lines(MaxSplitLines)); err != nil {
		t.Fatalf("%d lines: %v", MaxSplitLines, err)
	}
	in := lines(MaxSplitLines + 1)
	in.StatutoryPeriod = "2026-09"
	_, err := s.CreateRequest(t.Context(), p.am, in)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "at most 50") {
		t.Fatalf("%d lines = %v, want the line-limit refusal", MaxSplitLines+1, err)
	}
}

// R1-10 and the comparison report: each payment's deduction lines count in
// the month that payment was made. The first installment is dated last
// month, the re-reviewed balance this month.
func TestR1ReviewDeductionsCountInTheirPaymentsMonth(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := f.fxaAssignedWithNote(t) // TDS ₹2,000
	now := time.Now()
	thisMonth := now.Format("2006-01")
	lastMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local).AddDate(0, -1, 0)
	if _, err := historicalSettlement(ctx, f.s, f.acc1, id, PaymentInput{PaidOn: lastMonth.AddDate(0, 0, 14).Format(time.DateOnly), Amount: 4800000,
		PaymentMode: "neft", ReferenceNo: "UTR-M1"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc2.ID,
		Deductions: []Deduction{{Kind: "tds", Section: "194C", Rate: "2", Amount: 100000}}, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RecordPaymentForRequest(ctx, f.acc2, id, PaymentInput{PaidOn: todayISO(), Amount: 4900000,
		PaymentMode: "neft", ReferenceNo: "UTR-M2"}, "settled", "", nil); err != nil {
		t.Fatal(err)
	}
	rows, err := f.s.DeductionComparison(ctx, lastMonth.Format("2006-01"), thisMonth, allPayments)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]int64{}
	for _, r := range rows {
		if r.Kind == "tds" {
			got[r.Period] = [2]int64{r.Deducted, int64(r.DeductionPayments)}
		}
	}
	want := map[string][2]int64{lastMonth.Format("2006-01"): {200000, 1}, thisMonth: {100000, 1}}
	if len(got) != 2 || got[lastMonth.Format("2006-01")] != want[lastMonth.Format("2006-01")] || got[thisMonth] != want[thisMonth] {
		t.Fatalf("TDS by month = %v, want %v", got, want)
	}
}

// The deduction lines move onto the payment that carries them. Accounts
// review is switched off after the review, so the balance after the
// installment skips review and goes straight back to 'approved'; the second
// payment must not carry the first one's lines again.
func TestR1ReviewInstallmentWithoutReReviewCarriesLinesOnce(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := f.fxaAssignedWithNote(t) // TDS ₹2,000, assigned to acc1
	f.enable(t, false)
	first, err := f.s.RecordPaymentForRequest(ctx, f.acc1, id, PaymentInput{PaidOn: todayISO(), Amount: 4800000,
		PaymentMode: "neft", ReferenceNo: "UTR-O1"}, "installment", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, f.s, id); got != "approved" {
		t.Fatalf("after the installment status = %q, want approved (no re-review)", got)
	}
	if err := f.s.ReserveRequest(ctx, f.acc2, id); err != nil {
		t.Fatal(err)
	}
	second, err := f.s.RecordPaymentForRequest(ctx, f.acc2, id, PaymentInput{PaidOn: todayISO(), Amount: 5000000,
		PaymentMode: "neft", ReferenceNo: "UTR-O2"}, "settled", "", nil)
	if err != nil {
		t.Fatalf("second payment of the full balance: %v", err)
	}
	if a, d := paymentColumns(t, f.s, first); a != 5000000 || d != 200000 {
		t.Fatalf("first payment %d/%d, want 5000000/200000", a, d)
	}
	if a, d := paymentColumns(t, f.s, second); a != 5000000 || d != 0 {
		t.Fatalf("second payment %d/%d, want 5000000/0 (the lines carried once)", a, d)
	}
	if got := payDeductionsTotal(t, f.s, id); got != 200000 {
		t.Fatalf("deductions across payments = %d, want 200000", got)
	}
	cr5Integrity(t, f.s)
}
