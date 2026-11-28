package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// plantQueueRow writes one request in the given queue state for the R1 queue
// tests. approvedAt orders the Paid tab; seq keeps the number unique.
func plantQueueRow(t *testing.T, s *Store, seq int, status string, requester, manager, headID int64, extra requestRow) int64 {
	t.Helper()
	row := requestRow{
		"number": fmt.Sprintf("PR-2026-%06d", seq), "status": status, "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": 1000, "purpose": "Rent",
		"vendor_payee": "Landlord", "requester_id": requester, "manager_id": manager,
		"approved_amount": 1000, "approved_by": manager, "approved_at": sqlNow, "submitted_at": sqlNow,
	}
	for k, v := range extra {
		row[k] = v
	}
	return insertRequestRow(t, s, row)
}

// PERF-02 / R1-5: the Paid tab lists the newest 200 per page, says how many
// match, and the next page carries on where the first stopped.
func TestR1QueuePaidTabPagesNewestFirst(t *testing.T) {
	s := newTestStore(t)
	acc, req, mgrID, headID := seedRequestParty(t, s)
	const paid = 205
	for i := 1; i <= paid; i++ {
		// One minute apart, so "newest" is the highest seq.
		plantQueueRow(t, s, i, "completed", req.ID, mgrID, headID, requestRow{
			"approved_at": fmt.Sprintf("2026-01-01 %02d:%02d:00", i/60, i%60)})
	}
	plantQueueRow(t, s, 900, "approved", req.ID, mgrID, headID, nil) // not paid

	first, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Status: "paid", Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(first.Unavailable) + len(first.Available); got != 200 {
		t.Fatalf("first page has %d rows, want 200", got)
	}
	if first.Total != paid || !first.Truncated || first.Offset != 0 || first.Limit != 200 {
		t.Fatalf("first page total=%d truncated=%v offset=%d limit=%d, want %d true 0 200", first.Total, first.Truncated, first.Offset, first.Limit, paid)
	}
	if top := first.Unavailable[0].Number; top != "PR-2026-000205" {
		t.Fatalf("first row %s, want the newest PR-2026-000205", top)
	}

	second, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Status: "paid", Limit: 200, Offset: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Unavailable) != 5 || second.Truncated || second.Total != paid {
		t.Fatalf("second page rows=%d truncated=%v total=%d, want 5 false %d", len(second.Unavailable), second.Truncated, second.Total, paid)
	}
	if second.Unavailable[4].Number != "PR-2026-000001" {
		t.Fatalf("last row %s, want the oldest PR-2026-000001", second.Unavailable[4].Number)
	}
	// The tab count is still the whole scope's.
	if first.Counts.Paid != paid {
		t.Fatalf("Paid count %d, want %d", first.Counts.Paid, paid)
	}
}

// The total follows the search too, so "Showing 1–2 of 2" is honest.
func TestR1QueueTotalFollowsTheSearch(t *testing.T) {
	s := newTestStore(t)
	acc, req, mgrID, headID := seedRequestParty(t, s)
	plantQueueRow(t, s, 1, "approved", req.ID, mgrID, headID, requestRow{"vendor_payee": "Zebra Supplies"})
	plantQueueRow(t, s, 2, "approved", req.ID, mgrID, headID, requestRow{"vendor_payee": "Zebra Supplies"})
	plantQueueRow(t, s, 3, "approved", req.ID, mgrID, headID, nil)
	set, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Status: "approved", Query: "zebra", Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Available) != 2 || set.Total != 2 || set.Truncated || set.Counts.Approved != 3 {
		t.Fatalf("rows=%d total=%d truncated=%v count=%d, want 2 2 false 3", len(set.Available), set.Total, set.Truncated, set.Counts.Approved)
	}
}

// PERF-04 / USR-02: the Accounts queue badge is exactly the work the queue
// offers this person: the Approved tab (approved, unclaimed, not on hold) plus
// the Assigned-to-me tab, within their request scope.
func TestR1QueueAccountsQueueBadgeEqualsTheQueue(t *testing.T) {
	s := newTestStore(t)
	viewer := seedUser(t, s, "acc@example.test", "Accountant", "data_entry")
	other := seedUser(t, s, "other@example.test", "Other", "admin")
	headID := seedHead(t, s, "Operations", "Rent")
	seq := 0
	plant := func(status string, requester, manager int64, extra requestRow) {
		seq++
		plantQueueRow(t, s, seq, status, requester, manager, headID, extra)
	}
	plant("approved", other.ID, other.ID, nil)                                           // takeable
	plant("approved", viewer.ID, other.ID, nil)                                          // takeable, the viewer's own
	plant("approved", other.ID, viewer.ID, requestRow{"on_hold": 1, "hold_reason": "x"}) // on hold
	plant("processing", other.ID, other.ID, requestRow{"processing_by": viewer.ID})      // assigned to the viewer
	plant("processing", viewer.ID, other.ID, requestRow{"processing_by": viewer.ID})     // assigned to the viewer
	plant("processing", other.ID, other.ID, requestRow{"processing_by": other.ID})       // someone else's
	plant("completed", other.ID, other.ID, requestRow{"processing_by": viewer.ID})       // paid: done
	plant("pending", other.ID, other.ID, nil)                                            // not approved yet

	for _, c := range []struct {
		scope string
		want  int
	}{
		{ScopeAll, 4}, // positive control: the whole queue counts
		{ScopeAssigned, 2},
		{ScopeOwn, 2},
		{"", 0},
	} {
		t.Run("scope "+c.scope, func(t *testing.T) {
			queued := 0
			for _, tab := range []string{"approved", "mine"} {
				set, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: c.scope, ViewerID: viewer.ID, Status: tab, Limit: 200})
				if err != nil {
					t.Fatal(err)
				}
				queued += len(set.Available) + len(set.Unavailable)
			}
			badge, err := s.AccountsQueueBadge(t.Context(), viewer.ID, c.scope)
			if err != nil {
				t.Fatal(err)
			}
			if badge != queued || queued != c.want {
				t.Fatalf("badge %d, queue %d, want both %d", badge, queued, c.want)
			}
		})
	}
}

// PERF-03: a write clears only the writer's memo. Another user's memo is kept
// for the cache window, so one person's POST does not cost everybody a
// re-count.
func TestR1QueueBadgeInvalidationIsPerUser(t *testing.T) {
	s, ctx, actor, headID := newBadgeStore(t)
	otherID, err := s.CreateUser(ctx, "other@example.test", "Other", "hash", "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	perms := NewPermissionSet(AllGrants(), nil)
	before, err := s.BadgeCounts(ctx, actor.ID, perms)
	if err != nil {
		t.Fatal(err)
	}
	otherBefore, err := s.BadgeCounts(ctx, otherID, perms)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-04-10", Amount: 101, VendorPayee: "Per user", PaymentMode: "cash"}); err != nil {
		t.Fatal(err)
	}
	s.InvalidateBadgeCountsFor(actor.ID)

	mine, err := s.BadgeCounts(ctx, actor.ID, perms)
	if err != nil {
		t.Fatal(err)
	}
	if mine["my_payments"] != before["my_payments"]+1 || mine["receipts_missing"] != before["receipts_missing"]+1 {
		t.Fatalf("the writer's own badges are stale: before=%v after=%v", before, mine)
	}
	theirs, err := s.BadgeCounts(ctx, otherID, perms)
	if err != nil {
		t.Fatal(err)
	}
	if theirs["receipts_missing"] != otherBefore["receipts_missing"] {
		t.Fatalf("another user's memo was dropped: receipts_missing %d, want the memoised %d", theirs["receipts_missing"], otherBefore["receipts_missing"])
	}
}

// PERF-03: my_payments and the Accounts queue badge are answered from an
// index, not by reading every payment or request row.
func TestR1QueueBadgeQueriesUseIndexes(t *testing.T) {
	s := newTestStore(t)
	for _, c := range []struct {
		name, query, want string
	}{
		{"my_payments", `SELECT COUNT(*) FROM payments WHERE voided_at IS NULL AND entered_by = 1`, "USING COVERING INDEX idx_payments_entered_by"},
		{"receipts_missing", badgeExpr(t, "receipts_missing"), "USING COVERING INDEX"},
	} {
		plan := queueQueryPlan(t, s, c.query)
		if !strings.Contains(plan, c.want) || strings.Contains(plan, "SCAN payments") || strings.Contains(plan, "SCAN p ") {
			t.Fatalf("%s plan does not use %q:\n%s", c.name, c.want, plan)
		}
	}
	for _, spec := range badgeSpecs {
		if spec.Key == "my_payments" && !strings.Contains(spec.Expr, "entered_by") {
			t.Fatalf("my_payments no longer filters on entered_by: %s", spec.Expr)
		}
	}
}

func badgeExpr(t *testing.T, key string) string {
	t.Helper()
	for _, spec := range badgeSpecs {
		if spec.Key == key {
			return spec.Expr
		}
	}
	t.Fatalf("no badge %q", key)
	return ""
}

func queueQueryPlan(t *testing.T, s *Store, query string) string {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatal(err)
		}
		b.WriteString(detail + "\n")
	}
	return b.String()
}

// QUA-05: every payment mode in the vocabulary except "other" needs a
// reference, whichever spelling the form used.
func TestR1QueueReferenceRuleUsesTheCanonicalModes(t *testing.T) {
	for i, mode := range []string{"Bank transfer", "Demand draft", "NEFT", "dd"} {
		t.Run(mode, func(t *testing.T) {
			s := newTestStore(t)
			acc, req, mgrID, headID := seedRequestParty(t, s)
			reqID := seedApprovedRequest(t, s, i+1, req.ID, mgrID, headID, 5000, 5000)
			if err := s.ReserveRequest(t.Context(), acc, reqID); err != nil {
				t.Fatal(err)
			}
			in := PaymentInput{HeadID: headID, PaidOn: "2026-06-15", Amount: 5000, VendorPayee: "Acme Landlord", PaymentMode: mode}
			if _, err := historicalSettlement(t.Context(), s, acc, reqID, in, "settled", "", nil); !errors.Is(err, ErrValidation) {
				t.Fatalf("%s without a reference = %v, want ErrValidation", mode, err)
			}
			// Positive control: the same payment with a reference is recorded.
			in.ReferenceNo = "UTR-1"
			if _, err := historicalSettlement(t.Context(), s, acc, reqID, in, "settled", "", nil); err != nil {
				t.Fatalf("%s with a reference = %v, want it recorded", mode, err)
			}
		})
	}
}

// "other" stays the one mode that may go without a reference.
func TestR1QueueOtherModeNeedsNoReference(t *testing.T) {
	s := newTestStore(t)
	acc, req, mgrID, headID := seedRequestParty(t, s)
	reqID := seedApprovedRequest(t, s, 1, req.ID, mgrID, headID, 5000, 5000)
	if err := s.ReserveRequest(t.Context(), acc, reqID); err != nil {
		t.Fatal(err)
	}
	in := PaymentInput{HeadID: headID, PaidOn: "2026-06-15", Amount: 5000, VendorPayee: "Acme Landlord", PaymentMode: "other"}
	if _, err := historicalSettlement(t.Context(), s, acc, reqID, in, "settled", "", nil); err != nil {
		t.Fatalf("other without a reference = %v, want it recorded", err)
	}
}
