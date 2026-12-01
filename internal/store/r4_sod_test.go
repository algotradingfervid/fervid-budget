package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Round 4, task SOD: separation of duties after payment (ruling R4-1) and the
// Record-approval and recovery note lengths (ruling R4-4).

type sodWorld struct {
	s                          *Store
	req, mgr, mgr2, x, y, acc2 User
	head, vend                 int64
}

func sodUser(t *testing.T, s *Store, email, name string, roles ...string) User {
	t.Helper()
	var ids []int64
	for _, r := range roles {
		var id int64
		if err := s.DB().QueryRow(`SELECT id FROM roles WHERE name=?`, r).Scan(&id); err != nil {
			t.Fatalf("role %s: %v", r, err)
		}
		ids = append(ids, id)
	}
	id, err := s.CreateUserWithRoles(t.Context(), email, name, "hash", "data_entry", true, ids)
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.UserByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// sodSetup: x and y each hold Manager and Accounts, so either may pay a
// request or be its approver.
func sodSetup(t *testing.T) *sodWorld {
	s := newTestStore(t)
	return &sodWorld{s: s,
		req:  sodUser(t, s, "req@x.t", "Rita Req", "Requester"),
		mgr:  sodUser(t, s, "mgr@x.t", "Manoj Mgr", "Manager"),
		mgr2: sodUser(t, s, "mgr2@x.t", "Meera Mgr", "Manager"),
		x:    sodUser(t, s, "fin@x.t", "Farah Finance", "Manager", "Accounts"),
		y:    sodUser(t, s, "fin2@x.t", "Yusuf Finance", "Manager", "Accounts"),
		acc2: sodUser(t, s, "acc2@x.t", "Asha Acc", "Accounts"),
		head: seedHead(t, s, "Ops", "Rent"),
		vend: seedVendorNamed(t, s, "Sundaram Electricals Pvt Ltd"),
	}
}

func (w *sodWorld) rev(t *testing.T, id int64) string {
	t.Helper()
	r, err := w.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	v, err := w.s.RequestEditRevision(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (w *sodWorld) raise(t *testing.T, urgent bool) int64 {
	t.Helper()
	in := RequestInput{Treatment: "budget", Type: "vendor_invoice", ProjectID: projectOfHead(t, w.s, w.head), HeadID: w.head,
		VendorID: w.vend, ShortTitle: "Wiring", Amount: 10000000, Purpose: "p", InvoiceNo: "INV-" + time.Now().Format("150405.000000"),
		InvoiceDate: time.Now().Format("2006-01-02"), ManagerID: w.mgr.ID}
	if urgent {
		in.Urgent, in.UrgencyReason = true, "Generator down"
	}
	id, err := w.s.CreateRequest(t.Context(), w.req, in)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// partialReview: mgr approves ₹1,00,000, x reserves it and pays ₹40,000
// asking the approver to accept the shortfall.
func (w *sodWorld) partialReview(t *testing.T) int64 {
	t.Helper()
	ctx := t.Context()
	id := w.raise(t, false)
	if err := w.s.ApproveRequestAtRevision(ctx, w.mgr, id, 10000000, "", w.rev(t, id)); err != nil {
		t.Fatal(err)
	}
	if err := w.s.ReserveRequest(ctx, w.x, id); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.RecordPaymentForRequest(ctx, w.x, id, PaymentInput{PaidOn: time.Now().Format("2006-01-02"), Amount: 4000000, PaymentMode: "neft", ReferenceNo: "UTR1"}, "partial", "vendor short-shipped", nil); err != nil {
		t.Fatal(err)
	}
	return id
}

// verbalPaid: x pays an urgent request in full on mgr's verbal approval.
func (w *sodWorld) verbalPaid(t *testing.T) int64 {
	t.Helper()
	ctx := t.Context()
	id := w.raise(t, true)
	if err := w.s.PayOnVerbalApproval(ctx, w.x, id, true, &VerbalApproval{How: "phone", On: time.Now().Format("2006-01-02")}, w.rev(t, id), true); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.RecordPaymentForRequest(ctx, w.x, id, PaymentInput{PaidOn: time.Now().Format("2006-01-02"), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR2"}, "settled", "", nil); err != nil {
		t.Fatal(err)
	}
	return id
}

// forceManager moves id's approval to uid directly, as a reassignment made
// before ruling R4-1 left it: the backstops below must hold on such rows.
func (w *sodWorld) forceManager(t *testing.T, id, uid int64) {
	t.Helper()
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET manager_id=? WHERE id=?`, uid, id); err != nil {
		t.Fatal(err)
	}
}

// DAT-01 (hunter's TestR4DATReassignPartialToPayer): the accountant who paid
// short is not offered the approval, so cannot accept their own shortfall.
func TestSODReassignPartialReviewRefusesThePayer(t *testing.T) {
	w := sodSetup(t)
	ctx := t.Context()
	id := w.partialReview(t)
	if err := w.s.ReassignRequest(ctx, w.mgr, id, w.x.ID, "on leave this week", false); !errors.Is(err, ErrReassignToPayer) {
		t.Fatalf("reassigning a partial review to its payer = %v, want ErrReassignToPayer", err)
	}
	if r, _ := w.s.Request(ctx, id); r.ManagerID != w.mgr.ID {
		t.Fatalf("a refused reassignment moved the approval to %s", r.ManagerName)
	}
	// Positive control: anyone else who may approve takes it.
	if err := w.s.ReassignRequest(ctx, w.mgr, id, w.y.ID, "on leave this week", false); err != nil {
		t.Fatalf("reassigning to a colleague who did not pay: %v", err)
	}
	if err := w.s.AcceptPartial(ctx, w.y, id, ""); err != nil {
		t.Fatalf("the new approver accepts the shortfall: %v", err)
	}
}

// DAT-01 (hunter's TestR4DATReassignVerbalToPayer): the accountant who paid
// on a verbal approval is not made its approver.
func TestSODReassignVerbalPayOutRefusesThePayer(t *testing.T) {
	w := sodSetup(t)
	ctx := t.Context()
	id := w.verbalPaid(t)
	verbalGiverSetActive(t, w.s, w.mgr.ID, false) // only then may it move (decision 7)
	if err := w.s.ReassignRequest(ctx, w.mgr, id, w.x.ID, "on leave this week", false); !errors.Is(err, ErrReassignToPayer) {
		t.Fatalf("reassigning a verbal pay-out's approval to its payer = %v, want ErrReassignToPayer", err)
	}
	if err := w.s.ReassignRequest(ctx, w.mgr, id, w.y.ID, "on leave this week", false); err != nil {
		t.Fatalf("reassigning to a colleague who did not pay: %v", err)
	}
	if err := w.s.RecordApproval(ctx, w.y, id, "", w.rev(t, id), true); err != nil {
		t.Fatalf("the new approver records the approval: %v", err)
	}
}

// R4-1: the reservation holder and the verbal checker are left out too, even
// before any payment is recorded, and PaymentHandlers names exactly them.
func TestSODReassignRefusesTheHolderAndTheVerbalChecker(t *testing.T) {
	w := sodSetup(t)
	ctx := t.Context()
	id := w.raise(t, true)
	if err := w.s.PayOnVerbalApproval(ctx, w.x, id, true, &VerbalApproval{How: "phone", On: time.Now().Format("2006-01-02")}, w.rev(t, id), true); err != nil {
		t.Fatal(err)
	}
	// x checked the pay-out; y now holds the reservation, as an Admin's
	// reservation handover leaves it.
	if _, err := w.s.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, w.y.ID, id); err != nil {
		t.Fatal(err)
	}
	r, err := w.s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	handlers, err := w.s.PaymentHandlers(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if len(handlers) != 2 || !handlers[w.x.ID] || !handlers[w.y.ID] {
		t.Fatalf("PaymentHandlers = %v, want the checker %d and the holder %d", handlers, w.x.ID, w.y.ID)
	}
	verbalGiverSetActive(t, w.s, w.mgr.ID, false) // only then may it move (decision 7)
	for _, u := range []User{w.x, w.y} {
		if err := w.s.ReassignRequest(ctx, w.mgr, id, u.ID, "on leave this week", false); !errors.Is(err, ErrReassignToPayer) {
			t.Fatalf("reassigning to %s = %v, want ErrReassignToPayer", u.Name, err)
		}
	}
	if err := w.s.ReassignRequest(ctx, w.mgr, id, w.mgr2.ID, "on leave this week", false); err != nil {
		t.Fatalf("reassigning to an approver who never touched the payment: %v", err)
	}
}

// R4-1 backstop: an approver who recorded a payment, on a row reassigned
// before the rule, may not accept the shortfall.
func TestSODAcceptPartialRefusesThePayer(t *testing.T) {
	w := sodSetup(t)
	ctx := t.Context()
	id := w.partialReview(t)
	w.forceManager(t, id, w.x.ID)
	if err := w.s.AcceptPartial(ctx, w.x, id, ""); !errors.Is(err, ErrDecideOwnPayment) {
		t.Fatalf("the payer accepts their own shortfall = %v, want ErrDecideOwnPayment", err)
	}
	if got := requestStatus(t, w.s, id); got != "partial_review" {
		t.Fatalf("a refused accept moved the request to %s", got)
	}
	w.forceManager(t, id, w.y.ID)
	if err := w.s.AcceptPartial(ctx, w.y, id, ""); err != nil {
		t.Fatalf("an approver who did not pay accepts: %v", err)
	}
}

// R4-1 backstop and R4-4: the payer may not record the approval of their own
// pay-out, and the note is held to MaxReasonRunes with CRLF counted once.
func TestSODRecordApprovalRefusesThePayerAndALongNote(t *testing.T) {
	w := sodSetup(t)
	ctx := t.Context()
	id := w.verbalPaid(t)
	w.forceManager(t, id, w.x.ID)
	if err := w.s.RecordApproval(ctx, w.x, id, "", w.rev(t, id), true); !errors.Is(err, ErrDecideOwnPayment) {
		t.Fatalf("the payer records the approval of their own pay-out = %v, want ErrDecideOwnPayment", err)
	}
	w.forceManager(t, id, w.mgr.ID)
	long := strings.Repeat("n", MaxReasonRunes+1)
	if err := w.s.RecordApproval(ctx, w.mgr, id, long, w.rev(t, id), true); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "within 2000 characters") {
		t.Fatalf("a %d-character note = %v, want the length refusal", MaxReasonRunes+1, err)
	}
	// What the textarea allows: 1,990 letters and 10 line breaks, posted as
	// CRLF, so 2,010 bytes of text.
	fits := strings.Repeat(strings.Repeat("n", 198)+"\r\n", 10) + strings.Repeat("n", 10)
	if err := w.s.RecordApproval(ctx, w.mgr, id, fits, w.rev(t, id), true); err != nil {
		t.Fatalf("a 2,000-character note with line breaks: %v", err)
	}
}

// R4-1: whoever recorded a payment may not close the balance, approver or
// Accounts alike.
func TestSODCloseBalanceRefusesThePayer(t *testing.T) {
	w := sodSetup(t)
	ctx := t.Context()
	id := w.raise(t, false)
	if err := w.s.ApproveRequestAtRevision(ctx, w.mgr, id, 10000000, "", w.rev(t, id)); err != nil {
		t.Fatal(err)
	}
	if err := w.s.ReserveRequest(ctx, w.x, id); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.RecordPaymentForRequest(ctx, w.x, id, PaymentInput{PaidOn: time.Now().Format("2006-01-02"), Amount: 4000000, PaymentMode: "neft", ReferenceNo: "UTR3"}, "installment", "", nil); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, w.s, id); got != "approved" {
		t.Fatalf("after an installment the request is %s, want approved", got)
	}
	if err := w.s.CloseBalance(ctx, w.x, id, "Vendor cancelled the rest"); !errors.Is(err, ErrDecideOwnPayment) {
		t.Fatalf("the payer closes the balance = %v, want ErrDecideOwnPayment", err)
	}
	w.forceManager(t, id, w.x.ID)
	if err := w.s.CloseBalance(ctx, w.x, id, "Vendor cancelled the rest"); !errors.Is(err, ErrDecideOwnPayment) {
		t.Fatalf("the payer, as approver, closes the balance = %v, want ErrDecideOwnPayment", err)
	}
	if err := w.s.CloseBalance(ctx, w.acc2, id, "Vendor cancelled the rest"); err != nil {
		t.Fatalf("Accounts who did not pay closes the balance: %v", err)
	}
}

// ACC-01: the employee an advance was paid to may not record its recovery.
func TestSODRecoveryRefusesThePersonWhoRaisedIt(t *testing.T) {
	s, u, _, id := recoveryFixture(t)
	ctx := t.Context()
	var requester int64
	if err := s.DB().QueryRow(`SELECT requester_id FROM payment_requests WHERE id=?`, id).Scan(&requester); err != nil {
		t.Fatal(err)
	}
	// Give the employee the Accounts Manager role: request:create,
	// recoverable_report:view and payment:create, as ACC-01 found.
	if _, err := s.DB().Exec(`INSERT INTO user_roles(user_id,role_id) SELECT ?, id FROM roles WHERE name='Accounts Manager'`, requester); err != nil {
		t.Fatal(err)
	}
	employee, err := s.UserByID(ctx, requester)
	if err != nil {
		t.Fatal(err)
	}
	in := recoveryInput("sod-self-recovery-token", 700000)
	in.Kind = "expense"
	if _, err := s.RecordRecovery(ctx, employee, id, in); !errors.Is(err, ErrRecoverOwn) {
		t.Fatalf("the employee writes off their own advance = %v, want ErrRecoverOwn", err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM recovery_events WHERE request_id=?`, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a refused recovery left %d events (%v)", n, err)
	}
	// They may still read the history; someone else records it.
	if _, err := s.RecoveryEvents(ctx, employee, id); err != nil {
		t.Fatalf("the employee reads the recovery history: %v", err)
	}
	if _, err := s.RecordRecovery(ctx, u, id, in); err != nil {
		t.Fatalf("a colleague records the recovery: %v", err)
	}
}

// INP-05: the recovery note counts a posted CRLF once, as the textarea does,
// and keeps the form's 4,000-character limit (ruling R4-4).
func TestSODRecoveryNoteCountsLineBreaksOnce(t *testing.T) {
	s, u, _, id := recoveryFixture(t)
	ctx := context.Background()
	// 3,990 letters and 10 line breaks: 4,000 characters as the textarea
	// counts them, 4,010 as posted.
	in := recoveryInput("sod-note-with-line-breaks", 100)
	in.Note = strings.Repeat(strings.Repeat("e", 398)+"\r\n", 10) + strings.Repeat("e", 10)
	if _, err := s.RecordRecovery(ctx, u, id, in); err != nil {
		t.Fatalf("a 4,000-character note with line breaks: %v", err)
	}
	in = recoveryInput("sod-note-one-too-long", 100)
	in.Note = strings.Repeat("e", 4001)
	if _, err := s.RecordRecovery(ctx, u, id, in); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "within 4000 characters") {
		t.Fatalf("a 4,001-character note = %v, want the length refusal", err)
	}
}

// cancellationAfterVoidedPayment: mgr approves, x records a payment that is
// voided, and the requester asks to cancel. Nothing stands paid, so the
// cancellation may be accepted, but not by x (ruling R4-1).
func (w *sodWorld) cancellationAfterVoidedPayment(t *testing.T) int64 {
	t.Helper()
	ctx := t.Context()
	id := w.raise(t, false)
	if err := w.s.ApproveRequestAtRevision(ctx, w.mgr, id, 10000000, "", w.rev(t, id)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id,settlement,voided_at,voided_by,void_reason)
		VALUES(?,date('now'),4000000,'Sundaram','neft','UTR-V',?,?,'installment',CURRENT_TIMESTAMP,?,'wrong account')`, w.head, w.x.ID, id, w.x.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.s.RequestCancellation(ctx, w.req, id, "Ordered twice"); err != nil {
		t.Fatal(err)
	}
	return id
}

// R4-1: accepting a cancellation writes off the unpaid rest, so the payer may
// not accept it; another approver may, and the payer may still decline.
func TestSODAcceptCancellationRefusesThePayer(t *testing.T) {
	w := sodSetup(t)
	ctx := t.Context()
	accepted := w.cancellationAfterVoidedPayment(t)
	w.forceManager(t, accepted, w.x.ID)
	if err := w.s.DecideCancellation(ctx, w.x, accepted, true, "", w.rev(t, accepted)); !errors.Is(err, ErrDecideOwnPayment) {
		t.Fatalf("the payer accepts the cancellation = %v, want ErrDecideOwnPayment", err)
	}
	if got := requestStatus(t, w.s, accepted); got != "cancellation_requested" {
		t.Fatalf("a refused accept moved the request to %s", got)
	}
	w.forceManager(t, accepted, w.y.ID)
	if err := w.s.DecideCancellation(ctx, w.y, accepted, true, "", w.rev(t, accepted)); err != nil {
		t.Fatalf("an approver who did not pay accepts the cancellation: %v", err)
	}
	declined := w.cancellationAfterVoidedPayment(t)
	w.forceManager(t, declined, w.x.ID)
	if err := w.s.DecideCancellation(ctx, w.x, declined, false, "The goods are already on site", w.rev(t, declined)); err != nil {
		t.Fatalf("the payer declines the cancellation: %v", err)
	}
}
