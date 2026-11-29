package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Ruling R2-17: a comment, a reminder or a reply that closes a concern does
// not change a request's revision, so an open form is not refused because
// somebody talked about the request.
func TestR2FlowCommentsAndRemindersLeaveTheRevision(t *testing.T) {
	ctx := t.Context()
	s, requester, manager, _, id := staleVerbalFixture(t)
	before := r2VerbalRevision(t, s, id)
	if _, err := s.AddRequestComment(ctx, requester, id, "Signed copy follows tomorrow."); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRequestComment(ctx, manager, id, "Also add the lease number."); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkReminderSent(ctx, id, time.Now(), ReminderAudit{Label: "Pending-approval reminder", Recipients: []string{manager.Name}}); err != nil {
		t.Fatal(err)
	}
	if got := r2VerbalRevision(t, s, id); got != before {
		t.Fatalf("talk about the request moved the revision: %q -> %q", before, got)
	}
	// Positive control: a decision field still moves it.
	if _, err := s.DB().Exec(`UPDATE payment_requests SET purpose='other purpose' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if r2VerbalRevision(t, s, id) == before {
		t.Fatal("a changed purpose left the revision as it was")
	}
}

// A concern is closed by the accountant's reply, which is a comment, so it
// must not move the revision either.
func TestR2FlowConcernReplyLeavesTheRevision(t *testing.T) {
	ctx := t.Context()
	s, _, _, _, id := staleVerbalFixture(t)
	acc := seedUser(t, s, "acc-flow@example.com", "Flow Accountant", "admin")
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='partial_review', processing_by=?, concern_open=1 WHERE id=?`, acc.ID, id); err != nil {
		t.Fatal(err)
	}
	before := r2VerbalRevision(t, s, id)
	if _, err := s.AddRequestComment(ctx, acc, id, "The vendor short-shipped; balance next week."); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Request(ctx, id); r.ConcernOpen {
		t.Fatal("fixture: the reply did not close the concern")
	}
	if got := r2VerbalRevision(t, s, id); got != before {
		t.Fatal("the reply that closed a concern moved the revision")
	}
}

// A stale refusal is a StaleRevisionError (still an ErrValidation), and
// RequestChangesSince lists what changed after the posted revision, leaving
// out comments.
func TestR2FlowStaleRefusalNamesWhatChanged(t *testing.T) {
	ctx := t.Context()
	s, requester, manager, _, id := staleVerbalFixture(t)
	seen := r2VerbalRevision(t, s, id)
	req, err := s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	in := RequestInput{Treatment: req.Treatment, Type: req.Type, ShortTitle: req.ShortTitle, ProjectID: r2FlowDeref(req.ProjectID),
		HeadID: r2FlowDeref(req.HeadID), VendorPayee: req.VendorPayee, Amount: req.Amount + 500, Purpose: "Edited purpose",
		NeededBy: req.NeededBy, ExpenseDate: req.ExpenseDate, InvoiceNo: req.InvoiceNo, InvoiceDate: req.InvoiceDate,
		Urgent: req.Urgent, UrgencyReason: req.UrgencyReason, ManagerID: req.ManagerID}
	if err := s.EditRequest(ctx, requester, id, RequestEdit{Input: in, Revision: seen}); err != nil {
		t.Fatalf("edit at the current revision: %v", err)
	}
	if _, err := s.AddRequestComment(ctx, requester, id, "Changed the amount."); err != nil {
		t.Fatal(err)
	}
	err = s.RejectRequestAtRevision(ctx, manager, id, "Wrong rate", seen)
	var stale StaleRevisionError
	if !errors.As(err, &stale) || !errors.Is(err, ErrValidation) {
		t.Fatalf("stale reject: err = %v, want a StaleRevisionError wrapping ErrValidation", err)
	}
	changes, err := s.RequestChangesSince(ctx, id, seen)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes.Entries) != 1 {
		t.Fatalf("changes = %+v, want the one edit", changes)
	}
	if !changes.Fields["Amount"] || !changes.Fields["Purpose"] || changes.Fields["ManagerID"] {
		t.Fatalf("changed fields = %v, want Amount and Purpose, not ManagerID", changes.Fields)
	}
	var fields []string
	for _, c := range changes.Entries[0].Changes {
		fields = append(fields, c.Field)
	}
	if got := strings.Join(fields, ","); !strings.Contains(got, "amount") || !strings.Contains(got, "purpose") {
		t.Fatalf("the edit lists %q, want amount and purpose", got)
	}
	// Nothing changed since the current revision, and a revision this app did
	// not write names nothing.
	for _, rev := range []string{r2VerbalRevision(t, s, id), "", "garbled"} {
		if changes, err := s.RequestChangesSince(ctx, id, rev); err != nil || len(changes.Entries) != 0 || len(changes.Fields) != 0 {
			t.Fatalf("revision %q: changes = %+v, err = %v; want none", rev, changes, err)
		}
	}
	// Positive control: the current revision lets the decision through.
	if err := s.RejectRequestAtRevision(ctx, manager, id, "Wrong rate", r2VerbalRevision(t, s, id)); err != nil {
		t.Fatalf("current revision: %v", err)
	}
}

func r2FlowDeref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
