package store

import (
	"context"
	"errors"
	"testing"
)

// R1-4 / ADM-05: the vendor master refuses malformed statutory and bank
// values, and a default payment mode outside the vocabulary. Empty is allowed.
func TestR1VendCreateVendorRefusesBadFieldValues(t *testing.T) {
	cases := []struct {
		name  string
		field string
		edit  func(*VendorInput)
	}{
		{"PAN garbage", "pan", func(in *VendorInput) { in.PAN = "garbage" }},
		{"PAN wrong shape", "pan", func(in *VendorInput) { in.PAN = "AABC1429BB" }},
		{"TDS 250", "tds_rate", func(in *VendorInput) { in.TDSRate = "250" }},
		{"TDS negative", "tds_rate", func(in *VendorInput) { in.TDSRate = "-1" }},
		{"TDS NaN", "tds_rate", func(in *VendorInput) { in.TDSRate = "NaN" }},
		{"TDS Inf", "tds_rate", func(in *VendorInput) { in.TDSRate = "Inf" }},
		{"TDS text", "tds_rate", func(in *VendorInput) { in.TDSRate = "two" }},
		{"TDS exponent", "tds_rate", func(in *VendorInput) { in.TDSRate = "1e1" }},
		{"IFSC bad", "bank_ifsc", func(in *VendorInput) { in.Bank.IFSC = "HDFC1234567" }},
		{"IFSC short", "bank_ifsc", func(in *VendorInput) { in.Bank.IFSC = "HDFC0001" }},
		{"account letters", "bank_account_number", func(in *VendorInput) { in.Bank.AccountNumber = "50200ABC294471" }},
		{"account 8 digits", "bank_account_number", func(in *VendorInput) { in.Bank.AccountNumber = "12345678" }},
		{"account 19 digits", "bank_account_number", func(in *VendorInput) { in.Bank.AccountNumber = "1234567890123456789" }},
		{"terms negative", "payment_terms_days", func(in *VendorInput) { in.Bank.PaymentTermsDays = -1 }},
		{"terms 366", "payment_terms_days", func(in *VendorInput) { in.Bank.PaymentTermsDays = 366 }},
		{"mode unknown", "default_payment_mode", func(in *VendorInput) { in.Bank.DefaultPaymentMode = "Bitcoin" }},
		{"GSTIN short", "gstin", func(in *VendorInput) { in.GSTIN = "BAD" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			actor := seedUser(t, s, "qa@example.com", "QA User", "admin")
			in := validVendorInput()
			in.Bank = &VendorBank{AccountNumber: testAccountNumber, IFSC: testIFSC, DefaultPaymentMode: "neft", PaymentTermsDays: 30}
			tc.edit(&in)
			_, err := s.CreateVendor(context.Background(), actor, in)
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("CreateVendor err = %v, want ErrValidation", err)
			}
			var fields VendorFieldErrors
			if !errors.As(err, &fields) || fields[tc.field] == "" {
				t.Fatalf("CreateVendor err = %v, want a message for field %q", err, tc.field)
			}
			var n int
			if err := s.DB().QueryRow(`SELECT COUNT(*) FROM vendors`).Scan(&n); err != nil || n != 0 {
				t.Fatalf("a refused vendor was stored (n=%d err=%v)", n, err)
			}
		})
	}
}

// Every bad field is reported at once, so the form can mark them all.
func TestR1VendFieldErrorsAreReportedTogether(t *testing.T) {
	s := newTestStore(t)
	actor := seedUser(t, s, "qa@example.com", "QA User", "admin")
	in := validVendorInput()
	in.PAN, in.TDSRate = "garbage", "250"
	in.Bank = &VendorBank{IFSC: "nope", AccountNumber: "12", PaymentTermsDays: -5, DefaultPaymentMode: "Bitcoin"}
	_, err := s.CreateVendor(context.Background(), actor, in)
	var fields VendorFieldErrors
	if !errors.As(err, &fields) {
		t.Fatalf("err = %v, want VendorFieldErrors", err)
	}
	for _, f := range []string{"pan", "tds_rate", "bank_ifsc", "bank_account_number", "payment_terms_days", "default_payment_mode"} {
		if fields[f] == "" {
			t.Errorf("no message for %s in %v", f, fields)
		}
	}
}

// Positive control: well-formed values, lower-case PAN and IFSC (upper-cased
// before the check), the boundaries, and every field empty are all accepted.
func TestR1VendCreateVendorAcceptsGoodAndEmptyValues(t *testing.T) {
	cases := []struct {
		name string
		edit func(*VendorInput)
	}{
		{"all empty", func(in *VendorInput) {
			in.PAN, in.TDSRate, in.GSTIN = "", "", ""
			in.Bank = &VendorBank{}
		}},
		{"lower-case PAN and IFSC", func(in *VendorInput) { in.PAN = " aabcs1429b "; in.Bank.IFSC = "hdfc0000521" }},
		{"TDS 0", func(in *VendorInput) { in.TDSRate = "0" }},
		{"TDS 2.5", func(in *VendorInput) { in.TDSRate = "2.5" }},
		{"TDS 2%", func(in *VendorInput) { in.TDSRate = "2%" }},
		{"TDS 2 %", func(in *VendorInput) { in.TDSRate = "2 %" }},
		{"TDS 1.5 %", func(in *VendorInput) { in.TDSRate = " 1.5  % " }},
		{"TDS 100", func(in *VendorInput) { in.TDSRate = "100" }},
		{"account 9 digits", func(in *VendorInput) { in.Bank.AccountNumber = "123456789" }},
		{"account 18 digits", func(in *VendorInput) { in.Bank.AccountNumber = "123456789012345678" }},
		{"IFSC alnum branch", func(in *VendorInput) { in.Bank.IFSC = "SBIN0A1B2C3" }},
		{"terms 0", func(in *VendorInput) { in.Bank.PaymentTermsDays = 0 }},
		{"terms 365", func(in *VendorInput) { in.Bank.PaymentTermsDays = 365 }},
		{"mode label", func(in *VendorInput) { in.Bank.DefaultPaymentMode = "Bank transfer" }},
		{"mode code", func(in *VendorInput) { in.Bank.DefaultPaymentMode = "upi" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			actor := seedUser(t, s, "qa@example.com", "QA User", "admin")
			in := validVendorInput()
			in.Bank = &VendorBank{AccountNumber: testAccountNumber, IFSC: testIFSC, DefaultPaymentMode: "neft", PaymentTermsDays: 30}
			tc.edit(&in)
			id, err := s.CreateVendor(context.Background(), actor, in)
			if err != nil {
				t.Fatalf("CreateVendor: %v", err)
			}
			got, err := s.Vendor(context.Background(), id, bankViewer())
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "lower-case PAN and IFSC" && (got.PAN != "AABCS1429B" || got.Bank.IFSC != "HDFC0000521") {
				t.Fatalf("stored PAN %q IFSC %q, want upper-case", got.PAN, got.Bank.IFSC)
			}
		})
	}
}

// R1-4: a value stored before the rule existed is shown as it is, and refused
// on the next save. A bank-blind editor's save does not touch the bank block,
// so a bad stored account number does not block their profile edit.
func TestR1VendExistingBadValuesAreRefusedOnTheNextSave(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	actor := seedUser(t, s, "qa@example.com", "QA User", "admin")
	id := seedVendorWithBank(t, s, "Legacy Supplier")
	if _, err := s.DB().Exec(`UPDATE vendors SET pan='garbage', bank_account_number='12' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	v, err := s.Vendor(ctx, id, bankViewer())
	if err != nil || v.PAN != "garbage" {
		t.Fatalf("stored bad PAN not shown as is: %q %v", v.PAN, err)
	}
	in := vendorAuditInput(v)
	in.Bank = v.Bank
	editor := NewPermissionSet([]Grant{{"vendor", "edit"}, {"vendor_bank", "view"}, {"vendor_bank", "edit"}}, nil)
	err = s.UpdateVendor(ctx, actor, id, in, editor)
	var fields VendorFieldErrors
	if !errors.As(err, &fields) || fields["pan"] == "" || fields["bank_account_number"] == "" {
		t.Fatalf("UpdateVendor err = %v, want pan and bank_account_number refused", err)
	}

	// The bank-blind editor fixes the PAN; the bad bank value is not theirs to fix.
	in.PAN = "AABCS1429B"
	if err := s.UpdateVendor(ctx, actor, id, in, bankBlind()); err != nil {
		t.Fatalf("bank-blind profile save: %v", err)
	}
}
