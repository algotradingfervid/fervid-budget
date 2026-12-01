package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// V-pay-01 / V-adm-13: a vendor's payment destination changing while its
// money is being paid.

var bankFullPerms = NewPermissionSet([]Grant{{"vendor", "edit"}, {"vendor_bank", "edit"}, {"vendor_bank", "view"}}, nil)

// bankFixture is a vendor with bank details and an approved request for it,
// reserved by an accountant who neither raised nor approved it.
type bankFixture struct {
	s          *Store
	admin, acc User
	vendorID   int64
	reqID      int64
	in         VendorInput
}

func newBankFixture(t *testing.T) bankFixture {
	t.Helper()
	s := newTestStore(t)
	acc, requester, managerID, headID := seedRequestParty(t, s)
	admin := vendorActor(t, s)
	in := validVendorInput()
	in.Name = "Sahyadri Traders"
	in.Bank = &VendorBank{AccountName: "Sahyadri Traders", AccountNumber: "025105004321", IFSC: "ICIC0000251", UPIID: "sahyadri@icici", DefaultPaymentMode: "neft"}
	vendorID, err := s.CreateVendor(t.Context(), admin, in)
	if err != nil {
		t.Fatal(err)
	}
	reqID := seedVendorRequest(t, s, 1, "approved", requester.ID, managerID, headID, vendorID, 100000)
	if err := s.ReserveRequest(t.Context(), acc, reqID); err != nil {
		t.Fatal(err)
	}
	return bankFixture{s: s, admin: admin, acc: acc, vendorID: vendorID, reqID: reqID, in: in}
}

// changeBank saves new destination details as the admin.
func (f bankFixture) changeBank(t *testing.T, account, ifsc string) {
	t.Helper()
	f.in.Bank.AccountNumber, f.in.Bank.IFSC = account, ifsc
	changed, err := f.s.UpdateVendorReport(t.Context(), f.admin, f.vendorID, f.in, bankFullPerms)
	if err != nil || !changed {
		t.Fatalf("UpdateVendorReport = %v, %v; want a destination change", changed, err)
	}
}

func (f bankFixture) pay(t *testing.T, mutate func(*PaymentInput)) (int64, error) {
	t.Helper()
	in := PaymentInput{PaidOn: localDay(0), Amount: 100000, PaymentMode: "neft", ReferenceNo: "UTR-BANK-1"}
	if mutate != nil {
		mutate(&in)
	}
	return f.s.RecordPaymentForRequest(t.Context(), f.acc, f.reqID, in, "settled", "", nil)
}

func bankRev(n int64) *int64 { return &n }

// The payment keeps the destination it was paid to, and the payment page's
// reader without vendor_bank:view is given nothing.
func TestBankPaymentStoresTheDestination(t *testing.T) {
	f := newBankFixture(t)
	id, err := f.pay(t, func(in *PaymentInput) { in.BankRevision = bankRev(0) })
	if err != nil {
		t.Fatal(err)
	}
	d, err := f.s.PaymentDestination(t.Context(), id, bankFullPerms)
	if err != nil {
		t.Fatal(err)
	}
	want := PaymentDestination{AccountName: "Sahyadri Traders", AccountNumber: "025105004321", IFSC: "ICIC0000251", UPIID: "sahyadri@icici"}
	if d == nil || *d != want {
		t.Fatalf("destination = %+v, want %+v", d, want)
	}
	if hidden, err := f.s.PaymentDestination(t.Context(), id, NewPermissionSet([]Grant{{"payment", "view"}}, nil)); err != nil || hidden != nil {
		t.Fatalf("without vendor_bank:view = %+v, %v; want nil", hidden, err)
	}
	// Later vendor changes do not rewrite where this payment went.
	f.changeBank(t, "999988887777", "SBIN0001234")
	if d, _ := f.s.PaymentDestination(t.Context(), id, bankFullPerms); d.AccountNumber != "025105004321" {
		t.Fatalf("stored destination followed the vendor: %+v", d)
	}
}

// A confirmation drawn before the destination changed is refused, with a
// sentence naming who changed it; nothing is saved and the reservation stays.
func TestBankStaleConfirmationIsRefused(t *testing.T) {
	f := newBankFixture(t)
	opened, err := f.s.VendorBankChange(t.Context(), f.vendorID)
	if err != nil {
		t.Fatal(err)
	}
	f.changeBank(t, "999988887777", "SBIN0001234")
	_, err = f.pay(t, func(in *PaymentInput) { in.BankRevision = bankRev(opened.Revision); in.BankChangeConfirmed = true })
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "bank details were changed by Vendor Admin") {
		t.Fatalf("stale confirmation = %v, want the bank-changed refusal", err)
	}
	var n int
	if err := f.s.DB().QueryRow(`SELECT COUNT(*) FROM payments WHERE request_id=?`, f.reqID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("payments after refusal = %d, %v", n, err)
	}
	if got := requestStatus(t, f.s, f.reqID); got != "processing" {
		t.Fatalf("status after refusal = %s, want processing", got)
	}
}

// A change after approval needs the tick; with it the payment saves, the
// tick is stored and audited, and the details are never in the audit.
func TestBankChangeAfterApprovalNeedsTheTick(t *testing.T) {
	f := newBankFixture(t)
	f.changeBank(t, "999988887777", "SBIN0001234")
	now, err := f.s.VendorBankChange(t.Context(), f.vendorID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pay(t, func(in *PaymentInput) { in.BankRevision = bankRev(now.Revision) }); !errors.Is(err, ErrBankChangeUnconfirmed) {
		t.Fatalf("unticked = %v, want ErrBankChangeUnconfirmed", err)
	}
	id, err := f.pay(t, func(in *PaymentInput) { in.BankRevision = bankRev(now.Revision); in.BankChangeConfirmed = true })
	if err != nil {
		t.Fatal(err)
	}
	d, _ := f.s.PaymentDestination(t.Context(), id, bankFullPerms)
	if !d.ConfirmedChange || d.AccountNumber != "999988887777" {
		t.Fatalf("destination = %+v, want the new account, confirmed", d)
	}
	var summary, after string
	if err := f.s.DB().QueryRow(`SELECT summary, after_json FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='settle'`, f.reqID).Scan(&summary, &after); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "changed bank details were confirmed with the vendor") || !strings.Contains(after, `"bank_change_confirmed":true`) {
		t.Fatalf("settle audit = %q %s", summary, after)
	}
	var all string
	if err := f.s.DB().QueryRow(`SELECT group_concat(COALESCE(before_json,'')||after_json||summary,'|') FROM audit_log`).Scan(&all); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"999988887777", "SBIN0001234", "025105004321", "sahyadri@icici"} {
		if strings.Contains(all, secret) {
			t.Fatalf("audit holds %s", secret)
		}
	}
}

// NeedsConfirm: after approval, or within the window; an old change made
// before approval asks nothing, and no recorded change asks nothing.
func TestBankNeedsConfirmRule(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	for _, c := range []struct {
		name     string
		changed  *time.Time
		approved *time.Time
		want     bool
	}{
		{"never changed", nil, at(-time.Hour), false},
		{"after approval", at(-time.Hour), at(-2 * time.Hour), true},
		{"before approval, recent", at(-48 * time.Hour), at(-time.Hour), true},
		{"before approval, old", at(-BankChangeConfirmWindow - time.Hour), at(-time.Hour), false},
		{"no approval time, recent", at(-time.Hour), nil, true},
	} {
		if got := (BankChange{ChangedAt: c.changed}).NeedsConfirm(c.approved, now); got != c.want {
			t.Errorf("%s: NeedsConfirm = %v, want %v", c.name, got, c.want)
		}
	}
}

// Only a destination change bumps the revision and stamps who and when; the
// audit names the changed parts, so a new default mode reads differently from
// a new account (V-adm-13).
func TestBankOnlyDestinationChangesBumpTheRevision(t *testing.T) {
	f := newBankFixture(t)
	f.in.Bank.DefaultPaymentMode = "rtgs"
	changed, err := f.s.UpdateVendorReport(t.Context(), f.admin, f.vendorID, f.in, bankFullPerms)
	if err != nil || changed {
		t.Fatalf("mode-only save = %v, %v; want no destination change", changed, err)
	}
	c, _ := f.s.VendorBankChange(t.Context(), f.vendorID)
	if c.Revision != 0 || c.ChangedAt != nil {
		t.Fatalf("mode-only save moved the revision: %+v", c)
	}
	lastAfter := func() string {
		var after string
		if err := f.s.DB().QueryRow(`SELECT after_json FROM audit_log WHERE entity_type='vendor' AND entity_id=? ORDER BY id DESC LIMIT 1`, f.vendorID).Scan(&after); err != nil {
			t.Fatal(err)
		}
		return after
	}
	if a := lastAfter(); !strings.Contains(a, `"bank_changed_parts":["default payment mode"]`) || !strings.Contains(a, `"bank_destination_changed":false`) {
		t.Fatalf("mode-only audit = %s", a)
	}
	f.changeBank(t, "999988887777", "SBIN0001234")
	c, _ = f.s.VendorBankChange(t.Context(), f.vendorID)
	if c.Revision != 1 || c.ChangedAt == nil || c.ChangedByName != "Vendor Admin" {
		t.Fatalf("after an account change: %+v", c)
	}
	if a := lastAfter(); !strings.Contains(a, `"bank_changed_parts":["account number","IFSC"]`) || !strings.Contains(a, `"bank_destination_changed":true`) {
		t.Fatalf("account audit = %s", a)
	}
}
