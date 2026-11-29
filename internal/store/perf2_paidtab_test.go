package store

import (
	"fmt"
	"strings"
	"testing"
)

// PERF-08: the whole-company Paid tab reads its page from
// idx_requests_paid_order (v39). The index's WHERE must match the tab's
// status filter for SQLite to use it, so the page working at all proves the
// two agree; dropping the index then breaks the page, which proves the page
// reads it. A searched page and a narrower scope still work.
func TestPerf2PaidTabReadsThePaidOrderIndex(t *testing.T) {
	s := newTestStore(t)
	acc, req, mgrID, headID := seedRequestParty(t, s)
	for i := 1; i <= 5; i++ {
		plantQueueRow(t, s, i, "completed", req.ID, mgrID, headID, requestRow{"approved_at": fmt.Sprintf("2026-01-01 00:0%d:00", i)})
	}
	plantQueueRow(t, s, 6, "completed_partial", req.ID, mgrID, headID, requestRow{"approved_at": "2026-01-01 00:09:00"})
	for _, opt := range []LinkableOptions{
		{Scope: ScopeAll, ViewerID: acc.ID, Status: "paid", Limit: 3},
		{Scope: ScopeAll, ViewerID: acc.ID, Status: "paid", Limit: 3, Query: "PR-2026"},
		{Scope: ScopeOwn, ViewerID: req.ID, Status: "paid", Limit: 3},
	} {
		got, err := s.LinkablePaymentRequests(t.Context(), opt)
		if err != nil {
			t.Fatalf("%+v: %v", opt, err)
		}
		if got.Total != 6 || len(got.Unavailable) != 3 || got.Unavailable[0].Number != "PR-2026-000006" || got.Unavailable[1].Number != "PR-2026-000005" {
			t.Fatalf("%+v: total %d, rows %+v; want 6, newest approval first", opt, got.Total, got.Unavailable)
		}
	}
	if _, err := s.DB().Exec(`DROP INDEX idx_requests_paid_order`); err != nil {
		t.Fatal(err)
	}
	_, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Status: "paid", Limit: 3})
	if err == nil || !strings.Contains(err.Error(), "idx_requests_paid_order") {
		t.Fatalf("with the index dropped the page = %v; want it to fail naming idx_requests_paid_order", err)
	}
	// Positive control: other tabs never read it.
	if _, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Status: "processing", Limit: 3}); err != nil {
		t.Fatalf("processing tab: %v", err)
	}
}
