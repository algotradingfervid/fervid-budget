package store

import (
	"slices"
	"strings"
	"testing"
)

// CR-03/05 FX-E: every hard-coded status set that means "still open" or
// "approved, not yet paid" knows accounts_review, a request the manager has
// approved that waits for the Accounts Manager.

// Every status a request can hold is either open or closed on /requests, so a
// new status cannot slip out of both tabs again.
func TestFxeEveryStatusIsOpenOrClosed(t *testing.T) {
	for status := range requestStatuses {
		open := slices.Contains(requestBuckets["open"], status)
		closed := slices.Contains(requestBuckets["closed"], status)
		if open == closed {
			t.Errorf("status %q: open=%v closed=%v, want exactly one", status, open, closed)
		}
	}
}

// The Open tab counts and lists a request waiting in Accounts review, beside
// an approved one (the control). Nothing closed is counted.
func TestFxeOpenBucketIncludesAccountsReview(t *testing.T) {
	f := newReviewFixture(t)
	review := f.inReview(t, nil)
	approved := f.inReview(t, requestRow{"status": "approved"})
	opts := RequestListOptions{Scope: ScopeAll, ViewerID: f.admin.ID, Bucket: "open"}
	n, err := f.s.CountRequests(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("open count = %d, want 2 (approved + accounts_review)", n)
	}
	list, err := f.s.ListRequests(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, r := range list {
		ids = append(ids, r.ID)
	}
	if !slices.Contains(ids, review) || !slices.Contains(ids, approved) {
		t.Fatalf("open list = %v, want both %d (accounts_review) and %d (approved)", ids, review, approved)
	}
	opts.Bucket = "closed"
	if n, err := f.s.CountRequests(t.Context(), opts); err != nil || n != 0 {
		t.Fatalf("closed count = %d (%v), want 0", n, err)
	}
}

// The vendor list's "Open requests" column counts a request in Accounts review.
func TestFxeVendorOpenRequestsCountsAccountsReview(t *testing.T) {
	s := newTestStore(t)
	_, requester, mgrID, headID := seedRequestParty(t, s)
	vendorID := seedVendorNamed(t, s, "Sundaram Electricals Pvt Ltd")
	seedVendorRequest(t, s, 1, "approved", requester.ID, mgrID, headID, vendorID, 50000)
	seedVendorRequest(t, s, 2, "accounts_review", requester.ID, mgrID, headID, vendorID, 50000)
	rows, err := s.ListVendors(t.Context(), VendorListOptions{}, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	if got := vendorByName(t, rows, "Sundaram Electricals Pvt Ltd").OpenRequests; got != 2 {
		t.Fatalf("OpenRequests = %d, want 2 (approved + accounts_review)", got)
	}
}

// Deactivating a head warns about a request in Accounts review: it can still
// end in a payment, which needs an active head.
func TestFxeHeadDeactivationListsAccountsReview(t *testing.T) {
	f := newReviewFixture(t)
	review := f.inReview(t, nil)
	approved := f.inReview(t, requestRow{"status": "approved"})
	f.inReview(t, requestRow{"status": "cancelled"})
	open, err := f.s.OpenRequestsForHead(t.Context(), f.headID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, r := range open.Rows {
		ids = append(ids, r.ID)
	}
	if !slices.Equal(ids, []int64{review, approved}) {
		t.Fatalf("OpenRequestsForHead = %v, want [%d %d] (accounts_review, approved; not cancelled)", ids, review, approved)
	}
}

// Deactivating the approver lists a request in Accounts review, because a
// send-back returns it to them (ruling R3-13), but not an approved one.
func TestFxeApproverDeactivationListsAccountsReview(t *testing.T) {
	f := newReviewFixture(t)
	review := f.inReview(t, nil)
	f.inReview(t, requestRow{"status": "approved"})
	pending := f.inReview(t, requestRow{"status": "pending", "approved_amount": nil, "approved_by": nil, "approved_at": nil})
	got, err := f.s.RequestsAwaitingApprover(t.Context(), f.manager.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 || len(got.Rows) != 2 || got.Rows[0].ID != review || got.Rows[1].ID != pending {
		t.Fatalf("RequestsAwaitingApprover = %+v, want the one in review %d and the pending %d", got, review, pending)
	}
}

// A request read back after a cancellation was asked carries the status the
// cancellation was asked from, so screens can say where a decline returns it.
func TestFxeRequestReadsPreCancelStatus(t *testing.T) {
	f := newReviewFixture(t)
	for _, status := range []string{"accounts_review", "approved"} {
		id := f.inReview(t, requestRow{"status": status})
		if err := f.s.RequestCancellation(t.Context(), f.requester, id, "Order dropped"); err != nil {
			t.Fatal(err)
		}
		req, err := f.s.Request(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if req.Status != "cancellation_requested" || req.PreCancelStatus != status {
			t.Errorf("after asking to cancel from %s: status %q PreCancelStatus %q", status, req.Status, req.PreCancelStatus)
		}
	}
}

// A requester cannot withdraw a request in Accounts review (as with an
// approved one), and the refusal reads as plain words.
func TestFxeWithdrawRefusalNamesAccountsReview(t *testing.T) {
	f := newReviewFixture(t)
	for status, want := range map[string]string{
		"accounts_review": "a request in Accounts review cannot be withdrawn",
		"approved":        "an approved request cannot be withdrawn",
	} {
		id := f.inReview(t, requestRow{"status": status})
		err := f.s.WithdrawRequest(t.Context(), f.requester, id)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: withdraw error = %v, want %q", status, err, want)
		}
	}
}
