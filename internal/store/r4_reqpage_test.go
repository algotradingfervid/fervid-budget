package store

import (
	"strings"
	"testing"
)

// Round 4, task REQPAGE: the request page's stored facts.

// r4ReqpageReimbursement is a reimbursement the requester raises for headID.
func r4ReqpageReimbursement(headID, managerID int64, reason string, atts ...AttachmentInput) RequestInput {
	return RequestInput{Treatment: "budget", Type: "reimbursement", ShortTitle: "Taxi", ProjectID: 1, HeadID: headID,
		Amount: 45000, Purpose: "Site visit taxi", ExpenseDate: "2026-11-20", ManagerID: managerID,
		AttachmentExceptionReason: reason, Attachments: atts}
}

var r4ReqpageDoc = AttachmentInput{OriginalName: "bill.pdf", StoredPath: "/tmp/bill.pdf", MimeType: "application/pdf", SizeBytes: 9}

func r4ReqpageStoredReason(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var reason string
	if err := s.DB().QueryRow(`SELECT attachment_exception_reason FROM payment_requests WHERE id=?`, id).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	return reason
}

// DAT-02: a reason for having no document is not stored with a request that
// is raised with a document.
func TestR4ReqpageCreateWithDocumentDropsTheReason(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	id, err := s.CreateRequest(ctx, req, r4ReqpageReimbursement(headID, mgr.ID, "Original bill is with the driver", r4ReqpageDoc))
	if err != nil {
		t.Fatal(err)
	}
	if got := r4ReqpageStoredReason(t, s, id); got != "" {
		t.Fatalf("stored reason = %q beside a document, want none", got)
	}
	// Positive control: without a document the reason is kept.
	id, err = s.CreateRequest(ctx, req, r4ReqpageReimbursement(headID, mgr.ID, "Original bill is with the driver"))
	if err != nil {
		t.Fatal(err)
	}
	if got := r4ReqpageStoredReason(t, s, id); got != "Original bill is with the driver" {
		t.Fatalf("stored reason without a document = %q, want it kept", got)
	}
}

// DAT-02: an edit that adds a document, or keeps the reason on a request that
// already has one, leaves no reason stored.
func TestR4ReqpageEditWithDocumentDropsTheReason(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	in := r4ReqpageReimbursement(headID, mgr.ID, "Original bill is with the driver")
	id, err := s.CreateRequest(ctx, req, in)
	if err != nil {
		t.Fatal(err)
	}
	// Positive control: an edit with no document keeps the reason.
	in.Purpose = "Site visit taxi, both ways"
	if err := s.EditRequest(ctx, req, id, RequestEdit{Input: in}); err != nil {
		t.Fatal(err)
	}
	if got := r4ReqpageStoredReason(t, s, id); got == "" {
		t.Fatal("an edit without a document cleared the reason")
	}
	doc := r4ReqpageDoc
	if err := s.EditRequest(ctx, req, id, RequestEdit{Input: in, Attachment: &doc}); err != nil {
		t.Fatal(err)
	}
	if got := r4ReqpageStoredReason(t, s, id); got != "" {
		t.Fatalf("stored reason = %q after the edit added a document, want none", got)
	}
	// The correction form posts the reason back; a document is still there.
	if err := s.EditRequest(ctx, req, id, RequestEdit{Input: in}); err != nil {
		t.Fatal(err)
	}
	if got := r4ReqpageStoredReason(t, s, id); got != "" {
		t.Fatalf("stored reason = %q after an edit of a request with a document, want none", got)
	}
}

// DAT-02: the requester's answer to a hold with a document drops the reason.
func TestR4ReqpageHeldDocumentDropsTheReason(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	id, err := s.CreateRequest(ctx, req, r4ReqpageReimbursement(headID, mgr.ID, "Original bill is with the driver"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='approved', approved_amount=amount, approved_by=?, approved_at=CURRENT_TIMESTAMP, on_hold=1, hold_reason='Send the bill' WHERE id=?`, mgr.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddHeldRequestAttachment(ctx, req, id, r4ReqpageDoc); err != nil {
		t.Fatal(err)
	}
	if got := r4ReqpageStoredReason(t, s, id); got != "" {
		t.Fatalf("stored reason = %q after the held request got a document, want none", got)
	}
}

// USR-08: a cancellation reason or decline note that ends a sentence is not
// followed by a second full stop in the history.
func TestR4ReqpageCancellationSummariesHaveOneFullStop(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	for _, tc := range []struct{ reason, note, wantAsk, wantDecline string }{
		{"Vendor withdrew the order.", "The goods are already shipped.",
			": Vendor withdrew the order. Payment frozen.", ": The goods are already shipped. Payment unfrozen."},
		{"Is this still needed?", "Yes!", ": Is this still needed? Payment frozen.", ": Yes! Payment unfrozen."},
		// Positive control: an unclosed reason gets its full stop.
		{"Vendor withdrew the order", "Already shipped", ": Vendor withdrew the order. Payment frozen.", ": Already shipped. Payment unfrozen."},
	} {
		id, err := s.CreateRequest(ctx, req, r4ReqpageReimbursement(headID, mgr.ID, ""))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ApproveRequest(ctx, mgr, id, 45000, ""); err != nil {
			t.Fatal(err)
		}
		if err := s.RequestCancellation(ctx, req, id, tc.reason); err != nil {
			t.Fatal(err)
		}
		if err := s.DecideCancellation(ctx, mgr, id, false, tc.note); err != nil {
			t.Fatal(err)
		}
		audit, err := s.Audit(ctx, "payment_request", id, 20)
		if err != nil {
			t.Fatal(err)
		}
		var summaries []string
		for _, e := range audit {
			summaries = append(summaries, e.Summary)
		}
		all := strings.Join(summaries, "\n")
		for _, want := range []string{tc.wantAsk, tc.wantDecline} {
			if !strings.Contains(all, want) {
				t.Errorf("history lacks %q:\n%s", want, all)
			}
		}
		if strings.Contains(all, "..") || strings.Contains(all, "?.") || strings.Contains(all, "!.") {
			t.Errorf("history has a doubled stop:\n%s", all)
		}
	}
}
