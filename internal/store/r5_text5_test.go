package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Round 5, task TEXT5 (ruling R5-12): CleanToken strips control characters
// (Cc) as well as format characters, migration v49 back-fills the keys built
// from it, and IsBlank treats filler characters as blank.

// r5Text5Controls are control characters that draw nothing: C0, DEL and C1.
var r5Text5Controls = []string{"\x01", "\x1f", "\x7f", "\u0080", "\u009f"}

// INP-01: an invoice number that differs from a live one only by a control
// character is the same invoice to the warning and to the save check.
func TestR5Text5ControlCharInvoiceIsDuplicate(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Acme Traders")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-500", "")); err != nil {
		t.Fatal(err)
	}
	for _, c := range r5Text5Controls {
		for _, variant := range []string{"DUP-500" + c, c + "DUP-500", "DUP" + c + "-500"} {
			in := r2DupinvInvoice(mgr, headID, vendorID, variant, "")
			dups, err := s.DuplicateInvoices(ctx, in, 0, RequestListOptions{Scope: ScopeAll, ViewerID: req.ID})
			if err != nil {
				t.Fatal(err)
			}
			if len(dups) != 1 {
				t.Errorf("%q: the warning lists %d matches, want 1", variant, len(dups))
			}
			if _, err := s.CreateRequest(ctx, req, in); !errors.Is(err, ErrDuplicateInvoice) {
				t.Errorf("%q: saved without an override reason (err = %v)", variant, err)
			}
		}
	}
}

// Positive control: a different number still saves, and a control-character
// copy given an override reason saves with the control character stripped
// from the stored number and key.
func TestR5Text5ControlCharInvoiceOverrideSavesClean(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Acme Traders")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-500", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-501", "")); err != nil {
		t.Errorf("a different number was refused: %v", err)
	}
	id, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-500\x01", "second copy, agreed with vendor"))
	if err != nil {
		t.Fatalf("an override reason was refused: %v", err)
	}
	var no, key string
	if err := s.DB().QueryRow(`SELECT invoice_no, invoice_key FROM payment_requests WHERE id=?`, id).Scan(&no, &key); err != nil {
		t.Fatal(err)
	}
	if no != "DUP-500" || key != "dup500" {
		t.Errorf("stored invoice_no %q, invoice_key %q; want DUP-500, dup500 (V-req-12: no dashes)", no, key)
	}
}

// CleanToken drops control characters; tabs, line breaks and NEL (U+0085)
// still fold to one space, and format characters are still dropped.
func TestR5Text5CleanTokenStripsControls(t *testing.T) {
	for in, want := range map[string]string{
		"A\x00B\x01C\x07\x1b\x7f":  "ABC",
		"\u0080UTR\u009f-77\u0090": "UTR-77",
		"A\tB\nC\u0085D":           "A B C D",
		" DUP​-500‮ ":              "DUP-500",
		"ＤＵＰ－５００":                  "ＤＵＰ－５００", // width is InvoiceKey's job, not CleanToken's
		"DUP-500ㅤ":                 "DUP-500",
		"ᅟDUP⠀-500️":               "DUP-500",
		"ㅤ AㅤB ⠀":                  "AB", // a filler inside a word goes, like U+200B
	} {
		if got := CleanToken(in); got != want {
			t.Errorf("CleanToken(%q) = %q, want %q", in, got, want)
		}
	}
}

// Emails go through CleanToken too: a control character typed into a new
// user's email is dropped, and one typed at sign-in still finds the user.
func TestR5Text5EmailControlCharIsCleaned(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id, err := s.CreateUser(ctx, "rani\x01@example.com", "Rani", "x", "data_entry", true)
	if err != nil {
		t.Fatal(err)
	}
	var email string
	if err := s.DB().QueryRow(`SELECT email FROM users WHERE id=?`, id).Scan(&email); err != nil || email != "rani@example.com" {
		t.Fatalf("stored email %q (%v), want rani@example.com", email, err)
	}
	for _, typed := range []string{"rani@example.com", "rani@example.com\x7f", "\u0080Rani@example.com", "rani\u3164@example.com"} {
		u, err := s.UserByEmail(ctx, typed)
		if err != nil || u.ID != id {
			t.Errorf("UserByEmail(%q) = %d, %v; want user %d", typed, u.ID, err, id)
		}
	}
	for _, twin := range []string{"rani@example.com\x1f", "rani@example.com\u3164", "\u2800rani@example.com"} {
		if _, err := s.CreateUser(ctx, twin, "Rani Two", "x", "data_entry", true); !errors.Is(err, ErrDuplicate) {
			t.Errorf("an invisible-character twin %q of a stored email: err = %v, want ErrDuplicate", twin, err)
		}
	}
}

// v49 is listed once, as the invoice-key back-fill.
func TestR5Text5MigrationV49IsListed(t *testing.T) {
	var found int
	for _, m := range migrations {
		if m.Version == 49 {
			found++
			if m.Name != "invoice_key_controls" {
				t.Errorf("v49 is %q, want invoice_key_controls", m.Name)
			}
		}
	}
	if found != 1 {
		t.Fatalf("v49 is listed %d times, want once", found)
	}
}

// runR5Text5V49 runs migration v49's Up in its own transaction.
func runR5Text5V49(t *testing.T, s *Store) {
	t.Helper()
	var up func(*sql.Tx) error
	for _, m := range migrations {
		if m.Version == 49 {
			up = m.Up
		}
	}
	if up == nil {
		t.Fatal("no migration v49")
	}
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := up(tx); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// INP-01: v49 re-keys invoice numbers stored with a control character, so the
// guard matches them against new requests and new requests against them. Two
// rows that now share a key are both kept: invoice_key has no unique index,
// and sharing one is what makes the duplicate warning show.
func TestR5Text5MigrationV49BackfillsInvoiceKey(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Acme Traders")
	plain, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-500", ""))
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "OLD-9", ""))
	if err != nil {
		t.Fatal(err)
	}
	ctrl, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-777", ""))
	if err != nil {
		t.Fatal(err)
	}
	filler, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "FIL-3", ""))
	if err != nil {
		t.Fatal(err)
	}
	// As stored before v49: the control or filler character is in the number and in the key.
	for id, no := range map[int64]string{old: "OLD-9\x01", ctrl: "DUP-500\u0080", filler: "FIL-3\u3164"} {
		if _, err := s.DB().Exec(`UPDATE payment_requests SET invoice_no=?, invoice_key=? WHERE id=?`, no, strings.ToLower(no), id); err != nil {
			t.Fatal(err)
		}
	}
	runR5Text5V49(t, s)
	runR5Text5V49(t, s) // safe to re-run
	for id, want := range map[int64]string{plain: "dup500", old: "old9", ctrl: "dup500", filler: "fil3"} {
		var key string
		if err := s.DB().QueryRow(`SELECT invoice_key FROM payment_requests WHERE id=?`, id).Scan(&key); err != nil || key != want {
			t.Errorf("request %d: invoice_key %q (%v), want %q", id, key, err, want)
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM payment_requests WHERE id IN (?,?,?,?)`, plain, old, ctrl, filler).Scan(&n); err != nil || n != 4 {
		t.Fatalf("%d of the 4 rows remain (%v)", n, err)
	}
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "FIL-3", "")); !errors.Is(err, ErrDuplicateInvoice) {
		t.Errorf("a new FIL-3 is not matched to the back-filled filler row: %v", err)
	}
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "OLD-9", "")); !errors.Is(err, ErrDuplicateInvoice) {
		t.Errorf("a new OLD-9 is not matched to the back-filled row: %v", err)
	}
	dups, err := s.DuplicateInvoices(ctx, r2DupinvInvoice(mgr, headID, vendorID, "DUP-500", ""), plain, RequestListOptions{Scope: ScopeAll, ViewerID: req.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(dups) != 1 || dups[0].ID != ctrl {
		t.Errorf("DUP-500's warning lists %v, want the back-filled request %d", dups, ctrl)
	}
}

// NameKey is built from CleanToken too, so v49 re-keys vendor names stored
// with a control character; a vendor that becomes another's twin is kept and
// listed in the audit log, as v36 lists them.
func TestR5Text5MigrationV49BackfillsVendorNameKey(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	plain := seedTestVendor(t, s, "Kaveri Logistics")
	ctrl := seedTestVendor(t, s, "Kaveri Freight")
	filler := seedTestVendor(t, s, "Kaveri Couriers")
	for id, name := range map[int64]string{ctrl: "Kaveri\x01 Logistics", filler: "Kaveri Logistics\u3164"} {
		if _, err := s.DB().Exec(`UPDATE vendors SET name=?, name_key=? WHERE id=?`, name, strings.ToLower(name), id); err != nil {
			t.Fatal(err)
		}
	}
	runR5Text5V49(t, s)
	runR5Text5V49(t, s)
	for _, id := range []int64{ctrl, filler} {
		var key string
		if err := s.DB().QueryRow(`SELECT name_key FROM vendors WHERE id=?`, id).Scan(&key); err != nil || key != "kaveri logistics" {
			t.Errorf("vendor %d: name_key %q (%v), want kaveri logistics", id, key, err)
		}
	}
	for _, id := range []int64{plain, ctrl, filler} {
		var n int
		if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE entity_type='vendor' AND entity_id=? AND action='name_clash'`, id).Scan(&n); err != nil || n != 1 {
			t.Errorf("vendor %d: %d name_clash audit rows (%v), want 1", id, n, err)
		}
	}
}

// r5Text5Fillers are texts of letters and symbols that draw nothing.
var r5Text5Fillers = []string{
	"ㅤ",           // HANGUL FILLER
	"ᅟㅤ",          // HANGUL CHOSEONG FILLER, HANGUL FILLER
	"ᅠ",           // HANGUL JUNGSEONG FILLER
	"ﾠ",           // HALFWIDTH HANGUL FILLER
	"⠀⠀",          // BRAILLE PATTERN BLANK
	"͏",           // COMBINING GRAPHEME JOINER
	"឴឵",          // KHMER VOWEL INHERENT AQ, AA
	"️\U000e0100", // variation selectors
	" ㅤ ⠀\t\n",    // fillers among whitespace
}

// INP-04: a text of filler characters is blank.
func TestR5Text5FillersAreBlank(t *testing.T) {
	for _, f := range r5Text5Fillers {
		if !IsBlank(f) {
			t.Errorf("IsBlank(%q) = false, want true", f)
		}
		if got := CleanLine(f); got != "" {
			t.Errorf("CleanLine(%q) = %q, want blank", f, got)
		}
	}
	if n := visibleRunes(strings.Repeat("ㅤ", 10)); n != 0 {
		t.Errorf("ten Hangul fillers count %d visible characters, want 0", n)
	}
}

// Positive control: real text that holds a filler-like or joining character
// is not blank, keeps the character, and counts its visible letters.
func TestR5Text5RealTextIsNotBlank(t *testing.T) {
	for _, text := range []string{"한", "ㅤA", "⠁", "❤️", "കാര്‍‍ത്തിക്", "क्‍ष", "R"} {
		if IsBlank(text) {
			t.Errorf("IsBlank(%q) = true, want false", text)
		}
	}
	if got := CleanLine("ㅤA"); got != "ㅤA" {
		t.Errorf("CleanLine kept %q, want the filler kept beside real text", got)
	}
	if got := CleanLine("ക്‍ഷ"); got != "ക്‍ഷ" {
		t.Errorf("CleanLine dropped the ZWJ: %q", got)
	}
	if n := visibleRunes("ㅤ" + strings.Repeat("ab", 5)); n != 10 {
		t.Errorf("visibleRunes = %d, want 10", n)
	}
}

// INP-04: the hunter's request, with a filler title, a Braille-blank purpose
// and an override reason of ten fillers, is refused; so is a filler
// rejection reason.
func TestR5Text5FillerRequestRefused(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Acme Traders")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-600", "")); err != nil {
		t.Fatal(err)
	}
	title := r2DupinvInvoice(mgr, headID, vendorID, "NEW-1", "")
	title.ShortTitle = "ㅤ"
	if _, err := s.CreateRequest(ctx, req, title); !errors.Is(err, ErrValidation) {
		t.Errorf("a filler short title: err = %v, want ErrValidation", err)
	}
	purpose := r2DupinvInvoice(mgr, headID, vendorID, "NEW-2", "")
	purpose.Purpose = "⠀⠀"
	if _, err := s.CreateRequest(ctx, req, purpose); !errors.Is(err, ErrValidation) {
		t.Errorf("a Braille-blank purpose: err = %v, want ErrValidation", err)
	}
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-600", strings.Repeat("ㅤ", 10))); !errors.Is(err, ErrDuplicateInvoice) {
		t.Errorf("an override reason of ten fillers: err = %v, want ErrDuplicateInvoice", err)
	}
	id, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "NEW-3", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RejectRequest(ctx, mgr, id, "ᅟㅤ"); !errors.Is(err, ErrValidation) {
		t.Errorf("a filler rejection reason: err = %v, want ErrValidation", err)
	}
}

// Positive control: the same request with real text saves, a real override
// reason saves, and a real rejection reason is accepted.
func TestR5Text5RealTextRequestSaves(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Acme Traders")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-600", "")); err != nil {
		t.Fatal(err)
	}
	in := r2DupinvInvoice(mgr, headID, vendorID, "DUP-600", "ㅤvendor re-billed, agreed")
	in.ShortTitle, in.Purpose = "한글 청구서", "⠁ freight"
	id, err := s.CreateRequest(ctx, req, in)
	if err != nil {
		t.Fatalf("real text was refused: %v", err)
	}
	if err := s.RejectRequest(ctx, mgr, id, "ㅤwrong head"); err != nil {
		t.Errorf("a real rejection reason was refused: %v", err)
	}
}

// Fillers draw nothing, so CleanToken strips them as it strips control
// characters: an invoice number that differs only by a filler is the same
// invoice to the warning and to the save check.
func TestR5Text5FillerInvoiceIsDuplicate(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Acme Traders")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-500", "")); err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"DUP-500\u3164", "\u115fDUP-500", "DUP\uffa0-500", "DUP-500\u2800", "DUP-500\ufe0f", "DUP-\u034f500"} {
		in := r2DupinvInvoice(mgr, headID, vendorID, variant, "")
		dups, err := s.DuplicateInvoices(ctx, in, 0, RequestListOptions{Scope: ScopeAll, ViewerID: req.ID})
		if err != nil {
			t.Fatal(err)
		}
		if len(dups) != 1 {
			t.Errorf("%q: the warning lists %d matches, want 1", variant, len(dups))
		}
		if _, err := s.CreateRequest(ctx, req, in); !errors.Is(err, ErrDuplicateInvoice) {
			t.Errorf("%q: saved without an override reason (err = %v)", variant, err)
		}
	}
}

// Positive control: a filler-suffixed copy with an override reason saves
// with the filler stripped, a different number saves, and a real Hangul
// letter in a number is kept and makes a different invoice.
func TestR5Text5FillerInvoiceOverrideSavesClean(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, headID := seedRequestActors(t, s)
	vendorID := seedTestVendor(t, s, "Acme Traders")
	if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-500", "")); err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, "DUP-500\u3164", "second copy, agreed with vendor"))
	if err != nil {
		t.Fatalf("an override reason was refused: %v", err)
	}
	var no, key string
	if err := s.DB().QueryRow(`SELECT invoice_no, invoice_key FROM payment_requests WHERE id=?`, id).Scan(&no, &key); err != nil {
		t.Fatal(err)
	}
	if no != "DUP-500" || key != "dup500" {
		t.Errorf("stored invoice_no %q, invoice_key %q; want DUP-500, dup500 (V-req-12: no dashes)", no, key)
	}
	for _, other := range []string{"DUP-501", "DUP-500한"} {
		if _, err := s.CreateRequest(ctx, req, r2DupinvInvoice(mgr, headID, vendorID, other, "")); err != nil {
			t.Errorf("%q was refused as a duplicate of DUP-500: %v", other, err)
		}
	}
}

// Statutory category names: a name of fillers alone is refused as blank, and
// a filler-suffixed twin of the TDS category is refused as a duplicate
// (NameKey). It does not check the stored form, which is the cleaner's
// business (ADMIN5 moves it to CleanLine).
func TestR5Text5StatutoryCategoryFillers(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	admin := seedUser(t, s, "qa@example.com", "QA User", "admin")
	var pt int64
	if err := s.DB().QueryRow(`SELECT id FROM statutory_categories WHERE code='pt'`).Scan(&pt); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertStatutoryCategory(ctx, admin, pt, "ㅤ⠀", "State", true, 60); !errors.Is(err, ErrValidation) {
		t.Errorf("a filler-only name: err = %v, want ErrValidation", err)
	}
	if _, err := s.UpsertStatutoryCategory(ctx, admin, pt, "TDS — tax deducted at sourceㅤ", "State", true, 60); !errors.Is(err, ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), "another statutory category") {
		t.Errorf("a filler twin of the TDS category: err = %v, want refused as another category's name", err)
	}
}

// A vendor that v36 already listed as another's twin gets a fresh name_clash
// line from v49 when a third vendor joins its twin group under the new key,
// and the line names the newcomer. A second run adds no line.
func TestR5Text5MigrationV49RelistsChangedTwinGroup(t *testing.T) {
	s := newTestStore(t)
	a := seedTestVendor(t, s, "Kaveri Logistics")
	b := seedTestVendor(t, s, "Kaveri Freight")
	c := seedTestVendor(t, s, "Kaveri Couriers")
	// As stored before v49: B is a twin v36 found and listed; C held a filler,
	// so its old key kept it apart.
	if _, err := s.DB().Exec(`UPDATE vendors SET name=?, name_key=? WHERE id=?`, "Kaveri  Logistics", "kaveri logistics", b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE vendors SET name=?, name_key=? WHERE id=?`, "Kaveri Logisticsㅤ", "kaveri logisticsᅠ", c); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{a, b} {
		if _, err := s.DB().Exec(`INSERT INTO audit_log(actor_name,action,entity_type,entity_id,summary) VALUES('Fervid Budget','name_clash','vendor',?,'listed by v36')`, id); err != nil {
			t.Fatal(err)
		}
	}
	count := func(id int64) int {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='vendor' AND entity_id=? AND action='name_clash'`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	runR5Text5V49(t, s)
	var newest string
	if err := s.DB().QueryRow(`SELECT summary FROM audit_log WHERE entity_type='vendor' AND entity_id=? AND action='name_clash' ORDER BY id DESC LIMIT 1`, a).Scan(&newest); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(newest, fmt.Sprintf("vendor #%d", c)) {
		t.Errorf("A's newest name_clash line does not name C (#%d): %q", c, newest)
	}
	want := map[int64]int{a: 2, b: 2, c: 1}
	for id, n := range want {
		if got := count(id); got != n {
			t.Errorf("vendor %d: %d name_clash lines, want %d", id, got, n)
		}
	}
	runR5Text5V49(t, s)
	for id, n := range want {
		if got := count(id); got != n {
			t.Errorf("after a re-run, vendor %d: %d name_clash lines, want %d", id, got, n)
		}
	}
}
