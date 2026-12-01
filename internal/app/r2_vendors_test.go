package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r2VendorsSeedMany writes n active vendors named "<prefix> NNNN" straight to
// SQLite, so a test can push the list past its page size quickly.
func r2VendorsSeedMany(t *testing.T, s *appTestServer, prefix string, n int) {
	t.Helper()
	for i := range n {
		if _, err := s.st.DB().Exec(`INSERT INTO vendors(name,vendor_type,status) VALUES(?,'company','active')`,
			fmt.Sprintf("%s %04d", prefix, i)); err != nil {
			t.Fatal(err)
		}
	}
}

// r2VendorsFooter is the vendor list's <tfoot>.
func r2VendorsFooter(t *testing.T, body string) string {
	t.Helper()
	return between(t, body, "<tfoot>", "</tfoot>")
}

// QUA-04 / ADM-03: the footer totals every vendor the filter matches, not the
// rows on the page, and the list pages instead of stopping at 300.
func TestR2VendorsListFooterTotalsEveryMatchingVendor(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("R2 vendors")
	r2VendorsSeedMany(t, s, "Alpha Supplies", 302)
	// Two open requests against vendors that sort after every "Alpha" row, so
	// they are never on the first page.
	s.seedVendorRequest(1, admin.ID, admin.ID, headID, 150000, "Zenith Traders")
	s.seedVendorRequest(2, admin.ID, admin.ID, headID, 250000, "Zulu Works")
	s.loginAdmin()

	page := responseBody(t, s.request("GET", "/vendors", nil, ""))
	foot := r2VendorsFooter(t, page)
	mustContain(t, "footer over the whole filter", foot, "of 304", `data-label="Open">2<`)
	if rows := strings.Count(page, `data-label="Open requests"`); rows >= 304 {
		t.Fatalf("the first page drew %d rows; it must page", rows)
	}
	mustContain(t, "paging", page, "Next")
	if strings.Contains(page, "Zenith Traders") {
		t.Fatal("Zenith Traders is on the first page; the test needs it beyond the page")
	}

	// The last page holds the two vendors, and its footer is the same.
	last := responseBody(t, s.request("GET", "/vendors?offset=300", nil, ""))
	mustContain(t, "last page", last, "Zenith Traders", "Zulu Works", "Previous")
	mustContain(t, "last page footer", r2VendorsFooter(t, last), "of 304", `data-label="Open">2<`)

	// Positive control: a filter narrows the totals to what it matches.
	zen := responseBody(t, s.request("GET", "/vendors?q=zenith", nil, ""))
	foot = r2VendorsFooter(t, zen)
	mustContain(t, "filtered footer", foot, "1 shown of 1", `data-label="Open">1<`)
	mustNotContain(t, "filtered page", zen, "Next")
}

// QUA-05: a reader who may not see the columns sees "Restricted" in the footer
// too, not ₹0.00 and 0.
func TestR2VendorsFooterIsRestrictedLikeItsColumns(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("R2 restricted")
	s.seedVendorRequest(1, admin.ID, admin.ID, headID, 150000, "Zenith Traders")
	s.seedUserWithGrants("vendor-viewer@example.test", "ViewerPass1234", "Vendor Viewer",
		[]store.Grant{{Resource: "vendor", Action: "view"}})
	viewer := newAppTestClient(t, s)
	viewer.login("vendor-viewer@example.test", "ViewerPass1234")
	foot := r2VendorsFooter(t, responseBody(t, viewer.request("GET", "/vendors", nil, "")))
	mustNotContain(t, "restricted footer", foot, "₹0.00", `data-label="Open">0<`)
	if strings.Count(foot, "Restricted") != 2 {
		t.Fatalf("the footer must say Restricted under both restricted columns: %s", foot)
	}

	// Positive control: the admin sees the real totals.
	s.loginAdmin()
	foot = r2VendorsFooter(t, responseBody(t, s.request("GET", "/vendors", nil, "")))
	mustContain(t, "admin footer", foot, `data-label="Open">1<`)
	mustNotContain(t, "admin footer", foot, "Restricted")
}

// USR-01 / R2-4: a requester (request:create, no vendor:view) can search every
// active vendor and gets the id and name only.
func TestR2VendorsRequesterCanSearchEveryActiveVendor(t *testing.T) {
	s := newAppTestServer(t)
	r2VendorsSeedMany(t, s, "Alpha Supplies", 601)
	s.seedVendor(store.VendorInput{Name: "Zenith Traders", VendorType: "company", Status: "active",
		GSTIN: "29AABCS1429B1ZQ", City: "Hosur"})
	s.seedVendor(store.VendorInput{Name: "Zenith Retired", VendorType: "company", Status: "inactive"})
	s.seedRequester("req@example.test", "Riya Requester", "RequesterPass123")
	req := newAppTestClient(t, s)
	req.login("req@example.test", "RequesterPass123")

	resp := req.htmxGet("/vendors/search?q=zenith")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "requester search", body, "Zenith Traders", `data-id="`)
	mustNotContain(t, "requester search (names only, active only)", body,
		"29AABCS1429B1ZQ", "Hosur", "Zenith Retired", "Add a new vendor", `href="/vendors/`)
	// Matching is on the name only, so the GSTIN and city are not searchable either.
	mustNotContain(t, "search by GSTIN", responseBody(t, req.htmxGet("/vendors/search?q=29AABCS")), "Zenith Traders")

	// The form uses the search for everyone.
	form := responseBody(t, req.request("GET", "/requests/new?type=vendor_invoice", nil, ""))
	mustContain(t, "requester form", form, `class="combo-input"`, `hx-get="/vendors/search"`)
	// Without JavaScript, a GET search box narrows the select to every match.
	plain := responseBody(t, req.request("GET", "/requests/new?type=vendor_invoice&vendor_q=zenith", nil, ""))
	noscript := between(t, plain, `<select id="vendor-plain"`, "</select>")
	mustContain(t, "no-JS select after a search", noscript, ">Zenith Traders</option>")
	mustNotContain(t, "no-JS select after a search", noscript, "Alpha Supplies", "Zenith Retired")
	mustContain(t, "no-JS search box", plain, `name="vendor_q"`, `value="zenith"`)

	// Positive control: someone with no vendor or create permission is still refused.
	s.seedUserWithGrants("viewer@example.test", "ViewerPass1234", "Request Viewer",
		[]store.Grant{{Resource: "request", Action: "view"}})
	viewer := newAppTestClient(t, s)
	viewer.login("viewer@example.test", "ViewerPass1234")
	requireStatus(t, viewer.htmxGet("/vendors/search?q=zenith"), http.StatusForbidden)
	// And a vendor:view holder still gets the full picker row.
	s.loginAdmin()
	mustContain(t, "admin search", responseBody(t, s.htmxGet("/vendors/search?q=zenith")), "29AABCS1429B1ZQ", "Hosur")
}

// A refused form keeps the chosen vendor in the no-JS select even when it is
// not among the first names listed.
func TestR2VendorsNoScriptSelectKeepsTheChosenVendor(t *testing.T) {
	s := newAppTestServer(t)
	r2VendorsSeedMany(t, s, "Alpha Supplies", 601)
	id := s.seedVendor(store.VendorInput{Name: "Zenith Traders", VendorType: "company", Status: "active"})
	s.seedRequester("req@example.test", "Riya Requester", "RequesterPass123")
	req := newAppTestClient(t, s)
	req.login("req@example.test", "RequesterPass123")
	resp := req.postForm("/requests", url.Values{"type": {"vendor_invoice"}, "vendor_id": {fmt.Sprint(id)}})
	body := responseBody(t, resp)
	noscript := between(t, body, `<select id="vendor-plain"`, "</select>")
	mustContain(t, "refused form", noscript, fmt.Sprintf(`<option value="%d" selected>Zenith Traders</option>`, id))
}

// ADM-08 / R2-19: deactivating a vendor asks for confirmation and counts its
// open requests; nothing changes until it is confirmed.
func TestR2VendorsDeactivationAsksForConfirmation(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("R2 deactivate")
	_, vendorID := s.seedVendorRequest(1, admin.ID, admin.ID, headID, 150000, "Zeta Supplies")
	s.insertRequest(t, map[string]any{
		"number": requestNumber(2), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, headID), "head_id": headID, "amount": 250000, "vendor_id": vendorID,
		"purpose": "Chairs", "short_title": "Chairs", "requester_id": admin.ID, "manager_id": admin.ID, "submitted_at": sqlNow,
	})
	s.loginAdmin()
	path := fmt.Sprintf("/vendors/%d", vendorID)
	form := url.Values{"name": {"Zeta Supplies"}, "vendor_type": {"company"}, "status": {"inactive"}, "city": {"Pune"}}

	resp := s.postForm(path, form)
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "confirmation", body, "Deactivate Zeta Supplies?", "2 open requests name this vendor",
		"They can still be approved and paid", `name="confirm"`, `value="Pune"`, requestNumber(1), requestNumber(2))
	if st := r2VendorsStatus(t, s, vendorID); st != "active" {
		t.Fatalf("an unconfirmed deactivation saved the vendor as %q", st)
	}

	form.Set("confirm", "on")
	requireStatus(t, s.postForm(path, form), http.StatusSeeOther)
	if st := r2VendorsStatus(t, s, vendorID); st != "inactive" {
		t.Fatalf("a confirmed deactivation left the vendor %q", st)
	}

	// Positive control: an ordinary save of an active vendor needs no confirmation.
	other := s.seedVendor(store.VendorInput{Name: "Other Vendor", VendorType: "company", Status: "active"})
	requireStatus(t, s.postForm(fmt.Sprintf("/vendors/%d", other),
		url.Values{"name": {"Other Vendor"}, "vendor_type": {"company"}, "status": {"active"}, "city": {"Pune"}}), http.StatusSeeOther)
}

func r2VendorsStatus(t *testing.T, s *appTestServer, id int64) string {
	t.Helper()
	var st string
	if err := s.st.DB().QueryRow(`SELECT status FROM vendors WHERE id=?`, id).Scan(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// R2-19: request, review and payment screens say "Vendor inactive"; the
// payment itself is not blocked.
func TestR2VendorsInactiveVendorIsMarkedOnTheScreens(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.loginAdmin()
	mustNotContain(t, "active vendor", s.get(fmt.Sprintf("/requests/%d", f.id)), "Vendor inactive")
	if _, err := s.st.DB().Exec(`UPDATE vendors SET status='inactive' WHERE id=?`, f.vendorID); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "request page", s.get(fmt.Sprintf("/requests/%d", f.id)), "Vendor inactive")
	s.login(f.am.Email, amPassword)
	mustContain(t, "review page", s.get(f.path("accounts-review")), "Vendor inactive")

	// The payment screen, for an approved request whose vendor went inactive.
	s.loginAdmin()
	reqID, vendorID := s.seedVendorRequest(900, f.requester.ID, f.approverID, f.headID, 12345, "Retired Supplier")
	if _, err := s.st.DB().Exec(`UPDATE vendors SET status='inactive' WHERE id=?`, vendorID); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", reqID), url.Values{}), http.StatusSeeOther)
	entry := responseBody(t, s.request("GET", fmt.Sprintf("/payments/new?request=%d", reqID), nil, ""))
	mustContain(t, "payment entry", entry, "Vendor inactive")
	// Payment is not blocked.
	saved := s.postPayment(url.Values{"request_id": {fmt.Sprint(reqID)}, "head_id": {fmt.Sprint(f.headID)}, "amount": {"123.45"},
		"paid_on": {time.Now().Format("2006-01-02")}, "payment_mode": {"neft"}, "reference_no": {"R2-VENDOR-INACTIVE"}, "settlement": {"settled"}})
	requireStatus(t, saved, http.StatusSeeOther)
}

// A refused form never names an inactive vendor the requester merely posted:
// only a vendor:view holder, or the edit screen of a request that already
// names it, gets it back in the no-JS select.
func TestR2VendorsRefusedFormNeverNamesAnUnchosenInactiveVendor(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("R2 leak")
	managerID := seedSecondApprover(t, s)
	secret := s.seedVendor(store.VendorInput{Name: "Secret Retired Co", VendorType: "company", Status: "inactive"})
	stored := s.seedVendor(store.VendorInput{Name: "Stored Vendor Co", VendorType: "company", Status: "active"})
	requester := s.seedRequester("req@example.test", "Riya Requester", "RequesterPass123")
	id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "vendor_advance",
		ShortTitle: "Advance", ProjectID: projectOf(t, s, headID), HeadID: headID, Amount: 12345, AdvanceReason: "Mobilisation",
		Purpose: "Vendor advance", ManagerID: managerID, VendorID: stored})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`UPDATE vendors SET status='inactive' WHERE id=?`, stored); err != nil {
		t.Fatal(err)
	}
	req := newAppTestClient(t, s)
	req.login(requester.Email, "RequesterPass123")

	newForm := responseBody(t, req.postForm("/requests", url.Values{"type": {"vendor_invoice"}, "vendor_id": {fmt.Sprint(secret)}}))
	mustNotContain(t, "refused new form", newForm, "Secret Retired Co")
	edit := fmt.Sprintf("/requests/%d/edit", id)
	refusedEdit := responseBody(t, req.postForm(edit, url.Values{"type": {"vendor_advance"}, "vendor_id": {fmt.Sprint(secret)}}))
	mustNotContain(t, "refused edit form", refusedEdit, "Secret Retired Co")

	// Positive controls: the edit screen keeps the vendor the request already
	// names, marked inactive, and a vendor:view holder sees what they posted.
	mustContain(t, "edit form", req.get(edit), fmt.Sprintf(`<option value="%d" selected>Stored Vendor Co (inactive)</option>`, stored))
	s.loginAdmin()
	mustContain(t, "admin's refused form", responseBody(t, s.postForm("/requests", url.Values{"type": {"vendor_invoice"}, "vendor_id": {fmt.Sprint(secret)}})),
		fmt.Sprintf(`<option value="%d" selected>Secret Retired Co (inactive)</option>`, secret))
}

// A bad GSTIN stored before R2 is shown as stored, then refused on the next
// save, and the stored row is left alone.
func TestR2VendorsStoredBadGSTINIsShownThenRefused(t *testing.T) {
	s := newAppTestServer(t)
	id := s.seedVendor(store.VendorInput{Name: "Legacy GSTIN Co", VendorType: "company", Status: "active"})
	if _, err := s.st.DB().Exec(`UPDATE vendors SET gstin='ABCDEFGHIJKLMNO' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	path := fmt.Sprintf("/vendors/%d", id)
	mustContain(t, "vendor page", s.get(path), `value="ABCDEFGHIJKLMNO"`)
	resp := s.postForm(path, url.Values{"name": {"Legacy GSTIN Co"}, "vendor_type": {"company"}, "status": {"active"},
		"gstin": {"ABCDEFGHIJKLMNO"}, "city": {"Madurai"}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "refused save", strings.ToLower(responseBody(t, resp)), strings.ToLower("a GSTIN is 15 characters in the form 29AABCS1429B1ZQ"), `value="madurai"`)
	var gstin, city string
	if err := s.st.DB().QueryRow(`SELECT gstin, city FROM vendors WHERE id=?`, id).Scan(&gstin, &city); err != nil {
		t.Fatal(err)
	}
	if gstin != "ABCDEFGHIJKLMNO" || city != "" {
		t.Fatalf("a refused save changed the vendor: gstin=%q city=%q", gstin, city)
	}
}

// Deactivating with a field the store refuses shows the field error first,
// not a confirmation page that would only end in that refusal.
func TestR2VendorsDeactivationChecksTheFormFirst(t *testing.T) {
	s := newAppTestServer(t)
	id := s.seedVendor(store.VendorInput{Name: "Check First Co", VendorType: "company", Status: "active"})
	s.loginAdmin()
	resp := s.postForm(fmt.Sprintf("/vendors/%d", id), url.Values{"name": {"Check First Co"}, "vendor_type": {"company"},
		"status": {"inactive"}, "gstin": {"BAD"}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refused deactivation", strings.ToLower(body), "a gstin is 15 characters")
	mustNotContain(t, "refused deactivation", body, "Deactivate anyway")
}

// R2-19: the deductions "What to transfer" card marks an inactive vendor too.
func TestR2VendorsInactiveVendorIsMarkedOnTheDeductionsCard(t *testing.T) {
	s, reqID := deductionsAppFixture(t)
	if _, err := s.st.DB().Exec(`UPDATE vendors SET status='inactive' WHERE id=(SELECT vendor_id FROM payment_requests WHERE id=?)`, reqID); err != nil {
		t.Fatal(err)
	}
	card := between(t, s.get(fmt.Sprintf("/payments/new?request=%d", reqID)), "<h2>What to transfer</h2>", "</dl>")
	mustContain(t, "what to transfer", card, "Vendor inactive")
}
