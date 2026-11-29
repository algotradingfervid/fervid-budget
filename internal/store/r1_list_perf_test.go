package store

import (
	"context"
	"strings"
	"testing"
)

// queryPlan returns SQLite's EXPLAIN QUERY PLAN for q, one detail per line.
func queryPlan(t *testing.T, s *Store, q string, args []any) string {
	t.Helper()
	rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

// PERF-05: the company-wide lists that hold most of the table (All, Closed, a
// closed status) read their page off idx_requests_list_order instead of
// sorting every matching request. The Open tab, a small bounded set, still
// finds its rows through the status index and sorts only those.
func TestR1ListLargeTabsReadThePageOffTheOrderIndex(t *testing.T) {
	s := newTestStore(t)
	all := RequestListOptions{Scope: ScopeAll, ViewerID: 1}
	ordered := map[string]RequestListOptions{}
	for _, bucket := range []string{"all", "closed"} {
		opts := all
		opts.Bucket = bucket
		ordered["bucket "+bucket] = opts
	}
	completed := all
	completed.Bucket, completed.Statuses = "closed", []string{"completed"}
	ordered["status completed"] = completed
	single := all
	single.Status = "rejected"
	ordered["single status rejected"] = single
	for name, opts := range ordered {
		for _, offset := range []int{0, 200} {
			q, args := requestListQuery(RequestPageOptions{RequestListOptions: opts, Offset: offset})
			plan := queryPlan(t, s, q, args)
			if !strings.Contains(plan, "idx_requests_list_order") || strings.Contains(plan, "TEMP B-TREE FOR ORDER BY") {
				t.Errorf("%s offset %d: the page is sorted, not read off idx_requests_list_order:\n%s", name, offset, plan)
			}
		}
	}
	// Positive control: an open status stays on the selective status index.
	open := all
	open.Bucket = "open"
	q, args := requestListQuery(RequestPageOptions{RequestListOptions: open})
	if plan := queryPlan(t, s, q, args); !strings.Contains(plan, "idx_requests_status") {
		t.Errorf("open tab no longer uses idx_requests_status:\n%s", plan)
	}
}

// PERF-05: a count without a search reads payment_requests alone. R4-8: a
// count with one still joins nothing, and still finds names.
func TestR1ListCountJoinsOnlyForASearch(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	requester := seedUser(t, s, "rq@example.com", "Rhea Requester", "data_entry")
	manager := seedUser(t, s, "mg@example.com", "Manav Manager", "admin")
	headID := seedHead(t, s, "Operations", "Rent")
	for _, payee := range []string{"Acme Landlord", "Zenith Movers"} {
		insertRequestRow(t, s, requestRow{"number": "PR-2026-" + payee[:4], "status": "pending", "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(10000), "purpose": "Rent",
			"vendor_payee": payee, "requester_id": requester.ID, "manager_id": manager.ID})
	}
	all := RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Bucket: "all"}
	for _, bucket := range []string{"all", "open", "closed", "needs-me"} {
		opts := all
		opts.Bucket = bucket
		if q, _ := requestCountQuery(opts); strings.Contains(q, "JOIN") {
			t.Errorf("count of bucket %s with no search joins:\n%s", bucket, q)
		}
		// R4-8: a search matches the names in their own tables rather than
		// joining both to every request it reads.
		opts.Query = "acme"
		if q, _ := requestCountQuery(opts); strings.Contains(q, "JOIN") ||
			!strings.Contains(q, "SELECT id FROM users WHERE name LIKE") || !strings.Contains(q, "SELECT id FROM vendors WHERE name LIKE") {
			t.Errorf("count of bucket %s searching does not read the names from their own tables:\n%s", bucket, q)
		}
	}
	if n, err := s.CountRequests(ctx, all); err != nil || n != 2 {
		t.Fatalf("count with no search = %d, %v; want 2", n, err)
	}
	for _, c := range []struct {
		query string
		want  int
	}{{"acme", 1}, {"rhea", 2}, {"nobody", 0}} {
		opts := all
		opts.Query = c.query
		if n, err := s.CountRequests(ctx, opts); err != nil || n != c.want {
			t.Errorf("count searching %q = %d, %v; want %d", c.query, n, err, c.want)
		}
	}
}
