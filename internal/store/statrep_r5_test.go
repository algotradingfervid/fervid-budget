package store

// R5-9 (STATREP, PERF-04): the statutory register pages in SQL, with its
// period and state filters in SQL and its count, totals and tiles taken over
// the whole filter.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// statrepRows lists every row of the register opts matches.
func statrepRows(ctx context.Context, s *Store, opts StatutoryRegisterOptions) ([]StatutoryRow, error) {
	page, err := s.StatutoryRegister(ctx, opts)
	return page.Rows, err
}

// statrepIDs is the request ids of rows, in order.
func statrepIDs(rows []StatutoryRow) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.RequestID)
	}
	return ids
}

// The pages, read one after another, are the whole list in its order, and
// every page carries the whole filter's count and totals. An offset past the
// end shows the last page.
func TestStatrepRegisterPagesInSQL(t *testing.T) {
	p := newStRepParty(t)
	future := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	var amount, penalty int64
	for i := 1; i <= 7; i++ {
		period := fmt.Sprintf("2026-%02d", 3+i)
		p.statutory(t, "approved", "tds", period, future, int64(i)*1000, int64(i), "")
		amount, penalty = amount+int64(i)*1000, penalty+int64(i)
	}
	p.statutory(t, "rejected", "tds", "2026-05", future, 99999, 0, "") // never counted

	all, err := p.s.StatutoryRegister(t.Context(), StatutoryRegisterOptions{Access: allPayments})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Rows) != 7 || all.Matched != 7 || all.Listed != 7 || all.Amount != amount || all.Penalty != penalty || all.Truncated {
		t.Fatalf("whole register = %d rows, %+v", len(all.Rows), all)
	}
	if all.Rows[0].Period != "2026-10" || all.Rows[6].Period != "2026-04" {
		t.Fatalf("not newest period first: %v … %v", all.Rows[0].Period, all.Rows[6].Period)
	}

	var walked []StatutoryRow
	for _, c := range []struct{ offset, wantOffset, rows int }{{0, 0, 3}, {3, 3, 3}, {6, 6, 1}, {99, 6, 1}, {-5, 0, 3}} {
		page, err := p.s.StatutoryRegister(t.Context(), StatutoryRegisterOptions{Access: allPayments, Limit: 3, Offset: c.offset})
		if err != nil {
			t.Fatal(err)
		}
		if page.Offset != c.wantOffset || len(page.Rows) != c.rows || page.Truncated != (c.wantOffset+c.rows < 7) {
			t.Fatalf("offset %d: page at %d with %d rows, truncated %v", c.offset, page.Offset, len(page.Rows), page.Truncated)
		}
		if page.Matched != 7 || page.Listed != 7 || page.Amount != amount || page.Penalty != penalty {
			t.Fatalf("offset %d: totals %+v, want the whole filter", c.offset, page)
		}
		if c.offset == c.wantOffset {
			walked = append(walked, page.Rows...)
		}
	}
	if got, want := statrepIDs(walked[:7]), statrepIDs(all.Rows); !slices.Equal(got, want) {
		t.Fatalf("pages walked %v, want %v", got, want)
	}
}

// A reader whose payment access reaches only some requests pages through
// those, and the totals still count every request the filters match.
func TestStatrepRegisterScopedPageCountsEveryRequest(t *testing.T) {
	p := newStRepParty(t)
	var ids []int64
	for i := 1; i <= 4; i++ {
		id := p.statutory(t, "completed", "tds", fmt.Sprintf("2026-%02d", 4+i), "2026-12-31", 1000, 0, "")
		pay := p.payment(t, id, 0, "2026-11-01", 1000, 0, fmt.Sprintf("REF-%d", i), false)
		if i%2 == 0 {
			enteredBy(t, p.s, pay, p.requester.ID)
			ids = append(ids, id)
		}
	}
	own := PaymentAccess{View: true, Scope: ScopeOwn, RequestScope: ScopeAll, ViewerID: p.requester.ID}
	page, err := p.s.StatutoryRegister(t.Context(), StatutoryRegisterOptions{Access: own, Limit: 1, Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	if page.Matched != 4 || page.Amount != 4000 || page.Listed != 2 || len(page.Rows) != 1 || page.Truncated {
		t.Fatalf("scoped page = %+v", page)
	}
	// Newest period first: the second of the two reached is the older one.
	if page.Rows[0].RequestID != ids[0] || page.Rows[0].Reference != "REF-2" {
		t.Fatalf("scoped second page row = %+v, want request %d with REF-2", page.Rows[0], ids[0])
	}
}

// The state filter runs in SQL before the paging, and narrows the totals.
func TestStatrepRegisterStateFilterNarrowsTotals(t *testing.T) {
	p := newStRepParty(t)
	future := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	for i := 1; i <= 3; i++ {
		p.statutory(t, "approved", "tds", "2026-10", future, 100, 0, "")
	}
	var overdue []int64
	for i := 1; i <= 3; i++ {
		overdue = append(overdue, p.statutory(t, "approved", "esi", "2026-08", "2026-09-15", 1000, 50, ""))
	}
	late := p.statutory(t, "completed", "tds", "2026-09", "2026-10-07", 7000, 0, "")
	p.payment(t, late, 0, "2026-10-09", 7000, 0, "", false)

	page, err := p.s.StatutoryRegister(t.Context(), StatutoryRegisterOptions{State: "overdue", Access: allPayments, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if page.Matched != 3 || page.Amount != 3000 || page.Penalty != 150 || len(page.Rows) != 2 || !page.Truncated {
		t.Fatalf("overdue page = %+v", page)
	}
	for _, r := range page.Rows {
		if r.State != "overdue" || !slices.Contains(overdue, r.RequestID) {
			t.Fatalf("overdue page holds %+v", r)
		}
	}
	page, err = p.s.StatutoryRegister(t.Context(), StatutoryRegisterOptions{State: "paid_late", Access: allPayments, Limit: 2})
	if err != nil || page.Matched != 1 || len(page.Rows) != 1 || page.Rows[0].RequestID != late || page.Rows[0].PaidOn != "2026-10-09" {
		t.Fatalf("paid late page = %+v, %v", page, err)
	}
}

// statutoryEndMonthSQL places every period form in the month it counts in.
func TestStatrepEndMonthSQL(t *testing.T) {
	s := newTestStore(t)
	for period, want := range map[string]string{
		"2026-10": "2026-10", "FY2026-27-Q1": "2026-06", "FY2026-27-Q2": "2026-09", "FY2026-27-Q3": "2026-12",
		"FY2026-27-Q4": "2027-03", "FY2026-27": "2027-03", "FY2099-00": "2100-03", "FY0999-00": "1000-03",
		"FY2026-27-Q5": "FY2026-27-Q5", "fy2026-27": "fy2026-27", "": "",
	} {
		var got string
		if err := s.DB().QueryRow(`SELECT `+statutoryEndMonthSQL+` FROM (SELECT ? AS statutory_period) r`, period).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("end month of %q = %q, want %q", period, got, want)
		}
	}
}

// The tiles count every live statutory request, whatever the filters.
func TestStatrepTiles(t *testing.T) {
	p := newStRepParty(t)
	now := time.Now()
	thisMonth := now.Format("2006-01")
	later := now.AddDate(0, 0, 1)
	if later.Format("2006-01") != thisMonth {
		later = now // the last day of the month: due today is still due
	}
	p.statutory(t, "approved", "tds", "2026-10", later.Format("2006-01-02"), 4000, 0, "")
	p.statutory(t, "approved", "tds", "2026-10", now.AddDate(0, 2, 0).Format("2006-01-02"), 99, 0, "") // due, not this month
	p.statutory(t, "approved", "esi", "2026-08", "2026-01-15", 1000, 0, "")
	p.statutory(t, "approved", "epf", "2026-09", "2026-02-15", 1000, 0, "") // the newest overdue period
	fyStart := "2026-04"
	late := p.statutory(t, "completed", "gst", "2026-07", "2026-08-20", 5000, 300, "")
	p.payment(t, late, 0, "2026-08-25", 5000, 0, "", false)
	before := p.statutory(t, "completed", "gst", "2026-02", "2026-03-20", 5000, 700, "")
	p.payment(t, before, 0, "2026-03-25", 5000, 0, "", false) // late, but before the year
	p.statutory(t, "cancelled", "esi", "2026-07", "2026-01-15", 1000, 0, "")

	tiles, err := p.s.StatutoryTiles(t.Context(), now, fyStart)
	if err != nil {
		t.Fatal(err)
	}
	if tiles.DueCount != 1 || tiles.DueAmount != 4000 || tiles.OverdueCount != 2 || tiles.LateCount != 1 || tiles.Penalties != 300 {
		t.Fatalf("tiles = %+v", tiles)
	}
	if tiles.FirstOverdue.Category != "epf" || tiles.FirstOverdue.Period != "2026-09" || tiles.FirstLate.Category != "gst" || tiles.FirstLate.Period != "2026-07" {
		t.Fatalf("first overdue %+v, first late %+v", tiles.FirstOverdue, tiles.FirstLate)
	}
	if tiles.FirstOverdue.CategoryName == "" {
		t.Fatalf("first overdue has no category name: %+v", tiles.FirstOverdue)
	}

	// With nothing to count, every tile is zero.
	empty, err := newTestStore(t).StatutoryTiles(t.Context(), now, fyStart)
	if err != nil || empty != (StatutoryTiles{}) {
		t.Fatalf("empty tiles = %+v, %v", empty, err)
	}
}

// The register's queries, with the real driver: the requests come off
// idx_requests_statutory and each request's payments off
// idx_payments_request; neither table is scanned.
func TestStatrepRegisterPlans(t *testing.T) {
	s := newTestStore(t)
	today := time.Now().Format("2006-01-02")
	own := PaymentAccess{View: true, Scope: ScopeOwn, RequestScope: ScopeOwn, ViewerID: 1}
	type shape struct {
		name  string
		q     string
		args  []any
		index string
	}
	var shapes []shape
	for _, access := range []PaymentAccess{allPayments, own} {
		for _, opts := range []StatutoryRegisterOptions{
			{From: "2026-04", To: "2026-11", Access: access, Limit: 100},
			{From: "2026-04", To: "2026-11", Category: "tds", State: "overdue", Access: access, Limit: 100, Offset: 100},
			{From: "2026-04", To: "2026-11", ProjectID: 1, Access: access},
		} {
			name := fmt.Sprintf("scope %s, %+v", access.Scope, opts)
			index := "idx_requests_statutory (type=?)"
			if opts.Category != "" {
				index = "idx_requests_statutory (type=? AND statutory_category=?)"
			}
			q, args := statutoryRegisterSummarySQL(opts, today)
			shapes = append(shapes, shape{"summary, " + name, q, args, index})
			q, args = statutoryRegisterRowsSQL(opts, today)
			shapes = append(shapes, shape{"rows, " + name, q, args, index})
		}
	}
	q, args := statutoryTilesSQL(time.Now(), "2026-04")
	shapes = append(shapes, shape{"tiles", q, args, "idx_requests_statutory (type=?)"})

	// The table aliases the queries read; SCAN of anything else is of a
	// materialised CTE or subquery that holds only the matched requests.
	tables := map[string]bool{"r": true, "c": true, "py": true, "lp": true, "rr": true, "rs": true}
	for _, sh := range shapes {
		plan := queryPlan(t, s, sh.q, sh.args)
		if !strings.Contains(plan, "SEARCH r USING INDEX "+sh.index) || !strings.Contains(plan, "SEARCH py USING INDEX idx_payments_request (request_id=?)") {
			t.Errorf("%s: plan does not read requests off %s and payments off idx_payments_request:\n%s", sh.name, sh.index, plan)
		}
		for _, line := range strings.Split(plan, "\n") {
			if name, ok := strings.CutPrefix(line, "SCAN "); ok && tables[strings.Fields(name)[0]] {
				t.Errorf("%s: plan scans a table: %q\n%s", sh.name, line, plan)
			}
		}
	}
}

// An offset past the end lands on the first page when the reader reaches no
// row: an empty filter, and a scoped reader whose payments are on none.
func TestStatrepRegisterOffsetWithNothingReached(t *testing.T) {
	p := newStRepParty(t)
	id := p.statutory(t, "completed", "tds", "2026-10", "2026-11-07", 1000, 0, "")
	p.payment(t, id, 0, "2026-11-05", 1000, 0, "", false) // entered by the manager
	none := PaymentAccess{View: true, Scope: ScopeOwn, RequestScope: ScopeAll, ViewerID: p.requester.ID}
	for _, c := range []struct {
		name    string
		opts    StatutoryRegisterOptions
		matched int
	}{
		{"empty filter", StatutoryRegisterOptions{From: "2020-01", To: "2020-01", Access: allPayments}, 0},
		{"scoped reader reaching none", StatutoryRegisterOptions{Access: none}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.opts.Limit, c.opts.Offset = 100, 500
			page, err := p.s.StatutoryRegister(t.Context(), c.opts)
			if err != nil {
				t.Fatal(err)
			}
			if page.Offset != 0 || len(page.Rows) != 0 || page.Truncated || page.Listed != 0 || page.Matched != c.matched {
				t.Fatalf("page = %+v, want the first page, empty, %d matched", page, c.matched)
			}
		})
	}
}

// EachStatutoryRow hands on every reachable row, across a batch boundary, in
// the register's order, with each row's projects filled.
func TestStatrepEachStatutoryRowStreamsEveryRow(t *testing.T) {
	p := newStRepParty(t)
	future := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	var last int64
	for i := 0; i <= statutoryRowsBatch; i++ {
		last = p.statutory(t, "approved", "tds", "2026-10", future, 100, 0, "")
	}
	p.split(t, last, p.projectB, p.headB, 100) // the only row of the second batch

	var got []StatutoryRow
	if err := p.s.EachStatutoryRow(t.Context(), StatutoryRegisterOptions{Access: allPayments, Limit: 1, Offset: 7}, func(r StatutoryRow) error {
		got = append(got, r)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	all, err := p.s.StatutoryRegister(t.Context(), StatutoryRegisterOptions{Access: allPayments})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != statutoryRowsBatch+1 || !slices.Equal(statrepIDs(got), statrepIDs(all.Rows)) {
		t.Fatalf("streamed %d rows, want the register's %d in its order", len(got), len(all.Rows))
	}
	if r := got[len(got)-1]; r.RequestID != last || r.Projects != "Ridge Metro" {
		t.Fatalf("last streamed row = %+v, want request %d on Ridge Metro", r, last)
	}
}
