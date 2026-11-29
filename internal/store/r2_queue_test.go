package store

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// DAT-06, ruling R2-21: an installment that pays the whole balance is not an
// installment. It is refused with a sentence that says what to do instead, and
// nothing is recorded.
func TestR2QueueInstallmentEqualToTheBalanceIsRefused(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	acc, requester, mgr, head := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, mgr, head, 500000, 500000)
	if err := s.ReserveRequest(ctx, acc, id); err != nil {
		t.Fatal(err)
	}
	// Positive control: an installment below the balance is still accepted.
	if _, err := historicalSettlement(ctx, s, acc, id, PaymentInput{PaidOn: "2026-06-15", Amount: 200000, PaymentMode: "neft", ReferenceNo: "UTR-R2Q-1"}, "installment", "", nil); err != nil {
		t.Fatalf("an installment below the balance was refused: %v", err)
	}
	if err := s.ReserveRequest(ctx, acc, id); err != nil {
		t.Fatal(err)
	}
	_, err := historicalSettlement(ctx, s, acc, id, PaymentInput{PaidOn: "2026-06-16", Amount: 300000, PaymentMode: "neft", ReferenceNo: "UTR-R2Q-2"}, "installment", "", nil)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "Pay the balance as a full settlement.") {
		t.Fatalf("an installment equal to the balance: err = %v, want the full-settlement refusal", err)
	}
	r, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "processing" || r.PaidAmount != 200000 {
		t.Fatalf("the refused installment changed the request: status %s, paid %d", r.Status, r.PaidAmount)
	}
	// Positive control: the same amount as a full settlement completes it.
	if _, err := historicalSettlement(ctx, s, acc, id, PaymentInput{PaidOn: "2026-06-16", Amount: 300000, PaymentMode: "neft", ReferenceNo: "UTR-R2Q-2"}, "settled", "", nil); err != nil {
		t.Fatalf("the balance as a full settlement was refused: %v", err)
	}
	if got := requestStatus(t, s, id); got != "completed" {
		t.Fatalf("status after the full settlement = %s, want completed", got)
	}
}

// PERF-06: the queue's tab counts are read through the status index, never by
// scanning every request, and still count each tab correctly.
func TestR2QueueCountsUseTheStatusIndex(t *testing.T) {
	s := newTestStore(t)
	acc, requester, mgr, head := seedRequestParty(t, s)
	seq := 0
	plant := func(status string, extra requestRow) {
		t.Helper()
		seq++
		row := requestRow{
			"number": fmt.Sprintf("PR-2026-%06d", 900+seq), "status": status, "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOfHead(t, s, head), "head_id": head, "amount": 1000, "purpose": "Rent",
			"vendor_payee": "Landlord", "requester_id": requester.ID, "manager_id": mgr,
			"approved_amount": 1000, "approved_by": mgr, "approved_at": sqlNow, "submitted_at": sqlNow,
		}
		for k, v := range extra {
			row[k] = v
		}
		insertRequestRow(t, s, row)
	}
	plant("approved", nil)
	plant("approved", requestRow{"on_hold": 1})
	plant("processing", requestRow{"processing_by": acc.ID, "processing_at": sqlNow})
	plant("partial_review", nil)
	plant("completed", nil)
	plant("completed_partial", nil)
	plant("pending", requestRow{"urgent": 1})
	plant("rejected", nil)

	set, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Status: "approved"})
	if err != nil {
		t.Fatal(err)
	}
	want := LinkableCounts{Approved: 1, ApprovedAmount: 1000, Processing: 1, Hold: 1, PartialReview: 1, Paid: 2, ReservedByMe: 1, Verbal: 1}
	if set.Counts != want {
		t.Fatalf("counts = %+v, want %+v", set.Counts, want)
	}

	for _, scope := range []string{ScopeAll, ScopeAssigned, ScopeOwn} {
		q, args := accountsQueueCountsSQL(scope, acc.ID, "2026-01-01 00:00:00")
		plan := queryPlan(t, s, q, args)
		if strings.Contains(plan, "SCAN r") {
			t.Fatalf("scope %s: the counts scan every request:\n%s", scope, plan)
		}
	}
}

// R2-25 (queue part of PERF-02): the queue search calls no per-row string
// function. lower() and substr() allocate for every row and serialise the
// whole process on the SQLite allocator's lock.
func TestR2QueueSearchCallsNoPerRowStringFunction(t *testing.T) {
	src, err := os.ReadFile("accounts_queue.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	start := strings.Index(body, "func (s *Store) LinkablePaymentRequests(")
	if start < 0 {
		t.Fatal("LinkablePaymentRequests not found")
	}
	body = body[start:]
	if end := strings.Index(body[1:], "\nfunc "); end >= 0 {
		body = body[:end+1]
	}
	for _, fn := range []string{"lower(", "substr("} {
		if strings.Contains(body, fn) {
			t.Fatalf("LinkablePaymentRequests still calls %s on every row", fn)
		}
	}

	// Positive control: the search is still case-insensitive.
	s := newTestStore(t)
	acc, requester, mgr, head := seedRequestParty(t, s)
	seedApprovedRequest(t, s, 1, requester.ID, mgr, head, 1000, 1000)
	for _, q := range []string{"acme landlord", "ACME", "pr-2026-000001"} {
		set, err := s.LinkablePaymentRequests(t.Context(), LinkableOptions{Scope: ScopeAll, ViewerID: acc.ID, Status: "approved", Query: q})
		if err != nil {
			t.Fatal(err)
		}
		if set.Total != 1 {
			t.Fatalf("search %q found %d rows, want 1", q, set.Total)
		}
	}
}

// USR-11: the Accounts review badge is counted fresh, so a request that has
// just reached review shows on the very next page, and it uses an index.
func TestR2QueueAccountsReviewBadgeIsFresh(t *testing.T) {
	s := newTestStore(t)
	viewer := seedUser(t, s, "am-r2q@example.test", "Accounts Manager", "admin")
	head := seedHead(t, s, "Operations", "Rent")
	count := func() int {
		t.Helper()
		n, err := s.AccountsReviewBadge(t.Context(), viewer.ID, ScopeAll)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000801", "status": "accounts_review", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, head), "head_id": head, "amount": 1000, "purpose": "Rent",
		"vendor_payee": "Landlord", "requester_id": viewer.ID, "manager_id": viewer.ID,
		"approved_amount": 1000, "approved_by": viewer.ID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	if got := count(); got != before+1 {
		t.Fatalf("badge after a request reached review = %d, want %d", got, before+1)
	}
	plan := queryPlan(t, s, `SELECT COUNT(*) FROM payment_requests r WHERE `+accountsReviewWaitingSQL+` AND 1`, nil)
	if strings.Contains(plan, "SCAN r") {
		t.Fatalf("the review badge scans every request:\n%s", plan)
	}
}
