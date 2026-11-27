package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// deductionsFixture plants a vendor-invoice request approved for gross, held
// for processing by the accountant, with the given deduction lines saved on the
// request the way Accounts review leaves them. There is no review flow on this
// branch, so the lines are written directly.
func deductionsFixture(t *testing.T, s *Store, gross int64, ds ...Deduction) (acc User, headID, vendorID, id int64) {
	t.Helper()
	ctx := t.Context()
	acc, req, mgrID, headID := seedRequestParty(t, s)
	vendorID = seedVendorNamed(t, s, "Sundaram Electricals Pvt Ltd")
	id = seedVendorRequest(t, s, 141, "approved", req.ID, mgrID, headID, vendorID, gross)
	for i, d := range ds {
		if _, err := s.DB().ExecContext(ctx, `INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order) VALUES(?,?,?,?,?,?,?)`,
			id, d.Kind, d.Section, d.Rate, d.Amount, d.Note, i); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ReserveRequest(ctx, acc, id); err != nil {
		t.Fatal(err)
	}
	return acc, headID, vendorID, id
}

func todayISO() string { return time.Now().Format(time.DateOnly) }

func paymentColumns(t *testing.T, s *Store, id int64) (amount, deductions int64) {
	t.Helper()
	if err := s.DB().QueryRowContext(t.Context(), `SELECT amount,deductions_total FROM payments WHERE id=?`, id).Scan(&amount, &deductions); err != nil {
		t.Fatal(err)
	}
	return amount, deductions
}

var tds2000 = Deduction{Kind: "tds", Section: "194C", Rate: "2", Amount: 200000}

// Review focus 1: ₹1,00,000 approved, ₹2,000 TDS, ₹98,000 to the bank. The
// request completes at the full ₹1,00,000 with no short-payment reason, and
// every sum (grid, request paid, vendor paid this year) counts ₹1,00,000 once.
func TestPaymentWithDeductionsSettlesAtGross(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, headID, _, id := deductionsFixture(t, s, 10000000, tds2000)

	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 9800000, PaymentMode: "neft", ReferenceNo: "N309261105004217"}, "settled", "", nil)
	if err != nil {
		t.Fatalf("RecordPaymentForRequest: %v", err)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status = %q, want completed", got)
	}
	amount, deductions := paymentColumns(t, s, payID)
	if amount != 10000000 || deductions != 200000 {
		t.Fatalf("payment amount=%d deductions_total=%d, want 10000000 and 200000", amount, deductions)
	}
	lines, err := s.PaymentDeductions(ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != (Deduction{Kind: "tds", Section: "194C", Rate: "2", Amount: 200000}) {
		t.Fatalf("payment deductions = %+v, want the request's one TDS line", lines)
	}
	pay, err := s.Payment(ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if pay.BankAmount() != 9800000 {
		t.Fatalf("bank amount = %d, want 9800000", pay.BankAmount())
	}
	if got := gridActual(t, s, todayISO()[:7], headID); got != 10000000 {
		t.Fatalf("grid actual = %d, want 10000000", got)
	}
	req, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if req.PaidAmount != 10000000 {
		t.Fatalf("request paid = %d, want 10000000", req.PaidAmount)
	}
	vendors, err := s.ListVendors(ctx, VendorListOptions{}, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	if got := vendorByName(t, vendors, "Sundaram Electricals Pvt Ltd").PaidThisYear; got != 10000000 {
		t.Fatalf("vendor paid this year = %d, want 10000000", got)
	}
	var summary string
	if err := s.DB().QueryRowContext(ctx, `SELECT summary FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='settle'`, id).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	want := "Accounts recorded ₹98,000.00 paid to the bank and completed it at ₹1,00,000.00 (₹98,000.00 bank + ₹2,000.00 TDS)"
	if summary != want {
		t.Fatalf("history line = %q, want %q", summary, want)
	}
}

// N9: the bank amount may not exceed the net to transfer. The deductions are
// fixed by the Accounts Manager, so paying more is refused rather than
// silently over-settling.
func TestBankAmountOverNetRefused(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000, tds2000)
	_, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 9900000, PaymentMode: "neft", ReferenceNo: "UTR1"}, "settled", "", nil)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "₹99,000.00 is more than the net to transfer of ₹98,000.00.") {
		t.Fatalf("err = %v, want the over-net refusal", err)
	}
	if got := requestStatus(t, s, id); got != "processing" {
		t.Fatalf("status = %q, want processing (nothing saved)", got)
	}
}

// Review focus 3: the deductions travel only on the first payment. A second
// installment carries none, and the two still settle at the gross amount.
func TestDeductionsOnlyOnFirstPayment(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, headID, _, id := deductionsFixture(t, s, 10000000, tds2000)

	first, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 4800000, PaymentMode: "neft", ReferenceNo: "UTR1"}, "installment", "", nil)
	if err != nil {
		t.Fatalf("first payment: %v", err)
	}
	if a, d := paymentColumns(t, s, first); a != 5000000 || d != 200000 {
		t.Fatalf("first payment amount=%d deductions=%d, want 5000000 and 200000", a, d)
	}
	if got := requestStatus(t, s, id); got != "approved" {
		t.Fatalf("after the installment status = %q, want approved", got)
	}
	if err := s.ReserveRequest(ctx, acc, id); err != nil {
		t.Fatal(err)
	}
	second, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 5000000, PaymentMode: "neft", ReferenceNo: "UTR2"}, "settled", "", nil)
	if err != nil {
		t.Fatalf("second payment: %v", err)
	}
	if a, d := paymentColumns(t, s, second); a != 5000000 || d != 0 {
		t.Fatalf("second payment amount=%d deductions=%d, want 5000000 and 0", a, d)
	}
	if lines, err := s.PaymentDeductions(ctx, second); err != nil || len(lines) != 0 {
		t.Fatalf("second payment deductions = %+v (%v), want none", lines, err)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status = %q, want completed", got)
	}
	if got := gridActual(t, s, todayISO()[:7], headID); got != 10000000 {
		t.Fatalf("grid actual = %d, want 10000000", got)
	}
}

// Review focus 4: a voided payment's deductions are part of its amount, so the
// void drops both from the grid, and with no live payment left the request's
// deductions are no longer locked. A payment linked to a request cannot be
// voided through VoidPayment today, so the void is planted directly.
func TestVoidDropsDeductions(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, headID, _, id := deductionsFixture(t, s, 10000000, tds2000)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 9800000, PaymentMode: "neft", ReferenceNo: "UTR1"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.VoidPayment(ctx, acc, payID, "wrong account"); !errors.Is(err, ErrValidation) {
		t.Fatalf("VoidPayment on a linked payment = %v, want the existing refusal", err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE payments SET voided_at=CURRENT_TIMESTAMP, voided_by=?, void_reason='test' WHERE id=?`, acc.ID, payID); err != nil {
		t.Fatal(err)
	}
	if got := gridActual(t, s, todayISO()[:7], headID); got != 0 {
		t.Fatalf("grid actual after void = %d, want 0 (gross and deductions both dropped)", got)
	}
	if locked := lockedNow(t, s, id); locked {
		t.Fatal("deductions still locked with only a voided payment")
	}
}

// C14: the deductions lock once any live payment exists.
func TestDeductionsLockedAfterPayment(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000, tds2000)
	if lockedNow(t, s, id) {
		t.Fatal("deductions locked before any payment")
	}
	if _, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 1000000, PaymentMode: "neft", ReferenceNo: "UTR1"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	if !lockedNow(t, s, id) {
		t.Fatal("deductions not locked after the first payment")
	}
}

// A request without deductions pays exactly as before: the amount typed is the
// amount stored and nothing is copied.
func TestPaymentWithoutDeductionsUnchanged(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 500000)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 500000, PaymentMode: "neft", ReferenceNo: "UTR1"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a, d := paymentColumns(t, s, payID); a != 500000 || d != 0 {
		t.Fatalf("amount=%d deductions=%d, want 500000 and 0", a, d)
	}
	var summary string
	if err := s.DB().QueryRowContext(ctx, `SELECT summary FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='settle'`, id).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if summary != "Accounts settled the request as completed" {
		t.Fatalf("summary = %q, want today's wording", summary)
	}
}

func TestDeductionLabel(t *testing.T) {
	for _, tc := range []struct {
		d    Deduction
		want string
	}{
		{Deduction{Kind: "tds", Section: "194C", Rate: "2"}, "TDS 194C at 2%"},
		{Deduction{Kind: "gst"}, "GST"},
		{Deduction{Kind: "tcs", Section: "206C"}, "TCS 206C"},
		{Deduction{Kind: "other", Rate: "5"}, "Other at 5%"},
	} {
		if got := DeductionLabel(tc.d); got != tc.want {
			t.Errorf("DeductionLabel(%+v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func lockedNow(t *testing.T, s *Store, id int64) bool {
	t.Helper()
	tx, err := s.DB().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	locked, err := deductionsLockedTx(t.Context(), tx, id)
	if err != nil {
		t.Fatal(err)
	}
	return locked
}
