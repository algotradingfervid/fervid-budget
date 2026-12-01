package store

import (
	"context"
	"errors"
	"testing"
)

// FIX3: RecordPaymentForRequest applies the correction's placeholder rule, so
// no caller can record "N/A" as a payment's reference; a blank reference on an
// "other" payment stays the existing rule's business.
func TestFix3RecordPaymentRefusesPlaceholderReference(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	payuxOfferAllModes(t, s)
	acc, _, _, id := deductionsFixture(t, s, 10000000)
	for _, ref := range []string{"N/A", "-", "0000", "tbd"} {
		_, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "neft", ReferenceNo: ref}, "settled", "", nil)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("%q = %v, want ErrValidation", ref, err)
		}
	}
	if _, err := s.RecordPaymentForRequest(ctx, acc, id, PaymentInput{PaidOn: todayISO(), Amount: 10000000, PaymentMode: "other"}, "settled", "", nil); err != nil {
		t.Fatalf("other with no reference = %v", err)
	}
}
