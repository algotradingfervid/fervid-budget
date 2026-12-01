package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// r2DupinvInvoice is a valid vendor-invoice request for vendorID with the
// given invoice number, dated in 2026, and an optional override reason.
func r2DupinvInvoice(mgr User, headID, vendorID int64, invoice, reason string) RequestInput {
	return RequestInput{Treatment: "budget", Type: "vendor_invoice", ShortTitle: "Freight", ProjectID: 1, HeadID: headID,
		Amount: 64500, Purpose: "freight", ManagerID: mgr.ID, VendorID: vendorID, InvoiceNo: invoice,
		InvoiceDate: "2026-07-21", DuplicateReason: reason}
}

// R2-10 (QUA-06, INP-02): the warning and the save check match an invoice
// number on one key, so a number that differs only in case (Unicode too),
// width, spacing or invisible characters is the same invoice to both.
func TestR2DupinvVariantsAreOneInvoice(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Kaveri Logistics")
	for _, first := range []string{"DUP-77", "ÉCOLE-9", "STRASSE/4"} {
		if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, first, "")); err != nil {
			t.Fatalf("first %q: %v", first, err)
		}
	}
	for _, variant := range []string{
		"dup-77",   // ASCII case
		"DUP-77 ",  // trailing NBSP
		"DUP-77\t", // trailing tab
		"DUP-77\n", // trailing newline
		"DUP-77​",  // zero-width space
		"DUP​-77",  // zero-width space inside
		"DUP -77",  // a space inside
		"ＤＵＰ－７７",   // full-width (NFKC)
		"école-9",  // non-ASCII case
		"ÉCOLE-9", // decomposed É (NFKC)
		"straße/4", // full case folding
		"DUP‐77",   // hyphen U+2010
		"DUP–77",   // en dash U+2013
		"DUP−77",   // minus sign U+2212
		"DUP77",    // no separator (V-req-12)
		"DUP/77",   // another separator (V-req-12)
	} {
		in := r2DupinvInvoice(mgr, headID, vendorID, variant, "")
		dups, err := s.DuplicateInvoices(ctx, in, 0, RequestListOptions{Scope: ScopeAll, ViewerID: req.ID})
		if err != nil {
			t.Fatal(err)
		}
		if len(dups) != 1 {
			t.Errorf("%q: the warning lists %d matches, want 1", variant, len(dups))
		}
		if _, err := s.CreateRequest(ctx, req, in); !errors.Is(err, ErrValidation) {
			t.Errorf("%q: saved without an override reason (err = %v)", variant, err)
		}
	}
}

// Positive control: a different number, another year, or a long enough
// reason still saves.
func TestR2DupinvDifferentInvoiceStillSaves(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Kaveri Logistics")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-77", "")); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"DUP-78", "DUP-77A"} {
		if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, other, "")); err != nil {
			t.Errorf("%q was refused as a duplicate of DUP-77: %v", other, err)
		}
	}
	lastYear := r2DupinvInvoice(mgr, headID, vendorID, "dup-77", "")
	lastYear.InvoiceDate = "2025-03-02"
	if _, err := s.CreateRequest(ctx, req, lastYear); err != nil {
		t.Errorf("the same number in another invoice year was refused: %v", err)
	}
	other := seedTestVendor(t, s, "Other Vendor")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, other, "dup-77", "")); err != nil {
		t.Errorf("the same number for another vendor was refused: %v", err)
	}
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "dup-77", "₹₹₹₹₹₹₹₹₹₹")); err != nil {
		t.Errorf("a 10-character override reason was refused: %v", err)
	}
}

// R2-10 (QUA-07): the 10-character override reason counts characters, not
// bytes, for vendor invoices and statutory requests alike.
func TestR2DupinvReasonCountsCharacters(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Kaveri Logistics")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "KL/1", "")); err != nil {
		t.Fatal(err)
	}
	for _, short := range []string{"same", "₹₹₹₹", "दोहरा", "  ₹₹₹₹₹₹₹₹₹  "} {
		if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "KL/1", short)); !errors.Is(err, ErrValidation) {
			t.Errorf("vendor invoice: reason %q was accepted, want refused (err = %v)", short, err)
		}
	}

	p := seedStatutoryParty(t, s)
	if _, err := s.CreateRequest(ctx, p.am, p.tdsInput()); err != nil {
		t.Fatal(err)
	}
	again := p.tdsInput()
	again.DuplicateReason = "₹₹₹₹"
	var dup *StatutoryDuplicateError
	if _, err := s.CreateRequest(ctx, p.am, again); !errors.As(err, &dup) {
		t.Errorf("statutory: a 4-character reason was accepted (err = %v)", err)
	}
	again.DuplicateReason = "दोहरा भुगतान" // 12 characters
	if _, err := s.CreateRequest(ctx, p.am, again); err != nil {
		t.Errorf("statutory: a 12-character reason was refused: %v", err)
	}
}

// R2-10 (QUA-08, PERF-01): DuplicateInvoices reads only the matching rows,
// through the invoice-key index.
func TestR2DupinvLookupUsesTheIndex(t *testing.T) {
	s := newTestStore(t)
	q, args := duplicateInvoicesQuery(RequestInput{VendorID: 1, InvoiceNo: "INV-1", InvoiceDate: "2026-07-21"}, 0,
		RequestListOptions{Scope: ScopeAll, ViewerID: 1})
	plan := queryPlan(t, s, q, args)
	if !strings.Contains(plan, "idx_requests_invoice_key") || strings.Contains(plan, "SCAN r") {
		t.Fatalf("DuplicateInvoices does not read through idx_requests_invoice_key:\n%s", plan)
	}
	if !strings.Contains(q, "LIMIT") {
		t.Fatalf("DuplicateInvoices has no LIMIT:\n%s", q)
	}
}

// R2-10 (PERF-09): SimilarRequests reads a picked vendor's rows through
// idx_requests_vendor, and a typed payee's through the created_at index,
// instead of scanning the table.
func TestR2DupinvSimilarUsesAnIndex(t *testing.T) {
	s := newTestStore(t)
	for _, opt := range []SimilarRequestOptions{
		{Scope: ScopeAll, VendorID: 7, Amount: 100000, InvoiceNo: "INV-1"},
		{Scope: ScopeOwn, ViewerID: 1, Payee: "Acme", Amount: 100000},
	} {
		q, args := similarRequestsQuery(opt)
		plan := queryPlan(t, s, q, args)
		if strings.Contains(plan, "SCAN r") {
			t.Errorf("%+v scans payment_requests:\n%s", opt, plan)
		}
	}
}

// The scope still applies: the warning lists only what the viewer may see,
// and never the request being checked.
func TestR2DupinvScopeAndExclude(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	other := seedUser(t, s, "other@example.com", "Omar Other", "data_entry")
	vendorID := seedTestVendor(t, s, "Kaveri Logistics")
	theirs, err := s.CreateRequest(ctx, other, r2DupinvInvoice(mgr, headID, vendorID, "KL/9", ""))
	if err != nil {
		t.Fatal(err)
	}
	in := r2DupinvInvoice(mgr, headID, vendorID, "kl/9", "")
	own, err := s.DuplicateInvoices(ctx, in, 0, RequestListOptions{Scope: ScopeOwn, ViewerID: req.ID})
	if err != nil || len(own) != 0 {
		t.Fatalf("own scope sees %d matches (%v), want 0", len(own), err)
	}
	all, err := s.DuplicateInvoices(ctx, in, 0, RequestListOptions{Scope: ScopeAll, ViewerID: mgr.ID})
	if err != nil || len(all) != 1 || all[0].ID != theirs {
		t.Fatalf("all scope = %+v (%v), want request %d", all, err, theirs)
	}
	self, err := s.DuplicateInvoices(ctx, in, theirs, RequestListOptions{Scope: ScopeAll, ViewerID: mgr.ID})
	if err != nil || len(self) != 0 {
		t.Fatalf("excluding the request itself still lists %d (%v)", len(self), err)
	}
	// The save check counts the match the requester cannot see, and says so
	// with the typed error the form uses to explain it.
	if _, err := s.CreateRequest(ctx, req, in); !errors.Is(err, ErrDuplicateInvoice) {
		t.Fatalf("save err = %v, want ErrDuplicateInvoice", err)
	}
}

// Migration v33 fills invoice_key for rows written before it, and a re-raise
// copies the key with the number.
func TestR2DupinvMigrationBackfillsAndReraiseCopies(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Kaveri Logistics")
	id, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "OLD-1", ""))
	if err != nil {
		t.Fatal(err)
	}
	// As stored before v33 and before CleanToken: untrimmed, key empty.
	if _, err := s.DB().Exec(`UPDATE payment_requests SET invoice_no=?, invoice_key='' WHERE id=?`, " Old-1 ", id); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upInvoiceKey(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var key string
	if err := s.DB().QueryRow(`SELECT invoice_key FROM payment_requests WHERE id=?`, id).Scan(&key); err != nil || key != "old1" {
		t.Fatalf("backfilled key = %q (%v), want old1", key, err)
	}
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "OLD-1", "")); !errors.Is(err, ErrDuplicateInvoice) {
		t.Fatalf("a backfilled row is not matched: %v", err)
	}

	// Re-raise: reject, then re-raise; the copy keeps the key.
	src, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "RR-5", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RejectRequest(ctx, mgr, src, "wrong head"); err != nil {
		t.Fatal(err)
	}
	copyID, _, err := s.ReraiseRequest(ctx, req, src, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT invoice_key FROM payment_requests WHERE id=?`, copyID).Scan(&key); err != nil || key != "rr5" {
		t.Fatalf("re-raised key = %q (%v), want rr5", key, err)
	}
}
