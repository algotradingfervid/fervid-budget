package store

import (
	"errors"
	"testing"
)

// lfformsRequest loads request id or fails the test.
func lfformsRequest(t *testing.T, s *Store, id int64) Request {
	t.Helper()
	req, err := s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// d-L01: an edit that keeps an approver who lost the grant is refused naming
// them, and nothing moves; choosing someone who can approve saves.
func TestLfformsEditKeepingAnApproverWhoLostTheRoleIsRefusedByName(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	id := w.create(t, w.reimbursement(w.def.ID))
	execSQL(t, w.s, `DELETE FROM user_roles WHERE user_id=?`, w.def.ID)

	in := w.reimbursement(w.def.ID)
	in.Amount = 130000
	err := w.s.EditRequest(ctx, w.requester, id, RequestEdit{Input: in})
	var gone ApproverGoneError
	if !errors.As(err, &gone) || !errors.Is(err, ErrValidation) || gone.Name != w.def.Name {
		t.Fatalf("edit keeping the approver = %v, want ApproverGoneError naming %q", err, w.def.Name)
	}
	if want := "validation failed: " + w.def.Name + " can no longer approve. Choose another approver."; err.Error() != want {
		t.Fatalf("refusal = %q, want %q", err, want)
	}
	if got := lfformsRequest(t, w.s, id); got.ManagerID != w.def.ID || got.Amount != 120000 {
		t.Fatalf("refused edit changed the request: approver %d amount %d", got.ManagerID, got.Amount)
	}
	in.ManagerID = w.other.ID
	if err := w.s.EditRequest(ctx, w.requester, id, RequestEdit{Input: in}); err != nil {
		t.Fatalf("edit choosing another approver: %v", err)
	}
	if got := lfformsRequest(t, w.s, id); got.ManagerID != w.other.ID || got.Amount != 130000 {
		t.Fatalf("after choosing: approver %d amount %d", got.ManagerID, got.Amount)
	}
}

// d-L02: a retired recoverable category is refused by name, on an edit and on
// a new request alike; reactivated, it saves again.
func TestLfformsRetiredCategoryIsRefusedByName(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	deposit := RequestInput{Treatment: "recoverable", Type: "recoverable", RecoverableCategory: "emd",
		ShortTitle: "Tender EMD", ProjectID: w.projectID, Amount: 50000, Purpose: "tender deposit",
		ExpectedReturnDate: r4TextReturnDate, RepaymentNotes: "refund after award",
		VendorPayee: "Tender Authority", ManagerID: w.def.ID}
	id := w.create(t, deposit)
	execSQL(t, w.s, `UPDATE recoverable_categories SET active=0 WHERE code='emd'`)

	const want = "validation failed: EMD has been retired. Choose another category."
	err := w.s.EditRequest(ctx, w.requester, id, RequestEdit{Input: deposit})
	var retired RetiredCategoryError
	if !errors.As(err, &retired) || err.Error() != want {
		t.Fatalf("edit = %v, want %q", err, want)
	}
	if _, err := w.s.CreateRequest(ctx, w.requester, deposit); err == nil || err.Error() != want {
		t.Fatalf("new request = %v, want %q", err, want)
	}
	if why, err := w.s.ReraiseBlocker(ctx, lfformsRequest(t, w.s, id)); err != nil || why != "Its category EMD has been retired. Raise a new request in another category." {
		t.Fatalf("ReraiseBlocker = %q (%v)", why, err)
	}
	execSQL(t, w.s, `UPDATE recoverable_categories SET active=1 WHERE code='emd'`)
	if err := w.s.EditRequest(ctx, w.requester, id, RequestEdit{Input: deposit}); err != nil {
		t.Fatalf("edit after reactivating: %v", err)
	}
}
