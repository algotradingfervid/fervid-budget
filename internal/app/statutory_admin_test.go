package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// accountsReviewOn reads the switch straight from the store.
func accountsReviewOn(t *testing.T, s *appTestServer) bool {
	t.Helper()
	on, err := s.st.AccountsReviewEnabled(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return on
}

// Configuration shows the switch and the statutory category master, with the
// fixed rules as text and the editable fields as inputs (mock-up H1).
func TestConfigurationShowsAccountsReviewSwitchAndCategories(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	body := s.get("/configuration")
	mustContain(t, "configuration", body,
		"Accounts review before payment", `action="/configuration/accounts-review"`,
		"<legend>Statutory categories", `id="statutory-categories"`,
		"TDS — tax deducted at source", "Counts on project heads (split)", "Outside budget",
		"Month", "Quarter or financial year", "<code>income_tax</code> · never changes",
		"Codes never change.", "Only TDS and TCS appear in the comparison.")
	epf, err := s.st.StatutoryCategoryByCode(s.ctx, "epf")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "configuration", body, fmt.Sprintf(`action="/configuration/statutory-categories/%d"`, epf.ID))
}

// The switch refuses to turn on with no Accounts Manager, turns on once there
// is one, and turns off again. The general Configuration save can never move it.
func TestAccountsReviewSwitchRoute(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()

	resp := s.postForm("/configuration/accounts-review", url.Values{"enabled": {"on"}})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("switch on with no Accounts Manager = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refusal", body, "Give someone the Accounts Manager role first.")
	if accountsReviewOn(t, s) {
		t.Fatal("refused switch still turned Accounts review on")
	}

	s.seedRoleUser("priya.am@example.test", "Priya Nair", "PriyaPass12345", "Accounts Manager")
	requireStatus(t, s.postForm("/configuration/accounts-review", url.Values{"enabled": {"on"}}), http.StatusSeeOther)
	if !accountsReviewOn(t, s) {
		t.Fatal("Accounts review is still off")
	}

	// The general save posts no switch field and must leave it alone.
	requireStatus(t, s.postForm("/configuration", url.Values{"number_prefix": {"PR"}, "accounts_review_enabled": {"0"}}), http.StatusSeeOther)
	if !accountsReviewOn(t, s) {
		t.Fatal("the general Configuration save turned the switch off")
	}

	requireStatus(t, s.postForm("/configuration/accounts-review", url.Values{}), http.StatusSeeOther)
	if accountsReviewOn(t, s) {
		t.Fatal("Accounts review is still on")
	}
}

// An admin saves a category's editable fields; a role with only
// statutory_category:view (the Accounts Manager) may not.
func TestStatutoryCategorySaveRoute(t *testing.T) {
	s := newAppTestServer(t)
	epf, err := s.st.StatutoryCategoryByCode(s.ctx, "epf")
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/configuration/statutory-categories/%d", epf.ID)
	form := url.Values{"name": {"Provident fund"}, "default_authority": {"EPFO Chennai"}, "sort_order": {"4"},
		"period_kind": {"quarter_or_fy"}, "budget_scope": {"outside"}}

	s.seedRoleUser("priya.am@example.test", "Priya Nair", "PriyaPass12345", "Accounts Manager")
	s.login("priya.am@example.test", "PriyaPass12345")
	requireStatus(t, s.postForm(path, form), http.StatusForbidden)

	s.loginAdmin()
	requireStatus(t, s.postForm(path, form), http.StatusSeeOther)
	got, err := s.st.StatutoryCategoryByCode(s.ctx, "epf")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Provident fund" || got.DefaultAuthority != "EPFO Chennai" || got.Active {
		t.Fatalf("saved category = %+v", got)
	}
	if got.PeriodKind != "month" || got.BudgetScope != "split" {
		t.Fatalf("posted rules changed the fixed ones: %+v", got)
	}

	resp := s.postForm(path, url.Values{"name": {" "}, "active": {"on"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank name = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "blank-name refusal", responseBody(t, resp), "A statutory category needs a name.")
}

// Deactivating an accountant who holds assigned requests lists them first.
func TestDeactivationListsAssignedRequests(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Assigned")
	requester := s.seedRequester("asg.req@example.test", "Asg Requester", "AsgReqPass12345")
	payer := s.seedRoleUser("lakshmi@example.test", "Lakshmi Iyer", "LakshmiPass12345", "Accounts")
	am := s.seedRoleUser("priya.am@example.test", "Priya Nair", "PriyaPass12345", "Accounts Manager")
	id := s.seedApprovedRequest(971, requester.ID, admin.ID, headID, 100000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP, assigned_by=? WHERE id=?`,
		payer.ID, am.ID, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()

	form := url.Values{
		"id": {fmt.Sprint(payer.ID)}, "email": {payer.Email}, "name": {payer.Name},
		"role": {"data_entry"}, "default_approver_id": {"0"},
		"role_ids": {s.roleIDByName(t, "Accounts")},
	}
	resp := s.postForm("/users", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unconfirmed deactivation = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, "PR-2026-000971", "assigned to Lakshmi Iyer to pay", "Reassign", `name="confirm"`)
	if u, _ := s.st.UserByID(s.ctx, payer.ID); !u.Active {
		t.Fatal("deactivated before anyone confirmed")
	}
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
	if u, _ := s.st.UserByID(s.ctx, payer.ID); u.Active {
		t.Fatal("the confirmed deactivation did not save")
	}
}

// The admin dashboard warns when review items wait and nobody but an admin
// can review them.
func TestAdminWarnedWhenNoAccountsManager(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Review")
	requester := s.seedRequester("rev.req@example.test", "Rev Requester", "RevReqPass12345")
	for _, seq := range []int{981, 982, 983} {
		id := s.seedApprovedRequest(seq, requester.ID, admin.ID, headID, 100000)
		if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='accounts_review' WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
	}
	const warning = "3 requests are waiting for Accounts review, but no active user can review them."
	s.loginAdmin()
	mustContain(t, "admin dashboard", s.get("/dashboard"), warning,
		"Give someone the Accounts Manager role, or review them yourself.")

	// Not shown to someone who cannot give roles.
	s.login("rev.req@example.test", "RevReqPass12345")
	mustNotContain(t, "requester dashboard", s.get("/dashboard"), "waiting for Accounts review")

	s.seedRoleUser("priya.am@example.test", "Priya Nair", "PriyaPass12345", "Accounts Manager")
	s.loginAdmin()
	mustNotContain(t, "staffed dashboard", s.get("/dashboard"), "no active user can review them")
}
