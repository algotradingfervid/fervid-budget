package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Journeys round 2, payments (task payux): the store halves of V-pay-03,
// 07, 08, 10, 11, 12, 17, 22, 27 and V-adm-16.

// payuxUserWithout gives a new user a copy of the Admin role's grants and
// scopes minus resource:action, and nothing else.
func payuxUserWithout(t *testing.T, s *Store, email, name, resource, action string) User {
	t.Helper()
	ctx := t.Context()
	u := seedUser(t, s, email, name, "data_entry")
	var adminRole int64
	if err := s.DB().QueryRowContext(ctx, `SELECT id FROM roles WHERE is_system=1 AND lower(name)='admin'`).Scan(&adminRole); err != nil {
		t.Fatal(err)
	}
	res, err := s.DB().ExecContext(ctx, `INSERT INTO roles(name) VALUES(?)`, "Payux without "+resource+" "+action)
	if err != nil {
		t.Fatal(err)
	}
	role, _ := res.LastInsertId()
	for _, q := range []string{
		`INSERT INTO role_permissions(role_id,resource,action) SELECT ?,resource,action FROM role_permissions WHERE role_id=? AND NOT (resource=? AND action=?)`,
		`INSERT INTO role_data_scope(role_id,resource,scope) SELECT ?,resource,scope FROM role_data_scope WHERE role_id=? AND ?<>'' AND ?<>''`,
	} {
		if _, err := s.DB().ExecContext(ctx, q, role, adminRole, resource, action); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().ExecContext(ctx, `DELETE FROM user_roles WHERE user_id=?`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO user_roles(user_id,role_id) VALUES(?,?)`, u.ID, role); err != nil {
		t.Fatal(err)
	}
	return u
}

// V-pay-08 (decision 4): whoever reversed a payment may not take, be
// handed or record the payment again; someone else may.
func TestPayuxReverserMayNotPayAgain(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	rev := reverseReverser(t, s)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: "UTR-PX-1"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReversePayment(ctx, rev, payID, "paid to the wrong account"); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(ctx, rev, id); !errors.Is(err, ErrPayAfterReversing) {
		t.Fatalf("reverser reserving = %v, want ErrPayAfterReversing", err)
	}
	if reversed, err := s.ReversedOnRequest(ctx, id, rev.ID); err != nil || !reversed {
		t.Fatalf("ReversedOnRequest = %v, %v; want true", reversed, err)
	}
	other := seedUser(t, s, "other-payer@example.com", "Omar Other", "admin")
	if err := s.ReserveRequest(ctx, other, id); err != nil {
		t.Fatalf("a colleague reserving = %v, want it allowed", err)
	}
	// Handing the reservation to the reverser is refused too.
	if err := s.ReassignReservation(ctx, other, id, rev.ID, "over to Rekha", true, true); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "reversed a payment") {
		t.Fatalf("handing it to the reverser = %v, want the reversed-a-payment refusal", err)
	}
}

// V-pay-03 (decision 2): reversing the payment of a request whose balance
// was written off sends it back to its approver in partial review, and the
// outcome names the payer for the Accounts notice (V-pay-07).
func TestPayuxReversalOfAWrittenOffBalanceGoesBackToTheApprover(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 5900000)
	rev := reverseReverser(t, s)
	closer := seedUser(t, s, "closer@example.com", "Arjun Closer", "admin")
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 3000000, PaymentMode: "neft", ReferenceNo: "UTR-PX-I"}, "installment", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CloseBalance(ctx, closer, id, "vendor cancelled the rest of the order"); err != nil {
		t.Fatal(err)
	}
	if got := requestStatus(t, s, id); got != "completed_partial" {
		t.Fatalf("status after closing = %q", got)
	}
	out, err := s.ReversePaymentOutcome(ctx, rev, payID, "wrong account")
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != "partial_review" || requestStatus(t, s, id) != "partial_review" {
		t.Fatalf("outcome %+v, status %q; want partial_review", out, requestStatus(t, s, id))
	}
	if out.Payer != acc.ID || out.RequestID != id {
		t.Fatalf("outcome = %+v, want payer %d on request %d", out, acc.ID, id)
	}
	if again, err := s.PartialReviewAfterReversal(ctx, id); err != nil || !again {
		t.Fatalf("PartialReviewAfterReversal = %v, %v; want true", again, err)
	}
	var summary string
	if err := s.DB().QueryRow(`SELECT summary FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='reverse'`, id).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "decide again") {
		t.Fatalf("history line %q does not say the approver decides again", summary)
	}
}

// V-pay-07: the outcome names whoever held the request when it was reversed.
func TestPayuxReversalOutcomeNamesTheHolder(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	rev := reverseReverser(t, s)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 4000000, PaymentMode: "neft", ReferenceNo: "UTR-PX-H"}, "installment", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	holder := seedUser(t, s, "holder@example.com", "Hari Holder", "admin")
	if err := s.ReserveRequest(ctx, holder, id); err != nil {
		t.Fatal(err)
	}
	out, err := s.ReversePaymentOutcome(ctx, rev, payID, "wrong amount")
	if err != nil {
		t.Fatal(err)
	}
	if out.PreviousHolder != holder.ID || out.Payer != acc.ID || out.Status != "approved" {
		t.Fatalf("outcome = %+v, want holder %d, payer %d, approved", out, holder.ID, acc.ID)
	}
}

// V-pay-10, V-pay-11, V-pay-12, V-pay-17: a correction keeps a real
// reference whatever the mode, uses only the company's modes (or the one
// the payment already has), cleans the remarks and writes the request's
// own history line.
func TestPayuxCorrectionRules(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	payuxOfferAllModes(t, s)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	rev := reverseReverser(t, s)
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "bank_transfer", ReferenceNo: "UTR-PX-C"}, "settled", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE app_settings SET value='NEFT, RTGS, Other' WHERE key='payment_modes'`); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]PaymentCorrection{
		"other with a blank reference": {ReferenceNo: "", PaymentMode: "other", Reason: "typo"},
		"N/A":                          {ReferenceNo: "N/A", PaymentMode: "neft", Reason: "typo"},
		"dash":                         {ReferenceNo: "-", PaymentMode: "neft", Reason: "typo"},
		"zeros":                        {ReferenceNo: "0000", PaymentMode: "neft", Reason: "typo"},
		"a mode the company dropped":   {ReferenceNo: "UTR-PX-C2", PaymentMode: "cash", Reason: "typo"},
	} {
		if err := s.CorrectLinkedPayment(ctx, rev, payID, in); !errors.Is(err, ErrValidation) {
			t.Fatalf("%s = %v, want ErrValidation", name, err)
		}
	}
	// The payment's own mode stays allowed though the company dropped it.
	remarks := "fixed‮ by\x00 ന്‍ typo"
	if err := s.CorrectLinkedPayment(ctx, rev, payID, PaymentCorrection{ReferenceNo: "UTR-PX-C9", PaymentMode: "bank_transfer", Remarks: remarks, Reason: "UTR typed wrong"}); err != nil {
		t.Fatalf("keeping the payment's own mode = %v", err)
	}
	p, err := s.Payment(ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Remarks != "fixed by ന്‍ typo" {
		t.Fatalf("remarks stored %q, want the bidi override and NUL gone and the ZWJ kept", p.Remarks)
	}
	var summary string
	if err := s.DB().QueryRow(`SELECT summary FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='correct_payment'`, id).Scan(&summary); err != nil {
		t.Fatalf("no request history line for the correction: %v", err)
	}
	// Names what changed, never the reference itself (ruling R3-6).
	if !strings.Contains(summary, "corrected PAY-") || !strings.Contains(summary, "reference and remarks") ||
		!strings.Contains(summary, "Reason: UTR typed wrong") || strings.Contains(summary, "UTR-PX-C9") {
		t.Fatalf("request history line = %q", summary)
	}
}

// V-pay-11, V-pay-12, V-pay-27, V-adm-16: paying uses only the company's
// modes, stores clean remarks, says what a short full settlement wrote off,
// and needs payment:process even from the holder.
func TestPayuxPaymentRules(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	if _, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 9500000, PaymentMode: "bank_transfer", ReferenceNo: "UTR-PX-P"}, "settled", "Discount agreed", nil); !errors.Is(err, ErrPaymentModeNotOffered) {
		t.Fatalf("a mode the company does not offer = %v, want ErrPaymentModeNotOffered", err)
	}
	if _, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: "2026-02-30", Amount: 9500000, PaymentMode: "neft", ReferenceNo: "UTR-PX-P"}, "settled", "Discount agreed", nil); err == nil || !strings.Contains(err.Error(), "enter the date the money left the bank") {
		t.Fatalf("an impossible date = %v, want the date message", err)
	}
	payID, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 9500000, PaymentMode: "neft", ReferenceNo: "UTR-PX-P", Remarks: "a‮b\x00c"}, "settled", "Discount agreed", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Payment(ctx, payID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Remarks != "abc" {
		t.Fatalf("remarks stored %q, want abc", p.Remarks)
	}
	var summary string
	if err := s.DB().QueryRow(`SELECT summary FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='settle'`, id).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "₹5,000.00 short of the approved amount was written off: Discount agreed") {
		t.Fatalf("settle history line = %q", summary)
	}
}

func TestPayuxHolderWithoutProcessCannotPay(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	_, req, mgrID, headID := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, req.ID, mgrID, headID, 5000, 5000)
	holder := payuxUserWithout(t, s, "noprocess@example.com", "Nora Noprocess", "payment", "process")
	if err := s.ReserveRequest(ctx, holder, id); err != nil {
		t.Fatalf("reserving needs only reservation:reserve: %v", err)
	}
	if _, err := historicalSettlement(ctx, s, holder, id, PaymentInput{HeadID: headID, PaidOn: "2026-06-15", Amount: 5000, PaymentMode: "neft", ReferenceNo: "UTR-PX-N"}, "settled", "", nil); !errors.Is(err, ErrPayNeedsProcess) {
		t.Fatalf("paying without payment:process = %v, want ErrPayNeedsProcess", err)
	}
}
