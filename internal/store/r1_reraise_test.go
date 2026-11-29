package store

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

// R1-7: a request can be re-raised once. A second attempt returns the request
// the first one made, even after something has gone stale that would refuse a
// fresh re-raise.
func TestReraiseTwiceReturnsTheSameRequest(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	id := w.rejected(t, w.reimbursement(w.def.ID))
	before := requestCount(t, w.s)

	first, created, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	if err != nil || !created {
		t.Fatalf("first re-raise: created=%v, %v; want created", created, err)
	}
	second, created, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	if err != nil {
		t.Fatalf("second re-raise: %v", err)
	}
	if second != first || created {
		t.Fatalf("second re-raise = request %d, created=%v; want the first one's %d, not created", second, created, first)
	}
	// The approver can no longer approve: a fresh re-raise would be refused,
	// but this one was already made, so it is simply returned.
	execSQL(t, w.s, `UPDATE users SET active=0 WHERE id=?`, w.def.ID)
	third, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	if err != nil || third != first {
		t.Fatalf("re-raise after the approver went inactive = %d, %v; want %d, nil", third, err, first)
	}
	if n := requestCount(t, w.s); n != before+1 {
		t.Fatalf("requests %d -> %d, want exactly one new request", before, n)
	}
	var audits int
	if err := w.s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE action='reraise'`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("reraise audit rows = %d, want 1", audits)
	}
}

// Positive control for the guard: the re-raised copy is its own request, so if
// it is rejected too it can itself be re-raised once.
func TestReraiseOfAReraisedRequestStillWorks(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	id := w.rejected(t, w.reimbursement(w.def.ID))
	copyID, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.s.RejectRequest(ctx, w.def, copyID, "still not this month"); err != nil {
		t.Fatal(err)
	}
	again, _, err := w.s.ReraiseRequest(ctx, w.requester, copyID, 0, "")
	if err != nil {
		t.Fatalf("re-raise of the rejected copy: %v", err)
	}
	if again == copyID || again == id {
		t.Fatalf("re-raise of the copy returned %d, want a new request", again)
	}
}

// A double-click or two tabs: many re-raises of one request at the same moment
// all succeed and all get the one request that was made.
func TestConcurrentReraiseCreatesOneRequest(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	id := w.rejected(t, w.reimbursement(w.def.ID))
	before := requestCount(t, w.s)

	const attempts = 12
	start := make(chan struct{})
	ids := make([]int64, attempts)
	created := make([]bool, attempts)
	errs := make([]error, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			ids[i], created[i], errs[i] = w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
		}(i)
	}
	close(start)
	wg.Wait()

	made := 0
	for i, err := range errs {
		if err != nil {
			t.Errorf("re-raise %d failed: %v", i, err)
		}
		if ids[i] != ids[0] {
			t.Errorf("re-raise %d returned %d, re-raise 0 returned %d", i, ids[i], ids[0])
		}
		if created[i] {
			made++
		}
	}
	if made != 1 {
		t.Errorf("%d re-raises report that they created the request, want 1", made)
	}
	if n := requestCount(t, w.s); n != before+1 {
		t.Fatalf("requests %d -> %d after %d concurrent re-raises, want exactly one new request", before, n, attempts)
	}
}

func attachmentRows(t *testing.T, s *Store, requestID int64) []string {
	t.Helper()
	atts, err := s.RequestAttachments(t.Context(), requestID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range atts {
		out = append(out, a.OriginalName+"|"+a.StoredPath+"|"+a.MimeType)
	}
	return out
}

// The re-raised request carries the original's documents. The rows point at
// the same stored files; the original keeps its own rows.
func TestReraiseCopiesAttachments(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	in := w.reimbursement(w.def.ID)
	in.Attachments = []AttachmentInput{
		{OriginalName: "bill.pdf", StoredPath: "/data/attachments/a1.pdf", MimeType: "application/pdf", SizeBytes: 120},
		{OriginalName: "ticket.png", StoredPath: "/data/attachments/a2.png", MimeType: "image/png", SizeBytes: 80},
	}
	id := w.rejected(t, in)
	newID, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	orig, fresh := attachmentRows(t, w.s, id), attachmentRows(t, w.s, newID)
	if len(fresh) != 2 || strings.Join(fresh, ",") != strings.Join(orig, ",") {
		t.Fatalf("re-raised attachments = %v, want the original's %v", fresh, orig)
	}
}

// With attachments required, a re-raise with no document and no reason is
// refused exactly as a new request would be; with a reason it goes through.
func TestReraiseChecksTheAttachmentRule(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	bare := w.rejected(t, w.reimbursement(w.def.ID))
	withReason := w.reimbursement(w.def.ID)
	withReason.AttachmentExceptionReason = "paid in cash, no bill"
	excused := w.rejected(t, withReason)
	setSetting(t, w.s, "require_attachments", "1")
	before := requestCount(t, w.s)

	_, _, err := w.s.ReraiseRequest(ctx, w.requester, bare, 0, "")
	_, createErr := w.s.CreateRequest(ctx, w.requester, w.reimbursement(w.def.ID))
	if !errors.Is(err, ErrValidation) || createErr == nil || err.Error() != createErr.Error() {
		t.Fatalf("re-raise without a document = %v, want the new-request refusal %v", err, createErr)
	}
	if n := requestCount(t, w.s); n != before {
		t.Fatalf("refused re-raise wrote a request (%d -> %d)", before, n)
	}
	if _, _, err := w.s.ReraiseRequest(ctx, w.requester, excused, 0, ""); err != nil {
		t.Fatalf("re-raise with an attachment exception reason: %v", err)
	}
}

// A vendor invoice that is live on another request by now is refused as a
// duplicate, as a new request would be. Once that request is withdrawn the
// re-raise goes through.
func TestReraiseChecksForADuplicateInvoice(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	vendorID := seedTestVendor(t, w.s, "Acme Supplies")
	in := RequestInput{Treatment: "budget", Type: "vendor_invoice", ShortTitle: "Cement",
		ProjectID: w.projectID, HeadID: w.headID, Amount: 90000, Purpose: "cement",
		VendorID: vendorID, InvoiceNo: "INV-77", InvoiceDate: "2026-10-01", ManagerID: w.def.ID}
	id := w.rejected(t, in)
	other := w.create(t, in) // the original is rejected, so this needs no reason
	before := requestCount(t, w.s)

	_, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	_, createErr := w.s.CreateRequest(ctx, w.requester, in)
	if !errors.Is(err, ErrValidation) || createErr == nil || err.Error() != createErr.Error() {
		t.Fatalf("re-raise of a duplicate invoice = %v, want the new-request refusal %v", err, createErr)
	}
	if n := requestCount(t, w.s); n != before {
		t.Fatalf("refused re-raise wrote a request (%d -> %d)", before, n)
	}
	if err := w.s.WithdrawRequest(ctx, w.requester, other); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, ""); err != nil {
		t.Fatalf("re-raise once the other invoice was withdrawn: %v", err)
	}
}

// A statutory request already live for the same category and period refuses
// the re-raise as a duplicate, as it would a new statutory request; a second
// re-raise of a statutory request returns the first copy with its splits.
func TestReraiseStatutoryChecksDuplicatesAndIsOnce(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := seedStatutoryParty(t, s)
	reject := func(id int64) {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='rejected' WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.CreateRequest(ctx, p.am, p.epfInput())
	if err != nil {
		t.Fatal(err)
	}
	reject(id)
	live, err := s.CreateRequest(ctx, p.am, p.epfInput())
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.ReraiseRequest(ctx, p.am, id, 0, "")
	_, createErr := s.CreateRequest(ctx, p.am, p.epfInput())
	if err == nil || createErr == nil || err.Error() != createErr.Error() {
		t.Fatalf("statutory re-raise over a live duplicate = %v, want the new-request refusal %v", err, createErr)
	}

	reject(live)
	first, _, err := s.ReraiseRequest(ctx, p.am, id, 0, "")
	if err != nil {
		t.Fatalf("statutory re-raise with no live duplicate: %v", err)
	}
	second, _, err := s.ReraiseRequest(ctx, p.am, id, 0, "")
	if err != nil || second != first {
		t.Fatalf("second statutory re-raise = %d, %v; want %d, nil", second, err, first)
	}
	got, err := s.Request(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	splits, err := s.RequestSplits(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if got.StatutoryCategory != "epf" || len(splits) != 2 {
		t.Fatalf("re-raised statutory copy: category %q, %d splits", got.StatutoryCategory, len(splits))
	}
}

// The migration links requests re-raised before it existed, from the audit
// trail. Where the old bug re-raised one request twice, only the first copy is
// linked, so a later re-raise returns that one.
func TestReraiseLinkMigrationBackfillsFromAudit(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	id := w.rejected(t, w.reimbursement(w.def.ID))
	first, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the pre-migration state: no link, and a second copy the old
	// code would have made, recorded the way it recorded the first.
	var srcNumber string
	if err := w.s.DB().QueryRowContext(ctx, `SELECT number FROM payment_requests WHERE id=?`, id).Scan(&srcNumber); err != nil {
		t.Fatal(err)
	}
	execSQL(t, w.s, `UPDATE payment_requests SET reraised_from_id=NULL`)
	execSQL(t, w.s, `INSERT INTO payment_requests(number,status,treatment,type,short_title,amount,purpose,requester_id,manager_id)
 SELECT number||'-B','pending',treatment,type,short_title,amount,purpose,requester_id,manager_id FROM payment_requests WHERE id=?`, first)
	var dupID int64
	if err := w.s.DB().QueryRowContext(ctx, `SELECT MAX(id) FROM payment_requests`).Scan(&dupID); err != nil {
		t.Fatal(err)
	}
	execSQL(t, w.s, `INSERT INTO audit_log(action,entity_type,entity_id,after_json) VALUES('reraise','payment_request',?,json_object('source',?,'number','x'))`, dupID, srcNumber)

	tx, err := w.s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upReraiseLink(tx); err != nil {
		t.Fatalf("upReraiseLink: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	again, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	if err != nil || again != first {
		t.Fatalf("re-raise after backfill = %d, %v; want the first copy %d", again, err, first)
	}
}

func duplicateReasonOf(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var reason string
	if err := s.DB().QueryRowContext(t.Context(), `SELECT duplicate_override_reason FROM payment_requests WHERE id=?`, id).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	return reason
}

// Positive control for the duplicate check: an original raised with a
// duplicate-invoice override reason is re-raised while its match is still
// live, because the copy carries the reason the original was accepted with.
func TestReraiseCarriesTheInvoiceOverrideReason(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	vendorID := seedTestVendor(t, w.s, "Acme Supplies")
	in := RequestInput{Treatment: "budget", Type: "vendor_invoice", ShortTitle: "Cement",
		ProjectID: w.projectID, HeadID: w.headID, Amount: 90000, Purpose: "cement",
		VendorID: vendorID, InvoiceNo: "INV-88", InvoiceDate: "2026-10-01", ManagerID: w.def.ID}
	w.create(t, in) // the live match
	in.DuplicateReason = "Second delivery billed on the same invoice"
	id := w.rejected(t, in)
	if got := duplicateReasonOf(t, w.s, id); got != in.DuplicateReason {
		t.Fatalf("stored override reason = %q, want %q", got, in.DuplicateReason)
	}
	newID, created, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	if err != nil || !created {
		t.Fatalf("re-raise of an overridden duplicate = created %v, %v; want created", created, err)
	}
	if got := duplicateReasonOf(t, w.s, newID); got != in.DuplicateReason {
		t.Fatalf("re-raised copy's override reason = %q, want %q", got, in.DuplicateReason)
	}
}

// The reason given when an edit turns a request into a duplicate is stored
// too, so that request can be re-raised as well; an edit that gives no reason
// keeps the stored one.
func TestReraiseCarriesAnOverrideReasonGivenOnEdit(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	vendorID := seedTestVendor(t, w.s, "Acme Supplies")
	in := RequestInput{Treatment: "budget", Type: "vendor_invoice", ShortTitle: "Cement",
		ProjectID: w.projectID, HeadID: w.headID, Amount: 90000, Purpose: "cement",
		VendorID: vendorID, InvoiceNo: "INV-90", InvoiceDate: "2026-10-01", ManagerID: w.def.ID}
	w.create(t, in) // the live match
	other := in
	other.InvoiceNo = "INV-91"
	id := w.create(t, other)
	in.DuplicateReason = "Credit note reissued under the same number"
	if err := w.s.EditRequest(ctx, w.requester, id, RequestEdit{Input: in}); err != nil {
		t.Fatalf("edit into an overridden duplicate: %v", err)
	}
	in.DuplicateReason = ""
	in.Purpose = "cement, corrected"
	if err := w.s.EditRequest(ctx, w.requester, id, RequestEdit{Input: in}); err != nil {
		t.Fatalf("edit that leaves the invoice alone: %v", err)
	}
	if got := duplicateReasonOf(t, w.s, id); got != "Credit note reissued under the same number" {
		t.Fatalf("stored override reason after edits = %q", got)
	}
	if err := w.s.RejectRequest(ctx, w.def, id, "not this month"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, ""); err != nil {
		t.Fatalf("re-raise of a request overridden on edit: %v", err)
	}
}

// A reason given for one invoice does not cover another: an edit that moves
// the request to a different invoice drops the stored reason, so a later
// re-raise is checked against the new invoice's live match and refused.
func TestReraiseRefusedWhenAnEditMovedTheRequestOffItsOverriddenInvoice(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	vendorID := seedTestVendor(t, w.s, "Acme Supplies")
	in := RequestInput{Treatment: "budget", Type: "vendor_invoice", ShortTitle: "Cement",
		ProjectID: w.projectID, HeadID: w.headID, Amount: 90000, Purpose: "cement",
		VendorID: vendorID, InvoiceNo: "INV-1", InvoiceDate: "2026-10-01", ManagerID: w.def.ID}
	w.create(t, in) // INV-1's live match
	in.DuplicateReason = "Second delivery billed on the same invoice"
	id := w.create(t, in)
	in.InvoiceNo, in.DuplicateReason = "INV-2", "" // not a duplicate, so no reason is asked for
	if err := w.s.EditRequest(ctx, w.requester, id, RequestEdit{Input: in}); err != nil {
		t.Fatalf("edit to INV-2: %v", err)
	}
	if got := duplicateReasonOf(t, w.s, id); got != "" {
		t.Fatalf("reason kept after the invoice changed: %q", got)
	}
	if err := w.s.RejectRequest(ctx, w.def, id, "not this month"); err != nil {
		t.Fatal(err)
	}
	w.create(t, in) // INV-2's live match
	before := requestCount(t, w.s)
	if _, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("re-raise of INV-2 with a live match = %v, want the duplicate refusal", err)
	}
	if n := requestCount(t, w.s); n != before {
		t.Fatalf("refused re-raise wrote a request (%d -> %d)", before, n)
	}
}

// The same for a statutory period raised twice with a reason.
func TestReraiseCarriesTheStatutoryOverrideReason(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := seedStatutoryParty(t, s)
	if _, err := s.CreateRequest(ctx, p.am, p.epfInput()); err != nil { // the live match
		t.Fatal(err)
	}
	again := p.epfInput()
	again.DuplicateReason = "Arrears top-up after the revised return"
	id, err := s.CreateRequest(ctx, p.am, again)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='rejected' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, created, err := s.ReraiseRequest(ctx, p.am, id, 0, ""); err != nil || !created {
		t.Fatalf("re-raise of an overridden statutory duplicate = created %v, %v; want created", created, err)
	}
}

// The migration fills the reason in for requests raised before the column
// existed: from the latest submit row's after_json, or from an edit row's
// summary, ignoring audit rows whose JSON is not valid.
func TestDuplicateReasonMigrationBackfillsFromAudit(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	vendorID := seedTestVendor(t, w.s, "Acme Supplies")
	in := RequestInput{Treatment: "budget", Type: "vendor_invoice", ShortTitle: "Cement",
		ProjectID: w.projectID, HeadID: w.headID, Amount: 90000, Purpose: "cement",
		VendorID: vendorID, InvoiceNo: "INV-95", InvoiceDate: "2026-10-01", ManagerID: w.def.ID}
	w.create(t, in)
	in.DuplicateReason = "Reason given when it was submitted"
	submitted := w.create(t, in)
	in.InvoiceNo, in.DuplicateReason = "INV-96", ""
	edited := w.create(t, in)
	in.InvoiceNo, in.DuplicateReason = "INV-95", "Reason given on the edit"
	if err := w.s.EditRequest(ctx, w.requester, edited, RequestEdit{Input: in}); err != nil {
		t.Fatal(err)
	}
	in.InvoiceNo, in.DuplicateReason = "INV-97", ""
	plain := w.create(t, in)
	// Submitted with a reason, then edited onto another invoice: the reason
	// no longer applies.
	in.InvoiceNo, in.DuplicateReason = "INV-95", "Reason for INV-95 only"
	movedOff := w.create(t, in)
	in.InvoiceNo, in.DuplicateReason = "INV-98", ""
	if err := w.s.EditRequest(ctx, w.requester, movedOff, RequestEdit{Input: in}); err != nil {
		t.Fatal(err)
	}
	// Submitted with a reason, then edited without touching the invoice: the
	// reason still applies.
	in.InvoiceNo, in.DuplicateReason = "INV-95", "Reason that survives a purpose edit"
	touched := w.create(t, in)
	in.DuplicateReason, in.Purpose = "", "cement, corrected"
	if err := w.s.EditRequest(ctx, w.requester, touched, RequestEdit{Input: in}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, w.s, `UPDATE payment_requests SET duplicate_override_reason=''`)
	execSQL(t, w.s, `INSERT INTO audit_log(action,entity_type,entity_id,after_json) VALUES('submit','payment_request',?,'not json')`, plain)

	tx, err := w.s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upReraiseLink(tx); err != nil {
		t.Fatalf("upReraiseLink: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{submitted: "Reason given when it was submitted", edited: "Reason given on the edit", plain: "",
		movedOff: "", touched: "Reason that survives a purpose edit"} {
		if got := duplicateReasonOf(t, w.s, id); got != want {
			t.Errorf("request %d backfilled reason = %q, want %q", id, got, want)
		}
	}
}
