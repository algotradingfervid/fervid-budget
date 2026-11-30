package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// reverseTotals is every total a reversed payment must leave: the grid's
// actual for the head this month, the request's paid amount, the vendor's
// paid this year, TDS deducted this month and the request's deductions paid.
type reverseTotals struct {
	grid, paid, vendor, tds, paidDeductions int64
}

func reverseReadTotals(t *testing.T, s *Store, headID, requestID int64) reverseTotals {
	t.Helper()
	ctx := t.Context()
	month := todayISO()[:7]
	var out reverseTotals
	out.grid = gridActual(t, s, month, headID)
	req, err := s.Request(ctx, requestID)
	if err != nil {
		t.Fatal(err)
	}
	out.paid = req.PaidAmount
	vendors, err := s.ListVendors(ctx, VendorListOptions{}, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	out.vendor = vendorByName(t, vendors, "Sundaram Electricals Pvt Ltd").PaidThisYear
	rows, err := s.DeductionComparison(ctx, month, month, allPayments)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Kind == "tds" {
			out.tds += r.Deducted
		}
	}
	ds, err := s.PaidDeductions(ctx, requestID)
	if err != nil {
		t.Fatal(err)
	}
	out.paidDeductions = DeductionsTotal(ds)
	return out
}

// reverseReverser is an administrator who neither raised nor approved the
// fixture's request, so separation of duties lets them reverse it.
func reverseReverser(t *testing.T, s *Store) User {
	t.Helper()
	return seedUser(t, s, "reverser@example.com", "Rekha Reverser", "admin")
}

// A reversal puts every total back to what it was before the payment, puts
// the TDS line back on the request, and paying again counts once.
func TestReverseRestoresTotalsAndRepaymentCountsOnce(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, headID, _, id := deductionsFixture(t, s, 10000000, tds2000)
	rev := reverseReverser(t, s)
	before := reverseReadTotals(t, s, headID, id)
	if before != (reverseTotals{}) {
		t.Fatalf("totals before payment = %+v, want zero", before)
	}
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 9800000, PaymentMode: "neft", ReferenceNo: "UTR-REV-1"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	paidTotals := reverseTotals{grid: 10000000, paid: 10000000, vendor: 10000000, tds: 200000, paidDeductions: 200000}
	if got := reverseReadTotals(t, s, headID, id); got != paidTotals {
		t.Fatalf("totals after payment = %+v, want %+v", got, paidTotals)
	}

	reqID, err := s.ReversePayment(ctx, rev, payID, "Paid to the wrong account")
	if err != nil {
		t.Fatalf("ReversePayment: %v", err)
	}
	if reqID != id {
		t.Fatalf("ReversePayment returned request %d, want %d", reqID, id)
	}
	if got := reverseReadTotals(t, s, headID, id); got != before {
		t.Fatalf("totals after reversal = %+v, want the pre-payment %+v", got, before)
	}
	if got := requestStatus(t, s, id); got != "approved" {
		t.Fatalf("status after reversal = %q, want approved", got)
	}
	if pb := requestProcessingBy(t, s, id); pb != nil {
		t.Fatalf("still held by %d after reversal", *pb)
	}
	pay, err := s.Payment(ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if pay.VoidedAt == nil || pay.VoidReason != "Paid to the wrong account" || pay.VoidedBy == nil || *pay.VoidedBy != rev.ID {
		t.Fatalf("reversed payment = voided %v reason %q by %v", pay.VoidedAt, pay.VoidReason, pay.VoidedBy)
	}
	lines, err := s.RequestDeductions(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != tds2000 {
		t.Fatalf("request deductions after reversal = %+v, want the TDS line back", lines)
	}
	kept, err := s.PaymentDeductions(ctx, payID)
	if err != nil || len(kept) != 1 {
		t.Fatalf("the reversed payment's own lines = %+v, %v; want them kept in history", kept, err)
	}
	var audits int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='reverse' AND ((entity_type='payment' AND entity_id=?) OR (entity_type='payment_request' AND entity_id=?)) AND summary LIKE '%Paid to the wrong account%'`, payID, id).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 2 {
		t.Fatalf("reverse audit rows with the reason = %d, want 2 (payment and request)", audits)
	}

	// Accounts takes it and pays again as usual; TDS is carried again.
	if err := s.ReserveRequest(ctx, acc, id); err != nil {
		t.Fatalf("ReserveRequest after reversal: %v", err)
	}
	again, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 9800000, PaymentMode: "neft", ReferenceNo: "UTR-REV-2"}, "settled", "", nil)
	if err != nil {
		t.Fatalf("paying again: %v", err)
	}
	if amount, ded := paymentColumns(t, s, again); amount != 10000000 || ded != 200000 {
		t.Fatalf("re-payment amount=%d deductions=%d, want 10000000 and 200000", amount, ded)
	}
	if got := reverseReadTotals(t, s, headID, id); got != paidTotals {
		t.Fatalf("totals after paying again = %+v, want %+v (counted once)", got, paidTotals)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status after paying again = %q, want completed", got)
	}
}

// With Accounts review on, the request goes back to the Accounts Manager.
func TestReverseGoesToAccountsReviewWhenOn(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-AR"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO app_settings(key,value) VALUES(?, '1') ON CONFLICT(key) DO UPDATE SET value='1'`, SettingAccountsReview); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, reverseReverser(t, s), payID, "Duplicate transfer"); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, s, id); got != "accounts_review" {
		t.Fatalf("status = %q, want accounts_review", got)
	}
}

// The requester, the approver and anyone who ever approved it may not
// reverse or correct its payment, and nobody without payment:reverse may.
func TestReverseRefusesPartiesAndTheUngranted(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-SOD"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := s.UserByEmail(ctx, "manager@example.com")
	if err != nil {
		t.Fatal(err)
	}
	fix := PaymentCorrection{ReferenceNo: "UTR-SOD-2", PaymentMode: "neft", Reason: "typo"}
	if _, err := s.ReversePayment(ctx, manager, payID, "mine"); !errors.Is(err, ErrReverseOwnApproved) {
		t.Fatalf("approver reversing = %v, want ErrReverseOwnApproved", err)
	}
	if err := s.CorrectLinkedPayment(ctx, manager, payID, fix); !errors.Is(err, ErrReverseOwnApproved) {
		t.Fatalf("approver correcting = %v, want ErrReverseOwnApproved", err)
	}
	// An administrator raised it: refused as its requester.
	raiser := seedUser(t, s, "raiser@example.com", "Ravi Raiser", "admin")
	if _, err := s.DB().Exec(`UPDATE payment_requests SET requester_id=? WHERE id=?`, raiser.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, raiser, payID, "mine"); !errors.Is(err, ErrReverseOwnRaised) {
		t.Fatalf("requester reversing = %v, want ErrReverseOwnRaised", err)
	}
	// Someone who approved it before the approval moved on.
	past := seedUser(t, s, "past@example.com", "Pallavi Past", "admin")
	if _, err := s.DB().Exec(`INSERT INTO audit_log(actor_id,actor_name,action,entity_type,entity_id,summary) VALUES(?,?,'approve','payment_request',?,'approved')`, past.ID, past.Name, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, past, payID, "mine"); !errors.Is(err, ErrReverseOwnApproved) {
		t.Fatalf("past approver reversing = %v, want ErrReverseOwnApproved", err)
	}
	// An accountant holds payment:void but not payment:reverse.
	clerk := newAccountsUser(t, s, "clerk@example.com")
	if _, err := s.DB().Exec(`DELETE FROM user_roles WHERE user_id=?`, clerk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO user_roles(user_id,role_id) SELECT ?,id FROM roles WHERE lower(name)='accounts'`, clerk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, clerk, payID, "wrong"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("accountant without payment:reverse = %v, want ErrForbidden", err)
	}
	if err := s.CorrectLinkedPayment(ctx, clerk, payID, fix); !errors.Is(err, ErrForbidden) {
		t.Fatalf("accountant correcting without payment:reverse = %v, want ErrForbidden", err)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status after refusals = %q, want completed", got)
	}
}

// The Accounts Manager role holds payment:reverse, the Accounts role does not.
func TestReversePermissionGrantedToAdminAndAccountsManager(t *testing.T) {
	s := newTestStore(t)
	for role, want := range map[string]bool{"admin": true, "accounts manager": true, "accounts": false, "manager": false, "requester": false} {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id WHERE lower(r.name)=? AND rp.resource='payment' AND rp.action='reverse'`, role).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if (n == 1) != want {
			t.Fatalf("%s holds payment:reverse = %v, want %v", role, n == 1, want)
		}
	}
	// v54 re-run on an older database gives it to both, once.
	if _, err := s.DB().Exec(`DELETE FROM role_permissions WHERE resource='payment' AND action='reverse'`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upPaymentReverse(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM role_permissions WHERE resource='payment' AND action='reverse'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("grants after v54 twice = %d, %v; want 2", n, err)
	}
}

// Refusals that leave everything as it was: no reason, a locked month, an
// already reversed payment, a payment with no request.
func TestReverseRefusesBlankReasonLockedMonthTwiceAndUnlinked(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, headID, _, id := deductionsFixture(t, s, 10000000)
	rev := reverseReverser(t, s)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-LOCK"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, payID, "  ​ "); !errors.Is(err, ErrValidation) {
		t.Fatalf("blank reason = %v, want ErrValidation", err)
	}
	if _, err := s.DB().Exec(`INSERT INTO month_locks(month,locked_by,reason) VALUES(?,?,'closed')`, todayISO()[:7], acc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, payID, "wrong account"); !errors.Is(err, ErrLockedMonth) {
		t.Fatalf("locked month = %v, want ErrLockedMonth", err)
	}
	if err := s.CorrectLinkedPayment(ctx, rev, payID, PaymentCorrection{ReferenceNo: "UTR-X", PaymentMode: "neft", Reason: "typo"}); !errors.Is(err, ErrLockedMonth) {
		t.Fatalf("correcting in a locked month = %v, want ErrLockedMonth", err)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status = %q after refusals, want completed", got)
	}
	if _, err := s.DB().Exec(`DELETE FROM month_locks`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, payID, "wrong account"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, payID, "again"); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "already reversed") {
		t.Fatalf("second reversal = %v, want already reversed", err)
	}
	ledger, err := s.CreatePayment(ctx, acc, PaymentInput{HeadID: headID, PaidOn: todayISO(), Amount: 1000, VendorPayee: "Old"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, ledger, "wrong"); !errors.Is(err, ErrValidation) {
		t.Fatalf("reversing an unlinked payment = %v, want ErrValidation", err)
	}
}

// Installments: only the latest live payment can be reversed, and reversing
// it leaves the request part paid by the earlier one, payable again.
func TestReverseInstallmentsLatestFirst(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, headID, _, id := deductionsFixture(t, s, 10000000)
	rev := reverseReverser(t, s)
	first, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 4000000, PaymentMode: "neft", ReferenceNo: "UTR-I1"}, "installment", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(ctx, acc, id); err != nil {
		t.Fatal(err)
	}
	second, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 6000000, PaymentMode: "neft", ReferenceNo: "UTR-I2"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, first, "wrong"); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "Reverse PAY-") {
		t.Fatalf("reversing the earlier installment first = %v, want a refusal naming the later payment", err)
	}
	if _, err := s.ReversePayment(ctx, rev, second, "wrong amount"); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, s, id); got != "approved" {
		t.Fatalf("status = %q, want approved (part paid, balance payable)", got)
	}
	if got := reverseReadTotals(t, s, headID, id); got.paid != 4000000 || got.grid != 4000000 {
		t.Fatalf("after reversing the second installment paid=%d grid=%d, want 4000000", got.paid, got.grid)
	}
	if _, err := s.ReversePayment(ctx, rev, first, "wrong payee"); err != nil {
		t.Fatal(err)
	}
	if got := reverseReadTotals(t, s, headID, id); got.paid != 0 || got.grid != 0 {
		t.Fatalf("after reversing both paid=%d grid=%d, want 0", got.paid, got.grid)
	}
}

// A split payment's shares leave every head's actual when it is reversed.
func TestReverseSplitPaymentLeavesEveryHead(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	id := seedStatutoryRequest(t, s, f, 1, "epf", 21230000, f.line(t, s, f.headA, 8200000), f.line(t, s, f.headB, 13030000))
	payID, err := payStatutory(t, s, f, id, 21230000, "settled")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(t.Context(), reverseReverser(t, s), payID, "wrong challan"); err != nil {
		t.Fatal(err)
	}
	got, total := gridActuals(t, s)
	if got[f.headA] != 0 || got[f.headB] != 0 || total != 0 {
		t.Fatalf("after reversal Site A %d, Headquarters %d, total %d; want all 0", got[f.headA], got[f.headB], total)
	}
	if _, err := payStatutory(t, s, f, id, 21230000, "settled"); err != nil {
		t.Fatalf("paying again: %v", err)
	}
	if got, _ := gridActuals(t, s); got[f.headA] != 8200000 || got[f.headB] != 13030000 {
		t.Fatalf("after paying again Site A %d, Headquarters %d; want each line once", got[f.headA], got[f.headB])
	}
}

// A request paid on a verbal approval keeps its verbal record.
func TestReverseKeepsTheVerbalRecord(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-V"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET paid_on_verbal=1, verbal_how='phone', verbal_on=?, verbal_note='said yes', verbal_checked_by=? WHERE id=?`, todayISO(), acc.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, reverseReverser(t, s), payID, "wrong account"); err != nil {
		t.Fatal(err)
	}
	var verbal int
	var how, note string
	if err := s.DB().QueryRow(`SELECT paid_on_verbal,verbal_how,verbal_note FROM payment_requests WHERE id=?`, id).Scan(&verbal, &how, &note); err != nil {
		t.Fatal(err)
	}
	if verbal != 1 || how != "phone" || note != "said yes" {
		t.Fatalf("verbal record after reversal = %d %q %q, want it kept", verbal, how, note)
	}
}

// A recoverable advance is not reversed below what was recovered on it, in
// total or by any recovery's date.
func TestReverseRecoverableRecoveryGuards(t *testing.T) {
	ctx := context.Background()
	s, u, h, id := recoveryFixture(t) // 7,000 paid 2026-01-02, request manager u
	rev := reverseReverser(t, s)
	var first int64
	if err := s.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, id).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRecovery(ctx, u, id, recoveryInput("reverse-recovery-token-1", 200000)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, first, "wrong"); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "already been recovered") {
		t.Fatalf("reversing below the recovered amount = %v, want refused", err)
	}
	// A later payment, dated before the recovery, while the first stays.
	// Reversing it is fine in total and by date.
	second := payRecoverable(t, s, u, h, id, "2026-01-20", 100000)
	if _, err := s.ReversePayment(ctx, rev, second, "duplicate"); err != nil {
		t.Fatalf("reversing a payment the recoveries do not need: %v", err)
	}
	// Now the only payment the recovery's date can use is the one reversed:
	// move the first after the recovery and add a later one dated before it.
	if _, err := s.DB().Exec(`UPDATE payments SET paid_on='2026-03-01' WHERE id=?`, first); err != nil {
		t.Fatal(err)
	}
	third := payRecoverable(t, s, u, h, id, "2026-01-05", 300000)
	if _, err := s.ReversePayment(ctx, rev, third, "wrong"); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "by its date") {
		t.Fatalf("reversing the payment a recovery's date relies on = %v, want refused", err)
	}
}

// Correcting a typo changes only the reference, mode and remarks, and audits
// the before and after with the reason.
func TestCorrectLinkedPaymentChangesOnlyTheTypoFields(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, headID, _, id := deductionsFixture(t, s, 10000000)
	rev := reverseReverser(t, s)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-TYPO", Remarks: "first"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]PaymentCorrection{
		"no reason":    {ReferenceNo: "UTR-FIXED", PaymentMode: "neft"},
		"no change":    {ReferenceNo: "UTR-TYPO", PaymentMode: "neft", Remarks: "first", Reason: "typo"},
		"unknown mode": {ReferenceNo: "UTR-FIXED", PaymentMode: "barter", Reason: "typo"},
		"blank ref":    {ReferenceNo: "  ", PaymentMode: "neft", Reason: "typo"},
	} {
		if err := s.CorrectLinkedPayment(ctx, rev, payID, in); !errors.Is(err, ErrValidation) {
			t.Fatalf("%s = %v, want ErrValidation", name, err)
		}
	}
	if err := s.CorrectLinkedPayment(ctx, rev, payID, PaymentCorrection{ReferenceNo: "UTR-FIXED", PaymentMode: "RTGS", Remarks: "second", Reason: "UTR typed wrong"}); err != nil {
		t.Fatal(err)
	}
	p, err := s.Payment(ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if p.ReferenceNo != "UTR-FIXED" || p.PaymentMode != "rtgs" || p.Remarks != "second" || p.Amount != 10000000 || p.PaidOn != todayISO() || p.VoidedAt != nil {
		t.Fatalf("corrected payment = %+v", p)
	}
	var before, after, summary string
	if err := s.DB().QueryRow(`SELECT before_json,after_json,summary FROM audit_log WHERE entity_type='payment' AND entity_id=? AND action='update'`, payID).Scan(&before, &after, &summary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(before, "UTR-TYPO") || !strings.Contains(after, "UTR-FIXED") || !strings.Contains(summary, "UTR typed wrong") {
		t.Fatalf("audit before=%s after=%s summary=%q", before, after, summary)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status after a correction = %q, want completed", got)
	}
	if got := gridActual(t, s, todayISO()[:7], headID); got != 10000000 {
		t.Fatalf("grid after a correction = %d, want 10000000", got)
	}
	if _, err := s.ReversePayment(ctx, rev, payID, "wrong account"); err != nil {
		t.Fatal(err)
	}
	if err := s.CorrectLinkedPayment(ctx, rev, payID, PaymentCorrection{ReferenceNo: "UTR-LATE", PaymentMode: "neft", Reason: "typo"}); !errors.Is(err, ErrValidation) {
		t.Fatalf("correcting a reversed payment = %v, want ErrValidation", err)
	}
}

// After a reversal with nothing paid, the latest payment the requester's
// outcome shows is none, and the Accounts queue counts it as payable again.
func TestReverseLeavesNoLatestPaymentAndCountsInTheQueue(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-Q"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, reverseReverser(t, s), payID, "wrong account"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PaymentForRequest(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("PaymentForRequest after reversal = %v, want ErrNotFound", err)
	}
	set, err := s.LinkablePaymentRequests(ctx, LinkableOptions{ViewerID: acc.ID, Scope: ScopeAll, Status: "approved"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range set.Available {
		found = found || r.ID == id
	}
	if !found || set.Counts.Approved != 1 || set.Counts.Paid != 0 {
		t.Fatalf("queue after reversal: listed %v, counts %+v; want it approved and not paid", found, set.Counts)
	}
}

// Review 1: after a reversal of a payment made on a verbal approval, taking
// the request and releasing it again keeps the verbal record and leaves it
// approved; it does not go back to awaiting approval.
func TestReverseThenReleaseKeepsTheVerbalRecord(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-VR"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET paid_on_verbal=1, verbal_how='phone', verbal_on=?, verbal_note='said yes', verbal_recorded_by=?, verbal_checked_by=?, approval_recorded_at=NULL WHERE id=?`, todayISO(), acc.ID, acc.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, reverseReverser(t, s), payID, "wrong account"); err != nil {
		t.Fatal(err)
	}
	payer := seedUser(t, s, "payer2@example.com", "Second Payer", "admin")
	if err := s.ReserveRequest(ctx, payer, id); err != nil {
		t.Fatal(err)
	}
	if back, err := s.ReleaseRequest(ctx, payer, id, "not today", true, false); err != nil || back {
		t.Fatalf("ReleaseRequest = back %v, %v; want released to approved", back, err)
	}
	if got := requestStatus(t, s, id); got != "approved" {
		t.Fatalf("status after release = %q, want approved", got)
	}
	var verbal int
	var how, note string
	var approvedBy sql.NullInt64
	if err := s.DB().QueryRow(`SELECT paid_on_verbal,verbal_how,verbal_note,approved_by FROM payment_requests WHERE id=?`, id).Scan(&verbal, &how, &note, &approvedBy); err != nil {
		t.Fatal(err)
	}
	if verbal != 1 || how != "phone" || note != "said yes" || !approvedBy.Valid {
		t.Fatalf("after reverse and release: paid_on_verbal=%d how=%q note=%q approved_by=%v; want the verbal record and approval kept", verbal, how, note, approvedBy)
	}
}

// Review 2: whoever recorded the payment may neither reverse it nor correct
// it, as they may not close its balance.
func TestReverseRefusesWhoRecordedThePayment(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-OWN"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, acc, payID, "mine"); !errors.Is(err, ErrReverseOwnPayment) {
		t.Fatalf("recorder reversing = %v, want ErrReverseOwnPayment", err)
	}
	if err := s.CorrectLinkedPayment(ctx, acc, payID, PaymentCorrection{ReferenceNo: "UTR-OWN-2", PaymentMode: "neft", Reason: "typo"}); !errors.Is(err, ErrReverseOwnPayment) {
		t.Fatalf("recorder correcting = %v, want ErrReverseOwnPayment", err)
	}
}

// Review 3: lines a later review set for the balance are kept beside the
// reversed installment's lines. They cover different parts of the request, so
// paying it all again deducts each once: the total TDS is what the two
// payments together would have deducted, neither doubled nor short.
func TestReverseInstallmentKeepsLaterReviewLinesAndDeductsEachOnce(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	l1 := Deduction{Kind: "tds", Section: "194C", Rate: "2", Amount: 100000}
	acc, headID, _, id := deductionsFixture(t, s, 10000000, l1)
	first, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 4900000, PaymentMode: "neft", ReferenceNo: "UTR-L1"}, "installment", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// The next review sets TDS on the ₹50,000 balance.
	l2 := Deduction{Kind: "tds", Section: "194C", Rate: "2", Note: "balance", Amount: 100000}
	if _, err := s.DB().Exec(`INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order) VALUES(?,?,?,?,?,?,0)`, id, l2.Kind, l2.Section, l2.Rate, l2.Amount, l2.Note); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, reverseReverser(t, s), first, "wrong account"); err != nil {
		t.Fatal(err)
	}
	lines, err := s.RequestDeductions(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if DeductionsTotal(lines) != 200000 || len(lines) != 2 {
		t.Fatalf("request lines after reversal = %+v, want the balance's line and the reversed installment's", lines)
	}
	payer := seedUser(t, s, "payer3@example.com", "Third Payer", "admin")
	if err := s.ReserveRequest(ctx, payer, id); err != nil {
		t.Fatal(err)
	}
	again, err := s.RecordPaymentForRequest(ctx, payer, id, PaymentInput{PaidOn: todayISO(), Amount: 9800000, PaymentMode: "neft", ReferenceNo: "UTR-ALL"}, "settled", "", nil)
	if err != nil {
		t.Fatalf("paying the whole request again: %v", err)
	}
	if amount, ded := paymentColumns(t, s, again); amount != 10000000 || ded != 200000 {
		t.Fatalf("re-payment amount=%d deductions=%d, want 10000000 and 200000 (2%% once)", amount, ded)
	}
	if got := reverseReadTotals(t, s, headID, id); got.tds != 200000 || got.paid != 10000000 || got.grid != 10000000 {
		t.Fatalf("totals after paying again = %+v, want TDS 200000 and paid 10000000", got)
	}
}

// Review 4: a reversal that would leave a request nobody can pay (its head,
// or a split line's head, retired since) is refused up front with a sentence.
func TestReverseRefusesWhenTheHeadWasRetired(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, headID, _, id := deductionsFixture(t, s, 10000000)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-RET"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE heads SET active=0 WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
	rev := reverseReverser(t, s)
	if _, err := s.ReversePayment(ctx, rev, payID, "wrong"); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "Reactivate it first") {
		t.Fatalf("reversing on a retired head = %v, want a refusal asking to reactivate", err)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status = %q, want completed", got)
	}
	if _, err := s.DB().Exec(`UPDATE heads SET active=1 WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, payID, "wrong"); err != nil {
		t.Fatalf("reversing once reactivated: %v", err)
	}
}

// Review 4, split lines: a split line's project retired since.
func TestReverseRefusesWhenASplitLineWasRetired(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	rev := reverseReverser(t, s)
	f := newSplitFixture(t, s)
	sid := seedStatutoryRequest(t, s, f, 2, "epf", 21230000, f.line(t, s, f.headA, 8200000), f.line(t, s, f.headB, 13030000))
	spID, err := payStatutory(t, s, f, sid, 21230000, "settled")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE projects SET active=0 WHERE id=?`, projectOfHead(t, s, f.headB)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, spID, "wrong"); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "Headquarters") {
		t.Fatalf("reversing a split on a retired project = %v, want a refusal naming it", err)
	}
}

// Review 5: an accountant whose payment form opened before a reversal on the
// same request is told so in a sentence, and nothing is recorded.
func TestPayingAfterAReversalMeanwhileIsToldWhy(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	first, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 4000000, PaymentMode: "neft", ReferenceNo: "UTR-R1"}, "installment", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	payer := seedUser(t, s, "payer4@example.com", "Fourth Payer", "admin")
	if err := s.ReserveRequest(ctx, payer, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, reverseReverser(t, s), first, "duplicate"); err != nil {
		t.Fatal(err)
	}
	shown := int64(4000000)
	_, err = s.RecordPaymentForRequest(ctx, payer, id, PaymentInput{PaidOn: todayISO(), Amount: 6000000, PaymentMode: "neft", ReferenceNo: "UTR-R2", ExpectedPaid: &shown}, "settled", "", nil)
	if !errors.Is(err, ErrPaymentReversedMeanwhile) {
		t.Fatalf("paying from a form opened before the reversal = %v, want ErrPaymentReversedMeanwhile", err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM payments WHERE request_id=? AND voided_at IS NULL`, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("live payments = %d, %v; want none recorded", n, err)
	}
}

// Review 6: the notice token names the reversed payment's amount.
func TestLastReversedAmount(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	if got, err := s.LastReversedAmount(ctx, id); err != nil || got != 0 {
		t.Fatalf("before any reversal = %d, %v; want 0", got, err)
	}
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 3000000, PaymentMode: "neft", ReferenceNo: "UTR-N"}, "partial", "rest later", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, reverseReverser(t, s), payID, "wrong"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LastReversedAmount(ctx, id); err != nil || got != 3000000 {
		t.Fatalf("after reversal = %d, %v; want 3000000", got, err)
	}
}

// Review 7: v54 finds the Accounts Manager role by what it does, so a
// renamed one still gets payment:reverse; the Accounts role does not.
func TestReverseGrantReachesARenamedAccountsManagerRole(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.DB().Exec(`UPDATE roles SET name='Finance Controller' WHERE lower(name)='accounts manager'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`DELETE FROM role_permissions WHERE resource='payment' AND action='reverse'`); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upPaymentReverse(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string]bool{"finance controller": true, "admin": true, "accounts": false} {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id WHERE lower(r.name)=? AND rp.resource='payment' AND rp.action='reverse'`, role).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if (n == 1) != want {
			t.Fatalf("%s holds payment:reverse = %v, want %v", role, n == 1, want)
		}
	}
}
