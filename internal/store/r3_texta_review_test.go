package store

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

// textAJoinerWords are real words whose spelling needs ZWJ (U+200D) or ZWNJ
// (U+200C): CleanLine must keep them (R3-15 review).
var textAJoinerWords = map[string]string{
	"Malayalam chillu": "\u0d05\u0d35\u0d28\u0d4d\u200d",
	"Hindi ZWNJ":       "\u0915\u094d\u200c\u0937",
	"Hindi ZWJ":        "\u0930\u200d\u093e",
	"Kannada":          "\u0c95\u0ca8\u0ccd\u200d\u0ca8\u0ca1",
	"Urdu":             "\u0645\u06cc\u200c\u062e\u0648\u0627\u0645",
	"emoji family":     "\U0001F468\u200d\U0001F469\u200d\U0001F467",
}

// A word that needs a joiner keeps it in the title, the payee and the
// counterparty; a title made only of joiners is still no title.
func TestTextAJoinersAreKept(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	for name, word := range textAJoinerWords {
		t.Run(name, func(t *testing.T) {
			in := r2ReqinInput(manager.ID, head)
			in.Type, in.Treatment, in.RecoverableCategory = "recoverable", "recoverable", "security_deposit"
			in.ExpectedReturnDate, in.RepaymentNotes, in.ExpenseDate = time.Now().AddDate(0, 6, 0).Format("2006-01-02"), "Refunded on exit", ""
			in.ShortTitle, in.VendorPayee, in.Counterparty = word, word, word
			id, err := s.CreateRequest(ctx, requester, in)
			textAWantOK(t, name, err)
			req, err := s.Request(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if req.ShortTitle != word || req.VendorPayee != word || req.Counterparty != word {
				t.Fatalf("stored %q / %q / %q, want %q in each", req.ShortTitle, req.VendorPayee, req.Counterparty, word)
			}
		})
	}
	in := r2ReqinInput(manager.ID, head)
	in.ShortTitle = "\u200d\u200c\u200d"
	_, err := s.CreateRequest(ctx, requester, in)
	textAWantValidation(t, "a title of joiners only", err)
	if !IsBlank("\u200c\u200d") || visibleRunes("\u200d"+strings.Repeat("\u200c", 12)) != 0 {
		t.Fatal("joiners count as content")
	}
}

// Project, role and head names and planner line descriptions of invisible
// characters are refused like blank ones; real names save.
func TestTextAMasterNamesIgnoreInvisible(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	actor, head := seedActorAndHead(t, s)
	pid := projectOfHead(t, s, head)

	_, err := s.UpsertProject(ctx, 0, "\u200b\u2060", true, 1, actor)
	textAWantValidation(t, "an invisible project name", err)
	_, err = s.UpsertProject(ctx, 0, "Ridge Metro", true, 1, actor)
	textAWantOK(t, "a real project name", err)

	_, err = s.CreateRole(ctx, actor, "\u200b", "")
	textAWantValidation(t, "an invisible role name", err)
	_, err = s.CreateRole(ctx, actor, "Site clerk", "")
	textAWantOK(t, "a real role name", err)

	_, err = s.UpsertHead(ctx, 0, pid, "\ufeff\u200b", "5", true, 1, actor)
	textAWantValidation(t, "an invisible head name", err)
	_, err = s.UpsertHead(ctx, 0, pid, "Diesel", "5", true, 1, actor)
	textAWantOK(t, "a real head name", err)

	plan := BudgetPlan{Month: "2026-09", Projects: []PlanProject{{ID: pid, Heads: []PlanHead{{ID: head, Lines: []PlanLine{{Description: "\u200b\u2060", Amount: 100}}}}}}}
	err = s.SaveBudgetPlan(ctx, actor, plan, false)
	textAWantValidation(t, "an invisible planner line", err)
	plan.Projects[0].Heads[0].Lines[0].Description = "Base rent"
	textAWantOK(t, "a real planner line", s.SaveBudgetPlan(ctx, actor, plan, false))
}

// Item 7 of the review: an edit that keeps the visible text of an old request
// whose stored title and payee hold invisible characters saves at the
// revision the editor saw, keeps its duplicate override reason, and does not
// forget its verbal approval for a payee that only lost invisible characters.
func TestTextAEditCleaningOldTextKeepsRevisionOverrideAndVerbal(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	edit := func(t *testing.T, id int64, in RequestInput, plant string) Request {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, plant, id); err != nil {
			t.Fatal(err)
		}
		before, err := s.Request(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		rev, err := s.RequestEditRevision(ctx, before)
		if err != nil {
			t.Fatal(err)
		}
		// The form posts back what it showed.
		in.ShortTitle, in.VendorPayee = before.ShortTitle, before.VendorPayee
		if err := s.EditRequest(ctx, requester, id, RequestEdit{Input: in, Revision: rev}); err != nil {
			t.Fatalf("an unchanged edit was refused: %v", err)
		}
		after, err := s.Request(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return after
	}

	t.Run("duplicate override", func(t *testing.T) {
		vendorID := seedTestVendor(t, s, "Kaveri Logistics")
		_, err := s.CreateRequest(ctx, requester, r2DupinvInvoice(manager, head, vendorID, "DUPX-7", ""))
		textAWantOK(t, "the first invoice", err)
		in := r2DupinvInvoice(manager, head, vendorID, "DUPX-7", "Second instalment of the same bill")
		id, err := s.CreateRequest(ctx, requester, in)
		textAWantOK(t, "the override", err)
		in.DuplicateReason = ""
		after := edit(t, id, in, `UPDATE payment_requests SET short_title='Fre'||char(8203)||'ight' WHERE id=?`)
		if after.ShortTitle != "Freight" {
			t.Errorf("title stored as %q", after.ShortTitle)
		}
		var reason string
		if err := s.DB().QueryRowContext(ctx, `SELECT duplicate_override_reason FROM payment_requests WHERE id=?`, id).Scan(&reason); err != nil {
			t.Fatal(err)
		}
		if reason != "Second instalment of the same bill" {
			t.Errorf("override reason became %q", reason)
		}
	})

	t.Run("verbal approval", func(t *testing.T) {
		in := r2ReqinInput(manager.ID, head)
		in.Type, in.Treatment, in.RecoverableCategory = "recoverable", "recoverable", "other"
		in.ExpectedReturnDate, in.RepaymentNotes, in.ExpenseDate = time.Now().AddDate(0, 6, 0).Format("2006-01-02"), "Refunded on exit", ""
		in.VendorPayee = "Ravi Traders"
		id, err := s.CreateRequest(ctx, requester, in)
		textAWantOK(t, "the request", err)
		after := edit(t, id, in, `UPDATE payment_requests SET vendor_payee='Ravi'||char(8203)||' Traders', verbal_how='phone', verbal_on=date('now') WHERE id=?`)
		if after.VendorPayee != "Ravi Traders" {
			t.Errorf("payee stored as %q", after.VendorPayee)
		}
		if after.VerbalHow != "phone" {
			t.Errorf("the verbal approval was forgotten (verbal_how %q)", after.VerbalHow)
		}
	})
}

// R3-15 review item 2: migration v42 cleans the stored counterparty and payee
// as CleanLine cleans new ones, so old twins that differ only in spacing or
// invisible characters fall into one rollup group. Joiners are kept, and
// titles are left alone.
func TestTextAMigrationCleansStoredPayees(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	requester, manager, head := seedRequestActors(t, s)
	var up func(*sql.Tx) error
	for _, m := range migrations {
		if m.Version == 42 {
			up = m.Up
		}
	}
	if up == nil {
		t.Fatal("no migration v42")
	}
	kannada := "\u0c95\u0ca8\u0ccd\u200d\u0ca8\u0ca1"
	plant := func(n int, payee string) int64 {
		return insertRequestRow(t, s, requestRow{
			"number": fmt.Sprintf("PR-2026-%06d", 900+n), "status": "pending", "treatment": "recoverable", "type": "recoverable",
			"recoverable_category": "security_deposit", "project_id": projectOfHead(t, s, head), "head_id": head, "amount": int64(10000),
			"purpose": "Deposit", "short_title": "Deposit  title" + "\u200b", "vendor_payee": payee, "counterparty": payee,
			"requester_id": requester.ID, "manager_id": manager.ID,
		})
	}
	ids := []int64{plant(1, "Acme Ltd"), plant(2, "Acme  Ltd"), plant(3, "\u200b"+"Acme Ltd"+"\u2060"), plant(4, "Acme"+"\u00a0"+"Ltd ")}
	joined := plant(5, kannada)
	tx, err := s.DB().BeginTx(ctx, nil)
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
	for _, id := range ids {
		var payee, counterparty string
		if err := s.DB().QueryRowContext(ctx, `SELECT vendor_payee, counterparty FROM payment_requests WHERE id=?`, id).Scan(&payee, &counterparty); err != nil {
			t.Fatal(err)
		}
		if payee != "Acme Ltd" || counterparty != "Acme Ltd" {
			t.Errorf("request %d: payee %q, counterparty %q; want both \"Acme Ltd\"", id, payee, counterparty)
		}
	}
	var groups int
	if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(DISTINCT counterparty) FROM payment_requests WHERE id IN (?,?,?,?)`, ids[0], ids[1], ids[2], ids[3]).Scan(&groups); err != nil || groups != 1 {
		t.Errorf("%d rollup groups (%v), want 1", groups, err)
	}
	var payee, title string
	if err := s.DB().QueryRowContext(ctx, `SELECT vendor_payee, short_title FROM payment_requests WHERE id=?`, joined).Scan(&payee, &title); err != nil {
		t.Fatal(err)
	}
	if payee != kannada {
		t.Errorf("the joiner was dropped: %q", payee)
	}
	if title != "Deposit  title"+"\u200b" {
		t.Errorf("the title was changed: %q", title)
	}
}
