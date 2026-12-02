package app

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r1VendForm is a well-formed vendor submission, bank block included.
func r1VendForm() url.Values {
	return url.Values{
		"name": {"Meridian Facility Services"}, "vendor_type": {"company"}, "status": {"active"},
		"gstin": {"29AACCM7781L1ZR"}, "pan": {"AACCM7781L"}, "tds_rate": {"2"},
		"bank_account_number": {"50200041294471"}, "bank_ifsc": {"ICIC0000042"},
		"default_payment_mode": {"NEFT"}, "payment_terms_days": {"30"},
	}
}

func r1VendCount(t *testing.T, s *appTestServer) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM vendors`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// R1-4 / ADM-04 / INP-02 / ADM-05: bad values are refused, the form comes back
// with what was typed and a message on each bad field, and nothing is saved.
func TestR1VendFormRefusesBadValuesFieldByField(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	form := r1VendForm()
	form.Set("pan", "garbage")
	form.Set("tds_rate", "250")
	form.Set("bank_ifsc", "HDFC1234567")
	form.Set("bank_account_number", "12ab")
	form.Set("default_payment_mode", "Bitcoin")
	form.Set("payment_terms_days", "-5")
	resp := s.postForm("/vendors", form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refused vendor form", body,
		"Correct these fields",
		`href="#v-pan"`, `id="v-pan-error"`, `value="garbage"`,
		`href="#v-rate"`, `id="v-rate-error"`, `value="250"`,
		`href="#b-ifsc"`, `id="b-ifsc-error"`, `value="HDFC1234567"`,
		`href="#b-acc"`, `id="b-acc-error"`, `value="12ab"`,
		`href="#b-mode"`, `id="b-mode-error"`,
		`href="#b-terms"`, `id="b-terms-error"`, `value="-5"`,
		`value="Meridian Facility Services"`)
	if strings.Contains(body, `id="v-gst-error"`) {
		t.Fatal("a good GSTIN was marked as an error")
	}
	if n := r1VendCount(t, s); n != 0 {
		t.Fatalf("a refused vendor was saved (%d rows)", n)
	}

	// TDS NaN / Inf / text are refused like 250.
	for _, rate := range []string{"NaN", "Inf", "two"} {
		form := r1VendForm()
		form.Set("tds_rate", rate)
		resp := s.postForm("/vendors", form)
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, "TDS "+rate, responseBody(t, resp), `id="v-rate-error"`)
	}

	// Positive control: the same form with good values saves.
	resp = s.postForm("/vendors", r1VendForm())
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if n := r1VendCount(t, s); n != 1 {
		t.Fatalf("a good vendor was not saved (%d rows)", n)
	}
}

// INP-03: payment terms that are not a whole number are refused, not read as
// 0; empty terms are allowed and stored as 0.
func TestR1VendFormRefusesUnparsablePaymentTerms(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	for _, terms := range []string{"abc", "1.5", "366"} {
		form := r1VendForm()
		form.Set("payment_terms_days", terms)
		resp := s.postForm("/vendors", form)
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, "terms "+terms, strings.ToLower(responseBody(t, resp)), `id="b-terms-error"`, "payment terms are whole days from 0 to 365")
	}
	if n := r1VendCount(t, s); n != 0 {
		t.Fatalf("a refused vendor was saved (%d rows)", n)
	}

	form := r1VendForm()
	form.Set("payment_terms_days", "")
	resp := s.postForm("/vendors", form)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	all, err := s.st.ListVendors(s.ctx, store.VendorListOptions{Status: "all"}, allVendorPerms())
	if err != nil || len(all) != 1 || all[0].Bank == nil || all[0].Bank.PaymentTermsDays != 0 {
		t.Fatalf("empty terms: %+v %v", all, err)
	}
}

// R1-4: a value stored before the rule is shown as it is, then refused on the
// next save until it is corrected.
func TestR1VendExistingBadValueIsShownThenRefused(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	id := s.seedVendorWithBank("Legacy Supplier")
	if _, err := s.st.DB().Exec(`UPDATE vendors SET pan='garbage' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	path := "/vendors/" + strconvFormat(id)
	mustContain(t, path, s.get(path), `value="garbage"`)

	v, err := s.st.Vendor(s.ctx, id, allVendorPerms())
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"name": {v.Name}, "vendor_type": {"company"}, "status": {"active"}, "pan": {v.PAN},
		"bank_account_number": {v.Bank.AccountNumber}, "bank_ifsc": {v.Bank.IFSC}}
	resp := s.postForm(path, form)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "legacy save", responseBody(t, resp), `id="v-pan-error"`)

	form.Set("pan", "aacpl1234q")
	resp = s.postForm(path, form)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if v, _ := s.st.Vendor(s.ctx, id, allVendorPerms()); v.PAN != "AACPL1234Q" {
		t.Fatalf("corrected PAN stored as %q", v.PAN)
	}
}

// R1-11 / QUA-03, leak fix d-L04: the Payments tab and "Paid this year" list
// the payments linked to the vendor by id; a payment carrying only the
// vendor's name as payee text is on neither.
func TestR1VendPaymentsTabListsPayeeNamePayments(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	id := s.seedVendorWithBank("Legacy Supplier")
	actor, headID := s.seedHead("R1")
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,invoice_no,entered_by) VALUES
		(?,?,?,300000,'Legacy Supplier','INV-LINKED',?),
		(?,NULL,?,120000,'legacy supplier','INV-BYNAME',?)`,
		headID, id, time.Now().Format("2006-01-02"), actor.ID, headID, time.Now().Format("2006-01-02"), actor.ID); err != nil {
		t.Fatal(err)
	}
	tab := s.get("/vendors/" + strconvFormat(id) + "/payments")
	mustContain(t, "payments tab", tab, "INV-LINKED")
	mustNotContain(t, "payments tab", tab, "INV-BYNAME")
	list := s.get("/vendors")
	mustContain(t, "vendor list", list, "3,000.00")
	mustNotContain(t, "vendor list", list, "4,200")
}

// Unparsable payment terms do not hide the other bad fields: one refusal
// marks them all.
func TestR1VendUnparsableTermsShowWithOtherFieldErrors(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	form := r1VendForm()
	form.Set("payment_terms_days", "abc")
	form.Set("pan", "garbage")
	resp := s.postForm("/vendors", form)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "terms and PAN", responseBody(t, resp), "Correct these fields",
		`id="b-terms-error"`, `href="#b-terms"`, `id="v-pan-error"`, `href="#v-pan"`, `value="garbage"`)
	if n := r1VendCount(t, s); n != 0 {
		t.Fatalf("a refused vendor was saved (%d rows)", n)
	}
}

// ADM-05 with R1-4: the dropdown never offers an unknown mode from the
// settings list, but a vendor's own stored unknown mode is shown, selected and
// marked, so a save does not silently erase it; saving it unchanged is
// refused on the field until the editor picks a known mode. Known modes, in
// any configured spelling, are still offered.
func TestR1VendModeDropdownOffersOnlyKnownModes(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	actor, err := s.st.UserByEmail(s.ctx, s.cfg.AdminEmail)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.SetAppSetting(s.ctx, actor, "payment_modes", "NEFT, Bitcoin, UPI, Bank transfer"); err != nil {
		t.Fatal(err)
	}
	id := s.seedVendorWithBank("Legacy Supplier")
	if _, err := s.st.DB().Exec(`UPDATE vendors SET default_payment_mode='Barter' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	known := []string{`<option value="NEFT"`, `<option value="UPI"`, `<option value="Bank transfer"`}

	blank := s.get("/vendors/new")
	mustContain(t, "/vendors/new", blank, known...)
	for _, bad := range []string{`value="Bitcoin"`, `value="Barter"`} {
		if strings.Contains(blank, bad) {
			t.Fatalf("/vendors/new offers %s", bad)
		}
	}

	path := "/vendors/" + strconvFormat(id)
	page := s.get(path)
	mustContain(t, path, page, append(known, `<option value="Barter" selected>Barter (not a known mode)</option>`)...)
	if strings.Contains(page, `value="Bitcoin"`) {
		t.Fatalf("%s offers Bitcoin from the settings list", path)
	}

	// Saving with the stored mode unchanged is refused on that field.
	v, err := s.st.Vendor(s.ctx, id, allVendorPerms())
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"name": {v.Name}, "vendor_type": {"company"}, "status": {"active"}, "pan": {v.PAN}, "gstin": {v.GSTIN},
		"bank_account_number": {v.Bank.AccountNumber}, "bank_ifsc": {v.Bank.IFSC}, "default_payment_mode": {"Barter"}}
	resp := s.postForm(path, form)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "unchanged Barter", responseBody(t, resp), `id="b-mode-error"`, `<option value="Barter" selected>`)
	if v, _ := s.st.Vendor(s.ctx, id, allVendorPerms()); v.Bank.DefaultPaymentMode != "Barter" {
		t.Fatalf("stored mode is now %q, want Barter kept", v.Bank.DefaultPaymentMode)
	}

	// Positive control: picking a known mode saves.
	form.Set("default_payment_mode", "UPI")
	resp = s.postForm(path, form)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if v, _ := s.st.Vendor(s.ctx, id, allVendorPerms()); v.Bank.DefaultPaymentMode != "UPI" {
		t.Fatalf("stored mode is %q, want UPI", v.Bank.DefaultPaymentMode)
	}
}

// A reader who may see but not edit bank details sees a vendor's stored
// unknown mode as it is, not "Not set".
func TestR1VendUnknownModeIsShownToABankReader(t *testing.T) {
	s := newAppTestServer(t)
	id := s.seedVendorWithBank("Legacy Supplier")
	if _, err := s.st.DB().Exec(`UPDATE vendors SET default_payment_mode='Barter' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.seedUserWithGrants("bank-reader@example.test", "ReaderPass1234", "Bank Reader",
		[]store.Grant{{Resource: "vendor", Action: "view"}, {Resource: "vendor_bank", Action: "view"}})
	reader := newAppTestClient(t, s)
	reader.login("bank-reader@example.test", "ReaderPass1234")
	mustContain(t, "bank reader", reader.get("/vendors/"+strconvFormat(id)), `<option value="Barter" selected>Barter (not a known mode)</option>`)
}

// Unparsable terms with a refusal that names no field (a blank name): both
// the terms error and the page error are shown.
func TestR1VendUnparsableTermsKeepThePageError(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	form := r1VendForm()
	form.Set("name", "  ")
	form.Set("payment_terms_days", "abc")
	resp := s.postForm("/vendors", form)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "blank name and terms", responseBody(t, resp), `id="b-terms-error"`, "vendor name is required")
}
