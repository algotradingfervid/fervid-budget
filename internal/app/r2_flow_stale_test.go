package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// r2FlowFixture is a pending reimbursement from a requester to Kavita, who is
// signed in.
type r2FlowFixture struct {
	s         *appTestServer
	requester store.User
	manager   store.User
	in        store.RequestInput
}

func r2FlowSetup(t *testing.T) *r2FlowFixture {
	t.Helper()
	s := newAppTestServer(t)
	_, headID := s.seedHead("Flow stale")
	mgrID := seedSecondApprover(t, s)
	mgr, err := s.st.UserByID(s.ctx, mgrID)
	if err != nil {
		t.Fatal(err)
	}
	requester := s.seedRequester("flow-stale@example.test", "Riya Requester", "RequesterPass123")
	in := store.RequestInput{Treatment: "budget", Type: "reimbursement", ShortTitle: "Office rent", ProjectID: 1, HeadID: headID,
		Amount: 650000, Purpose: "Rent for November", ManagerID: mgrID, ExpenseDate: "2026-09-26"}
	return &r2FlowFixture{s: s, requester: requester, manager: mgr, in: in}
}

func (f *r2FlowFixture) raise(t *testing.T) int64 {
	t.Helper()
	id, err := f.s.st.CreateRequest(f.s.ctx, f.requester, f.in)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// edit is the requester changing the purpose and amount underneath an open page.
func (f *r2FlowFixture) edit(t *testing.T, id int64) {
	t.Helper()
	in := f.in
	in.Purpose, in.Amount = "Rent for November per the new lease", 695000
	if err := f.s.st.UpdateRequest(f.s.ctx, f.requester, id, in); err != nil {
		t.Fatal(err)
	}
}

// r2FlowTextarea is the text of the textarea with id in page.
func r2FlowTextarea(page, id string) string {
	m := regexp.MustCompile(`(?s)<textarea id="` + id + `"[^>]*>(.*?)</textarea>`).FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return html.UnescapeString(m[1])
}

// r2FlowSheetOpen reports whether the overlay with id is drawn open.
func r2FlowSheetOpen(page, id string) bool {
	return strings.Contains(page, `id="`+id+`" data-open-on-load`)
}

// USR-02: Reject or Return on a request the requester changed meanwhile comes
// back on the request page, with the typed reason kept, what changed listed,
// and the current revision, so pressing it again goes through.
func TestR2FlowStaleReturnAndRejectKeepTheReason(t *testing.T) {
	f := r2FlowSetup(t)
	f.s.login("kavita@example.test", "ApproverPass123")
	long := "This invoice duplicates last month and the rate is wrong; please talk to facilities before raising again."
	for _, c := range []struct{ verb, field, sheet, textarea, want string }{
		{"reject", "reason", "reject-sheet", "rj-reason", "rejected"},
		{"return", "comment", "return-sheet", "rt-reason", "returned"},
	} {
		id := f.raise(t)
		seen := requestRevisionFromPage(t, f.s.get(fmt.Sprintf("/requests/%d", id)))
		f.edit(t, id)
		resp := f.s.postForm(fmt.Sprintf("/requests/%d/%s", id, c.verb), url.Values{c.field: {long}, "revision": {seen}})
		requireStatus(t, resp, http.StatusBadRequest)
		body := responseBody(t, resp)
		if got := r2FlowTextarea(body, c.textarea); got != long {
			t.Fatalf("%s: the typed reason was lost; textarea holds %q", c.verb, got)
		}
		if r2FlowSheetOpen(body, c.sheet) {
			t.Fatalf("%s: the sheet opened over the list of changes", c.verb)
		}
		mustContain(t, c.verb, html.UnescapeString(body), "What changed since you opened it", "Rent for November per the new lease")
		if got, _ := f.s.st.Request(f.s.ctx, id); got.Status != "pending" {
			t.Fatalf("%s: a stale decision changed the status to %q", c.verb, got.Status)
		}
		// Pressing it again from the redrawn page goes through.
		resp = f.s.postForm(fmt.Sprintf("/requests/%d/%s", id, c.verb), url.Values{c.field: {long}, "revision": {requestRevisionFromPage(t, body)}})
		requireStatus(t, resp, http.StatusSeeOther)
		if got, _ := f.s.st.Request(f.s.ctx, id); got.Status != c.want {
			t.Fatalf("%s from the redrawn page left status %q", c.verb, got.Status)
		}
	}
}

// A refusal that is not about a stale page opens the sheet again with what
// was typed and the reason on it.
func TestR2FlowRefusedRejectReopensTheSheet(t *testing.T) {
	f := r2FlowSetup(t)
	f.s.login("kavita@example.test", "ApproverPass123")
	id := f.raise(t)
	page := f.s.get(fmt.Sprintf("/requests/%d", id))
	tooLong := strings.Repeat("x", store.MaxReasonRunes+1)
	resp := f.s.postForm(fmt.Sprintf("/requests/%d/reject", id), url.Values{"reason": {tooLong}, "revision": {requestRevisionFromPage(t, page)}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	if !r2FlowSheetOpen(body, "reject-sheet") || r2FlowTextarea(body, "rj-reason") != tooLong {
		t.Fatal("a refused reject did not reopen its sheet with the typed reason")
	}
	mustContain(t, "refused reject", body, `class="field-error-message" role="alert"`)
	// Review m3: the refusal is said once, inside the open sheet, not also in
	// the page banner behind it.
	if n := strings.Count(strings.ToLower(body), "2000 characters"); n != 1 {
		t.Fatalf("the refusal appears %d times, want once inside the sheet", n)
	}
	mustNotContain(t, "refused reject", body, `<div class="alert error"`)
}

// USR-03, ruling R2-17: a comment does not make an open page stale.
func TestR2FlowCommentsDoNotStaleOpenForms(t *testing.T) {
	f := r2FlowSetup(t)
	// The approver's page survives the requester's comment.
	id := f.raise(t)
	f.s.login("kavita@example.test", "ApproverPass123")
	seen := requestRevisionFromPage(t, f.s.get(fmt.Sprintf("/requests/%d", id)))
	if _, err := f.s.st.AddRequestComment(f.s.ctx, f.requester, id, "Attaching the signed copy tomorrow."); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, f.s.postForm(fmt.Sprintf("/requests/%d/reject", id), url.Values{"reason": {"Wrong rate"}, "revision": {seen}}), http.StatusSeeOther)

	// The requester's edit form survives the approver's comment.
	id = f.raise(t)
	f.s.login("flow-stale@example.test", "RequesterPass123")
	path := fmt.Sprintf("/requests/%d/edit", id)
	seen = requestRevisionFromPage(t, f.s.get(path))
	if _, err := f.s.st.AddRequestComment(f.s.ctx, f.manager, id, "Also please add the lease number."); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"revision": {seen}, "type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Office rent"},
		"project_id": {"1"}, "head_id": {strconvFormat(f.in.HeadID)}, "amount": {"6950"}, "purpose": {"Corrected: rent per the new lease"},
		"expense_date": {"2026-09-26"}, "manager_id": {strconvFormat(f.in.ManagerID)}}
	requireStatus(t, f.s.postForm(path, form), http.StatusSeeOther)
	if got, _ := f.s.st.Request(f.s.ctx, id); got.Amount != 695000 {
		t.Fatalf("the edit was not saved: amount %d", got.Amount)
	}
}

// Review MAJOR 3: a stale edit form shows what somebody else changed as it is
// now, with what the requester's form said beside it, and keeps the fields
// only the requester changed as typed. Saving it again keeps the new approver.
func TestR2FlowStaleEditKeepsOthersChanges(t *testing.T) {
	f := r2FlowSetup(t)
	m2 := seedThirdApprover(t, f.s)
	id := f.raise(t)
	f.s.login("flow-stale@example.test", "RequesterPass123")
	path := fmt.Sprintf("/requests/%d/edit", id)
	seen := requestRevisionFromPage(t, f.s.get(path))
	admin := f.s.admin()
	if err := f.s.st.ReassignRequest(f.s.ctx, admin, id, m2, "Kavita is on leave", true); err != nil {
		t.Fatal(err)
	}
	typedPurpose := "Corrected: rent per the new lease"
	form := url.Values{"revision": {seen}, "type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Office rent"},
		"project_id": {"1"}, "head_id": {strconvFormat(f.in.HeadID)}, "amount": {"6950"}, "purpose": {typedPurpose},
		"expense_date": {"2026-09-26"}, "manager_id": {strconvFormat(f.in.ManagerID)}}
	resp := f.s.postForm(path, form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "stale edit", body, fmt.Sprintf(`<option value="%d" selected>`, m2), "You typed: Kavita Rao", typedPurpose, `value="6950"`)
	mustNotContain(t, "stale edit", body, fmt.Sprintf(`<option value="%d" selected>`, f.in.ManagerID), "You typed: "+typedPurpose)

	// Saving the redrawn form, as the browser would send it, keeps Rakesh.
	form.Set("revision", requestRevisionFromPage(t, body))
	form.Set("manager_id", strconvFormat(m2))
	requireStatus(t, f.s.postForm(path, form), http.StatusSeeOther)
	got, _ := f.s.st.Request(f.s.ctx, id)
	if got.ManagerID != m2 || got.Purpose != typedPurpose || got.Amount != 695000 {
		t.Fatalf("after the second save: manager %d (want %d), purpose %q, amount %d", got.ManagerID, m2, got.Purpose, got.Amount)
	}
}

// Re-check minor: a vendor changed since the form was drawn (in another tab)
// comes back as the vendor now, by name and id, with the form's vendor named
// beside it.
func TestR2FlowStaleEditCarriesTheCurrentVendor(t *testing.T) {
	f := r2FlowSetup(t)
	alpha := f.s.seedVendor(store.VendorInput{Name: "Alpha Traders", VendorType: "company", Status: "active"})
	beta := f.s.seedVendor(store.VendorInput{Name: "Beta Supplies", VendorType: "company", Status: "active"})
	in := f.in
	in.Type, in.VendorID, in.InvoiceNo, in.InvoiceDate, in.ExpenseDate = "vendor_invoice", alpha, "INV-1", "2026-09-20", ""
	id, err := f.s.st.CreateRequest(f.s.ctx, f.requester, in)
	if err != nil {
		t.Fatal(err)
	}
	f.s.login("flow-stale@example.test", "RequesterPass123")
	path := fmt.Sprintf("/requests/%d/edit", id)
	seen := requestRevisionFromPage(t, f.s.get(path))
	other := in
	other.VendorID = beta
	if err := f.s.st.UpdateRequest(f.s.ctx, f.requester, id, other); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"revision": {seen}, "type": {"vendor_invoice"}, "treatment": {"budget"}, "short_title": {"Office rent"},
		"project_id": {"1"}, "head_id": {strconvFormat(f.in.HeadID)}, "amount": {"6500"}, "purpose": {"Rent, corrected"},
		"vendor_id": {strconvFormat(alpha)}, "q": {"Alpha Traders"}, "invoice_no": {"INV-1"}, "invoice_date": {"2026-09-20"},
		"manager_id": {strconvFormat(f.in.ManagerID)}}
	resp := f.s.postForm(path, form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "stale vendor", body, `id="vendor" name="q"`, `value="Beta Supplies"`,
		fmt.Sprintf(`id="vendor-id" data-combo-value value="%d"`, beta), "You typed: Alpha Traders")
}

// r2FlowApproveSheet is the approve sheet's markup in page.
func r2FlowApproveSheet(t *testing.T, page string) string {
	t.Helper()
	i := strings.Index(page, `id="approve-sheet"`)
	if i < 0 {
		t.Fatal("no approve sheet")
	}
	return page[i : i+strings.Index(page[i:], "</form>")]
}

// Review MAJOR 2: a stale approve comes back with the amount asked for now in
// the sheet, not the stale typed one, its words agreeing, and says it changed.
func TestR2FlowStaleApprovePrefillsTheCurrentAmount(t *testing.T) {
	f := r2FlowSetup(t)
	f.in.Amount = 1000000
	id := f.raise(t)
	f.s.login("kavita@example.test", "ApproverPass123")
	seen := requestRevisionFromPage(t, f.s.get(fmt.Sprintf("/requests/%d", id)))
	in := f.in
	in.Amount = 5000000
	if err := f.s.st.UpdateRequest(f.s.ctx, f.requester, id, in); err != nil {
		t.Fatal(err)
	}
	resp := f.s.postForm(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"10,000.00"}, "note": {"ok"}, "revision": {seen}})
	requireStatus(t, resp, http.StatusBadRequest)
	sheet := r2FlowApproveSheet(t, responseBody(t, resp))
	mustContain(t, "stale approve sheet", html.UnescapeString(sheet), `value="`+amountValue(5000000)+`"`,
		money.InWords(5000000), "The amount asked for changed since you opened this")
	mustNotContain(t, "stale approve sheet", sheet, `value="10,000.00"`)
	if got, _ := f.s.st.Request(f.s.ctx, id); got.Status != "pending" {
		t.Fatalf("a stale approve changed the status to %q", got.Status)
	}
}

// Re-check B: when the amount did not change, a stale approve keeps the
// partial amount the approver typed.
func TestR2FlowStaleApproveKeepsATypedPartialAmount(t *testing.T) {
	f := r2FlowSetup(t)
	f.in.Amount = 1000000
	id := f.raise(t)
	f.s.login("kavita@example.test", "ApproverPass123")
	seen := requestRevisionFromPage(t, f.s.get(fmt.Sprintf("/requests/%d", id)))
	in := f.in
	in.Purpose = "Rent for November per the new lease"
	if err := f.s.st.UpdateRequest(f.s.ctx, f.requester, id, in); err != nil {
		t.Fatal(err)
	}
	resp := f.s.postForm(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"5,000.00"}, "revision": {seen}})
	requireStatus(t, resp, http.StatusBadRequest)
	sheet := r2FlowApproveSheet(t, responseBody(t, resp))
	mustContain(t, "stale approve sheet", sheet, `value="5,000.00"`)
	mustNotContain(t, "stale approve sheet", sheet, "The amount asked for changed")
}

// Positive control: an unreadable amount keeps what was typed.
func TestR2FlowRefusedApproveKeepsTheTypedAmount(t *testing.T) {
	f := r2FlowSetup(t)
	id := f.raise(t)
	f.s.login("kavita@example.test", "ApproverPass123")
	seen := requestRevisionFromPage(t, f.s.get(fmt.Sprintf("/requests/%d", id)))
	resp := f.s.postForm(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"12.345"}, "revision": {seen}})
	requireStatus(t, resp, http.StatusBadRequest)
	sheet := r2FlowApproveSheet(t, responseBody(t, resp))
	mustContain(t, "refused approve sheet", sheet, `value="12.345"`)
	mustNotContain(t, "refused approve sheet", sheet, "The amount asked for changed")
}
