package store

import (
	"testing"
)

// Review m6: the Accounts review list pages in SQL, narrows by the reader's
// request scope in SQL, and takes its count and totals from SQL over the
// whole filter, not from the page. AccountsReviewBadge equals its total.
func TestR2FlowAccountsReviewListPagesInSQL(t *testing.T) {
	f := newReviewFixture(t)
	ctx := t.Context()
	var ids []int64
	for i := 0; i < 5; i++ {
		ids = append(ids, f.inReview(t, requestRow{"approved_amount": int64(100000 * (i + 1))}))
	}
	// One is part-paid: ₹200 of its ₹1,000 approved.
	if _, err := f.s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,reference_no,entered_by,request_id) VALUES(?,?,?,?,?,?)`,
		f.headID, "2026-11-01", 20000, "UTR-PART", f.admin.ID, ids[0]); err != nil {
		t.Fatal(err)
	}
	// Someone else's request, outside an own scope.
	other := f.inReview(t, requestRow{"requester_id": f.manager.ID, "manager_id": f.admin.ID, "approved_by": f.admin.ID, "approved_amount": int64(700000)})

	page, err := f.s.AccountsReviewList(ctx, AccountsReviewOptions{ViewerID: f.am.ID, Scope: ScopeAll, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	// 1,000+2,000+3,000+4,000+5,000+7,000 approved, less ₹200 paid.
	if len(page.Requests) != 2 || page.Total != 6 || page.Unpaid != 2200000-20000 || !page.PartPaid || !page.Truncated {
		t.Fatalf("first page: %d rows, total %d, unpaid %d, part-paid %v, truncated %v", len(page.Requests), page.Total, page.Unpaid, page.PartPaid, page.Truncated)
	}
	if page.OldestNumber == "" {
		t.Fatal("the oldest wait is not named")
	}
	last, err := f.s.AccountsReviewList(ctx, AccountsReviewOptions{ViewerID: f.am.ID, Scope: ScopeAll, Limit: 2, Offset: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Requests) != 2 || last.Truncated || last.Total != 6 {
		t.Fatalf("last page: %d rows, truncated %v, total %d", len(last.Requests), last.Truncated, last.Total)
	}
	badge, err := f.s.AccountsReviewBadge(ctx, f.am.ID, ScopeAll)
	if err != nil || badge != page.Total {
		t.Fatalf("badge %d, %v; want the list total %d", badge, err, page.Total)
	}

	// An own scope: only the requests the viewer raised, counted in SQL.
	own, err := f.s.AccountsReviewList(ctx, AccountsReviewOptions{ViewerID: f.manager.ID, Scope: ScopeOwn, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if own.Total != 1 || len(own.Requests) != 1 || own.Requests[0].ID != other || own.Unpaid != 700000 || own.PartPaid {
		t.Fatalf("own scope: total %d, rows %d, unpaid %d", own.Total, len(own.Requests), own.Unpaid)
	}
	if badge, _ := f.s.AccountsReviewBadge(ctx, f.manager.ID, ScopeOwn); badge != own.Total {
		t.Fatalf("own badge %d, want the list total %d", badge, own.Total)
	}
}
