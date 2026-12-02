package store

import (
	"testing"
	"time"
)

// lfholdMonthStart is the start of this local month.
func lfholdMonthStart() time.Time {
	n := time.Now()
	return time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, time.Local)
}

// a-L01 and v2: a request whose cancellation is undecided still counts as
// approved and unpaid (and as frozen), in the head figure and the lock
// count; an approval from an earlier month is counted apart.
func TestLFHoldApprovedUnpaidKeepsFrozenAndSplitsMonths(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	_, requester, managerID, headID := seedRequestParty(t, s)
	frozen := seedApprovedRequest(t, s, 1, requester.ID, managerID, headID, 70000, 70000)
	old := seedApprovedRequest(t, s, 2, requester.ID, managerID, headID, 50000, 50000)
	before := lfholdMonthStart().AddDate(0, 0, -10).UTC().Format("2006-01-02 15:04:05")
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET approved_at=? WHERE id=?`, before, old); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestCancellation(ctx, requester, frozen, "Not needed"); err != nil {
		t.Fatal(err)
	}
	got, err := s.HeadApprovedUnpaid(ctx, headID, lfholdMonthStart())
	if err != nil || got != (ApprovedUnpaid{ThisMonth: 70000, Earlier: 50000, Frozen: 70000}) {
		t.Fatalf("HeadApprovedUnpaid = %+v (%v), want 70000 this month, 50000 earlier, 70000 frozen", got, err)
	}
	n, fz, err := s.AwaitingPaymentCount(ctx)
	if err != nil || n != 2 || fz != 1 {
		t.Fatalf("AwaitingPaymentCount = %d, %d (%v), want 2, 1", n, fz, err)
	}
}
