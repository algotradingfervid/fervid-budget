package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

// PERF-06: the vendor list counts open requests by grouping them once and
// joining, never with a subquery per vendor, and the page and its footer come
// from one statement, so "Paid this year" is totalled once per view.
func TestPerf2VendorListAggregatesOnceInOneStatement(t *testing.T) {
	s := newTestStore(t)
	for _, opt := range []VendorListOptions{{}, {Query: "works"}, {Status: "all", Limit: 2, Offset: 1}} {
		query, args := vendorListQuery(opt, bankBlind(), nil)
		plan := vendQueryPlan(t, s, query, args...)
		correlated, paid := planShape(plan)
		open := strings.Count(strings.Join(plan, "\n"), "MATERIALIZE vendor_open")
		if correlated != 0 || paid != 1 || open != 1 {
			t.Fatalf("opt %+v: %d correlated subqueries, vendor_paid materialised %d times, vendor_open %d; want 0, 1 and 1. Plan:\n%s",
				opt, correlated, paid, open, strings.Join(plan, "\n"))
		}
	}
}

// The page and the footer of VendorListPage match a direct count over the
// whole filter, on every page and past the last one, and a reader who may not
// see requests gets no open-request figures.
func TestPerf2VendorListPageTotalsTheWholeFilter(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	accountant, requester, mgrID, headID := seedRequestParty(t, s)
	year := time.Now().Format("2006")
	for i, name := range []string{"Alpha Works", "Beta Works", "Gamma Works"} {
		id := seedVendorNamed(t, s, name)
		seedVendorRequest(t, s, 300+2*i, "pending", requester.ID, mgrID, headID, id, 1000)
		seedVendorRequest(t, s, 301+2*i, "completed", requester.ID, mgrID, headID, id, 1000) // not open
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,vendor_id,entered_by) VALUES(?,?,?,?,?,?)`,
			headID, year+"-03-01", int64(1000*(i+1)), name, id, accountant.ID); err != nil {
			t.Fatal(err)
		}
	}
	seedVendorNamed(t, s, "Delta Other")

	opt := VendorListOptions{Query: "works", Limit: 2}
	for _, offset := range []int{0, 2, 5} {
		opt.Offset = offset
		rows, totals, err := s.VendorListPage(ctx, opt, bankBlind())
		if err != nil {
			t.Fatal(err)
		}
		// Offset 5 is past the end, so it shows the last page, offset 2 (ruling R5-7).
		if want := map[int]int{0: 2, 2: 1, 5: 1}[offset]; len(rows) != want {
			t.Fatalf("offset %d: %d rows, want %d", offset, len(rows), want)
		}
		if totals.Count != 3 || totals.OpenRequests != 3 || totals.PaidThisYear != 6000 || !totals.PaidVisible || !totals.RequestsVisible {
			t.Fatalf("offset %d: totals %+v, want 3 vendors, 3 open requests and 6000 paid over the whole filter", offset, totals)
		}
		for _, v := range rows {
			if v.OpenRequests != 1 {
				t.Errorf("offset %d: %s shows %d open requests, want 1", offset, v.Name, v.OpenRequests)
			}
		}
	}
	// Positive control: the separate calls agree with the combined one.
	opt.Offset = 0
	if totals, err := s.VendorListTotals(ctx, opt, bankBlind()); err != nil || totals.Count != 3 || totals.OpenRequests != 3 || totals.PaidThisYear != 6000 {
		t.Fatalf("VendorListTotals = %+v, %v", totals, err)
	}
	blind := NewPermissionSet([]Grant{{"vendor", "view"}}, nil)
	rows, totals, err := s.VendorListPage(ctx, opt, blind)
	if err != nil || totals.RequestsVisible || totals.PaidVisible || totals.OpenRequests != 0 || totals.PaidThisYear != 0 || totals.Count != 3 || len(rows) != 2 || rows[0].OpenRequests != 0 {
		t.Fatalf("restricted page = %+v, %+v, %v", rows, totals, err)
	}
}
