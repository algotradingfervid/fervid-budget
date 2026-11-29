package store

import (
	"slices"
	"testing"
	"time"
)

// r4VendorNames is the names of the vendors in rows, in list order.
func r4VendorNames(rows []Vendor) []string {
	out := make([]string, 0, len(rows))
	for _, v := range rows {
		out = append(out, v.Name)
	}
	return out
}

// r4VendorSeedCategories plants the ADM-02 vendors, each with one linked
// payment this year so the category's "Paid this year" footer can be checked.
func r4VendorSeedCategories(t *testing.T, s *Store) {
	t.Helper()
	actor, headID := seedActorAndHead(t, s)
	today := time.Now().Format("2006-01-02")
	for _, v := range []struct {
		name, categories string
		paid             int64
	}{
		{"Byte Systems", "IT", 100000},
		{"Guardian Watch", "Security, Facilities", 200000},
		{"Paper Mart", "Stationery,  Printing ", 400000},
		{"Lower Case Labs", " it ,Training", 800000},
	} {
		id := seedVendorNamed(t, s, v.name)
		if _, err := s.DB().Exec(`UPDATE vendors SET categories=? WHERE id=?`, v.categories, id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?,?)`,
			headID, id, today, v.paid, v.name, actor.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// ADM-02: the category filter offers whole categories, so choosing one lists
// exactly the vendors holding that category (ignoring case and the spaces
// around commas), never a vendor whose category merely contains the text.
// The page, its count and its paid total all follow the same filter.
func TestR4VendorCategoryFilterMatchesWholeCategories(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	r4VendorSeedCategories(t, s)

	cases := []struct {
		category string
		want     []string
		paid     int64
	}{
		{"IT", []string{"Byte Systems", "Lower Case Labs"}, 900000}, // not "Guardian Watch" (secur-it-y)
		{"it", []string{"Byte Systems", "Lower Case Labs"}, 900000},
		{"at", nil, 0}, // not "Paper Mart" (St-at-ionery)
		{"Facilities", []string{"Guardian Watch"}, 200000},
		{"printing", []string{"Paper Mart"}, 400000},
		{"Security, Facilities", nil, 0}, // the stored text is not a category
		{"all", []string{"Byte Systems", "Guardian Watch", "Lower Case Labs", "Paper Mart"}, 1500000},
	}
	for _, c := range cases {
		opt := VendorListOptions{Category: c.category}
		rows, totals, err := s.VendorListPage(ctx, opt, bankBlind())
		if err != nil {
			t.Fatalf("category %q: %v", c.category, err)
		}
		if got := r4VendorNames(rows); !slices.Equal(got, c.want) && (len(got) != 0 || len(c.want) != 0) {
			t.Errorf("category %q lists %v, want %v", c.category, got, c.want)
		}
		if totals.Count != len(c.want) || totals.PaidThisYear != c.paid {
			t.Errorf("category %q footer: %d vendors, paid %d; want %d and %d", c.category, totals.Count, totals.PaidThisYear, len(c.want), c.paid)
		}
		// The footer counted on its own (a page past the end) agrees.
		alone, err := s.VendorListTotals(ctx, opt, bankBlind())
		if err != nil {
			t.Fatal(err)
		}
		if alone.Count != len(c.want) || alone.PaidThisYear != c.paid {
			t.Errorf("category %q VendorListTotals: %d vendors, paid %d; want %d and %d", c.category, alone.Count, alone.PaidThisYear, len(c.want), c.paid)
		}
		if _, past, err := s.VendorListPage(ctx, VendorListOptions{Category: c.category, Offset: 100}, bankBlind()); err != nil {
			t.Fatal(err)
		} else if past.Count != len(c.want) || past.PaidThisYear != c.paid {
			t.Errorf("category %q past the end: %d vendors, paid %d; want %d and %d", c.category, past.Count, past.PaidThisYear, len(c.want), c.paid)
		}
	}

	// Every option the filter offers finds at least the vendors that hold it.
	options, err := s.VendorCategories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, option := range options {
		rows, err := s.ListVendors(ctx, VendorListOptions{Category: option}, bankBlind())
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			t.Errorf("category option %q lists no vendor", option)
		}
	}
}

// r4VendorPaidFixture is QUA-02's ledger: one vendor with two paid requests,
// one routed to the auditor and one to another manager, plus a direct ledger
// payment with no request.
type r4VendorPaidFixture struct {
	auditor, other User
	vendorID       int64
}

func r4VendorSeedPaid(t *testing.T, s *Store) r4VendorPaidFixture {
	t.Helper()
	accountant, requester, managerID, headID := seedRequestParty(t, s)
	auditor := seedUser(t, s, "aud@example.com", "Vendor Auditor", "data_entry")
	vendorID := seedVendorNamed(t, s, "QUA Vendor")
	today := time.Now().Format("2006-01-02")
	seen := seedVendorRequest(t, s, 1, "paid", requester.ID, auditor.ID, headID, vendorID, 200000)
	hidden := seedVendorRequest(t, s, 2, "paid", requester.ID, managerID, headID, vendorID, 300000)
	for _, p := range []struct {
		request any
		amount  int64
		by      int64
	}{{seen, 200000, accountant.ID}, {hidden, 300000, accountant.ID}, {nil, 50000, auditor.ID}} {
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,vendor_id,request_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?,?,?)`,
			headID, vendorID, p.request, today, p.amount, "QUA Vendor", p.by); err != nil {
			t.Fatal(err)
		}
	}
	return r4VendorPaidFixture{auditor: auditor, other: accountant, vendorID: vendorID}
}

// QUA-02, ruling R4-10: the list's "Paid this year" and its footer follow the
// payment rule (paymentRuleSQL), so they equal what the vendor's Payments tab
// shows the same reader.
func TestR4VendorPaidThisYearFollowsThePaymentRule(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	f := r4VendorSeedPaid(t, s)
	vendor, err := s.Vendor(ctx, f.vendorID, bankBlind())
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name         string
		paymentScope string
		requestScope string
		viewer       User
		want         int64
	}{
		// The finding: payment scope all, request scope assigned. The
		// request routed elsewhere is out of reach; the direct payment is in.
		{"payment all, request assigned", ScopeAll, ScopeAssigned, f.auditor, 250000},
		// Positive control: both scopes all reach every payment.
		{"payment all, request all", ScopeAll, ScopeAll, f.auditor, 550000},
		// Payment scope own reaches the payments the reader entered.
		{"payment own, request all", ScopeOwn, ScopeAll, f.auditor, 50000},
		{"payment own, request all, other reader", ScopeOwn, ScopeAll, f.other, 500000},
	}
	for _, c := range cases {
		perms := NewPermissionSet([]Grant{{"vendor", "view"}, {"payment", "view"}, {"request", "view"}},
			[]ScopeGrant{{"payment", c.paymentScope}, {"request", c.requestScope}})
		opt := VendorListOptions{ViewerID: c.viewer.ID}
		rows, totals, err := s.VendorListPage(ctx, opt, perms)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		row := vendorByName(t, rows, "QUA Vendor")
		if !row.PaidTotalVisible || !totals.PaidVisible {
			t.Fatalf("%s: the paid total is hidden; a payment:view holder sees what the rule reaches", c.name)
		}
		if row.PaidThisYear != c.want || totals.PaidThisYear != c.want {
			t.Errorf("%s: row paid %d, footer %d; want %d", c.name, row.PaidThisYear, totals.PaidThisYear, c.want)
		}
		alone, err := s.VendorListTotals(ctx, opt, perms)
		if err != nil {
			t.Fatal(err)
		}
		if alone.PaidThisYear != c.want {
			t.Errorf("%s: VendorListTotals paid %d, want %d", c.name, alone.PaidThisYear, c.want)
		}
		tab, err := s.VendorPayments(ctx, vendor, c.paymentScope, c.requestScope, c.viewer.ID, 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		var tabTotal int64
		for _, p := range tab {
			tabTotal += p.Amount
		}
		if tabTotal != row.PaidThisYear {
			t.Errorf("%s: Payments tab totals %d but the list says %d", c.name, tabTotal, row.PaidThisYear)
		}
	}

	// Without payment:view the total stays Restricted.
	noPay := NewPermissionSet([]Grant{{"vendor", "view"}}, nil)
	rows, totals, err := s.VendorListPage(ctx, VendorListOptions{ViewerID: f.auditor.ID}, noPay)
	if err != nil {
		t.Fatal(err)
	}
	if row := vendorByName(t, rows, "QUA Vendor"); row.PaidTotalVisible || row.PaidThisYear != 0 || totals.PaidVisible || totals.PaidThisYear != 0 {
		t.Fatalf("without payment:view: row %+v, footer %+v; want the total hidden and zero", row, totals)
	}
}
