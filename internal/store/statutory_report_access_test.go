package store

import (
	"slices"
	"testing"
)

// allPayments is the access of someone with payment:view over every payment.
var allPayments = PaymentAccess{View: true, Scope: ScopeAll, RequestScope: ScopeAll}

// enteredBy moves a payment to another person, as if they had recorded it.
func enteredBy(t *testing.T, s *Store, paymentID, userID int64) {
	t.Helper()
	if _, err := s.DB().ExecContext(t.Context(), `UPDATE payments SET entered_by=? WHERE id=?`, userID, paymentID); err != nil {
		t.Fatal(err)
	}
}

// R5: the register's totals cover every statutory request, but a row's
// request number, link and reference are given only to a viewer with
// payment:view, and only for payments inside their payment data scope.
func TestStatutoryRegisterRowsFollowPaymentAccess(t *testing.T) {
	p := newStRepParty(t)
	mine := p.statutory(t, "completed", "tds", "2026-10", "2026-11-07", 14860000, 0, "")
	p.payment(t, mine, 0, "2026-11-05", 14860000, 0, "ITNS-MINE", false)
	theirs := p.statutory(t, "completed", "tds", "2026-09", "2026-10-07", 13265000, 0, "CHALLAN-9")
	enteredBy(t, p.s, p.payment(t, theirs, 0, "2026-10-05", 13265000, 0, "ITNS-THEIRS", false), p.requester.ID)
	unpaid := p.statutory(t, "approved", "esi", "2026-08", "2026-09-15", 3840000, 0, "")
	const total = 14860000 + 13265000 + 3840000

	cases := []struct {
		name   string
		access PaymentAccess
		listed []int64
	}{
		{"payment view over everything lists every row", allPayments, []int64{mine, theirs, unpaid}},
		{"own scope lists only requests the viewer paid", PaymentAccess{View: true, Scope: ScopeOwn, RequestScope: ScopeAll, ViewerID: p.manager.ID}, []int64{mine}},
		{"assigned narrows the same way as own", PaymentAccess{View: true, Scope: ScopeAssigned, RequestScope: ScopeAll, ViewerID: p.requester.ID}, []int64{theirs}},
		{"no payment scope lists nothing", PaymentAccess{View: true, Scope: "", RequestScope: ScopeAll, ViewerID: p.manager.ID}, nil},
		{"no payment view lists nothing", PaymentAccess{View: false, Scope: ScopeAll, RequestScope: ScopeAll, ViewerID: p.manager.ID}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// R5-9: the totals come from SQL over the whole filter, so a
			// request the reader cannot reach never leaves the store.
			page, err := p.s.StatutoryRegister(t.Context(), StatutoryRegisterOptions{Access: c.access})
			if err != nil {
				t.Fatal(err)
			}
			var listed []int64
			for _, r := range page.Rows {
				listed = append(listed, r.RequestID)
				if r.Number == "" {
					t.Fatalf("listed row %d has no request number", r.RequestID)
				}
			}
			if page.Matched != 3 || page.Amount != total {
				t.Fatalf("%d matched totalling %d, want all 3 totalling %d whatever the access", page.Matched, page.Amount, total)
			}
			if page.Listed != len(c.listed) {
				t.Fatalf("listed count %d, want %d", page.Listed, len(c.listed))
			}
			slices.Sort(listed)
			if !slices.Equal(listed, c.listed) {
				t.Fatalf("listed %v, want %v", listed, c.listed)
			}
		})
	}
}

// R5: a listed row's paid date and bank reference come from the payments the
// reader's scope reaches, never from a payment someone else entered. The
// row's state still follows the request as a whole.
func TestScopedRegisterRowShowsOnlyInScopePayments(t *testing.T) {
	p := newStRepParty(t)
	id := p.statutory(t, "completed", "tds", "2026-10", "2026-11-07", 2000, 0, "")
	enteredBy(t, p.s, p.payment(t, id, 0, "2026-10-01", 1000, 0, "REF-MINE", false), p.requester.ID)
	p.payment(t, id, 0, "2026-10-05", 1000, 0, "REF-THEIRS", false) // entered by the manager

	cases := []struct {
		name        string
		access      PaymentAccess
		paidOn, ref string
	}{
		// Positive control: full access sees the settling payment.
		{"payment view over everything", allPayments, "2026-10-05", "REF-THEIRS"},
		{"own scope", PaymentAccess{View: true, Scope: ScopeOwn, RequestScope: ScopeAll, ViewerID: p.requester.ID}, "2026-10-01", "REF-MINE"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows, err := statrepRows(t.Context(), p.s, StatutoryRegisterOptions{Access: c.access})
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 {
				t.Fatalf("rows = %+v, want the one listed row", rows)
			}
			r := rows[0]
			if r.PaidOn != c.paidOn || r.Reference != c.ref || r.State != "paid_on_time" {
				t.Fatalf("paid %q ref %q state %s, want paid %q ref %q, paid_on_time", r.PaidOn, r.Reference, r.State, c.paidOn, c.ref)
			}
		})
	}
}

// R5: the comparison's "paid by" names only the statutory requests the
// reader's payment scope reaches; the paid total still counts them all.
func TestComparisonPaidByFollowsPaymentAccess(t *testing.T) {
	p := newStRepParty(t)
	mine := p.statutory(t, "completed", "tds", "2026-10", "2026-11-07", 1000, 0, "")
	enteredBy(t, p.s, p.payment(t, mine, 0, "2026-11-05", 1000, 0, "", false), p.requester.ID)
	theirs := p.statutory(t, "completed", "tds", "2026-10", "2026-11-07", 3000, 0, "")
	p.payment(t, theirs, 0, "2026-11-06", 3000, 0, "", false)
	number := func(id int64) string {
		var n string
		if err := p.s.DB().QueryRow(`SELECT number FROM payment_requests WHERE id=?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	cases := []struct {
		name   string
		access PaymentAccess
		paidBy string
	}{
		{"payment view over everything", allPayments, number(mine) + ", " + number(theirs)},
		{"own scope", PaymentAccess{View: true, Scope: ScopeOwn, RequestScope: ScopeAll, ViewerID: p.requester.ID}, number(mine)},
		{"no payment view", PaymentAccess{Scope: ScopeAll, RequestScope: ScopeAll}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows, err := p.s.DeductionComparison(t.Context(), "2026-10", "2026-10", c.access)
			if err != nil {
				t.Fatal(err)
			}
			got := comparisonByKey(rows)["2026-10/tds"]
			if got.Paid != 4000 || got.PaidBy != c.paidBy {
				t.Fatalf("paid %d by %q, want 4000 by %q", got.Paid, got.PaidBy, c.paidBy)
			}
		})
	}
}

// R5: the deduction drill-down lists individual payments, so it follows the
// viewer's payment access the same way the ledger does.
func TestDeductionDetailFollowsPaymentAccess(t *testing.T) {
	p := newStRepParty(t)
	vendor := seedTestVendor(t, p.s, "Apex Consulting")
	managers := p.vendorPaymentWithTDS(t, p.headA, vendor, "2026-10-10", "tds", "194J", 450000000, 4500000, false)
	requesters := p.vendorPaymentWithTDS(t, p.headB, vendor, "2026-10-12", "tds", "194C", 62000000, 1240000, false)
	enteredBy(t, p.s, requesters, p.requester.ID)

	cases := []struct {
		name   string
		access PaymentAccess
		want   []int64
	}{
		{"payment view over everything", allPayments, []int64{managers, requesters}},
		{"own scope", PaymentAccess{View: true, Scope: ScopeOwn, RequestScope: ScopeAll, ViewerID: p.requester.ID}, []int64{requesters}},
		{"assigned scope", PaymentAccess{View: true, Scope: ScopeAssigned, RequestScope: ScopeAll, ViewerID: p.manager.ID}, []int64{managers}},
		{"no payment scope", PaymentAccess{View: true, Scope: "", RequestScope: ScopeAll, ViewerID: p.manager.ID}, nil},
		{"no payment view", PaymentAccess{View: false, Scope: ScopeAll, RequestScope: ScopeAll, ViewerID: p.manager.ID}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows, err := p.s.DeductionDetail(t.Context(), "2026-10", "tds", c.access)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, r := range rows {
				got = append(got, r.PaymentID)
			}
			slices.Sort(got)
			if !slices.Equal(got, c.want) {
				t.Fatalf("payments %v, want %v", got, c.want)
			}
		})
	}

	// The scope rule is the ledger's: for every scope the drill-down keeps
	// exactly the payments ListPayments shows the same viewer.
	for _, scope := range []string{ScopeAll, ScopeOwn, ScopeAssigned, "", "bogus"} {
		ledger, err := p.s.ListPayments(t.Context(), PaymentListOptions{Month: "2026-10", Scope: scope, RequestScope: ScopeAll, ViewerID: p.requester.ID})
		if err != nil {
			t.Fatal(err)
		}
		detail, err := p.s.DeductionDetail(t.Context(), "2026-10", "tds", PaymentAccess{View: true, Scope: scope, RequestScope: ScopeAll, ViewerID: p.requester.ID})
		if err != nil {
			t.Fatal(err)
		}
		if len(ledger) != len(detail) {
			t.Fatalf("scope %q: ledger shows %d payments, drill-down %d", scope, len(ledger), len(detail))
		}
	}
}
