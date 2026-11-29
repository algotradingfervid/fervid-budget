package store

import (
	"errors"
	"testing"
)

// Round 3, task ACCOUNTS, review follow-ups.

// DAT-01: closing a balance also drops the deduction lines set for the next
// payment, the hold and the Accounts Manager's assignment note.
func TestAccountsR3CloseBalanceClearsDeductionsHoldAndAssignment(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := accountsR3PartlyPaid(t, f, "accounts_review")
	if _, err := f.s.DB().Exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Which account?', assigned_by=?, assign_note='Pay Friday' WHERE id=?`, f.am.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB().Exec(`INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order) VALUES(?,'tds','194C','2',120000,'',0)`, id); err != nil {
		t.Fatal(err)
	}
	if err := f.s.CloseBalance(t.Context(), f.am, id, "Order closed short by the vendor"); err != nil {
		t.Fatal(err)
	}
	r, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if r.OnHold || r.HoldReason != "" || r.AssignedBy != nil || r.AssignNote != "" {
		t.Fatalf("closed request keeps hold %v %q or assignment %v %q", r.OnHold, r.HoldReason, r.AssignedBy, r.AssignNote)
	}
	var lines int
	if err := f.s.DB().QueryRow(`SELECT COUNT(*) FROM request_deductions WHERE request_id=?`, id).Scan(&lines); err != nil {
		t.Fatal(err)
	}
	if lines != 0 {
		t.Fatalf("closed request keeps %d deduction lines for a payment that will never be made", lines)
	}
}

// USR-01: a verbal reservation released back to awaiting approval loses its
// hold, since a pending request cannot be on hold.
func TestAccountsR3VerbalReleaseToPendingClearsTheHold(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow, "assigned_by": f.am.ID,
		"urgent": 1, "urgency_reason": "Generator down", "paid_on_verbal": 1, "verbal_checked_by": f.am.ID,
		"verbal_how": "phone", "verbal_on": localDay(0), "verbal_recorded_by": f.requester.ID,
		"on_hold": 1, "hold_reason": "Need the GST invoice"})
	back, err := f.s.ReleaseRequest(t.Context(), f.acc1, id, "Approver not reachable yet", true, false)
	if err != nil || !back {
		t.Fatalf("release = %v (back to pending %v), want back to pending", err, back)
	}
	r, err := f.s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "pending" || r.OnHold || r.HoldReason != "" {
		t.Fatalf("after the release: %s on_hold=%v %q, want pending and not held", r.Status, r.OnHold, r.HoldReason)
	}
}

// USR-01: lifting a hold follows the same rule as placing one. With review
// on, another accountant cannot lift the Accounts Manager's hold on a request
// in review, nor the assignee's hold on a processing one; those two can.
func TestAccountsR3UnholdFollowsTheHoldRule(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	inReview := f.inReview(t, nil)
	assigned := f.inReview(t, requestRow{"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow, "assigned_by": f.am.ID})
	if err := f.s.HoldRequest(t.Context(), f.am, inReview, "Which bank account?"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.HoldRequest(t.Context(), f.acc1, assigned, "Need the GST invoice"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{inReview, assigned} {
		if err := f.s.UnholdRequest(t.Context(), f.acc2, id); !errors.Is(err, ErrForbidden) {
			t.Fatalf("another accountant lifts the hold on %d: %v, want ErrForbidden", id, err)
		}
		if r, _ := f.s.Request(t.Context(), id); !r.OnHold {
			t.Fatalf("a refused unhold lifted the hold on %d", id)
		}
	}
	if err := f.s.UnholdRequest(t.Context(), f.am, inReview); err != nil {
		t.Fatalf("the Accounts Manager lifts their hold: %v", err)
	}
	if err := f.s.UnholdRequest(t.Context(), f.acc1, assigned); err != nil {
		t.Fatalf("the assignee lifts their hold: %v", err)
	}
}
