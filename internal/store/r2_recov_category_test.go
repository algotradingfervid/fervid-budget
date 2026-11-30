package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// r2RecovCategory returns the category saved under name.
func r2RecovCategory(t *testing.T, s *Store, name string) RecoverableCategory {
	t.Helper()
	cats, err := s.ListRecoverableCategories(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cats {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no recoverable category named %q", name)
	return RecoverableCategory{}
}

// ADM-05: a category name in an Indian script (or with accents) is a real
// name. Its code keeps the name's letters, and two names that share only their
// digits get different codes.
func TestR2RecovCategoryAcceptsNamesInAnyScript(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	codes := map[string]string{}
	for _, name := range []string{"जमानत राशि", "जमानत 2026", "बयाना 2026", "Kaution ÄÖÜ"} {
		if _, err := s.UpsertRecoverableCategory(ctx, actor, 0, name, false, false, true, 95); err != nil {
			t.Fatalf("create %q: %v", name, err)
		}
		c := r2RecovCategory(t, s, name)
		if c.Code == "" {
			t.Fatalf("%q was saved with no code", name)
		}
		if other, taken := codes[c.Code]; taken {
			t.Fatalf("%q and %q share the code %q", name, other, c.Code)
		}
		codes[c.Code] = name
	}
	if c := r2RecovCategory(t, s, "जमानत राशि"); c.Code != "जमानत_राशि" {
		t.Fatalf("code for जमानत राशि = %q, want जमानत_राशि", c.Code)
	}
	if c := r2RecovCategory(t, s, "Kaution ÄÖÜ"); c.Code != "kaution_äöü" {
		t.Fatalf("code for Kaution ÄÖÜ = %q, want kaution_äöü", c.Code)
	}
}

// A category in an Indian script can be used on a request: its code is the
// identity the request validator resolves rules by.
func TestR2RecovIndicCategoryIsUsableOnARequest(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	req, mgr, _ := seedRequestActors(t, s)
	admin, _ := s.UserByID(ctx, mgr.ID)
	if _, err := s.UpsertRecoverableCategory(ctx, admin, 0, "जमानत राशि", false, false, true, 95); err != nil {
		t.Fatal(err)
	}
	code := r2RecovCategory(t, s, "जमानत राशि").Code
	id, err := s.CreateRequest(ctx, req, RequestInput{
		Treatment: "recoverable", Type: "recoverable", ShortTitle: "Deposit",
		RecoverableCategory: code, Amount: 250000, Purpose: "Tender deposit",
		VendorPayee: "Ridge Metro Rail Corporation", ExpectedReturnDate: r4TextReturnDate,
		RepaymentNotes: "Refund after award", ManagerID: mgr.ID,
	})
	if err != nil {
		t.Fatalf("request with an Indic category refused: %v", err)
	}
	var linked *int64
	if err := s.DB().QueryRowContext(ctx, `SELECT recoverable_category_id FROM payment_requests WHERE id=?`, id).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if linked == nil {
		t.Fatal("the request did not link to the Indic category")
	}
}

// ADM-05: renaming a category keeps its code, so the old name must still be
// free for a new category, and a different name that happens to derive the
// same code ("Bid-security" beside "Bid security") is not a clash.
func TestR2RecovRenamedCategoryFreesItsOldName(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	id, err := s.UpsertRecoverableCategory(ctx, actor, 0, "Tender deposit", false, false, true, 90)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertRecoverableCategory(ctx, actor, id, "Bid security", false, false, true, 90); err != nil {
		t.Fatalf("rename: %v", err)
	}
	// Positive control: the rename kept the code requests resolve by.
	if c := r2RecovCategory(t, s, "Bid security"); c.Code != "tender_deposit" {
		t.Fatalf("rename changed the code to %q", c.Code)
	}
	if _, err := s.UpsertRecoverableCategory(ctx, actor, 0, "Tender deposit", false, false, true, 91); err != nil {
		t.Fatalf("a new category with the old name was refused: %v", err)
	}
	if _, err := s.UpsertRecoverableCategory(ctx, actor, 0, "Bid-security", false, false, true, 92); err != nil {
		t.Fatalf("a different name was refused: %v", err)
	}
	if a, b := r2RecovCategory(t, s, "Tender deposit").Code, r2RecovCategory(t, s, "Bid security").Code; a == b {
		t.Fatalf("two categories share the code %q", a)
	}
}

// A name that really is taken is refused as a name clash that names the
// category, and a name with no letter or digit at all is still refused.
func TestR2RecovTakenCategoryNameIsRefusedByName(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	_, err := s.UpsertRecoverableCategory(ctx, actor, 0, "emd", false, false, true, 90)
	if !errors.Is(err, ErrDuplicate) || !strings.Contains(err.Error(), "a recoverable category named emd already exists") {
		t.Fatalf("taken name on create = %v, want a duplicate naming the category", err)
	}
	id, err := s.UpsertRecoverableCategory(ctx, actor, 0, "Retention", false, false, true, 90)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.UpsertRecoverableCategory(ctx, actor, id, "PBG", false, false, true, 90)
	if !errors.Is(err, ErrDuplicate) || !strings.Contains(err.Error(), "a recoverable category named PBG already exists") {
		t.Fatalf("taken name on rename = %v, want a duplicate naming the category", err)
	}
	if _, err := s.UpsertRecoverableCategory(ctx, actor, 0, "— —", false, false, true, 90); !errors.Is(err, ErrValidation) {
		t.Fatalf("a name with no letter or digit = %v, want a validation refusal", err)
	}
}

// The name clash is found by an explicit check inside the write transaction,
// not inferred from whichever unique index failed: with the name index gone, a
// taken name is still refused as a taken name. A category may still change the
// case of its own name.
func TestR2RecovCategoryNameIsCheckedBeforeTheWrite(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	if _, err := s.DB().ExecContext(ctx, `DROP INDEX idx_recoverable_categories_name_nocase`); err != nil {
		t.Fatal(err)
	}
	_, err := s.UpsertRecoverableCategory(ctx, actor, 0, "Emd", false, false, true, 90)
	if !errors.Is(err, ErrDuplicate) || !strings.Contains(err.Error(), "a recoverable category named Emd already exists") {
		t.Fatalf("taken name without the index = %v, want a duplicate naming the category", err)
	}
	emd := r2RecovCategory(t, s, "EMD")
	if _, err := s.UpsertRecoverableCategory(ctx, actor, emd.ID, "emd", true, false, true, emd.SortOrder); err != nil {
		t.Fatalf("changing the case of a category's own name was refused: %v", err)
	}
}
