package store

import (
	"errors"
	"strings"
	"testing"
)

// giveRole puts a user on the named role.
func giveRole(t *testing.T, s *Store, userID int64, role string) {
	t.Helper()
	if _, err := s.DB().Exec(`INSERT INTO user_roles(user_id,role_id) VALUES(?,?)`, userID, roleIDByName(t, s, role)); err != nil {
		t.Fatal(err)
	}
}

// Turning Accounts review on is refused until someone other than an admin can
// review: otherwise every approval would wait on nobody.
func TestSwitchRefusedWithoutAccountsManager(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := seedUser(t, s, "admin@example.com", "Asha Admin", "admin")

	err := s.SetAccountsReviewEnabled(ctx, admin, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "Give someone the Accounts Manager role first.") {
		t.Fatalf("switch on with only admins = %v, want the Accounts Manager refusal", err)
	}
	if on, _ := s.AccountsReviewEnabled(ctx); on {
		t.Fatal("the refused switch still turned Accounts review on")
	}

	// An inactive Accounts Manager does not count.
	am := seedUser(t, s, "priya@example.com", "Priya Nair", "data_entry")
	giveRole(t, s, am.ID, "Accounts Manager")
	if _, err := s.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, am.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAccountsReviewEnabled(ctx, admin, true); !errors.Is(err, ErrValidation) {
		t.Fatalf("switch on with an inactive Accounts Manager = %v, want refusal", err)
	}

	if _, err := s.DB().Exec(`UPDATE users SET active=1 WHERE id=?`, am.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAccountsReviewEnabled(ctx, admin, true); err != nil {
		t.Fatalf("switch on with an active Accounts Manager: %v", err)
	}
	if on, _ := s.AccountsReviewEnabled(ctx); !on {
		t.Fatal("Accounts review is still off")
	}
	// Turning it off is never refused.
	if _, err := s.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, am.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAccountsReviewEnabled(ctx, admin, false); err != nil {
		t.Fatalf("switch off: %v", err)
	}
	if on, _ := s.AccountsReviewEnabled(ctx); on {
		t.Fatal("Accounts review is still on")
	}
}

func TestSwitchAudited(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := seedUser(t, s, "admin@example.com", "Asha Admin", "admin")
	am := seedUser(t, s, "priya@example.com", "Priya Nair", "data_entry")
	giveRole(t, s, am.ID, "Accounts Manager")

	if err := s.SetAccountsReviewEnabled(ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAccountsReviewEnabled(ctx, admin, false); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Audit(ctx, "app_setting", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var summaries []string
	for _, r := range rows {
		summaries = append(summaries, r.Summary)
	}
	got := strings.Join(summaries, " | ")
	for _, want := range []string{"Asha Admin turned Accounts review on", "Asha Admin turned Accounts review off"} {
		if !strings.Contains(got, want) {
			t.Fatalf("audit summaries %q lack %q", got, want)
		}
	}
}

// Only the name, default authority, active flag and sort order may change; the
// code, period kind and budget scope are rules other code depends on.
func TestUpsertStatutoryCategoryKeepsRulesFixed(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := seedUser(t, s, "admin@example.com", "Asha Admin", "admin")
	before, err := s.StatutoryCategoryByCode(ctx, "epf")
	if err != nil {
		t.Fatal(err)
	}

	id, err := s.UpsertStatutoryCategory(ctx, admin, before.ID, "  Provident fund  ", " EPFO Chennai ", false, 9)
	if err != nil {
		t.Fatalf("UpsertStatutoryCategory: %v", err)
	}
	if id != before.ID {
		t.Fatalf("saved id = %d, want %d", id, before.ID)
	}
	after, err := s.StatutoryCategoryByCode(ctx, "epf")
	if err != nil {
		t.Fatal(err)
	}
	if after.Name != "Provident fund" || after.DefaultAuthority != "EPFO Chennai" || after.Active || after.SortOrder != 9 {
		t.Fatalf("editable fields not saved: %+v", after)
	}
	if after.Code != before.Code || after.PeriodKind != before.PeriodKind || after.BudgetScope != before.BudgetScope {
		t.Fatalf("fixed rules changed: before %+v, after %+v", before, after)
	}
	entries, err := s.Audit(ctx, "statutory_category", before.ID, 5)
	if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Summary, "Asha Admin ") {
		t.Fatalf("audit rows = %+v (%v), want one starting with the actor's name", entries, err)
	}

	// No new categories: there is no way to give one its rules.
	if _, err := s.UpsertStatutoryCategory(ctx, admin, 0, "Cess", "", true, 1); !errors.Is(err, ErrValidation) {
		t.Fatalf("create = %v, want ErrValidation", err)
	}
	if _, err := s.UpsertStatutoryCategory(ctx, admin, before.ID, "  ", "", true, 1); !errors.Is(err, ErrValidation) {
		t.Fatalf("blank name = %v, want ErrValidation", err)
	}
	if _, err := s.UpsertStatutoryCategory(ctx, admin, 99999, "Ghost", "", true, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id = %v, want ErrNotFound", err)
	}
}

// Deactivating a user who holds assigned or self-reserved requests must list
// them, so they can be reassigned.
func TestDeactivationListsAssignedRequests(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	requester, manager, headID := seedRequestActors(t, s)
	am := seedUser(t, s, "priya@example.com", "Priya Nair", "data_entry")
	payer := seedUser(t, s, "lakshmi@example.com", "Lakshmi Iyer", "data_entry")
	base := func(number, status string) requestRow {
		return requestRow{"number": number, "status": status, "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(100000),
			"purpose": "Rent", "vendor_payee": "Acme", "requester_id": requester.ID, "manager_id": manager.ID,
			"approved_amount": int64(100000), "approved_by": manager.ID, "approved_at": sqlNow}
	}
	assigned := base("PR-2026-000001", "processing")
	assigned["processing_by"], assigned["processing_at"], assigned["assigned_by"] = payer.ID, sqlNow, am.ID
	assignedID := insertRequestRow(t, s, assigned)
	selfTaken := base("PR-2026-000002", "processing") // self-reserved: not assigned
	selfTaken["processing_by"], selfTaken["processing_at"] = payer.ID, sqlNow
	selfID := insertRequestRow(t, s, selfTaken)
	other := base("PR-2026-000003", "processing") // assigned to someone else
	other["processing_by"], other["processing_at"], other["assigned_by"] = am.ID, sqlNow, am.ID
	insertRequestRow(t, s, other)
	paid := base("PR-2026-000004", "paid") // paid: processing_by stays set, but nothing is held
	paid["processing_by"], paid["processing_at"], paid["assigned_by"] = payer.ID, sqlNow, am.ID
	insertRequestRow(t, s, paid)

	// R2-20: a self-reserved request is held too, so it is listed.
	got, err := reservationsHeldQ(ctx, s.DB(), `SELECT ?`, payer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != assignedID || got[0].Number != "PR-2026-000001" || got[1].ID != selfID {
		t.Fatalf("held requests = %+v, want PR-2026-000001 and the self-reserved PR-2026-000002, not someone else's or the paid one", got)
	}
}

// A send-back is the same kind of message as a return for correction: someone
// wrote to the reader and waits on them, so it files under Mentions. An
// assignment, like a reassigned reservation, and a review-needed notice, like
// an approval, are activity.
func TestAccountsReviewNotificationKinds(t *testing.T) {
	for event, want := range map[string]string{
		"request_sent_back":      "mention",
		"request_returned":       "mention",
		"request_assigned":       "activity",
		"reservation_reassigned": "activity",
		"accounts_review_needed": "activity",
	} {
		if got := notificationKind(event); got != want {
			t.Errorf("notificationKind(%s) = %q, want %q", event, got, want)
		}
	}
}

// The admin dashboard warns when requests wait in Accounts review and nobody
// but an admin can review them.
func TestAdminWarnedWhenNoAccountsManager(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	requester, manager, headID := seedRequestActors(t, s)
	for _, n := range []string{"PR-2026-000011", "PR-2026-000012"} {
		insertRequestRow(t, s, requestRow{"number": n, "status": "accounts_review", "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(100000),
			"purpose": "Rent", "vendor_payee": "Acme", "requester_id": requester.ID, "manager_id": manager.ID,
			"approved_amount": int64(100000), "approved_by": manager.ID, "approved_at": sqlNow})
	}
	n, err := s.UnreviewedWithoutAccountsManager(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("waiting with no reviewer = %d, want 2", n)
	}
	am := seedUser(t, s, "priya@example.com", "Priya Nair", "data_entry")
	giveRole(t, s, am.ID, "Accounts Manager")
	if n, err := s.UnreviewedWithoutAccountsManager(ctx); err != nil || n != 0 {
		t.Fatalf("with an Accounts Manager = %d, %v; want 0", n, err)
	}
}
