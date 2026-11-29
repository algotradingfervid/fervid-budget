package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// Only vendor invoices are duplicates of each other: an old non-invoice row
// that kept a vendor and an invoice number neither blocks the save nor shows
// in the panel, because both read duplicateInvoiceSQL.
func TestR2DupinvNonInvoiceRowIsNoDuplicate(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Kaveri Logistics")
	insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000901", "status": "pending", "treatment": "budget", "type": "vendor_advance",
		"project_id": projectOfHead(t, s, headID), "head_id": headID, "vendor_id": vendorID, "amount": 64500,
		"purpose": "advance", "invoice_no": "ADV-1", "invoice_key": InvoiceKey("ADV-1"), "invoice_date": "2026-07-01",
		"requester_id": req.ID, "manager_id": mgr.ID, "submitted_at": sqlNow,
	})
	in := r2DupinvInvoice(mgr, headID, vendorID, "ADV-1", "")
	dups, err := s.DuplicateInvoices(ctx, in, 0, RequestListOptions{Scope: ScopeAll, ViewerID: mgr.ID})
	if err != nil || len(dups) != 0 {
		t.Fatalf("panel lists %d rows (%v), want 0", len(dups), err)
	}
	if _, err := s.CreateRequest(ctx, req, in); err != nil {
		t.Fatalf("a vendor advance blocked the invoice: %v", err)
	}
	// Positive control: the invoice just saved does block the next one.
	if _, err := s.CreateRequest(ctx, req, in); !errors.Is(err, ErrDuplicateInvoice) {
		t.Fatalf("second invoice err = %v, want ErrDuplicateInvoice", err)
	}
}

// SimilarRequests applies the viewer's scope in SQL before its LIMIT, so
// requests the viewer cannot open never crowd out one they can.
func TestR2DupinvSimilarScopeBeforeLimit(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	other := seedUser(t, s, "other@example.com", "Omar Other", "data_entry")
	vendorID := seedTestVendor(t, s, "Kaveri Logistics")
	mine, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "MINE-1", ""))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 6 {
		if _, err := s.CreateRequest(ctx, other, r2DupinvInvoice(mgr, headID, vendorID, fmt.Sprintf("THEIRS-%d", i), "")); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.SimilarRequests(ctx, SimilarRequestOptions{VendorID: vendorID, Amount: 64500, Scope: ScopeOwn, ViewerID: req.ID})
	if err != nil || len(got) != 1 || got[0].ID != mine {
		t.Fatalf("own scope = %d rows (%v), want only request %d", len(got), err, mine)
	}
	// Positive control: the whole company sees the five newest.
	all, err := s.SimilarRequests(ctx, SimilarRequestOptions{VendorID: vendorID, Amount: 64500, Scope: ScopeAll, ViewerID: mgr.ID})
	if err != nil || len(all) != 5 {
		t.Fatalf("all scope = %d rows (%v), want 5", len(all), err)
	}
}

// R2-10 review: every Unicode dash is the ASCII hyphen in the key.
func TestR2DupinvDashesAreOneHyphen(t *testing.T) {
	for _, d := range []rune{0x2010, 0x2011, 0x2012, 0x2013, 0x2014, 0x2015, 0x2212} {
		if got := InvoiceKey("DUP" + string(d) + "77"); got != InvoiceKey("DUP-77") {
			t.Errorf("U+%04X: key %q, want %q", d, got, InvoiceKey("DUP-77"))
		}
	}
}
