package store

import (
	"context"
	"testing"
)

// The ledger's "Paid on verbal approval" filter keeps only payments whose
// request was paid on a verbal approval, and every ledger row carries what
// the ledger pill and the payment detail read: the flag, when the approval
// was recorded, and the request's earliest (not voided) payment day.
func TestListPaymentsFiltersPaidOnVerbalAndCarriesTheVerbalFacts(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	accountant, requester, managerID, headID := seedRequestParty(t, s)
	verbal := seedApprovedRequest(t, s, 901, requester.ID, managerID, headID, 300000, 300000)
	ordinary := seedApprovedRequest(t, s, 902, requester.ID, managerID, headID, 100000, 100000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='completed', urgent=1, paid_on_verbal=1,
		verbal_how='phone', verbal_on='2026-09-18', verbal_recorded_by=?, verbal_checked_by=?,
		approval_recorded_at='2026-09-21 04:35:00' WHERE id=?`, requester.ID, accountant.ID, verbal); err != nil {
		t.Fatal(err)
	}
	insert := func(req int64, paidOn string, amount int64, voided bool) int64 {
		t.Helper()
		voidedAt := any(nil)
		if voided {
			voidedAt = "2026-09-30 10:00:00"
		}
		res, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement,voided_at)
			VALUES(?,?,?,'Acme Landlord',?,?,'settled',?)`, headID, paidOn, amount, accountant.ID, req, voidedAt)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	insert(verbal, "2026-09-17", 1000, true) // voided: not the first payment day
	first := insert(verbal, "2026-09-18", 200000, false)
	second := insert(verbal, "2026-09-25", 100000, false)
	plain := insert(ordinary, "2026-09-20", 100000, false)

	got, err := s.ListPayments(ctx, PaymentListOptions{Month: "2026-09", Scope: ScopeAll, RequestScope: ScopeAll, PaidOnVerbal: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("the verbal filter lists %d payments, want the 2 active verbal ones: %+v", len(got), got)
	}
	for _, p := range got {
		if p.ID != first && p.ID != second {
			t.Fatalf("the verbal filter listed payment %d", p.ID)
		}
		if !p.PaidOnVerbal || p.ApprovalRecordedAt == nil || p.RequestFirstPaidOn != "2026-09-18" {
			t.Fatalf("verbal payment %d = PaidOnVerbal %v, ApprovalRecordedAt %v, RequestFirstPaidOn %q",
				p.ID, p.PaidOnVerbal, p.ApprovalRecordedAt, p.RequestFirstPaidOn)
		}
	}

	all, err := s.ListPayments(ctx, PaymentListOptions{Month: "2026-09", Scope: ScopeAll, RequestScope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("without the filter the ledger lists %d payments, want 3", len(all))
	}
	for _, p := range all {
		if p.ID == plain && (p.PaidOnVerbal || p.ApprovalRecordedAt != nil) {
			t.Fatalf("the ordinary payment reads as verbal: %+v", p)
		}
	}

	// The single-payment read used by the detail page carries the same facts.
	one, err := s.Payment(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	if !one.PaidOnVerbal || one.RequestFirstPaidOn != "2026-09-18" {
		t.Fatalf("Payment(%d) = PaidOnVerbal %v, RequestFirstPaidOn %q", second, one.PaidOnVerbal, one.RequestFirstPaidOn)
	}
}
