package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// V-req-12: an invoice number's dashes, spaces and punctuation are ignored.
func TestDupesInvoiceKeyIgnoresPunctuation(t *testing.T) {
	for _, c := range []struct{ a, b string }{
		{"INV-23716", "inv 23716"},
		{"INV-23716", "INV23716"},
		{"SE/2526/0099", "SE-2526-0099"},
		{"SE/2526/0099", "se.2526.0099"},
		{"DCST/26-27/0417", "DCST 26 27 0417"},
		{"A_1#2", "a12"},
	} {
		if InvoiceKey(c.a) != InvoiceKey(c.b) {
			t.Errorf("InvoiceKey(%q)=%q, InvoiceKey(%q)=%q: want one key", c.a, InvoiceKey(c.a), c.b, InvoiceKey(c.b))
		}
	}
	if InvoiceKey("INV-23716") == InvoiceKey("INV-23717") {
		t.Error("different numbers share a key")
	}
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Deccan Cement and Steel Traders")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "INV-23716", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "inv 23716", "")); !errors.Is(err, ErrDuplicateInvoice) {
		t.Fatalf(`"inv 23716" after "INV-23716": err = %v, want ErrDuplicateInvoice`, err)
	}
}

// V-req-13, decision 11: the same vendor and number within a year either
// side is a repeat, across the calendar year end too.
func TestDupesInvoiceYearBoundary(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Shree Enterprises")
	first := r2DupinvInvoice(mgr, headID, vendorID, "SE/2526/0099", "")
	first.InvoiceDate = "2024-12-31"
	if _, err := s.CreateRequest(ctx, req, first); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		date string
		dup  bool
	}{
		{"2025-01-01", true},  // the next day, a new calendar year
		{"2025-12-31", true},  // a year on
		{"2023-12-31", true},  // a year before
		{"2026-01-01", false}, // over a year on
		{"2023-12-30", false}, // over a year before
	} {
		in := r2DupinvInvoice(mgr, headID, vendorID, "SE/2526/0099", "")
		in.InvoiceDate = c.date
		dups, err := s.DuplicateInvoices(ctx, in, 0, RequestListOptions{Scope: ScopeAll, ViewerID: req.ID})
		if err != nil {
			t.Fatal(err)
		}
		if got := len(dups) == 1; got != c.dup {
			t.Errorf("%s: panel lists %d, want duplicate=%v", c.date, len(dups), c.dup)
		}
		_, err = s.CreateRequest(ctx, req, in)
		if c.dup && !errors.Is(err, ErrDuplicateInvoice) {
			t.Errorf("%s: saved without a reason (err = %v)", c.date, err)
		}
		if !c.dup && err != nil {
			t.Errorf("%s: refused: %v", c.date, err)
		}
	}
}

// V-req-14: "&" and "and", and punctuation, make no new vendor.
func TestDupesVendorKey(t *testing.T) {
	for _, c := range []struct{ a, b string }{
		{"Deccan Cement and Steel Traders", "Deccan Cement & Steel Traders"},
		{"Deccan Cement and Steel Traders", "DECCAN CEMENT&STEEL TRADERS"},
		{"Sundaram Electricals Pvt. Ltd.", "Sundaram Electricals Pvt Ltd"},
		{"Kaveri Logistics (Pune)", "Kaveri Logistics - Pune"},
	} {
		if VendorKey(c.a) != VendorKey(c.b) {
			t.Errorf("VendorKey(%q)=%q, VendorKey(%q)=%q: want one key", c.a, VendorKey(c.a), c.b, VendorKey(c.b))
		}
	}
	if VendorKey("Sri Ram Traders") == VendorKey("Sriram Traders") || VendorKey("Andheri Traders") == VendorKey("And Heri Traders") {
		t.Error("distinct words were merged")
	}
	ctx := context.Background()
	s := newTestStore(t)
	admin := seedUser(t, s, "admin@example.com", "Asha Admin", "admin")
	in := validVendorInput()
	in.Name = "Deccan Cement and Steel Traders"
	if _, err := s.CreateVendor(ctx, admin, in); err != nil {
		t.Fatal(err)
	}
	in.Name = "Deccan Cement & Steel Traders"
	var taken VendorNameTakenError
	if _, err := s.CreateVendor(ctx, admin, in); !errors.As(err, &taken) || taken.Other != "Deccan Cement and Steel Traders" {
		t.Fatalf("the \"&\" twin was saved: err = %v", err)
	}
}

// v60 re-keys stored invoice numbers and vendor names, keeps twins, lists
// them once, and a re-run changes nothing.
func TestDupesMigrationRekeys(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	admin := seedUser(t, s, "admin@example.com", "Asha Admin", "admin")
	in := validVendorInput()
	in.Name = "Deccan Cement and Steel Traders"
	a, err := s.CreateVendor(ctx, admin, in)
	if err != nil {
		t.Fatal(err)
	}
	// As an older build stored them: the "&" twin with its NameKey, and an
	// invoice key that kept the dash.
	b := r3TextBRawVendor(t, s, "Deccan Cement & Steel Traders")
	if _, err := s.DB().Exec(`UPDATE vendors SET name_key=? WHERE id=?`, NameKey("Deccan Cement & Steel Traders"), b); err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, b, "DCST/26-27/0417", ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET invoice_key='dcst/26-27/0417' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	dupesRunV60 := func() {
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := upDupesRekey(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	dupesRunV60()
	dupesRunV60() // safe to re-run
	var key string
	if err := s.DB().QueryRow(`SELECT invoice_key FROM payment_requests WHERE id=?`, id).Scan(&key); err != nil || key != "dcst26270417" {
		t.Fatalf("invoice_key = %q (%v), want dcst26270417", key, err)
	}
	var ka, kb string
	if err := s.DB().QueryRow(`SELECT (SELECT name_key FROM vendors WHERE id=?), (SELECT name_key FROM vendors WHERE id=?)`, a, b).Scan(&ka, &kb); err != nil {
		t.Fatal(err)
	}
	if ka != kb || ka != VendorKey("Deccan Cement and Steel Traders") {
		t.Fatalf("name keys %q and %q, want both %q", ka, kb, VendorKey("Deccan Cement and Steel Traders"))
	}
	for _, v := range []int64{a, b} {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='vendor' AND entity_id=? AND action='name_clash' AND summary LIKE '%"&" for "and"%'`, v).Scan(&n); err != nil || n != 1 {
			t.Fatalf("vendor %d has %d v60 name_clash lines (%v), want 1", v, n, err)
		}
	}
	// The same invoice against the original vendor is now a repeat.
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, a, "DCST/26-27/0417", "")); !errors.Is(err, ErrDuplicateInvoice) {
		t.Fatalf("the twin vendor's invoice was not matched: %v", err)
	}
}

// V-req-02: a statutory request for the same category and period warns when
// it shares any project with a live one, and names the shared projects.
func TestDupesStatutoryProjectOverlap(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	third := seedHead(t, s, "Nashik Highway Widening", "Site staff")
	thirdProject := projectOfHead(t, s, third)
	both := p.epfInput() // HQ ₹68,000 + Metro ₹1,78,000
	firstID, err := s.CreateRequest(ctx, p.am, both)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Request(ctx, firstID)
	if err != nil {
		t.Fatal(err)
	}
	line := func(project, head, amount int64) Split {
		return Split{ProjectID: project, HeadID: head, Amount: amount}
	}
	for _, c := range []struct {
		name   string
		splits []Split
		shared string // "" means no warning
	}{
		{"subset", []Split{line(p.hqProject, p.hqHead, 20000)}, "Headquarters"},
		{"other subset", []Split{line(p.metProject, p.metHead, 20000)}, "Ridge Metro Phase II"},
		{"superset", []Split{line(p.hqProject, p.hqHead, 10000), line(p.metProject, p.metHead, 10000), line(thirdProject, third, 10000)}, "Headquarters and Ridge Metro Phase II"},
		{"overlap", []Split{line(p.metProject, p.metHead, 10000), line(thirdProject, third, 10000)}, "Ridge Metro Phase II"},
		{"disjoint", []Split{line(thirdProject, third, 10000)}, ""},
	} {
		in := p.epfInput()
		in.Splits = c.splits
		in.Amount = 0
		for _, sp := range c.splits {
			in.Amount += sp.Amount
		}
		tx, err := s.DB().BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = requireStatutoryDuplicateReasonTx(ctx, tx, in, 0)
		tx.Rollback()
		var dup *StatutoryDuplicateError
		if c.shared == "" {
			if err != nil {
				t.Errorf("%s: warned: %v", c.name, err)
			}
			continue
		}
		want := "EPF for October 2026 was already raised as " + first.Number + ", which also charges " + c.shared + ". Give a reason to raise it again."
		if !errors.As(err, &dup) || dup.Msg != want {
			t.Errorf("%s: err = %v, want %q", c.name, err, want)
		}
	}
	// An edit of the request itself is no duplicate of itself.
	tx, err := s.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := requireStatutoryDuplicateReasonTx(ctx, tx, both, firstID); err != nil {
		t.Errorf("an edit of the request warned against itself: %v", err)
	}
}

// V-pay-29: a line whose head belongs to another project names both.
func TestDupesSplitHeadOfAnotherProject(t *testing.T) {
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	in := p.epfInput()
	in.Splits[1].HeadID = p.hqHead // line 2 names Ridge Metro, with an HQ head
	_, err := s.CreateRequest(t.Context(), p.am, in)
	want := "Line 2: Headquarters / Staff costs — statutory is not a head of Ridge Metro Phase II."
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// V-req-15: the Project filter finds a split statutory request by any of its
// lines' projects, in the list and in the count, through the indexes.
func TestDupesProjectFilterFindsSplitLines(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	id, err := s.CreateRequest(ctx, p.am, p.epfInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range []int64{p.hqProject, p.metProject} {
		opts := RequestListOptions{Scope: ScopeAll, ViewerID: p.am.ID, Bucket: "all", ProjectID: project}
		rows, err := s.ListRequests(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		n, err := s.CountRequests(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].ID != id || n != 1 {
			t.Errorf("project %d: %d rows, count %d, want request %d once", project, len(rows), n, id)
		}
	}
	opts := RequestListOptions{Scope: ScopeAll, ViewerID: p.am.ID, Bucket: "all", ProjectID: p.metProject}
	q, args := requestCountQuery(opts)
	plan := queryPlan(t, s, q, args)
	if !strings.Contains(plan, "idx_request_splits_project") || !strings.Contains(plan, "idx_requests_project_status") {
		t.Errorf("the project count does not read both project indexes:\n%s", plan)
	}
	if strings.Contains(plan, "SCAN r") {
		t.Errorf("the project count scans payment_requests:\n%s", plan)
	}
	lq, largs := requestListQuery(RequestPageOptions{RequestListOptions: opts})
	lplan := queryPlan(t, s, lq, largs)
	if !strings.Contains(lplan, "idx_request_splits_project") {
		t.Errorf("the project list does not read request_splits by project:\n%s", lplan)
	}
}

// Decision 14: an Accounts Manager reviews a statutory request they raised
// only when no other Accounts Manager can; the history then says so.
func TestDupesOwnStatutoryReview(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	ctx := t.Context()
	id := f.inReview(t, requestRow{"requester_id": f.am.ID, "type": "statutory", "treatment": "budget"})
	am2 := withRole(t, f.s, f.admin, "meera@example.com", "Meera Das", "Accounts Manager")
	err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true)
	var own OwnStatutoryReviewError
	if !errors.As(err, &own) || !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "You raised this statutory request, so Meera Das reviews it.") {
		t.Fatalf("own review with a second Accounts Manager: err = %v", err)
	}
	if err := f.s.AccountsSendBack(ctx, f.am, id, "please fix the challan number", f.revision(t, id), 0, true); !errors.As(err, &own) {
		t.Fatalf("own send-back with a second Accounts Manager: err = %v", err)
	}
	req, err := f.s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if others, err := f.s.OtherStatutoryReviewers(ctx, f.am.ID, req); err != nil || len(others) != 1 || others[0] != "Meera Das" {
		t.Fatalf("OtherStatutoryReviewers = %v, %v", others, err)
	}
	if others, err := f.s.OtherStatutoryReviewers(ctx, am2.ID, req); err != nil || others != nil {
		t.Fatalf("another AM's view = %v, %v; want nil", others, err)
	}
	// A second Accounts Manager who approved it cannot review it, so does
	// not count.
	if _, err := f.s.DB().Exec(`UPDATE payment_requests SET manager_id=?, approved_by=? WHERE id=?`, am2.ID, am2.ID, id); err != nil {
		t.Fatal(err)
	}
	req, err = f.s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if others, err := f.s.OtherStatutoryReviewers(ctx, f.am.ID, req); err != nil || others != nil {
		t.Fatalf("an approving AM counted as a reviewer: %v, %v", others, err)
	}
	if _, err := f.s.DB().Exec(`UPDATE payment_requests SET manager_id=?, approved_by=? WHERE id=?`, f.manager.ID, f.manager.ID, id); err != nil {
		t.Fatal(err)
	}
	// With the second one deactivated, the raiser may review it.
	if _, err := f.s.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, am2.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AccountsApprove(ctx, f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatalf("own review with no other Accounts Manager: %v", err)
	}
	if s := lastAuditSummary(t, f.s, id, "accounts_approve"); !strings.Contains(s, "Raised and reviewed by the same person") {
		t.Fatalf("history = %q, want it to say raised and reviewed by the same person", s)
	}
}
