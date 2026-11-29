package store

import "testing"

// A head- or project-filtered payment list (the report drill-down) shows a
// split statutory payment at that head's or project's share, naming the head
// it charged, and keeps the whole payment in SplitTotal for the "share of"
// marker. The unfiltered ledger still shows the whole bank payment.
func TestFilteredPaymentsShowOnlyTheSplitShare(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	id := seedStatutoryRequest(t, s, f, 1, "epf", 21230000, f.line(t, s, f.headA, 8200000), f.line(t, s, f.headB, 13030000))
	payID, err := payStatutory(t, s, f, id, 21230000, "settled")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		opts      PaymentListOptions
		share     int64
		head      string
		projectID int64
	}{
		{"head A", PaymentListOptions{HeadID: f.headA, ProjectID: projectOfHead(t, s, f.headA)}, 8200000, "Salaries", projectOfHead(t, s, f.headA)},
		{"head B", PaymentListOptions{HeadID: f.headB, ProjectID: projectOfHead(t, s, f.headB)}, 13030000, "Staff costs", projectOfHead(t, s, f.headB)},
		{"project B only", PaymentListOptions{ProjectID: projectOfHead(t, s, f.headB)}, 13030000, "Staff costs", projectOfHead(t, s, f.headB)},
	}
	for _, c := range cases {
		c.opts.Month, c.opts.Scope, c.opts.RequestScope = "2026-06", ScopeAll, ScopeAll
		ps, err := s.ListPayments(t.Context(), c.opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(ps) != 1 || ps[0].ID != payID {
			t.Fatalf("%s: listed %+v, want payment %d", c.name, ps, payID)
		}
		var sum int64
		for _, p := range ps {
			sum += p.Amount
		}
		p := ps[0]
		if sum != c.share || p.SplitTotal != 21230000 || p.Head != c.head || p.ProjectID != c.projectID || p.BankAmount() != c.share {
			t.Fatalf("%s: amount %d (sum %d), split total %d, head %q, project %d; want share %d of 21230000 on %q",
				c.name, p.Amount, sum, p.SplitTotal, p.Head, p.ProjectID, c.share, c.head)
		}
	}
	ledger, err := s.ListPayments(t.Context(), PaymentListOptions{Month: "2026-06", Scope: ScopeAll, RequestScope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if len(ledger) != 1 || ledger[0].Amount != 21230000 || ledger[0].SplitTotal != 0 {
		t.Fatalf("unfiltered ledger: %+v, want the whole 21230000 with no share marker", ledger)
	}
}
