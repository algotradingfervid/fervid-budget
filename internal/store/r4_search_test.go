package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// r4SearchBulk plants n requests titled title, numbered prefix-000001 on, in
// status, raised by requester for manager, in one statement.
func r4SearchBulk(t *testing.T, s *Store, n int, prefix, status, title string, requester, manager User, headID int64) {
	t.Helper()
	_, err := s.DB().ExecContext(t.Context(), `WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<?)
INSERT INTO payment_requests(number,status,treatment,type,project_id,head_id,amount,purpose,short_title,vendor_payee,requester_id,manager_id)
SELECT printf('%s-%06d', ?, i), ?, 'budget', 'vendor_invoice', ?, ?, 1000, 'Site supplies', ?, 'Payee', ?, ? FROM seq`,
		n, prefix, status, projectOfHead(t, s, headID), headID, title, requester.ID, manager.ID)
	if err != nil {
		t.Fatal(err)
	}
}

// R4-8 (PERF-01): a search's tab counts stop one past SearchCountCap, so a
// common word no longer reads every request it matches; a tab with fewer
// matches than the cap is still counted exactly.
func TestR4SearchTabCountsStopPastTheCap(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	r4SearchBulk(t, s, SearchCountCap+100, "CL", "completed", "Cement invoice", requester, manager, headID)
	r4SearchBulk(t, s, 30, "OP", "pending", "Cement invoice", requester, manager, headID)
	r4SearchBulk(t, s, 40, "OT", "pending", "Steel order", requester, manager, headID)
	base := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: "invoice"}
	counts, err := s.RequestTabCounts(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"all": SearchCountCap + 1, "closed": SearchCountCap + 1, "open": 30, "needs-me": 30}
	for tab, n := range want {
		if counts[tab] != n {
			t.Errorf("search %q: tab %s counts %d, want %d", base.Query, tab, counts[tab], n)
		}
	}

	// The page of a capped tab says so and offers the next page; the page of
	// an exact tab does not.
	page, _, err := s.ListRequestsWithTabCounts(t.Context(), RequestPageOptions{RequestListOptions: r4SearchWith(base, "all")})
	if err != nil {
		t.Fatal(err)
	}
	if !page.Capped || page.Total != SearchCountCap+1 || !page.Truncated || len(page.Requests) != defaultRequestLimit {
		t.Errorf("all tab: capped %v, total %d, truncated %v, rows %d; want capped, %d, truncated, %d",
			page.Capped, page.Total, page.Truncated, len(page.Requests), SearchCountCap+1, defaultRequestLimit)
	}
	page, _, err = s.ListRequestsWithTabCounts(t.Context(), RequestPageOptions{RequestListOptions: r4SearchWith(base, "open")})
	if err != nil {
		t.Fatal(err)
	}
	if page.Capped || page.Total != 30 || page.Truncated || len(page.Requests) != 30 {
		t.Errorf("open tab: capped %v, total %d, truncated %v, rows %d; want exact 30 on one page",
			page.Capped, page.Total, page.Truncated, len(page.Requests))
	}

	// Past the cap the pages go on to the real end: rows 1001 to 1130.
	page, _, err = s.ListRequestsWithTabCounts(t.Context(), RequestPageOptions{RequestListOptions: r4SearchWith(base, "all"), Offset: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if page.Offset != 1000 || len(page.Requests) != 130 || page.Truncated {
		t.Errorf("page past the cap: offset %d, rows %d, truncated %v; want 1000, 130, not truncated", page.Offset, len(page.Requests), page.Truncated)
	}
	// A stale offset past the real end is counted only as far as the offset,
	// which finds the real total, and lands on the last page.
	page, _, err = s.ListRequestsWithTabCounts(t.Context(), RequestPageOptions{RequestListOptions: r4SearchWith(base, "all"), Offset: 5000})
	if err != nil {
		t.Fatal(err)
	}
	if page.Capped || page.Total != SearchCountCap+130 || page.Offset != 1000 || len(page.Requests) != 130 {
		t.Errorf("stale offset past a capped search: capped %v, total %d, offset %d, rows %d; want the last page of %d",
			page.Capped, page.Total, page.Offset, len(page.Requests), SearchCountCap+130)
	}

	// Positive control: a search matching fewer than the cap is counted
	// exactly on every tab, and each count equals its list.
	narrow := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: "steel"}
	counts, err = s.RequestTabCounts(t.Context(), narrow)
	if err != nil {
		t.Fatal(err)
	}
	for tab, n := range map[string]int{"all": 40, "open": 40, "closed": 0, "needs-me": 40} {
		if counts[tab] != n {
			t.Errorf("search %q: tab %s counts %d, want %d", narrow.Query, tab, counts[tab], n)
		}
		if listed, err := s.CountRequests(t.Context(), r4SearchWith(narrow, tab)); err != nil || listed != n {
			t.Errorf("search %q: tab %s list counts %d, %v; want %d", narrow.Query, tab, listed, err, n)
		}
	}
	// Without a search nothing is capped.
	counts, err = s.RequestTabCounts(t.Context(), RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID})
	if err != nil {
		t.Fatal(err)
	}
	if counts["all"] != SearchCountCap+170 {
		t.Errorf("no search: all tab counts %d, want %d", counts["all"], SearchCountCap+170)
	}
}

// r4SearchWith is opts on bucket.
func r4SearchWith(opts RequestListOptions, bucket string) RequestListOptions {
	opts.Bucket = bucket
	return opts
}

// R4-9 (QUA-07): an offset past the end of an unsearched list, from a stale
// or hand-edited URL, shows the last page rather than an empty one.
func TestR4SearchStaleOffsetShowsTheLastPage(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	r4SearchBulk(t, s, 25, "ST", "pending", "Cement", requester, manager, headID)
	opts := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Bucket: "all", Limit: 10}
	for _, read := range []struct {
		name string
		page func(offset int) (RequestPage, error)
	}{
		{"ListRequestsPage", func(offset int) (RequestPage, error) {
			return s.ListRequestsPage(t.Context(), RequestPageOptions{RequestListOptions: opts, Offset: offset})
		}},
		{"ListRequestsWithTabCounts", func(offset int) (RequestPage, error) {
			page, _, err := s.ListRequestsWithTabCounts(t.Context(), RequestPageOptions{RequestListOptions: opts, Offset: offset})
			return page, err
		}},
	} {
		page, err := read.page(900)
		if err != nil {
			t.Fatal(err)
		}
		if page.Offset != 20 || len(page.Requests) != 5 || page.Total != 25 || page.Truncated {
			t.Errorf("%s offset 900: offset %d, rows %d, total %d, truncated %v; want the last page, 21-25 of 25",
				read.name, page.Offset, len(page.Requests), page.Total, page.Truncated)
		}
		// Positive control: an offset inside the list is kept.
		page, err = read.page(10)
		if err != nil {
			t.Fatal(err)
		}
		if page.Offset != 10 || len(page.Requests) != 10 || !page.Truncated {
			t.Errorf("%s offset 10: offset %d, rows %d, truncated %v; want 11-20, truncated", read.name, page.Offset, len(page.Requests), page.Truncated)
		}
	}
}

// R4-8 (PERF-02): only heavyReadSlots large reads run at once; the next one
// waits for a slot, and gives up when its request ends.
func TestR4SearchHeavyReadsWaitForASlot(t *testing.T) {
	s := newTestStore(t)
	var releases []func()
	for range heavyReadSlots {
		release, err := s.heavyRead(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.heavyRead(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a read past the slots got %v, want it to wait until its request ended", err)
	}
	// A search waits too, rather than running past the limit.
	if _, err := s.RequestTabCounts(ctx, RequestListOptions{Scope: ScopeAll, ViewerID: 1, Query: "x"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a search past the slots got %v, want it to wait", err)
	}
	// Positive control: a freed slot is taken at once.
	releases[0]()
	release, err := s.heavyRead(t.Context())
	if err != nil {
		t.Fatalf("a freed slot was not taken: %v", err)
	}
	release()
	for _, release := range releases[1:] {
		release()
	}
	if _, err := s.RequestTabCounts(t.Context(), RequestListOptions{Scope: ScopeAll, ViewerID: 1, Query: "x"}); err != nil {
		t.Fatalf("a search with the slots free: %v", err)
	}
}

// R4-8: a work queue's search (an /approvals tab, the requests a person
// holds) reads that person's own index with LIKE alone, never every match of
// request_search: "invoice" matches half the company's requests, an
// approver's are a few thousand at most.
func TestR4SearchWorkQueuesSearchTheirOwnIndex(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	r4SearchBulk(t, s, 5, "QA", "pending", "Cement invoice", requester, manager, headID)
	r4SearchBulk(t, s, 5, "QB", "pending", "Steel invoice", requester, requester, headID)
	routed := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, RoutedToViewer: true, Statuses: []string{"pending"}, Query: "invoice"}
	held := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, HeldByViewer: true, Statuses: []string{"partial_review"}, Query: "invoice"}
	for name, opts := range map[string]RequestListOptions{"routed": routed, "held": held} {
		q, args := requestCountQuery(opts)
		if plan := queryPlan(t, s, q, args); strings.Contains(plan, "request_search") {
			t.Errorf("%s queue search reads request_search:\n%s", name, plan)
		}
	}
	// It still finds exactly the reader's own matches.
	if n, err := s.CountRequests(t.Context(), routed); err != nil || n != 5 {
		t.Errorf("routed search found %d, %v; want 5", n, err)
	}
	// Positive control: the company-wide list still searches through
	// request_search, and finds both people's matches.
	all := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: "invoice"}
	q, args := requestCountQuery(all)
	if plan := queryPlan(t, s, q, args); !strings.Contains(plan, "request_search") {
		t.Errorf("the company-wide search no longer reads request_search:\n%s", plan)
	}
	if n, err := s.CountRequests(t.Context(), all); err != nil || n != 10 {
		t.Errorf("company-wide search found %d, %v; want 10", n, err)
	}
}

// R4-8: a stale offset on a capped search is never answered by counting every
// match. Inside searchPageReach the matches are counted only as far as the
// offset; past it the page lands on the last one the cap reached; and a
// capped search offers no Next page past the reach.
func TestR4SearchStaleOffsetOnACappedSearchIsBounded(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	r4SearchBulk(t, s, searchPageReach+100, "RB", "completed", "Cement invoice", requester, manager, headID)
	base := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Bucket: "all", Query: "invoice"}
	page := func(offset int) RequestPage {
		t.Helper()
		p, _, err := s.ListRequestsWithTabCounts(t.Context(), RequestPageOptions{RequestListOptions: base, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Past the reach: the last page the cap reached, still capped.
	if p := page(searchPageReach * 5); p.Offset != 800 || len(p.Requests) != 200 || !p.Capped || !p.Truncated {
		t.Errorf("offset past the reach: offset %d, rows %d, capped %v, truncated %v; want 801-1000 of 1,000+ with a Next page",
			p.Offset, len(p.Requests), p.Capped, p.Truncated)
	}
	// Inside the reach and inside the list: the page is read and the count
	// stays capped, because it was counted only as far as the offset.
	if p := page(5000); p.Offset != 5000 || len(p.Requests) != 200 || !p.Capped || p.Total != SearchCountCap+1 {
		t.Errorf("offset 5000: offset %d, rows %d, capped %v, total %d; want the page, still capped",
			p.Offset, len(p.Requests), p.Capped, p.Total)
	}
	// The last page within the reach offers no Next; the one before does.
	last := searchPageReach - defaultRequestLimit
	if p := page(last); len(p.Requests) != defaultRequestLimit || p.Truncated {
		t.Errorf("offset %d: rows %d, truncated %v; want a full page and no Next past the reach", last, len(p.Requests), p.Truncated)
	}
	if p := page(last - defaultRequestLimit); !p.Truncated {
		t.Errorf("offset %d: no Next page inside the reach", last-defaultRequestLimit)
	}
}
