package app

// Ruling R3-13: deactivating a user, changing their roles or changing a
// role's grants must not strand work they hold (QUA-01, ADM-01, ADM-03,
// ADM-05, ADM-13).

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// strandUserForm is the Users screen's edit sheet for u as drawn, with the
// given roles; active says whether "Active" stays ticked.
func strandUserForm(u store.User, active bool, roleIDs ...string) url.Values {
	form := url.Values{
		"id": {fmt.Sprint(u.ID)}, "email": {u.Email}, "name": {u.Name},
		"role": {"data_entry"}, "default_approver_id": {fmt.Sprint(u.DefaultApproverID)}, "role_ids": roleIDs,
	}
	if active {
		form.Set("active", "on")
	}
	return form
}

// strandRoleForm is the Roles screen's form for role as stored, less the
// grants in drop.
func strandRoleForm(t *testing.T, s *appTestServer, roleName string, drop ...store.Grant) url.Values {
	t.Helper()
	id := s.roleID(t, roleName)
	grants, scopes, err := s.st.RolePermissions(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"role_id": {fmt.Sprint(id)}, "name": {roleName}}
	for _, g := range grants {
		keep := true
		for _, d := range drop {
			if d == g {
				keep = false
			}
		}
		if keep {
			form.Add("perm", g.Resource+":"+g.Action)
		}
	}
	for _, sc := range scopes {
		form.Set("scope_"+sc.Resource, sc.Scope)
	}
	return form
}

func strandActive(t *testing.T, s *appTestServer, id int64) bool {
	t.Helper()
	u, err := s.st.UserByID(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return u.Active
}

// QUA-01: a request in Accounts review waits on its approver, so the
// deactivation warning lists it.
func TestStrandDeactivatingAnApproverListsRequestsInAccountsReview(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	kavita := mustUser(t, s, f.approverID)
	s.loginAdmin()
	form := strandUserForm(kavita, false, s.roleIDByName(t, "Manager"))
	resp := s.postForm("/users", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unconfirmed deactivation = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, "PR-2026-000141", "waiting on Kavita Rao to decide", `name="confirm"`, "Deactivate anyway")
	if !strandActive(t, s, kavita.ID) {
		t.Fatal("deactivated before anyone confirmed")
	}
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
	if strandActive(t, s, kavita.ID) {
		t.Fatal("the confirmed deactivation did not save")
	}
}

// QUA-01: sending a request back to an approver who can no longer approve is
// refused with a sentence, and the sheet offers a new approver; choosing one
// sends it to them.
func TestStrandSendBackToAnApproverWhoCannotApproveAsksForANewOne(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	rakesh := seedThirdApprover(t, s)
	if _, err := s.st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, f.approverID); err != nil {
		t.Fatal(err)
	}
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	rev := requestRevisionFromPage(t, page)
	mustContain(t, "send-back sheet", page, "Kavita Rao can no longer approve requests", `name="approver_id"`, "Rakesh Iyer")

	resp := s.postForm(f.path("accounts-send-back"), url.Values{"revision": {rev}, "comment": {"Invoice is for Block D, not C"}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	strandContainsFold(t, "refused send-back", body, "Kavita Rao can no longer approve requests. Choose who approves it now.")
	mustContain(t, "refused send-back keeps the sheet", body, "Invoice is for Block D, not C", `name="approver_id"`)
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("after the refused send-back status = %q, want accounts_review", got)
	}

	resp = s.postForm(f.path("accounts-send-back"), url.Values{"revision": {rev}, "comment": {"Invoice is for Block D, not C"}, "approver_id": {fmt.Sprint(rakesh)}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := requestStatusApp(t, s, f.id); got != "pending" {
		t.Fatalf("status = %q, want pending", got)
	}
	if got := s.managerOf(f.id); got != rakesh {
		t.Fatalf("manager = %d, want the chosen approver %d", got, rakesh)
	}
}

// The positive control: while the approver can still approve, the sheet
// offers no choice and a posted one is ignored.
func TestStrandSendBackToAnApproverWhoCanApproveKeepsThem(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	rakesh := seedThirdApprover(t, s)
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	if strings.Contains(page, `name="approver_id"`) {
		t.Fatal("the sheet offers a new approver while the approver can still approve")
	}
	resp := s.postForm(f.path("accounts-send-back"), url.Values{"revision": {requestRevisionFromPage(t, page)},
		"comment": {"Invoice is for Block D, not C"}, "approver_id": {fmt.Sprint(rakesh)}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := s.managerOf(f.id); got != f.approverID {
		t.Fatalf("manager = %d, want the original approver %d", got, f.approverID)
	}
}

// A send-back refused for another reason (a short comment) keeps the new
// approver that was chosen.
func TestStrandRefusedSendBackKeepsTheChosenApprover(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	rakesh := seedThirdApprover(t, s)
	if _, err := s.st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, f.approverID); err != nil {
		t.Fatal(err)
	}
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	resp := s.postForm(f.path("accounts-send-back"), url.Values{"revision": {requestRevisionFromPage(t, page)},
		"comment": {"Too short"}, "approver_id": {fmt.Sprint(rakesh)}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	strandContainsFold(t, "refused send-back", body, "Write what needs fixing")
	mustContain(t, "refused send-back keeps the choice", body, fmt.Sprintf(`<option value="%d" selected>Rakesh Iyer</option>`, rakesh))
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("after the refused send-back status = %q, want accounts_review", got)
	}
}

// The confirmation page draws at most store.ConfirmListLimit requests and
// says how many more there are, counted in SQL.
func TestStrandConfirmationListsAreCapped(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Strand")
	requester := s.seedRequester("strand.req@example.test", "Strand Requester", "StrandPass12345")
	m1 := s.seedManager("m1@example.test", "Manager One", "ManagerPass12345")
	for seq := 1; seq <= store.ConfirmListLimit+2; seq++ {
		s.seedPendingRequest(seq, requester.ID, m1.ID, headID, 1000)
	}
	s.loginAdmin()
	resp := s.postForm("/users", strandUserForm(m1, false, s.roleIDByName(t, "Manager")))
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	mustContain(t, "capped confirmation", body, "102 unfinished requests are waiting on Manager One to decide.",
		"PR-2026-000100", "And 2 more requests, not listed here.")
	if strings.Contains(body, "PR-2026-000101") {
		t.Fatal("the confirmation lists more than the cap")
	}
}

// ADM-01: taking away the role an approver decides with, while they stay
// active, asks first and lists what waits on them.
func TestStrandRoleChangeThatStopsAnApproverAsks(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Strand")
	requester := s.seedRequester("strand.req@example.test", "Strand Requester", "StrandPass12345")
	m1 := s.seedManager("m1@example.test", "Manager One", "ManagerPass12345")
	s.seedPendingRequest(901, requester.ID, m1.ID, headID, 150000)
	s.loginAdmin()

	form := strandUserForm(m1, true, s.roleIDByName(t, "Requester"))
	resp := s.postForm("/users", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unconfirmed role change = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, "PR-2026-000901", "waiting on Manager One to decide", "Reassign approval", `name="confirm"`, "Save anyway")
	if roles, _ := s.st.UserRoles(s.ctx, m1.ID); len(roles) != 1 || roles[0].Name != "Manager" {
		t.Fatalf("roles changed before anyone confirmed: %+v", roles)
	}
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
	if roles, _ := s.st.UserRoles(s.ctx, m1.ID); len(roles) != 1 || roles[0].Name != "Requester" {
		t.Fatalf("after confirming roles = %+v, want Requester", roles)
	}
	if !strandActive(t, s, m1.ID) {
		t.Fatal("the role change deactivated the user")
	}
}

// The positive control: a role change that leaves the approver able to
// decide saves straight away.
func TestStrandRoleChangeThatKeepsAnApproverSaves(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Strand")
	requester := s.seedRequester("strand.req@example.test", "Strand Requester", "StrandPass12345")
	m1 := s.seedManager("m1@example.test", "Manager One", "ManagerPass12345")
	s.seedPendingRequest(902, requester.ID, m1.ID, headID, 150000)
	s.loginAdmin()
	requireStatus(t, s.postForm("/users", strandUserForm(m1, true, s.roleIDByName(t, "Manager"), s.roleIDByName(t, "Requester"))), http.StatusSeeOther)
	if roles, _ := s.st.UserRoles(s.ctx, m1.ID); len(roles) != 2 {
		t.Fatalf("roles = %+v, want Manager and Requester", roles)
	}
}

// ADM-01: removing the Accounts role from someone who holds a request to pay
// asks first.
func TestStrandRoleChangeThatStopsAPayerAsks(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Strand")
	requester := s.seedRequester("strand.req@example.test", "Strand Requester", "StrandPass12345")
	payer := s.seedRoleUser("lakshmi@example.test", "Lakshmi Iyer", "LakshmiPass12345", "Accounts")
	id := s.seedApprovedRequest(903, requester.ID, admin.ID, headID, 100000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, payer.ID, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	form := strandUserForm(payer, true, s.roleIDByName(t, "Requester"))
	resp := s.postForm("/users", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unconfirmed role change = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, "PR-2026-000903", "reserved by Lakshmi Iyer to pay", "Save anyway")
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
}

// ADM-01: unticking Approve on a role strands every holder's queue, so the
// role save asks first; saving it unchanged does not.
func TestStrandGrantChangeThatStopsApproversAsks(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Strand")
	requester := s.seedRequester("strand.req@example.test", "Strand Requester", "StrandPass12345")
	m1 := s.seedManager("m1@example.test", "Manager One", "ManagerPass12345")
	s.seedPendingRequest(904, requester.ID, m1.ID, headID, 150000)
	s.loginAdmin()

	requireStatus(t, s.postForm("/roles", strandRoleForm(t, s, "Manager")), http.StatusSeeOther)

	form := strandRoleForm(t, s, "Manager", store.Grant{Resource: "approval", Action: "approve"})
	resp := s.postForm("/roles", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unconfirmed grant change = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, "PR-2026-000904", "waiting on Manager One to decide", `action="/roles"`, "Save anyway")
	if !s.strandRoleGrants(t, "Manager")["approval:approve"] {
		t.Fatal("the grant was removed before anyone confirmed")
	}
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/roles", form), http.StatusSeeOther)
	if s.strandRoleGrants(t, "Manager")["approval:approve"] {
		t.Fatal("the confirmed grant change did not save")
	}
}

func (s *appTestServer) strandRoleGrants(t *testing.T, roleName string) map[string]bool {
	t.Helper()
	grants, _, err := s.st.RolePermissions(s.ctx, s.roleID(t, roleName))
	if err != nil {
		t.Fatal(err)
	}
	held := map[string]bool{}
	for _, g := range grants {
		held[g.Resource+":"+g.Action] = true
	}
	return held
}

// ADM-05: deactivating, or taking the role of, the last person who can
// review while Accounts review is on says so.
func TestStrandRemovingTheLastReviewerSaysSo(t *testing.T) {
	s := newAppTestServer(t)
	admin, _ := s.seedHead("Strand")
	am := s.seedRoleUser("priya@example.test", "Priya Nair", "PriyaPass12345", "Accounts Manager")
	if err := s.st.SetAccountsReviewEnabled(s.ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	const last = "nobody but an admin can review requests in Accounts review"
	for _, form := range []url.Values{
		strandUserForm(am, false, s.roleIDByName(t, "Accounts Manager")),
		strandUserForm(am, true, s.roleIDByName(t, "Accounts")),
	} {
		resp := s.postForm("/users", form)
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("removing the last reviewer = %d, want 200 with a confirmation page", resp.StatusCode)
		}
		strandContainsFold(t, "confirmation", body, last, `name="confirm"`)
	}
	if !strandActive(t, s, am.ID) {
		t.Fatal("deactivated before anyone confirmed")
	}

	// The positive control: with a second reviewer, deactivating one saves.
	s.seedRoleUser("anil@example.test", "Anil Kumar", "AnilPass12345", "Accounts Manager")
	requireStatus(t, s.postForm("/users", strandUserForm(am, false, s.roleIDByName(t, "Accounts Manager"))), http.StatusSeeOther)
	if strandActive(t, s, am.ID) {
		t.Fatal("the deactivation with another reviewer left did not save")
	}
}

// ADM-13: a leaver whose own default approver can no longer approve can
// still be deactivated.
func TestStrandDeactivatingAUserWithAStaleDefaultApprover(t *testing.T) {
	s := newAppTestServer(t)
	s.seedHead("Strand")
	m1 := s.seedManager("m1@example.test", "Manager One", "ManagerPass12345")
	r1 := s.seedRequester("r1@example.test", "Requester One", "RequesterPass12345")
	if err := s.st.SetUserDefaultApprover(s.ctx, s.admin(), r1.ID, m1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, m1.ID); err != nil {
		t.Fatal(err)
	}
	r1 = mustUser(t, s, r1.ID)
	s.loginAdmin()

	// The positive control: an active save still refuses the stale approver.
	resp := s.postForm("/users", strandUserForm(r1, true, s.roleIDByName(t, "Requester")))
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	strandContainsFold(t, "active save", body, "Choose an active default approver")

	requireStatus(t, s.postForm("/users", strandUserForm(r1, false, s.roleIDByName(t, "Requester"))), http.StatusSeeOther)
	if strandActive(t, s, r1.ID) {
		t.Fatal("the leaver is still active")
	}
}

// strandContainsFold is mustContain matching case-insensitively, for refusal
// sentences.
func strandContainsFold(t *testing.T, what, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(strings.ToLower(body), strings.ToLower(want)) {
			t.Errorf("%s lacks %q", what, want)
		}
	}
}
