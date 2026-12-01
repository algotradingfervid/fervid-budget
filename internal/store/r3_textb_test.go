package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// R3-15 (INP-03, ADM-14): a vendor name that differs from a stored one only
// in case (Unicode too), spacing, NBSP, width or invisible characters is the
// same vendor and is refused as a duplicate.
func TestR3TextBVendorTwinsAreRefused(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	for _, first := range []string{"Acme ₹ Traders", "Śrī Ganesh", "Ärzte Supplies"} {
		in := validVendorInput()
		in.Name = first
		if _, err := s.CreateVendor(ctx, admin, in); err != nil {
			t.Fatalf("first %q: %v", first, err)
		}
	}
	for _, twin := range []string{
		"ACME ₹ TRADERS",             // ASCII case
		"Acme\u00a0₹ Traders",        // NBSP
		"Acme ₹ Traders\u200b",       // zero-width space
		"Acme  ₹ Traders",            // double space
		"Ａｃｍｅ ₹ Traders",             // full width (NFKC)
		"ŚRĪ GANESH",                 // non-ASCII case
		"ärzte supplies",             // non-ASCII case
		"\u202eAcme ₹ Traders\u202c", // bidi controls
	} {
		in := validVendorInput()
		in.Name = twin
		if _, err := s.CreateVendor(ctx, admin, in); !r3TextBTwinRefusal(err) {
			t.Errorf("%q: err = %v, want the twin-name refusal", twin, err)
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM vendors`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("vendors = %d (%v), want 3", n, err)
	}
}

// Positive control: a different name saves, is stored cleaned, and a vendor
// saved again under its own name is not its own duplicate. Renaming another
// vendor onto a twin is refused.
func TestR3TextBVendorDistinctNameSaves(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	perms := EmptyPermissions()
	in := validVendorInput()
	in.Name = "Acme ₹ Traders"
	first, err := s.CreateVendor(ctx, admin, in)
	if err != nil {
		t.Fatal(err)
	}
	in.Name = "  Acme\u00a0₹  Traders  Bengaluru\u200b "
	second, err := s.CreateVendor(ctx, admin, in)
	if err != nil {
		t.Fatalf("a different name was refused: %v", err)
	}
	v, err := s.Vendor(ctx, second, perms)
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "Acme ₹ Traders Bengaluru" {
		t.Errorf("stored name = %q, want the cleaned name", v.Name)
	}
	in.Name = "acme ₹ traders"
	if err := s.UpdateVendor(ctx, admin, first, in, perms); err != nil {
		t.Errorf("re-saving a vendor under its own name (new case) was refused: %v", err)
	}
	if err := s.UpdateVendor(ctx, admin, second, in, perms); !r3TextBTwinRefusal(err) {
		t.Errorf("renaming onto a twin: err = %v, want the twin-name refusal", err)
	}
}

// R3-15: a vendor name of invisible characters only is blank, and a name is
// at most 120 characters.
func TestR3TextBVendorNameBlankAndLength(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	for _, blank := range []string{"\u200b", "\u200b\u00a0\ufeff", "\u202e", "\u200d", " \u200c ", "\u200c\u200d"} {
		in := validVendorInput()
		in.Name = blank
		if _, err := s.CreateVendor(ctx, admin, in); !errors.Is(err, ErrValidation) {
			t.Errorf("%q: err = %v, want ErrValidation", blank, err)
		}
	}
	in := validVendorInput()
	in.Name = strings.Repeat("क", 121)
	var tooLong NameTooLongError
	if _, err := s.CreateVendor(ctx, admin, in); !errors.As(err, &tooLong) {
		t.Errorf("121 characters: err = %v, want NameTooLongError", err)
	}
	in.Name = strings.Repeat("क", 120)
	if _, err := s.CreateVendor(ctx, admin, in); err != nil {
		t.Errorf("120 characters (360 bytes) was refused: %v", err)
	}
}

// r3TextBRawVendor inserts a vendor row as an older build stored it, without
// a name key.
func r3TextBRawVendor(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	res, err := s.DB().Exec(`INSERT INTO vendors(name,vendor_type,status) VALUES(?,'company','active')`, name)
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// r3TextBRunNameKeyMigration runs v36 again over the stored rows.
func r3TextBRunNameKeyMigration(t *testing.T, s *Store) {
	t.Helper()
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := upVendorNameKey(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// R3-15: v36 back-fills every vendor's name key, keeps stored twins as they
// are (never merged) and lists each twin for the admin in the audit log, once.
func TestR3TextBNameKeyBackfillListsTwins(t *testing.T) {
	s := newTestStore(t)
	a := r3TextBRawVendor(t, s, "Acme ₹ Traders")
	b := r3TextBRawVendor(t, s, "Acme\u00a0₹ Traders")
	c := r3TextBRawVendor(t, s, "Śrī Ganesh")
	d := r3TextBRawVendor(t, s, "ŚRĪ GANESH")
	other := r3TextBRawVendor(t, s, "Kaveri Logistics")
	r3TextBRunNameKeyMigration(t, s)
	r3TextBRunNameKeyMigration(t, s) // safe to re-run

	keys := map[int64]string{}
	rows, err := s.DB().Query(`SELECT id, name_key FROM vendors`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var k string
		if err := rows.Scan(&id, &k); err != nil {
			t.Fatal(err)
		}
		keys[id] = k
	}
	rows.Close()
	if len(keys) != 5 {
		t.Fatalf("%d vendors after the backfill, want 5 (twins kept)", len(keys))
	}
	if keys[a] == "" || keys[a] != keys[b] || keys[c] != keys[d] || keys[a] == keys[other] {
		t.Fatalf("keys = %v", keys)
	}
	for _, id := range []int64{a, b, c, d} {
		var n int
		var summary string
		if err := s.DB().QueryRow(`SELECT COUNT(*), COALESCE(MAX(summary),'') FROM audit_log WHERE entity_type='vendor' AND entity_id=? AND action='name_clash'`, id).Scan(&n, &summary); err != nil {
			t.Fatal(err)
		}
		if n != 1 || !strings.Contains(summary, "Rename") {
			t.Errorf("vendor %d: %d name-clash audit rows (%q), want 1", id, n, summary)
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_id=? AND action='name_clash'`, other).Scan(&n); err != nil || n != 0 {
		t.Errorf("a vendor with no twin got %d name-clash rows (%v)", n, err)
	}
}

// R3-15 (INP-03): the duplicate-invoice guard sees through a twin vendor, so
// the same invoice cannot be raised again by picking the look-alike.
func TestR3TextBDuplicateInvoiceSeesTwinVendors(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	first := r3TextBRawVendor(t, s, "Acme ₹ Traders")
	twin := r3TextBRawVendor(t, s, "Acme\u00a0₹ Traders")
	other := r3TextBRawVendor(t, s, "Kaveri Logistics")
	r3TextBRunNameKeyMigration(t, s)
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, first, "INV-9", "")); err != nil {
		t.Fatal(err)
	}
	in := r2DupinvInvoice(mgr, headID, twin, "INV-9", "")
	dups, err := s.DuplicateInvoices(ctx, in, 0, RequestListOptions{Scope: ScopeAll, ViewerID: req.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(dups) != 1 {
		t.Errorf("the warning lists %d matches for the twin vendor, want 1", len(dups))
	}
	if _, err := s.CreateRequest(ctx, req, in); !errors.Is(err, ErrDuplicateInvoice) {
		t.Errorf("same invoice on the twin vendor: err = %v, want ErrDuplicateInvoice", err)
	}
	// Positive controls: another vendor, or a long enough reason.
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, other, "INV-9", "")); err != nil {
		t.Errorf("same invoice number from a different vendor was refused: %v", err)
	}
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, twin, "INV-9", "billed twice on purpose")); err != nil {
		t.Errorf("an override reason did not let the twin's invoice save: %v", err)
	}
}

// R3-15 (ADM-14): project and head names that differ only in the case of a
// non-ASCII letter, or in spacing, are the same name.
func TestR3TextBProjectAndHeadNamesFoldUnicode(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	pid, err := s.UpsertProject(ctx, 0, "Ärzte Haus", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, twin := range []string{"ärzte haus", "Ärzte\u00a0Haus", "Ärzte  Haus\u200b"} {
		if _, err := s.UpsertProject(ctx, 0, twin, true, 2); !errors.Is(err, ErrDuplicate) {
			t.Errorf("project %q: err = %v, want ErrDuplicate", twin, err)
		}
	}
	if _, err := s.UpsertHead(ctx, 0, pid, "Śrī Rent", "5", true, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertHead(ctx, 0, pid, "ŚRĪ RENT", "5", true, 2); !errors.Is(err, ErrDuplicate) {
		t.Errorf("head twin: err = %v, want ErrDuplicate", err)
	}
	// Positive controls: a different name, the same head name under another
	// project, and a record re-saved under its own name.
	other, err := s.UpsertProject(ctx, 0, "Ärzte Klinik", true, 2)
	if err != nil {
		t.Fatalf("a different project name was refused: %v", err)
	}
	if _, err := s.UpsertHead(ctx, 0, other, "ŚRĪ RENT", "5", true, 1); err != nil {
		t.Errorf("the same head name under another project was refused: %v", err)
	}
	if _, err := s.UpsertProject(ctx, pid, "ärzte haus", true, 1); err != nil {
		t.Errorf("re-saving a project under its own name was refused: %v", err)
	}
}

// R3-15 (ADM-14): the budget planner's new project and head checks fold the
// same way.
func TestR3TextBPlannerNamesFoldUnicode(t *testing.T) {
	s, u, _ := plannerFixture(t)
	ctx := context.Background()
	if _, err := s.UpsertProject(ctx, 0, "Ärzte Haus", true, 2); err != nil {
		t.Fatal(err)
	}
	plan := BudgetPlan{Month: "2026-09", Projects: []PlanProject{{Name: "ärzte haus", Heads: []PlanHead{{Name: "Rent", Lines: []PlanLine{{Description: "x", Amount: 100}}}}}}}
	if err := s.SaveBudgetPlan(ctx, u, plan, false); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("planner project twin: err = %v, want already exists", err)
	}
	plan.Projects[0].Name = "Ärzte Klinik"
	plan.Projects[0].Heads = []PlanHead{{Name: "Śrī Rent", Lines: []PlanLine{{Description: "x", Amount: 100}}}, {Name: "ŚRĪ RENT", Lines: []PlanLine{{Description: "y", Amount: 100}}}}
	if err := s.SaveBudgetPlan(ctx, u, plan, false); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("planner head twins: err = %v, want already exists", err)
	}
	plan.Projects[0].Heads = plan.Projects[0].Heads[:1]
	if err := s.SaveBudgetPlan(ctx, u, plan, false); err != nil {
		t.Errorf("a plan with distinct names was refused: %v", err)
	}
}

// R3-15 (ADM-06): a statutory category name already used by another category
// (case and spacing ignored) is refused, and the name and authority are at
// most 120 characters.
func TestR3TextBStatutoryCategoryNames(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	var gst, pt int64
	if err := s.DB().QueryRow(`SELECT id FROM statutory_categories WHERE code='gst'`).Scan(&gst); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT id FROM statutory_categories WHERE code='pt'`).Scan(&pt); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TDS — tax deducted at source", "tds — TAX deducted\u00a0at source\u200b"} {
		if _, err := s.UpsertStatutoryCategory(ctx, admin, gst, name, "CBIC", true, 30); !errors.Is(err, ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), "another statutory category") {
			t.Errorf("%q: err = %v, want refused as another category's name", name, err)
		}
	}
	long := strings.Repeat("G", 121)
	if _, err := s.UpsertStatutoryCategory(ctx, admin, pt, long, "State", true, 60); !errors.Is(err, ErrValidation) {
		t.Errorf("121-character name: err = %v, want ErrValidation", err)
	}
	if _, err := s.UpsertStatutoryCategory(ctx, admin, pt, "Professional tax", long, true, 60); !errors.Is(err, ErrValidation) {
		t.Errorf("121-character authority: err = %v, want ErrValidation", err)
	}
	if _, err := s.UpsertStatutoryCategory(ctx, admin, pt, "\u200b", "State", true, 60); !errors.Is(err, ErrValidation) {
		t.Errorf("invisible name: err = %v, want ErrValidation", err)
	}
	// Positive controls: its own name in another case, and 120 characters.
	if _, err := s.UpsertStatutoryCategory(ctx, admin, gst, "gst", "CBIC", true, 30); err != nil {
		t.Errorf("re-saving GST under its own name was refused: %v", err)
	}
	if _, err := s.UpsertStatutoryCategory(ctx, admin, pt, strings.Repeat("प", 120), strings.Repeat("A", 120), true, 60); err != nil {
		t.Errorf("120-character name and authority were refused: %v", err)
	}
}

// R3-15 (INP-06, ADM-07): a user's email is one bare address.
func TestR3TextBUserEmailIsOneAddress(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	for _, bad := range []string{"@", "rani@", "a@b.test,attacker@evil.example", "bob@x.in, eve@evil.example", "Rani Two <rani2@x.test>", "two words@x.test", "@x.test"} {
		if _, err := s.CreateUser(ctx, bad, "Someone", "hash", "data_entry", true); !errors.Is(err, ErrValidation) {
			t.Errorf("%q: err = %v, want ErrValidation", bad, err)
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d refused users were stored (%v)", n, err)
	}
	// Positive control: a plain address, cleaned of case and invisible
	// characters, still saves.
	id, err := s.CreateUser(ctx, " Rani.Two@Example.in\u200b", "Rani", "hash", "data_entry", true)
	if err != nil {
		t.Fatalf("a valid address was refused: %v", err)
	}
	u, err := s.UserByID(ctx, id)
	if err != nil || u.Email != "rani.two@example.in" {
		t.Fatalf("stored email = %q (%v)", u.Email, err)
	}
}

// R3-15 (INP-05): statutory periods start in 2000.
func TestR3TextBValidPeriodFloor(t *testing.T) {
	for _, tc := range []struct {
		kind, period string
		want         bool
	}{
		{"month", "0026-10", false},
		{"month", "1999-12", false},
		{"month", "2000-01", true},
		{"month", "2026-10", true},
		{"quarter_or_fy", "FY0026-27", false},
		{"quarter_or_fy", "FY1999-00", false},
		{"quarter_or_fy", "FY2000-01", true},
		{"quarter_or_fy", "FY2026-27-Q3", true},
	} {
		if got := ValidPeriod(tc.kind, tc.period); got != tc.want {
			t.Errorf("ValidPeriod(%q, %q) = %v, want %v", tc.kind, tc.period, got, tc.want)
		}
	}
}

// R3-15 (INP-05): a statutory due date before 2000 is refused; a due date in
// the past after that still saves (R2-8a).
func TestR3TextBStatutoryDueDateFloor(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	for _, due := range []string{"0026-11-07", "1900-01-01", "1999-12-31"} {
		in := p.tdsInput()
		in.NeededBy = due
		if _, err := s.CreateRequest(ctx, p.am, in); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "2000") {
			t.Errorf("due %s: err = %v, want refused with the 2000 floor", due, err)
		}
	}
	in := p.tdsInput()
	in.StatutoryPeriod, in.ShortTitle, in.NeededBy = "2001-03", "TDS for March 2001", "2001-04-07"
	if _, err := s.CreateRequest(ctx, p.am, in); err != nil {
		t.Errorf("a past due date after 2000 was refused: %v", err)
	}
}

// r3TextBTwinRefusal reports whether err is the refusal of a name another
// vendor already has, naming that vendor.
func r3TextBTwinRefusal(err error) bool {
	return errors.Is(err, ErrDuplicate) && strings.Contains(err.Error(), "already has this name. Rename one of them.")
}

// R3-15 review: the stored vendor name keeps ZWNJ and ZWJ, which shape
// Indian scripts, and loses every other format, control and bidi character.
// The key drops the joiners, so a joiner-less twin is still refused.
func TestR3TextBVendorNameKeepsJoiners(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	perms := EmptyPermissions()
	for _, tc := range []struct{ name, twin string }{
		{"ന്\u200d ട്രേഡേഴ്സ്", "ന് ട്രേഡേഴ്സ്"},
		{"क्\u200dष", "क्ष"},
		{"रा\u200cम", "राम"},
	} {
		in := validVendorInput()
		in.Name = tc.name
		id, err := s.CreateVendor(ctx, admin, in)
		if err != nil {
			t.Fatalf("%q: %v", tc.name, err)
		}
		v, err := s.Vendor(ctx, id, perms)
		if err != nil || v.Name != tc.name {
			t.Errorf("stored %q (%v), want %q unchanged", v.Name, err, tc.name)
		}
		in.Name = tc.twin
		if _, err := s.CreateVendor(ctx, admin, in); !r3TextBTwinRefusal(err) {
			t.Errorf("joiner-less twin %q: err = %v, want the twin-name refusal", tc.twin, err)
		}
	}
	in := validVendorInput()
	in.Name = "\u202eBeta\u0001 \u200bTraders\ufeff"
	id, err := s.CreateVendor(ctx, admin, in)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Vendor(ctx, id, perms); v.Name != "Beta Traders" {
		t.Errorf("stored %q, want bidi, control and other format characters dropped", v.Name)
	}
}

// R3-15 review: the key folds the hyphen family to "-", as InvoiceKey does.
func TestR3TextBVendorNameKeyFoldsHyphens(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	in := validVendorInput()
	in.Name = "Shree-Ganesh Traders"
	if _, err := s.CreateVendor(ctx, admin, in); err != nil {
		t.Fatal(err)
	}
	for _, twin := range []string{"Shree\u2013Ganesh Traders", "Shree\u2010Ganesh Traders", "Shree\u2212Ganesh Traders"} {
		in.Name = twin
		if _, err := s.CreateVendor(ctx, admin, in); !r3TextBTwinRefusal(err) {
			t.Errorf("%q: err = %v, want the twin-name refusal", twin, err)
		}
	}
	in.Name = "Shree Ganesh Stores" // positive control: another name (since V-req-14 a hyphen reads as a space)
	if _, err := s.CreateVendor(ctx, admin, in); err != nil {
		t.Errorf("a different name was refused: %v", err)
	}
}

// R3-15 review: CheckVendorName, which the form calls before asking to
// confirm a deactivation, refuses a stored twin and names the other vendor.
func TestR3TextBCheckVendorNameNamesTheTwin(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	first := r3TextBRawVendor(t, s, "Acme ₹ Traders")
	twin := r3TextBRawVendor(t, s, "Acme\u00a0₹ Traders")
	other := r3TextBRawVendor(t, s, "Kaveri Logistics")
	r3TextBRunNameKeyMigration(t, s)
	err := s.CheckVendorName(ctx, twin, "Acme ₹ Traders")
	if !r3TextBTwinRefusal(err) || !strings.Contains(err.Error(), "Another vendor, Acme ₹ Traders, already") {
		t.Errorf("err = %v, want the refusal naming vendor %d", err, first)
	}
	if err := s.CheckVendorName(ctx, other, "Kaveri Logistics"); err != nil {
		t.Errorf("a vendor with no twin was refused: %v", err)
	}
}

// R3-15 review: a statutory period is no later than the next financial year
// on the app's local clock.
func TestR3TextBPeriodCeiling(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		period string
		beyond bool
	}{
		{"2028-03", false}, {"2028-04", true}, {"2026-11", false},
		{"FY2027-28", false}, {"FY2027-28-Q4", false}, {"FY2028-29", true}, {"FY9999-00", true},
	} {
		if got := PeriodBeyondNextFY(tc.period, now); got != tc.beyond {
			t.Errorf("PeriodBeyondNextFY(%q) = %v, want %v", tc.period, got, tc.beyond)
		}
	}
	jan := time.Date(2027, 1, 15, 10, 0, 0, 0, time.Local) // still FY2026-27
	if PeriodBeyondNextFY("2028-03", jan) || !PeriodBeyondNextFY("2028-04", jan) {
		t.Error("January must belong to the financial year that began the April before")
	}

	ctx := context.Background()
	s := newTestStore(t)
	p := seedStatutoryParty(t, s)
	start := time.Now().Year()
	if time.Now().Month() < time.April {
		start--
	}
	in := p.tdsInput()
	in.StatutoryPeriod = fmt.Sprintf("%04d-04", start+2)
	if _, err := s.CreateRequest(ctx, p.am, in); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "next financial year") {
		t.Errorf("period %s: err = %v, want refused beyond the next financial year", in.StatutoryPeriod, err)
	}
	in.StatutoryPeriod = fmt.Sprintf("%04d-03", start+2) // positive control: the last month allowed
	if _, err := s.CreateRequest(ctx, p.am, in); err != nil {
		t.Errorf("period %s was refused: %v", in.StatutoryPeriod, err)
	}
}
