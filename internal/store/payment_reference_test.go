package store

import (
	"context"
	"errors"
	"testing"
)

func TestPaymentReferenceRejectsWhitespaceWithoutWriting(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	acc, requester, manager, head := seedRequestParty(t, s)
	payuxOfferAllModes(t, s)
	for i, mode := range []string{"neft", "rtgs", "upi", "cheque", "card", "dd", "bank_transfer", "cash"} {
		t.Run(mode, func(t *testing.T) {
			id := seedApprovedRequest(t, s, i+1, requester.ID, manager, head, 101, 101)
			if err := s.ReserveRequest(ctx, acc, id); err != nil {
				t.Fatal(err)
			}
			in := PaymentInput{PaidOn: "2026-06-15", Amount: 101, PaymentMode: mode, ReferenceNo: " \t\n "}
			if _, err := historicalSettlement(ctx, s, acc, id, in, "settled", "", nil); !errors.Is(err, ErrValidation) {
				t.Fatalf("blank reference accepted: %v", err)
			}
			rows, err := s.RequestPayments(ctx, id)
			if err != nil || len(rows) != 0 {
				t.Fatalf("rejection wrote payments: %v %v", rows, err)
			}
			in.ReferenceNo = "BANK-101-" + mode
			if _, err := historicalSettlement(ctx, s, acc, id, in, "settled", "", nil); err != nil {
				t.Fatalf("corrected reference rejected: %v", err)
			}
		})
	}
}

// payuxOfferAllModes makes the company offer every mode in the vocabulary,
// for tests that loop over modes the default list leaves out (V-pay-11).
func payuxOfferAllModes(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.DB().Exec(`UPDATE app_settings SET value='NEFT, RTGS, Bank transfer, Cheque, UPI, Cash, Card, DD, Other' WHERE key='payment_modes'`); err != nil {
		t.Fatal(err)
	}
}
