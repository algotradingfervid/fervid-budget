package app

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// R1-13 (USR-04): a request Accounts paid on the approver's verbal word is not
// "Nothing pending" while that approver still has to record the approval. The
// approver reads it as waiting on them; everyone else reads whom it waits on.
func TestR1UXVerbalPayoutWaitsOnTheApproverToRecord(t *testing.T) {
	s := newAppTestServer(t)
	seedSecondApprover(t, s)
	id, _, _ := verbalRecordFixture(t, s, 41, "2026-11-18")
	path := fmt.Sprintf("/requests/%d", id)

	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(path)
	mustContain(t, "approver's request page", page, `<span class="waiting you">Waiting on you to record your approval</span>`)
	mustNotContain(t, "approver's request page", page, "Nothing pending")

	s.login("arun41@example.test", "RequesterPass123")
	page = s.get(path)
	mustContain(t, "requester's request page", page, "Waiting on Kavita Rao to record their approval")
	mustNotContain(t, "requester's request page", page, "Nothing pending")

	// Positive control: once the approval is recorded, nothing is pending.
	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.postForm(path+"/record-approval", url.Values{"note": {"Confirmed on my return."}, "revision": {requestRevisionFromPage(t, s.get(path))}}), http.StatusSeeOther)
	page = s.get(path)
	mustContain(t, "approver's page after recording", page, `<span class="waiting done">Nothing pending</span>`)
	mustNotContain(t, "approver's page after recording", page, "to record your approval")
}

// The rule holds in every status a verbal pay-out passes through. It promises
// the approver the Record approval step only when they hold approval:approve,
// the same grant the page's button needs; without it the line stays neutral.
// A turn the reader already has keeps its wording; on hold the approver reads
// both steps.
func TestR1UXWaitingOnApprovalToRecordAcrossStatuses(t *testing.T) {
	const approver, requester, other = int64(2), int64(3), int64(4)
	now := time.Now()
	paid := func(status string) store.Request {
		return store.Request{Status: status, ManagerID: approver, ManagerName: "Kavita Rao",
			RequesterID: requester, RequesterName: "Arun Mehta", PaidOnVerbal: true, PaidAmount: 100}
	}
	held := func() store.Request { r := paid("approved"); r.OnHold = true; return r }
	mayApprove := store.NewPermissionSet([]store.Grant{{Resource: "approval", Action: "approve"}}, nil)
	mayNot := store.NewPermissionSet([]store.Grant{{Resource: "request", Action: "view"}}, nil)
	record := Waiting{"Waiting on you to record your approval", "you"}
	neutral := Waiting{Text: "Your approval is still to be recorded"}
	for _, tc := range []struct {
		name   string
		req    store.Request
		viewer int64
		perms  store.PermissionSet
		want   Waiting
	}{
		{"completed, approver", paid("completed"), approver, mayApprove, record},
		{"completed, other", paid("completed"), other, mayApprove, Waiting{Text: "Waiting on Kavita Rao to record their approval"}},
		{"approved, approver", paid("approved"), approver, mayApprove, record},
		{"approved, other", paid("approved"), other, mayApprove, Waiting{Text: "Waiting on Accounts"}},
		{"processing, approver", paid("processing"), approver, mayApprove, record},
		// Without approval:approve the page offers no Record approval button.
		{"completed, approver without approve", paid("completed"), approver, mayNot, neutral},
		{"approved, approver without approve", paid("approved"), approver, mayNot, neutral},
		// On hold the approver reads the requester's step and their own.
		{"on hold, approver", held(), approver, mayApprove, Waiting{"Waiting on Arun Mehta to clarify, and on you to record your approval", "you"}},
		{"on hold, approver without approve", held(), approver, mayNot, Waiting{Text: "Waiting on Arun Mehta to clarify. Your approval is still to be recorded"}},
		{"on hold, other", held(), other, mayApprove, Waiting{Text: "Waiting on Arun Mehta to clarify"}},
		{"on hold, requester", held(), requester, mayApprove, Waiting{"Waiting on you", "you"}},
		// Positive controls: recorded, cancelled, or not paid on verbal.
		{"recorded", func() store.Request { r := paid("completed"); r.ApprovalRecordedAt = &now; return r }(), approver, mayApprove, Waiting{"Nothing pending", "done"}},
		{"cancelled", paid("cancelled"), approver, mayApprove, Waiting{"Cancelled. Nothing can be paid against it", "closed"}},
		{"ordinary completed", store.Request{Status: "completed", ManagerID: approver}, approver, mayApprove, Waiting{"Nothing pending", "done"}},
		// The reader's own turn keeps its wording.
		{"partial review, approver", paid("partial_review"), approver, mayApprove, Waiting{"Waiting on you", "you"}},
	} {
		if got := waitingOn(tc.req, tc.viewer, tc.perms); got != tc.want {
			t.Errorf("%s: waitingOn = %+v, want %+v", tc.name, got, tc.want)
		}
	}
	// A reader with no permissions (nil) is never promised the
	// action.
	if got := waitingOn(paid("completed"), approver, nil); got != neutral {
		t.Errorf("without permissions: waitingOn = %+v, want %+v", got, neutral)
	}
}

// R1-13 (USR-05): a requester without request:cancel has no Request
// cancellation button, so the unpaid lock banner does not mention one.
func TestR1UXLockBannerWithoutCancelPermissionOffersNoCancellation(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("NoCancel")
	requester := s.seedProbeUser("nocancel@example.test", "No Cancel Requester", "RequesterPass123", "Viewer only",
		[]store.Grant{{Resource: "request", Action: "view"}}, []store.ScopeGrant{{Resource: "request", Scope: store.ScopeOwn}})
	id := s.seedApprovedRequest(45, requester.ID, admin.ID, headID, 1200000)
	s.login(requester.Email, "RequesterPass123")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	banner := between(t, page, `<div class="banner locked">`, `</div>
</div>`)
	mustContain(t, "no-cancel lock banner", banner, "Approved requests are locked", "You can no longer edit this.")
	mustNotContain(t, "no-cancel lock banner", banner, "ask for it to be cancelled", "payment freezes", "already been paid")
	mustNotContain(t, "no-cancel action bar", page, fmt.Sprintf(`href="/requests/%d/cancel"`, id))
}

// The approver of a held verbal pay-out reads both steps on the request page.
func TestR1UXHeldVerbalPayoutNamesTheRecordStepForTheApprover(t *testing.T) {
	s := newAppTestServer(t)
	seedSecondApprover(t, s)
	id, _, _ := verbalRecordFixture(t, s, 46, "")
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='approved', on_hold=1, hold_reason='Which site?', processing_by=NULL, processing_at=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "approver's held page", page,
		`<span class="waiting you">Waiting on Arun Mehta to clarify, and on you to record your approval</span>`,
		`data-open="record-approval-sheet"`)
}

// R1-13 (USR-05): the approved-lock banner offers cancellation only when the
// Request cancellation button exists. Once part of it is paid it says why it
// can no longer be cancelled.
func TestR1UXPartlyPaidLockBannerOffersOnlyRealActions(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("PartlyPaid")
	requester := s.seedRequester("partly@example.test", "Partly Requester", "RequesterPass123")
	id := s.seedApprovedRequest(42, requester.ID, admin.ID, headID, 1200000)
	path := fmt.Sprintf("/requests/%d", id)
	cancelLink := fmt.Sprintf(`href="/requests/%d/cancel"`, id)
	s.login(requester.Email, "RequesterPass123")

	// Positive control: unpaid, so the cancellation it offers is there.
	page := s.get(path)
	banner := between(t, page, `<div class="banner locked">`, `</div>
</div>`)
	mustContain(t, "unpaid lock banner", banner, "ask for it to be cancelled")
	mustContain(t, "unpaid action bar", page, cancelLink)

	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'installment')`,
		headID, "2026-11-18", int64(700000), "Acme Landlord", admin.ID, id); err != nil {
		t.Fatal(err)
	}
	page = s.get(path)
	banner = between(t, page, `<div class="banner locked">`, `</div>
</div>`)
	mustContain(t, "partly-paid lock banner", banner, "Approved requests are locked", "Part of it has already been paid, so it can no longer be cancelled.")
	mustNotContain(t, "partly-paid lock banner", banner, "ask for it to be cancelled", "payment freezes")
	mustNotContain(t, "partly-paid action bar", page, cancelLink)
}

// USR-11: the payment-history count agrees with its noun.
func TestR1UXPaymentHistoryCountIsPluralisedProperly(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("OnePayment")
	id := s.seedApprovedRequest(43, admin.ID, admin.ID, headID, 1200000)
	pay := func() {
		if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'installment')`,
			headID, "2026-11-18", int64(100000), "Acme Landlord", admin.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	s.loginAdmin()
	pay()
	page := s.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "one payment", page, "<span>1 linked payment</span>")
	mustNotContain(t, "one payment", page, "1 linked payments")
	pay()
	mustContain(t, "two payments", s.get(fmt.Sprintf("/requests/%d", id)), "<span>2 linked payments</span>")
}

// USR-11: after submitting, the "My requests" button opens the viewer's own
// requests even for someone whose /requests is All requests.
func TestR1UXSubmittedMyRequestsLinkOpensOwnRequests(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Submitted")
	id := s.seedApprovedRequest(44, admin.ID, admin.ID, headID, 1200000)
	s.loginAdmin()
	page := s.get(fmt.Sprintf("/requests/%d/submitted", id))
	mustContain(t, "submitted screen", page, `href="/requests?scope=own">My requests</a>`)
	mustContain(t, "own list", s.get("/requests?scope=own"), "<h1>My requests</h1>")
}

// USR-10: on the edit and returned screens the duplicate-override reason sits
// above the action bar, as it does on the new-request form. It is drawn only
// when it is needed: a save refused as a duplicate of a real earlier invoice.
func TestR1UXDuplicateOverrideSitsAboveTheActions(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("DupOverride")
	managerID := seedSecondApprover(t, s)
	requester := s.seedRequester("dup-override@example.test", "Dup Requester", "RequesterPass123")
	vendorID := s.seedVendor(store.VendorInput{Name: "Dup Override Vendor", VendorType: "company", Status: "active"})
	raise := func(invoice string) int64 {
		t.Helper()
		id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "vendor_invoice",
			ShortTitle: "Dup override", ProjectID: 1, HeadID: headID, Amount: 12345,
			Purpose: "Check the override placement", ManagerID: managerID, VendorID: vendorID, InvoiceNo: invoice, InvoiceDate: "2026-09-26"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	raise("DUP-OVR-1") // the earlier invoice the edit is changed onto
	id := raise("DUP-OVR-2")
	s.login(requester.Email, "RequesterPass123")
	above := func(what, page string) {
		t.Helper()
		reason, bar := strings.Index(page, `id="duplicate-reason"`), strings.LastIndex(page, `<div class="action-bar">`)
		if reason < 0 || bar < 0 || reason > bar {
			t.Errorf("%s: duplicate-override reason at %d, action bar at %d; want the reason first", what, reason, bar)
		}
	}
	editPath := fmt.Sprintf("/requests/%d/edit", id)
	// refusedEdit posts the edit form with the invoice changed onto the
	// earlier one, which the store refuses as a duplicate.
	refusedEdit := func(what string) string {
		t.Helper()
		page := s.get(editPath)
		m := regexp.MustCompile(`name="revision" value="([^"]+)"`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("%s: no revision on the form", what)
		}
		resp := s.postForm(editPath, url.Values{"revision": {m[1]}, "type": {"vendor_invoice"}, "treatment": {"budget"},
			"short_title": {"Dup override"}, "amount": {"123.45"}, "purpose": {"Check the override placement"},
			"vendor_id": {strconvFormat(vendorID)}, "invoice_no": {"DUP-OVR-1"}, "invoice_date": {"2026-09-26"},
			"project_id": {"1"}, "head_id": {strconvFormat(headID)}, "manager_id": {strconvFormat(managerID)}})
		requireStatus(t, resp, http.StatusBadRequest)
		return responseBody(t, resp)
	}

	// Nothing duplicates yet, so the edit screen does not ask for a reason.
	mustNotContain(t, "edit screen without a duplicate", s.get(editPath), `id="duplicate-reason"`)
	above("refused edit screen", refusedEdit("edit"))
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='returned', decision_reason='Fix it' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, "returned screen without a duplicate", s.get(fmt.Sprintf("/requests/%d", id)), `id="duplicate-reason"`)
	above("refused returned screen", refusedEdit("returned"))
	above("new form", s.get("/requests/new?type=vendor_invoice"))
}

// USR-07: the vendor control is required in the browser wherever the server
// requires it, and the server's refusal reads as a sentence.
func TestR1UXVendorIsRequiredOnTheClientAndRefusedInASentence(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("VendorRequired")
	managerID := seedSecondApprover(t, s)
	requester := s.seedRequester("vendor-required@example.test", "Vendor Requester", "RequesterPass123")
	vendorID := s.seedVendor(store.VendorInput{Name: "Vendor Required Co", VendorType: "company", Status: "active"})
	id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "vendor_advance",
		ShortTitle: "Advance", ProjectID: 1, HeadID: headID, Amount: 12345, AdvanceReason: "Mobilisation",
		Purpose: "Vendor advance", ManagerID: managerID, VendorID: vendorID})
	if err != nil {
		t.Fatal(err)
	}

	// The requester has no vendor:view but may search vendor names (R2-4), so
	// every vendor form gives the combobox, and its no-script select is required.
	s.login(requester.Email, "RequesterPass123")
	for _, path := range []string{"/requests/new?type=vendor_invoice", "/requests/new?type=vendor_advance", fmt.Sprintf("/requests/%d/edit", id)} {
		mustContain(t, path, s.get(path), `class="combo-input"`, `<select id="vendor-plain" name="vendor_id" required>`)
	}
	// Positive control: a type without a vendor has no vendor control at all.
	mustNotContain(t, "reimbursement form", s.get("/requests/new?type=reimbursement"), `name="vendor_id"`)

	// The administrator searches the vendor master: the combobox's no-script
	// select is required too. (The combobox's text box is not: without
	// scripting the select beside it is the control that carries the vendor.)
	s.loginAdmin()
	mustContain(t, "admin's vendor invoice form", s.get("/requests/new?type=vendor_invoice"), `<select id="vendor-plain" name="vendor_id" required>`)

	s.login(requester.Email, "RequesterPass123")
	resp := s.postForm("/requests", url.Values{
		"type": {"vendor_advance"}, "treatment": {"budget"}, "project_id": {"1"}, "head_id": {strconvFormat(headID)},
		"short_title": {"No vendor"}, "amount": {"100"}, "purpose": {"Refused for want of a vendor"},
		"advance_reason": {"Mobilisation"}, "manager_id": {strconvFormat(managerID)},
	})
	body := responseBody(t, resp)
	open := `<div class="alert error" role="alert" aria-live="assertive">`
	alert := strings.TrimPrefix(between(t, body, open, `</div>`), open)
	if alert != "Choose a vendor from the vendor master." {
		t.Errorf("refusal banner = %q, want a capitalised sentence", alert)
	}
}

// The error banner's wording: capitalised and closed, never doubled up.
func TestR1UXSentenceClosesAMessageOnce(t *testing.T) {
	for in, want := range map[string]string{
		"choose a vendor from the vendor master": "Choose a vendor from the vendor master.",
		"Already a sentence.":                    "Already a sentence.",
		"is this right?":                         "Is this right?",
		"":                                       "",
		// A message may open with a multi-byte character.
		"₹1.00 is more than the net to transfer": "₹1.00 is more than the net to transfer.",
		"देवेंद्र has already reserved it":       "देवेंद्र has already reserved it.",
		"élan is not a vendor":                   "Élan is not a vendor.",
		// Closing punctuation is read past a closing quote or bracket.
		"wait…":                 "Wait…",
		`name "Foo."`:           `Name "Foo."`,
		"see the note (below.)": "See the note (below.)",
		`name "Foo"`:            `Name "Foo".`,
		"choose one (or both)":  "Choose one (or both).",
	} {
		if got := sentence(in); got != want {
			t.Errorf("sentence(%q) = %q, want %q", in, got, want)
		}
	}
}
