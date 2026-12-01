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
	"fervidbudget/internal/store"
)

// V-pay-01 / V-adm-13 through the real HTTP app: the vendor's bank details
// change while an accountant has the pay form open.

const bankAppAccPassword = "BankAccPass123"

var bankAppAllPerms = store.NewPermissionSet([]store.Grant{{Resource: "vendor", Action: "edit"}, {Resource: "vendor_bank", Action: "view"}, {Resource: "vendor_bank", Action: "edit"}}, nil)

type bankAppFixture struct {
	s        *appTestServer
	acc, am  store.User
	reqID    int64
	vendorID int64
}

func newBankAppFixture(t *testing.T) bankAppFixture {
	t.Helper()
	s := newAppTestServer(t)
	_, head := s.seedHead("Bank")
	reqID, vendorID := s.seedVendorRequest(901, s.accountsR3Raiser(), s.accountsR3Approver(), head, 200000, "Sahyadri Traders")
	if _, err := s.st.DB().Exec(`UPDATE vendors SET vendor_type='company', bank_account_name='Sahyadri Traders', bank_account_number='025105004321',
		bank_ifsc='ICIC0000251', default_payment_mode='neft' WHERE id=?`, vendorID); err != nil {
		t.Fatal(err)
	}
	am := s.seedRoleUser("bank.am@example.test", "Suresh Menon", "BankAmPass123", "Accounts Manager")
	acc := s.seedRoleUser("bank.acc@example.test", "Meera Nair", bankAppAccPassword, "Accounts")
	if err := s.st.ReserveRequest(s.ctx, acc, reqID); err != nil {
		t.Fatal(err)
	}
	return bankAppFixture{s: s, acc: acc, am: am, reqID: reqID, vendorID: vendorID}
}

// bankAppChange saves new destination details as the administrator, the way
// another browser would while the pay form is open.
func (f bankAppFixture) bankAppChange(t *testing.T, account, ifsc string) {
	t.Helper()
	admin := f.s.admin()
	v, err := f.s.st.Vendor(f.s.ctx, f.vendorID, bankAppAllPerms)
	if err != nil {
		t.Fatal(err)
	}
	b := *v.Bank
	b.AccountNumber, b.IFSC = account, ifsc
	in := store.VendorInput{Name: v.Name, VendorType: v.VendorType, Status: v.Status, Bank: &b}
	if _, err := f.s.st.UpdateVendorReport(f.s.ctx, admin, f.vendorID, in, bankAppAllPerms); err != nil {
		t.Fatal(err)
	}
}

func (f bankAppFixture) bankAppPayForm(extra url.Values) url.Values {
	form := url.Values{"request_id": {strconvFormat(f.reqID)}, "paid_on": {time.Now().Format(time.DateOnly)},
		"amount": {"2000.00"}, "payment_mode": {"neft"}, "reference_no": {"UTR-BANK-9"}, "settlement": {"settled"}}
	for k, v := range extra {
		form[k] = v
	}
	return form
}

func bankAppPaymentCount(t *testing.T, s *appTestServer, reqID int64) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM payments WHERE request_id=?`, reqID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The two-browser flow: the form and sheet show the destination; a change
// after the sheet was drawn refuses the confirm with a sentence and draws
// the sheet again with the new account and the tick; the tick is required;
// the payment keeps the account it was paid to.
func TestBankAppChangedDetailsWarnRefuseAndRecord(t *testing.T) {
	f := newBankAppFixture(t)
	s := f.s
	s.login(f.acc.Email, bankAppAccPassword)

	page := s.get(fmt.Sprintf("/payments/new?request=%d", f.reqID))
	mustContain(t, "pay form", page, `name="bank_rev" value="0"`, "025105004321", "[name=bank_rev]")
	mustNotContain(t, "pay form", page, "data-bank-changed")

	sheet := responseBody(t, s.postFormHX(fmt.Sprintf("/requests/%d/settlement-preview", f.reqID),
		url.Values{"amount": {"2000.00"}, "bank_rev": {"0"}}))
	mustContain(t, "sheet", sheet, "Paying to", "••••4321", "ICIC0000251", `name="bank_rev_shown" value="0"`)
	mustNotContain(t, "sheet", sheet, `name="bank_confirmed"`, "025105004321")

	f.bankAppChange(t, "999988887777", "SBIN0001234")

	resp := s.postPayment(f.bankAppPayForm(url.Values{"bank_rev": {"0"}, "bank_rev_shown": {"0"}}))
	body := html.UnescapeString(responseBody(t, resp))
	if resp.StatusCode != http.StatusUnprocessableEntity && resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("stale confirm status = %d:\n%s", resp.StatusCode, body)
	}
	mustContain(t, "stale confirm", body, "Sahyadri Traders's bank details were changed by", "Nothing has been saved",
		"••••7777", "SBIN0001234", `name="bank_rev_shown" value="1"`, `name="bank_confirmed"`, "data-bank-changed",
		"changed after you opened this form")
	if n := bankAppPaymentCount(t, s, f.reqID); n != 0 {
		t.Fatalf("stale confirm saved %d payments", n)
	}

	resp = s.postPayment(f.bankAppPayForm(url.Values{"bank_rev": {"0"}, "bank_rev_shown": {"1"}}))
	body = html.UnescapeString(responseBody(t, resp))
	if resp.StatusCode == http.StatusSeeOther {
		t.Fatal("an unticked confirm to changed details was saved")
	}
	mustContain(t, "unticked confirm", body, "I confirmed the new bank details with the vendor")

	requireStatus(t, s.postPayment(f.bankAppPayForm(url.Values{"bank_rev": {"0"}, "bank_rev_shown": {"1"}, "bank_confirmed": {"1"}})), http.StatusSeeOther)
	var payID int64
	if err := s.st.DB().QueryRow(`SELECT id FROM payments WHERE request_id=?`, f.reqID).Scan(&payID); err != nil {
		t.Fatal(err)
	}
	detail := html.UnescapeString(s.get(fmt.Sprintf("/payments/%d", payID)))
	mustContain(t, "payment page", detail, "Paid to", "999988887777", "SBIN0001234", "confirmed them with the vendor")

	grantsDropRoleGrant(t, s, "Accounts", store.Grant{Resource: "vendor_bank", Action: "view"})
	detail = s.get(fmt.Sprintf("/payments/%d", payID))
	mustNotContain(t, "payment page without vendor_bank:view", detail, "data-paid-to", "999988887777")
}

// Editing a vendor's account tells the Accounts Managers and administrators
// in-app, never the editor; a default-mode change alone tells nobody.
func TestBankAppVendorChangeNotifiesAccountsManagers(t *testing.T) {
	f := newBankAppFixture(t)
	s := f.s
	s.loginAdmin()
	form := url.Values{"name": {"Sahyadri Traders"}, "vendor_type": {"company"}, "status": {"active"},
		"bank_account_name": {"Sahyadri Traders"}, "bank_account_number": {"025105004321"}, "bank_ifsc": {"ICIC0000251"},
		"default_payment_mode": {"RTGS"}}
	requireStatus(t, s.postForm(fmt.Sprintf("/vendors/%d", f.vendorID), form), http.StatusSeeOther)
	count := func(uid int64) int {
		var n int
		if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=?`, uid, notify.EventVendorBankChanged).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(f.am.ID); n != 0 {
		t.Fatalf("a default-mode change notified the Accounts Manager %d times", n)
	}
	form.Set("bank_account_number", "50100999988887")
	form.Set("bank_ifsc", "HDFC0001234")
	requireStatus(t, s.postForm(fmt.Sprintf("/vendors/%d", f.vendorID), form), http.StatusSeeOther)
	if n := count(f.am.ID); n != 1 {
		t.Fatalf("Accounts Manager notices = %d, want 1", n)
	}
	if n := count(s.admin().ID); n != 0 {
		t.Fatalf("the editor was notified of their own change (%d)", n)
	}
	var title, body, href string
	if err := s.st.DB().QueryRow(`SELECT title, body, href FROM notifications WHERE user_id=? AND event=?`, f.am.ID, notify.EventVendorBankChanged).Scan(&title, &body, &href); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(title, "Sahyadri Traders") || !strings.Contains(body, "Changed by") || href != fmt.Sprintf("/vendors/%d", f.vendorID) ||
		strings.Contains(title+body, "50100999988887") {
		t.Fatalf("notice = %q / %q / %q", title, body, href)
	}
}

// The vendor history tells a new account from a new default mode (V-adm-13),
// naming the parts and never the values; rows written before the parts were
// recorded keep the old sentence.
func TestBankAppVendorAuditNamesTheChangedParts(t *testing.T) {
	line := func(after string) string {
		return strings.Join(vendorAuditChanges(store.AuditEntry{Action: "update", BeforeJSON: `{"audit_version":2,"name":"S"}`, AfterJSON: after}), "|")
	}
	if got := line(`{"audit_version":2,"name":"S","bank_changed":true,"bank_changed_parts":["account number","IFSC"],"bank_destination_changed":true}`); got != "Where the vendor is paid changed: account number, IFSC. Bank and UPI values are kept out of the audit log." {
		t.Errorf("account change = %q", got)
	}
	if got := line(`{"audit_version":2,"name":"S","bank_changed":true,"bank_changed_parts":["default payment mode"],"bank_destination_changed":false}`); got != "Payment details changed: default payment mode. Bank and UPI values are kept out of the audit log." {
		t.Errorf("mode change = %q", got)
	}
	if got := line(`{"audit_version":2,"name":"S","bank_changed":true}`); got != "Payment details changed. Bank and UPI values are kept out of the audit log." {
		t.Errorf("older row = %q", got)
	}
}
