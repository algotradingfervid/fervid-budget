package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/notify"
)

// Leak-fix group "forms" (d-L01, d-L02, d-L07, d-L08): a form never drops a
// stored value the requester did not change, Re-raise is offered only when it
// can work, and adding a vendor from the request form comes back to it.

// lfformsEditForm is the reimbursement edit form as the browser posts it.
func lfformsEditForm(t *testing.T, p reqflowParty, id, managerID int64, amount string) url.Values {
	t.Helper()
	return url.Values{
		"type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Site visit"}, "amount": {amount},
		"purpose": {"Site visit"}, "expense_date": {time.Now().AddDate(0, 0, -1).Format(time.DateOnly)},
		"project_id": {strconvFormat(projectOf(t, p.s, p.head))}, "head_id": {strconvFormat(p.head)},
		"manager_id": {strconvFormat(managerID)}, "revision": {decidedRevision(t, p.s, id)},
	}
}

// d-L01: the edit form keeps the stored approver who can no longer approve,
// marked, and the save is refused naming them until another is chosen. The
// request stays with them everywhere else: its page, the other approver's
// notices and the history are untouched by the refused save.
func TestLfformsEditKeepsAnApproverWhoCanNoLongerApprove(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	if _, err := p.s.st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, p.kavita); err != nil {
		t.Fatal(err)
	}
	p.asRita()
	form := html.UnescapeString(p.s.get(fmt.Sprintf("/requests/%d/edit", id)))
	mustContain(t, "edit form", form,
		fmt.Sprintf(`<option value="%d" selected data-follows-name="your approver">Kavita Rao — can no longer approve</option>`, p.kavita),
		"Save and notify your approver")
	mustNotContain(t, "edit form", form, fmt.Sprintf(`<option value="%d" selected>`, p.rakesh))
	audits := p.s.countAudit("payment_request", id)

	resp := p.s.postForm(fmt.Sprintf("/requests/%d/edit", id), lfformsEditForm(t, p, id, p.kavita, "600"))
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "refused edit", body, "Kavita Rao can no longer approve. Choose another approver.",
		fmt.Sprintf(`<option value="%d" selected data-follows-name="your approver">Kavita Rao — can no longer approve</option>`, p.kavita))
	req, err := p.s.st.Request(p.s.ctx, id)
	if err != nil || req.ManagerID != p.kavita || req.Amount != 50000 {
		t.Fatalf("after the refused save: manager %d amount %d (%v), want Kavita and 50000 unchanged", req.ManagerID, req.Amount, err)
	}
	// Other surfaces: no history row, no notice to anybody, and the page
	// still says who it waits on.
	if n := p.s.countAudit("payment_request", id); n != audits {
		t.Fatalf("the refused save wrote %d audit rows", n-audits)
	}
	if n := reqflowNotices(t, p.s, p.rakesh, notify.EventRequestEdited, id); n != 0 {
		t.Fatalf("Rakesh got %d edited notices from a refused save", n)
	}
	mustContain(t, "request page", p.s.get(fmt.Sprintf("/requests/%d", id)), "Waiting on Kavita Rao (inactive)")

	// Choosing another approver saves and moves it to them.
	requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/edit", id), lfformsEditForm(t, p, id, p.rakesh, "600")), http.StatusSeeOther)
	if req, err := p.s.st.Request(p.s.ctx, id); err != nil || req.ManagerID != p.rakesh || req.Amount != 60000 {
		t.Fatalf("after choosing Rakesh: manager %d amount %d (%v)", req.ManagerID, req.Amount, err)
	}
	if n := reqflowNotices(t, p.s, p.rakesh, notify.EventRequestEdited, id); n != 1 {
		t.Fatalf("Rakesh got %d edited notices, want 1", n)
	}
}

// d-L01, with approver choice off: the request goes to the default approver,
// as the returned screen does (V-req-18), and the form says so.
func TestLfformsEditWithChoiceOffSendsToTheDefaultApprover(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	if _, err := p.s.st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, p.kavita); err != nil {
		t.Fatal(err)
	}
	if _, err := p.s.st.DB().Exec(`UPDATE users SET default_approver_id=? WHERE id=?`, p.rakesh, p.rita.ID); err != nil {
		t.Fatal(err)
	}
	if err := p.s.st.SetAppSetting(p.s.ctx, p.s.admin(), "allow_approver_choice", "0"); err != nil {
		t.Fatal(err)
	}
	p.asRita()
	form := html.UnescapeString(p.s.get(fmt.Sprintf("/requests/%d/edit", id)))
	mustContain(t, "edit form", form, fmt.Sprintf(`<input type="hidden" name="manager_id" value="%d">`, p.rakesh),
		"Kavita Rao can no longer approve, so saving sends it to your default approver, Rakesh Iyer.")
	requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/edit", id), lfformsEditForm(t, p, id, p.rakesh, "500")), http.StatusSeeOther)
	if req, err := p.s.st.Request(p.s.ctx, id); err != nil || req.ManagerID != p.rakesh {
		t.Fatalf("manager %d (%v), want Rakesh", req.ManagerID, err)
	}
}

// lfformsDeposit seeds Rita's pending EMD deposit charged to the head's project.
func lfformsDeposit(t *testing.T, p reqflowParty, seq int, status string) int64 {
	t.Helper()
	return p.s.insertRequest(t, map[string]any{
		"number": requestNumber(seq), "status": status, "treatment": "recoverable", "type": "recoverable",
		"recoverable_category": "emd", "recoverable_category_id": categoryIDByCode(t, p.s, "emd"),
		"project_id": projectOf(t, p.s, p.head), "amount": int64(4000000), "purpose": "Tender deposit", "short_title": "Metro EMD",
		"vendor_payee": "Metro Rail Corp", "expected_return_date": r4TextReturnDate, "repayment_notes": "Refundable on award",
		"needed_by":    time.Now().AddDate(0, 0, 7).Format(time.DateOnly),
		"requester_id": p.rita.ID, "manager_id": p.kavita, "submitted_at": sqlNow, "decision_reason": "No",
	})
}

// d-L02: a retired category stays shown and selected on the deposit's edit
// form (and through the htmx field swap); saving with it is refused naming
// it, and a rejected one is not offered for re-raise.
func TestLfformsRetiredCategoryIsShownAndRefusedByName(t *testing.T) {
	p := newReqflowParty(t)
	id := lfformsDeposit(t, p, 1, "pending")
	if _, err := p.s.st.DB().Exec(`UPDATE recoverable_categories SET active=0 WHERE code='emd'`); err != nil {
		t.Fatal(err)
	}
	p.asRita()
	form := html.UnescapeString(p.s.get(fmt.Sprintf("/requests/%d/edit", id)))
	mustContain(t, "edit form", form, `<option value="emd" selected>EMD (retired)</option>`)
	mustNotContain(t, "edit form", form, `<option value="" selected>Choose a category</option>`)
	fields := html.UnescapeString(p.s.get(fmt.Sprintf("/requests/new/fields?type=recoverable&treatment=recoverable&recoverable_category=emd&project_id=%d", projectOf(t, p.s, p.head))))
	mustContain(t, "field swap", fields, `<option value="emd" selected>EMD (retired)</option>`)

	resp := p.s.postForm(fmt.Sprintf("/requests/%d/edit", id), url.Values{
		"type": {"recoverable"}, "treatment": {"recoverable"}, "recoverable_category": {"emd"},
		"short_title": {"Metro EMD"}, "amount": {"41000"}, "purpose": {"Tender deposit"},
		"needed_by":  {time.Now().AddDate(0, 0, 7).Format(time.DateOnly)},
		"project_id": {strconvFormat(projectOf(t, p.s, p.head))}, "vendor_payee": {"Metro Rail Corp"},
		"expected_return_date": {r4TextReturnDate}, "repayment_notes": {"Refundable on award"},
		"manager_id": {strconvFormat(p.kavita)}, "revision": {decidedRevision(t, p.s, id)},
	})
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "refused edit", body, "EMD has been retired. Choose another category.", `<option value="emd" selected>EMD (retired)</option>`)
	if req, err := p.s.st.Request(p.s.ctx, id); err != nil || req.Amount != 4000000 || req.RecoverableCategory != "emd" {
		t.Fatalf("after the refused save: amount %d category %q (%v)", req.Amount, req.RecoverableCategory, err)
	}

	// Another surface: a rejected deposit in the retired category says why
	// it cannot be re-raised instead of offering a button that fails.
	rejected := lfformsDeposit(t, p, 2, "rejected")
	page := html.UnescapeString(p.s.get(fmt.Sprintf("/requests/%d", rejected)))
	mustContain(t, "rejected deposit", page, "Its category EMD has been retired. Raise a new request in another category.")
	mustNotContain(t, "rejected deposit", page, `id="reraise-form"`)
}

// d-L07: Re-raise is hidden while the vendor is inactive, with a line saying
// why; a re-raise posted anyway is refused with the same sentence. Once the
// vendor is reactivated it is offered again and works.
func TestLfformsReraiseHiddenWhileTheVendorIsInactive(t *testing.T) {
	p := newReqflowParty(t)
	if _, err := p.s.st.DB().Exec(`INSERT INTO vendors(name,status) VALUES('Bolt Logistics','active')`); err != nil {
		t.Fatal(err)
	}
	id := p.s.insertRequest(t, map[string]any{
		"number": requestNumber(1), "status": "rejected", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, p.s, p.head), "head_id": p.head, "amount": int64(250000),
		"vendor_id": sqlExpr("(SELECT id FROM vendors WHERE name='Bolt Logistics')"),
		"purpose":   "Freight", "short_title": "Freight", "invoice_no": "BL-1", "invoice_date": "2026-07-01",
		"requester_id": p.rita.ID, "manager_id": p.kavita, "submitted_at": sqlNow, "decision_reason": "No",
	})
	if _, err := p.s.st.DB().Exec(`UPDATE vendors SET status='inactive' WHERE name='Bolt Logistics'`); err != nil {
		t.Fatal(err)
	}
	p.asRita()
	page := html.UnescapeString(p.s.get(fmt.Sprintf("/requests/%d", id)))
	mustContain(t, "rejected page", page, "Its vendor Bolt Logistics is inactive. Reactivate the vendor to re-raise.")
	mustNotContain(t, "rejected page", page, `id="reraise-form"`, "Raise it again")

	resp := p.s.postForm(fmt.Sprintf("/requests/%d/reraise", id), url.Values{})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "posted re-raise", html.UnescapeString(responseBody(t, resp)), "Its vendor Bolt Logistics is inactive. Reactivate the vendor to re-raise.")
	var copies int
	if err := p.s.st.DB().QueryRow(`SELECT COUNT(*) FROM payment_requests WHERE reraised_from_id=?`, id).Scan(&copies); err != nil || copies != 0 {
		t.Fatalf("copies = %d (%v), want none", copies, err)
	}

	if _, err := p.s.st.DB().Exec(`UPDATE vendors SET status='active' WHERE name='Bolt Logistics'`); err != nil {
		t.Fatal(err)
	}
	page = html.UnescapeString(p.s.get(fmt.Sprintf("/requests/%d", id)))
	mustContain(t, "after reactivation", page, `id="reraise-form"`)
	mustNotContain(t, "after reactivation", page, "Reactivate the vendor to re-raise.")
	requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/reraise", id), url.Values{}), http.StatusSeeOther)
}

// d-L08: "+ Add a new vendor" carries the typed name and the form it came
// from; saving the vendor returns there with it selected. A return address
// that is not a request form is ignored.
func TestLfformsAddVendorFromTheRequestFormComesBack(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	// The combobox row names the typed text and the form the search ran on.
	req, err := http.NewRequest(http.MethodGet, s.server.URL+"/vendors/search?q=Zeta+%26+Co", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Current-URL", s.server.URL+"/requests/new?type=vendor_invoice")
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "combo options", responseBody(t, resp),
		`href="/vendors/new?name=Zeta&#43;%26&#43;Co&amp;return=%2Frequests%2Fnew%3Ftype%3Dvendor_invoice"`)

	form := html.UnescapeString(s.get("/vendors/new?name=Zeta%20%26%20Co&return=%2Frequests%2Fnew%3Ftype%3Dvendor_invoice"))
	mustContain(t, "vendor form", form, `name="name"`, `value="Zeta & Co"`,
		`<input type="hidden" name="return" value="/requests/new?type=vendor_invoice">`, `href="/requests/new?type=vendor_invoice&restore=1"`, "Back to the request", "Save and return to the request")

	resp = s.postForm("/vendors", url.Values{"name": {"Zeta & Co"}, "vendor_type": {"company"}, "status": {"active"},
		"return": {"/requests/new?type=vendor_invoice"}})
	requireStatus(t, resp, http.StatusSeeOther)
	var vendorID int64
	if err := s.st.DB().QueryRow(`SELECT id FROM vendors WHERE name='Zeta & Co'`).Scan(&vendorID); err != nil {
		t.Fatal(err)
	}
	back := resp.Header.Get("Location")
	if want := fmt.Sprintf("/requests/new?type=vendor_invoice&vendor_id=%d", vendorID); back != want {
		t.Fatalf("Location = %q, want %q", back, want)
	}
	// Another surface: the request form it returns to has the vendor chosen
	// and asks the page to restore the rest; no request was created.
	page := html.UnescapeString(s.get(back))
	mustContain(t, "request form", page, fmt.Sprintf(`name="vendor_id" id="vendor-id" data-combo-value value="%d"`, vendorID),
		`value="Zeta & Co"`, `data-restore-draft`)
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM payment_requests`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("payment_requests = %d (%v), want none until submit", n, err)
	}

	for _, bad := range []string{"//evil.example/x", "https://evil.example/requests/new", "/vendors", "/requests/new/../../admin", "/requests/12/edit/x"} {
		resp := s.postForm("/vendors", url.Values{"name": {"Other " + strings.Trim(bad, "/:.")}, "vendor_type": {"company"}, "status": {"active"}, "return": {bad}})
		requireStatus(t, resp, http.StatusSeeOther)
		if loc := resp.Header.Get("Location"); !strings.HasPrefix(loc, "/vendors/") {
			t.Fatalf("return %q led to %q, want the vendor page", bad, loc)
		}
	}
}

// d-L08: only a request form is a return address, rebuilt from its parts.
func TestLfformsVendorReturnPathAcceptsOnlyRequestForms(t *testing.T) {
	for raw, want := range map[string]string{
		"/requests/new?type=vendor_invoice":                      "/requests/new?type=vendor_invoice",
		"/requests/new?type=vendor_advance&vendor_q=x":           "/requests/new?type=vendor_advance",
		"http://lf.localhost:1/requests/new?type=vendor_invoice": "/requests/new?type=vendor_invoice",
		"/requests/42/edit":                                      "/requests/42/edit",
		"/requests/42/edit?vendor_id=9":                          "/requests/42/edit",
		"/requests/new?type=reimbursement":                       "",
		"/requests/0/edit":                                       "",
		"//evil.example/requests/42/edit":                        "",
		"/requests/42/edit/../../../admin":                       "",
		"javascript:alert(1)":                                    "",
		"":                                                       "",
	} {
		if got := vendorReturnPath(raw); got != want {
			t.Errorf("vendorReturnPath(%q) = %q, want %q", raw, got, want)
		}
	}
}
