package store

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// r2ListsSeed plants one request in each state the /requests tabs split on,
// for a requester and a manager, and returns them.
func r2ListsSeed(t *testing.T, s *Store) (requester, manager User) {
	t.Helper()
	requester, manager, headID := seedRequestActors(t, s)
	project := projectOfHead(t, s, headID)
	for i, row := range []struct{ status, title string }{
		{"pending", "Acme cement"}, {"returned", "Acme travel"}, {"approved", "ACME steel"},
		{"partial_review", "Acme diesel"}, {"completed", "Acme bricks"}, {"rejected", "Hotel"},
		{"cancellation_requested", "Acme tiles"}, {"withdrawn", "acme sand"},
	} {
		insertRequestRow(t, s, requestRow{
			"number": fmt.Sprintf("PR-2026-%06d", i+1), "status": row.status, "treatment": "budget", "type": "vendor_invoice",
			"project_id": project, "head_id": headID, "amount": int64(1000 * (i + 1)),
			"purpose": "Site supplies", "short_title": row.title, "vendor_payee": "Payee " + row.title,
			"requester_id": requester.ID, "manager_id": manager.ID,
		})
	}
	return requester, manager
}

// R2-25 (PERF-02): the request search calls no string function on the
// columns. lower() and substr() allocate for every row, and the SQLite
// allocator's lock is shared by the whole process, so one search slowed every
// other query.
func TestR2ListsRequestSearchCallsNoPerRowStringFunction(t *testing.T) {
	opts := RequestPageOptions{RequestListOptions: RequestListOptions{Scope: ScopeAll, ViewerID: 1, Bucket: "all", Query: "Acme"}}
	listSQL, _ := requestListQuery(opts)
	countSQL, _ := requestCountQuery(opts.RequestListOptions)
	tabsSQL, _ := requestTabCountQuery(opts.RequestListOptions)
	for name, q := range map[string]string{"list": listSQL, "count": countSQL, "tab counts": tabsSQL} {
		for _, fn := range []string{"lower(", "substr("} {
			if strings.Contains(q, fn) {
				t.Errorf("the %s query calls %s on every row:\n%s", name, fn, q)
			}
		}
	}

	// Positive control: the search still ignores case, both ways round.
	s := newTestStore(t)
	_, manager := r2ListsSeed(t, s)
	for _, q := range []string{"acme", "ACME", "AcMe"} {
		n, err := s.CountRequests(t.Context(), RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Bucket: "all", Query: q})
		if err != nil {
			t.Fatal(err)
		}
		if n != 7 {
			t.Errorf("search %q found %d requests, want 7", q, n)
		}
	}
	// LIKE wildcards typed into the box are still literal.
	if n, err := s.CountRequests(t.Context(), RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Bucket: "all", Query: "a%e"}); err != nil || n != 0 {
		t.Errorf("search %q found %d requests (err %v), want 0", "a%e", n, err)
	}
}

// R2-25 (PERF-03): every /requests tab is counted in one pass over the
// filter, and each count equals the count of the list that tab shows.
func TestR2ListsTabCountsEqualEachTabsList(t *testing.T) {
	s := newTestStore(t)
	requester, manager := r2ListsSeed(t, s)
	for _, viewer := range []struct {
		name  string
		id    int64
		scope string
	}{{"requester", requester.ID, ScopeOwn}, {"manager", manager.ID, ScopeAll}} {
		for _, query := range []string{"", "acme"} {
			base := RequestListOptions{Scope: viewer.scope, ViewerID: viewer.id, Query: query}
			counts, err := s.RequestTabCounts(t.Context(), base)
			if err != nil {
				t.Fatal(err)
			}
			for _, bucket := range []string{"open", "needs-me", "closed", "all"} {
				opts := base
				opts.Bucket = bucket
				want, err := s.CountRequests(t.Context(), opts)
				if err != nil {
					t.Fatal(err)
				}
				if counts[bucket] != want {
					t.Errorf("%s, search %q: tab %s counts %d, its list has %d", viewer.name, query, bucket, counts[bucket], want)
				}
			}
		}
	}
	// The counts are the right numbers, not only equal to each other: every
	// status the tabs split on matches the search, so a status dropped from a
	// bucket shows here. Open: pending, returned, approved, partial_review,
	// cancellation_requested. Closed: completed, rejected, withdrawn ("Hotel"
	// is the one row the search misses). Needs me (the approver): pending,
	// partial_review, cancellation_requested.
	for query, want := range map[string]map[string]int{
		"":     {"all": 8, "open": 5, "closed": 3, "needs-me": 3},
		"acme": {"all": 7, "open": 5, "closed": 2, "needs-me": 3},
	} {
		counts, err := s.RequestTabCounts(t.Context(), RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: query})
		if err != nil {
			t.Fatal(err)
		}
		for tab, n := range want {
			if counts[tab] != n {
				t.Errorf("search %q: manager's %s tab counts %d, want %d", query, tab, counts[tab], n)
			}
		}
	}
	// The requester's Needs me tab is their returned request.
	counts, err := s.RequestTabCounts(t.Context(), RequestListOptions{Scope: ScopeOwn, ViewerID: requester.ID, Query: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	if counts["needs-me"] != 1 {
		t.Errorf("requester's needs-me tab counts %d, want 1 (the returned request)", counts["needs-me"])
	}
}

// The /requests page reads its tab counts and its page total in one pass: the
// page's Total is the count of its own tab.
func TestR2ListsPageWithTabsTotalIsItsTabsCount(t *testing.T) {
	s := newTestStore(t)
	_, manager := r2ListsSeed(t, s)
	for _, bucket := range []string{"open", "needs-me", "closed", "all"} {
		page, counts, err := s.ListRequestsWithTabCounts(t.Context(), RequestPageOptions{RequestListOptions: RequestListOptions{
			Scope: ScopeAll, ViewerID: manager.ID, Bucket: bucket, Limit: 2}})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != counts[bucket] {
			t.Errorf("tab %s: page total %d, tab count %d", bucket, page.Total, counts[bucket])
		}
		if page.Truncated != (page.Total > 2) {
			t.Errorf("tab %s: truncated %v with %d of %d rows", bucket, page.Truncated, len(page.Requests), page.Total)
		}
	}
	// A status filter narrows the page but not the tabs, so its total is
	// counted on its own.
	page, counts, err := s.ListRequestsWithTabCounts(t.Context(), RequestPageOptions{RequestListOptions: RequestListOptions{
		Scope: ScopeAll, ViewerID: manager.ID, Bucket: "open", Statuses: []string{"approved"}}})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Requests) != 1 || counts["open"] != 5 {
		t.Errorf("status filter: total %d, rows %d, open tab %d; want 1, 1, 5", page.Total, len(page.Requests), counts["open"])
	}
}

// R2-26 (PERF-08): EachRequest hands over every matching request in list
// order, with no cap, one at a time.
func TestR2ListsEachRequestStreamsTheWholeFilterInListOrder(t *testing.T) {
	s := newTestStore(t)
	_, manager := r2ListsSeed(t, s)
	opts := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Bucket: "all"}
	want, err := s.ListRequests(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := s.EachRequest(t.Context(), RequestPageOptions{RequestListOptions: opts}, func(r Request) error {
		got = append(got, r.Number)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("streamed %d requests, the list has %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i].Number {
			t.Fatalf("row %d: streamed %s, the list has %s", i, got[i], want[i].Number)
		}
	}
	// An error from the callback stops the stream and is returned.
	stop := fmt.Errorf("stop")
	calls := 0
	if err := s.EachRequest(t.Context(), RequestPageOptions{RequestListOptions: opts}, func(Request) error { calls++; return stop }); err != stop || calls != 1 {
		t.Errorf("callback error: got %v after %d calls, want stop after 1", err, calls)
	}
}

// QUA-11 (INP-09): avatar initials are whole characters, never a byte cut
// from the middle of one.
func TestR2ListsInitialsAreWholeCharacters(t *testing.T) {
	for name, want := range map[string]string{
		"अर्जुन मेहता":     "अम",
		"ółga":             "Ó",
		"Arun Kumar Mehta": "AM", // positive control: first and last word
		"":                 "?",
	} {
		if got := initials(name); got != want {
			t.Errorf("initials(%q) = %q, want %q", name, got, want)
		}
	}
}

// R2-25 (PERF-02, recoverable part): the register's search and counterparty
// filter call no string function on every row, and still ignore case.
func TestR2ListsRecoverableSearchCallsNoPerRowStringFunction(t *testing.T) {
	src, err := os.ReadFile("recoverables.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(src), "\n") {
		if (strings.Contains(line, "LIKE ?") || strings.Contains(line, "recoverableCounterparty + `)")) && strings.Contains(line, "lower(") {
			t.Errorf("the register still lowers every row: %s", strings.TrimSpace(line))
		}
	}

	// Positive control: search and counterparty filter ignore ASCII case.
	s := newTestStore(t)
	actor := seedUser(t, s, "rec@example.com", "Rhea Requester", "admin")
	headID := seedHead(t, s, "Operations", "Deposits")
	seedRecoverableRequestOnly(t, s, actor, headID, 0, "PR-2026-000501", "approved", "security_deposit", "Harith Infra", "2027-01-31", 5000, false)
	for _, opts := range []RecoverableReportOptions{{Query: "HARITH"}, {Query: "pr-2026-000501"}, {Counterparty: "harith infra"}} {
		opts.Viewer = RecoverableViewerAll()
		rows, err := s.RecoverableReport(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Errorf("%+v found %d rows, want 1", opts, len(rows))
		}
	}
}

// The recoverables list reads each page's rows and the whole filter's count
// and outstanding total in one query (window totals), so the payments are
// summed once a page, not twice. The separate count runs only for a page past
// the end, which has no row to carry the totals.
func TestR2ListsRecoverablePageSumsPaymentsOnce(t *testing.T) {
	src, err := os.ReadFile("recoverables.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	start := strings.Index(body, "func (s *Store) RecoverableReportPage(")
	if start < 0 {
		t.Fatal("RecoverableReportPage not found")
	}
	body = body[start:]
	body = body[:strings.Index(body[1:], "\nfunc ")+1]
	guard := strings.Index(body, "len(page.Rows) == 0")
	if count := strings.Index(body, "SELECT COUNT(*)"); count >= 0 && (guard < 0 || count < guard) {
		t.Error("RecoverableReportPage runs a separate count query on every page")
	}

	// The totals still cover the whole filter on every page, past the end too.
	s := newTestStore(t)
	actor := seedUser(t, s, "rec@example.com", "Rhea Requester", "admin")
	headID := seedHead(t, s, "Operations", "Deposits")
	var want int64
	for i := 1; i <= 5; i++ {
		amount := int64(i) * 10000
		id := seedRecoverableRequestOnly(t, s, actor, headID, 0, fmt.Sprintf("PR-2026-%06d", 800+i), "completed", "emd", "Ridge Metro", "2027-01-15", amount, false)
		payRecoverable(t, s, actor, headID, id, "2026-07-05", amount)
		want += amount
		if i == 1 { // a recovery lowers the outstanding total
			if _, err := s.DB().Exec(`INSERT INTO recovery_events(request_id,kind,amount,occurred_on,reference,note,actor_id,actor_name,token) VALUES(?,?,?,?,?,?,?,?,?)`,
				id, "return", 5000, "2026-07-20", "UTR1", "", actor.ID, actor.Name, "r2lists-1"); err != nil {
				t.Fatal(err)
			}
			want -= 5000
		}
	}
	for _, offset := range []int{0, 2, 4, 10} {
		page, err := s.RecoverableReportPage(t.Context(), RecoverableReportOptions{Viewer: RecoverableViewerAll(), Order: "number", Limit: 2, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != 5 || page.Outstanding != want {
			t.Errorf("offset %d: total %d, outstanding %d; want 5 and %d (the whole filter)", offset, page.Total, page.Outstanding, want)
		}
		// An offset past the end shows the last page (ruling R5-7).
		at := min(offset, 4)
		if wantRows := min(5-at, 2); len(page.Rows) != wantRows || page.Truncated != (at+wantRows < 5) || page.Offset != at {
			t.Errorf("offset %d: %d rows, truncated %v", offset, len(page.Rows), page.Truncated)
		}
	}
	// A filter narrows the totals with the rows.
	page, err := s.RecoverableReportPage(t.Context(), RecoverableReportOptions{Viewer: RecoverableViewerAll(), Query: "PR-2026-000805", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Outstanding != 50000 || len(page.Rows) != 1 {
		t.Errorf("filtered page: total %d, outstanding %d, rows %d; want 1, 50000, 1", page.Total, page.Outstanding, len(page.Rows))
	}
}
