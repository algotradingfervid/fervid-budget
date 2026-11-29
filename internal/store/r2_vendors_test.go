package store

import (
	"context"
	"errors"
	"testing"
)

// INP-06: the GSTIN is checked for its format, counted in characters, and the
// vendor email must be an email address.
func TestR2VendorsGSTINAndEmailAreChecked(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	actor := vendorActor(t, s)

	for _, tc := range []struct{ name, field, gstin, email string }{
		// 15 bytes, but six of them are two Devanagari digits.
		{"Indic digits", "gstin", "२९AABCS1429", ""},
		{"15 letters", "gstin", "ABCDEFGHIJKLMNO", ""},
		{"no Z", "gstin", "29AABCS1429B1XQ", ""},
		{"not an email", "email", "", "accounts at sundaram"},
		{"display name", "email", "", "Accounts <accounts@sundaram.example>"},
		{"two addresses", "email", "", "a@sundaram.example, b@sundaram.example"},
	} {
		in := validVendorInput()
		in.Name = "Vendor " + tc.name
		in.GSTIN, in.Email = tc.gstin, tc.email
		if tc.gstin == "" {
			in.GSTIN = "29AABCS1429B1ZQ"
		}
		_, err := s.CreateVendor(ctx, actor, in)
		var fields VendorFieldErrors
		if !errors.As(err, &fields) || fields[tc.field] == "" {
			t.Errorf("%s: CreateVendor = %v, want a %s field refusal", tc.name, err, tc.field)
		}
	}

	// Positive control: a real GSTIN and email, and blanks, are accepted.
	in := validVendorInput()
	in.Email = "accounts@sundaram.example"
	if _, err := s.CreateVendor(ctx, actor, in); err != nil {
		t.Fatalf("a valid GSTIN and email were refused: %v", err)
	}
	in = validVendorInput()
	in.Name, in.GSTIN, in.Email = "Blank Statutory Vendor", "", ""
	if _, err := s.CreateVendor(ctx, actor, in); err != nil {
		t.Fatalf("a blank GSTIN and email were refused: %v", err)
	}
}

// QUA-04: the list's totals come from SQL over the whole filter, not from the
// rows of one page.
func TestR2VendorsListTotalsCoverTheWholeFilter(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, requester, mgrID, headID := seedRequestParty(t, s)
	for i, name := range []string{"Alpha Works", "Beta Works", "Gamma Works"} {
		id := seedVendorNamed(t, s, name)
		seedVendorRequest(t, s, 200+i, "pending", requester.ID, mgrID, headID, id, 1000)
	}
	seedVendorNamed(t, s, "Delta Other")

	opt := VendorListOptions{Query: "works", Limit: 2}
	rows, err := s.ListVendors(ctx, opt, bankBlind())
	if err != nil || len(rows) != 2 {
		t.Fatalf("ListVendors = %d rows, %v; want 2", len(rows), err)
	}
	totals, err := s.VendorListTotals(ctx, opt, bankBlind())
	if err != nil {
		t.Fatal(err)
	}
	if totals.Count != 3 || totals.OpenRequests != 3 || !totals.PaidVisible || !totals.RequestsVisible {
		t.Fatalf("totals = %+v, want 3 vendors and 3 open requests over the whole filter", totals)
	}
	opt.Offset = 2
	if rows, err := s.ListVendors(ctx, opt, bankBlind()); err != nil || len(rows) != 1 || rows[0].Name != "Gamma Works" {
		t.Fatalf("page 2 = %+v, %v; want Gamma Works", rows, err)
	}

	// A reader without the request scope gets no open-request total.
	blind := NewPermissionSet([]Grant{{"vendor", "view"}}, nil)
	if totals, err := s.VendorListTotals(ctx, opt, blind); err != nil || totals.RequestsVisible || totals.OpenRequests != 0 || totals.Count != 3 {
		t.Fatalf("restricted totals = %+v, %v", totals, err)
	}
}
