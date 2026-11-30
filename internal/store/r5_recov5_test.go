package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Round 5, task RECOV5: recoveries on a recoverable.

// recov5Expect is a pointer to an outstanding balance as a form showed it.
func recov5Expect(v int64) *int64 { return &v }

// recov5EventCount is how many recovery events request id holds.
func recov5EventCount(t *testing.T, s *Store, id int64) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM recovery_events WHERE request_id=?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// DAT-02 (ruling R5-2): two forms opened on the same ₹7,000 balance each
// post the same refund. The first saves; the second's balance has changed
// since it opened, so it is refused and nothing more is stored. A retry of
// the first is still the same saved event, and a form opened on the new
// balance saves.
func TestRECOV5StaleRecoveryFormIsRefused(t *testing.T) {
	s, u, _, id := recoveryFixture(t)
	ctx := context.Background()
	first := recoveryInput("recov5-first-tab-token", 50000)
	first.ExpectedOutstanding = recov5Expect(700000)
	firstID, err := s.RecordRecovery(ctx, u, id, first)
	if err != nil {
		t.Fatalf("the first tab: %v", err)
	}
	second := recoveryInput("recov5-second-tab-token", 50000)
	second.ExpectedOutstanding = recov5Expect(700000)
	_, err = s.RecordRecovery(ctx, u, id, second)
	var stale StaleRevisionError
	if !errors.As(err, &stale) || !strings.Contains(err.Error(), "this recoverable changed since you opened it. Reload to see the change") {
		t.Fatalf("the second tab = %v, want the stale-form refusal", err)
	}
	if n := recov5EventCount(t, s, id); n != 1 {
		t.Fatalf("after the refused second tab there are %d events, want 1", n)
	}
	// The first tab's retry is the event already saved.
	if again, err := s.RecordRecovery(ctx, u, id, first); err != nil || again != firstID {
		t.Fatalf("the first tab's retry = %d, %v; want %d", again, err, firstID)
	}
	// Positive control: a form opened on the current balance saves.
	second.ExpectedOutstanding = recov5Expect(650000)
	if _, err := s.RecordRecovery(ctx, u, id, second); err != nil {
		t.Fatalf("a form opened on the current balance: %v", err)
	}
	// A voided payment moves the balance too.
	if _, err := s.DB().Exec(`UPDATE payments SET voided_at=CURRENT_TIMESTAMP WHERE request_id=?`, id); err != nil {
		t.Fatal(err)
	}
	third := recoveryInput("recov5-after-void-token", 100)
	third.ExpectedOutstanding = recov5Expect(600000)
	if _, err := s.RecordRecovery(ctx, u, id, third); !errors.As(err, &stale) {
		t.Fatalf("a form opened before a void = %v, want the stale-form refusal", err)
	}
}

// DAT-04 (ruling R5-1): a balance adjustment is refused for anyone who
// handled the recoverable's money: who recorded a payment, holds its
// reservation, or checked its verbal pay-out. Money returned stays allowed
// for them, and a colleague who handled none of it may adjust.
func TestRECOV5AdjustmentRefusedForWhoeverHandledTheMoney(t *testing.T) {
	s, payer, _, id := recoveryFixture(t)
	ctx := context.Background()
	holder := seedUser(t, s, "recov5-holder@example.com", "Hari Holder", "admin")
	checker := seedUser(t, s, "recov5-checker@example.com", "Chitra Checker", "admin")
	colleague := seedUser(t, s, "recov5-colleague@example.com", "Kavya Colleague", "admin")
	if _, err := s.DB().Exec(`UPDATE payment_requests SET processing_by=?, verbal_checked_by=? WHERE id=?`, holder.ID, checker.ID, id); err != nil {
		t.Fatal(err)
	}
	for _, who := range []User{payer, holder, checker} {
		in := recoveryInput("recov5-adjust-by-"+who.Email, 700000)
		in.Kind = "adjustment"
		if _, err := s.RecordRecovery(ctx, who, id, in); !errors.Is(err, ErrAdjustHandledMoney) {
			t.Fatalf("a balance adjustment by %s = %v, want ErrAdjustHandledMoney", who.Name, err)
		}
	}
	if n := recov5EventCount(t, s, id); n != 0 {
		t.Fatalf("refused adjustments left %d events", n)
	}
	// Positive controls: the payer records money returned; a colleague who
	// handled none of the money adjusts the rest.
	if _, err := s.RecordRecovery(ctx, payer, id, recoveryInput("recov5-payer-return", 200000)); err != nil {
		t.Fatalf("money returned recorded by the payer: %v", err)
	}
	in := recoveryInput("recov5-colleague-adjust", 500000)
	in.Kind = "adjustment"
	if _, err := s.RecordRecovery(ctx, colleague, id, in); err != nil {
		t.Fatalf("a balance adjustment by a colleague: %v", err)
	}
}

// INP-03: the recovery reference is single-line text, cleaned with
// CleanLine: control, format and bidi characters go, ZWJ and ZWNJ stay.
func TestRECOV5RecoveryReferenceIsCleaned(t *testing.T) {
	s, u, _, id := recoveryFixture(t)
	ctx := context.Background()
	in := recoveryInput("recov5-dirty-reference", 100)
	in.Reference = "‮UTR\x00-77\a"
	if _, err := s.RecordRecovery(ctx, u, id, in); err != nil {
		t.Fatal(err)
	}
	in = recoveryInput("recov5-joiner-reference", 100)
	in.Reference = "കൊച്ചി‍ UTR-78"
	if _, err := s.RecordRecovery(ctx, u, id, in); err != nil {
		t.Fatal(err)
	}
	rows, err := s.DB().Query(`SELECT reference FROM recovery_events WHERE request_id=? ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			t.Fatal(err)
		}
		got = append(got, ref)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "UTR-77" || got[1] != "കൊച്ചി‍ UTR-78" {
		t.Fatalf("stored references %q", got)
	}
	// A reference of nothing but control characters is blank.
	in = recoveryInput("recov5-control-only-reference", 100)
	in.Reference = "‮\x00\a"
	if _, err := s.RecordRecovery(ctx, u, id, in); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "reference and an explanatory note are required") {
		t.Fatalf("a control-only reference = %v, want the required refusal", err)
	}
}

// R5-1 review: a colleague saves an adjustment, then takes the reservation.
// A resubmit of the same form is the saved event, not a refusal; a new
// adjustment by them is refused.
func TestRECOV5AdjustmentRetryAfterTheRecorderHandlesTheMoney(t *testing.T) {
	s, _, _, id := recoveryFixture(t)
	ctx := context.Background()
	colleague := seedUser(t, s, "recov5-retry@example.com", "Rhea Retry", "admin")
	in := recoveryInput("recov5-adjust-then-reserve", 100000)
	in.Kind = "adjustment"
	first, err := s.RecordRecovery(ctx, colleague, id, in)
	if err != nil {
		t.Fatalf("the colleague's adjustment: %v", err)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, colleague.ID, id); err != nil {
		t.Fatal(err)
	}
	if again, err := s.RecordRecovery(ctx, colleague, id, in); err != nil || again != first {
		t.Fatalf("the resubmitted adjustment = %d, %v; want %d", again, err, first)
	}
	next := recoveryInput("recov5-adjust-after-reserve", 100000)
	next.Kind = "adjustment"
	if _, err := s.RecordRecovery(ctx, colleague, id, next); !errors.Is(err, ErrAdjustHandledMoney) {
		t.Fatalf("a new adjustment by the holder = %v, want ErrAdjustHandledMoney", err)
	}
}
