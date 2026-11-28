package app

// Round-1 bug-hunt fixes for the admin screens (ruling R1-8 and ADM-02/06/07):
// retiring a project, the confirm pages' request lists, the user-save ceiling
// order, atomic role saves, one audit row per user edit, and master-name
// refusals that keep the form.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

var (
	headEditGrants    = []store.Grant{{Resource: "head", Action: "view"}, {Resource: "head", Action: "edit"}}
	projectEditGrants = []store.Grant{{Resource: "project", Action: "view"}, {Resource: "project", Action: "edit"}}
	requestViewAll    = []store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}}
)

func (s *appTestServer) projectActive(id int64) bool {
	s.t.Helper()
	var active int
	if err := s.st.DB().QueryRow(`SELECT active FROM projects WHERE id=?`, id).Scan(&active); err != nil {
		s.t.Fatal(err)
	}
	return active == 1
}

// DAT-07 / ADM-01: retiring a project that still has open requests stops on a
// confirm page that counts and lists them; it saves only once confirmed.
func TestR1AdminRetiringAProjectWithOpenRequestsAsksForConfirmation(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Retire")
	requester := s.seedRequester("proj.retire@example.test", "Proj Retire", "RetirePass12345")
	s.seedPendingRequest(981, requester.ID, admin.ID, headID, 120000)
	projectID := projectOf(t, s, headID)
	s.loginAdmin()

	form := url.Values{"id": {fmt.Sprint(projectID)}, "name": {"Operations Retire"}, "sort_order": {"1"}}
	resp := s.postForm("/projects", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unconfirmed retirement status = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	for _, want := range []string{"1 unfinished request", "PR-2026-000981", `name="confirm"`, `action="/projects"`} {
		if !strings.Contains(body, want) {
			t.Errorf("confirmation page lacks %q", want)
		}
	}
	if !s.projectActive(projectID) {
		t.Fatal("the project was retired before anyone confirmed")
	}

	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/projects", form), http.StatusSeeOther)
	if s.projectActive(projectID) {
		t.Fatal("the confirmed retirement did not save")
	}
}

// Positive control: a project with nothing open retires without a question.
func TestR1AdminRetiringAQuietProjectSavesStraightAway(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Quiet")
	projectID := projectOf(t, s, headID)
	s.loginAdmin()
	requireStatus(t, s.postForm("/projects", url.Values{"id": {fmt.Sprint(projectID)}, "name": {"Operations Quiet"}, "sort_order": {"1"}}), http.StatusSeeOther)
	if s.projectActive(projectID) {
		t.Fatal("a project with nothing open should retire without a question")
	}
}

// ACC-01: someone who may retire a head but may not view requests sees how
// many are affected, never which ones.
func TestR1AdminHeadConfirmShowsOnlyACountWithoutRequestView(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Hidden")
	requester := s.seedRequester("hidden.req@example.test", "Hidden Req", "HiddenPass12345")
	s.seedPendingRequest(982, requester.ID, admin.ID, headID, 120000)
	s.seedPendingRequest(983, requester.ID, admin.ID, headID, 50000)
	s.seedProbeUser("head.editor@example.test", "Head Editor", "HeadEditor12345", "Head editor", headEditGrants, nil)
	s.login("head.editor@example.test", "HeadEditor12345")

	resp := s.postForm("/heads", url.Values{
		"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectOf(t, s, headID))},
		"name": {"Rent Hidden"}, "due_day": {"5"}, "sort_order": {"1"},
	})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	if !strings.Contains(body, "2 unfinished requests") {
		t.Errorf("the confirm page does not give the count: %s", firstLines(body))
	}
	for _, leak := range []string{"PR-2026-000982", "PR-2026-000983", "Site visit", "/requests/"} {
		if strings.Contains(body, leak) {
			t.Errorf("the confirm page shows %q to a user without request:view", leak)
		}
	}
	if !s.headActive(headID) {
		t.Fatal("the head was deactivated before anyone confirmed")
	}
}

// Positive control for ACC-01: the same deactivate permission plus
// request:view over every request lists them.
func TestR1AdminHeadConfirmListsRequestsWithRequestViewInScope(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Shown")
	requester := s.seedRequester("shown.req@example.test", "Shown Req", "ShownPass12345")
	s.seedPendingRequest(984, requester.ID, admin.ID, headID, 120000)
	grants := append(append([]store.Grant{}, headEditGrants...), store.Grant{Resource: "request", Action: "view"})
	s.seedProbeUser("head.viewer@example.test", "Head Viewer", "HeadViewer12345", "Head viewer", grants, requestViewAll)
	s.login("head.viewer@example.test", "HeadViewer12345")

	body := responseBody(t, s.postForm("/heads", url.Values{
		"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectOf(t, s, headID))},
		"name": {"Rent Shown"}, "due_day": {"5"}, "sort_order": {"1"},
	}))
	if !strings.Contains(body, "PR-2026-000984") {
		t.Fatalf("a user with request:view over all requests is not shown the list: %s", firstLines(body))
	}
}

// ACC-01 for projects: the same count-only rule.
func TestR1AdminProjectConfirmShowsOnlyACountWithoutRequestView(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("ProjHidden")
	requester := s.seedRequester("ph.req@example.test", "PH Req", "PHReqPass12345")
	s.seedPendingRequest(985, requester.ID, admin.ID, headID, 120000)
	s.seedProbeUser("proj.editor@example.test", "Project Editor", "ProjEditor12345", "Project editor", projectEditGrants, nil)
	s.login("proj.editor@example.test", "ProjEditor12345")

	resp := s.postForm("/projects", url.Values{"id": {fmt.Sprint(projectOf(t, s, headID))}, "name": {"Operations ProjHidden"}, "sort_order": {"1"}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	if !strings.Contains(body, "1 unfinished request") {
		t.Errorf("the confirm page does not give the count: %s", firstLines(body))
	}
	if strings.Contains(body, "PR-2026-000985") {
		t.Error("the confirm page lists a request to a user without request:view")
	}
}

// ACC-01/ACC-02 for users: a user editor whose request scope is "own" sees the
// waiting request they raised listed, and the other one only counted.
func TestR1AdminUserConfirmListsOnlyRequestsInTheEditorsScope(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Scope")
	approver := s.seedRequester("scope.apr@example.test", "Scope Approver", "ScopeApr12345")
	other := s.seedRequester("scope.other@example.test", "Scope Other", "ScopeOther12345")
	editor := s.seedRequester("scope.editor@example.test", "Scope Editor", "ScopeEditor12345")
	s.grantAlso(editor.ID, "User editor", []store.Grant{{Resource: "user", Action: "view"}, {Resource: "user", Action: "edit"}}, nil)
	s.seedPendingRequest(986, editor.ID, approver.ID, headID, 120000)
	s.seedPendingRequest(987, other.ID, approver.ID, headID, 50000)
	s.login("scope.editor@example.test", "ScopeEditor12345")

	resp := s.postForm("/users", url.Values{
		"id": {fmt.Sprint(approver.ID)}, "name": {"Scope Approver"}, "role": {"data_entry"},
		"default_approver_id": {"0"}, "role_ids": {s.roleIDByName(t, "Requester")},
	})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	if !strings.Contains(body, "2 unfinished requests") {
		t.Errorf("the confirm page does not give the full count: %s", firstLines(body))
	}
	if !strings.Contains(body, "PR-2026-000986") {
		t.Error("the editor's own request is not listed")
	}
	if strings.Contains(body, "PR-2026-000987") {
		t.Error("a request outside the editor's scope is listed")
	}
}

// ACC-02: the role ceiling is checked before the confirm page, so an editor
// who may not change this user learns nothing about their requests.
func TestR1AdminUserCeilingIsCheckedBeforeTheConfirmPage(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Ceiling")
	requester := s.seedRequester("ceil.req@example.test", "Ceil Req", "CeilReqPass12345")
	approver := s.seedManager("ceil.apr@example.test", "Ceil Approver", "CeilApr12345")
	s.seedPendingRequest(988, requester.ID, approver.ID, headID, 120000)
	s.seedProbeUser("ceil.editor@example.test", "Ceil Editor", "CeilEditor12345", "Bare user editor",
		[]store.Grant{{Resource: "user", Action: "view"}, {Resource: "user", Action: "edit"}}, nil)
	s.login("ceil.editor@example.test", "CeilEditor12345")

	resp := s.postForm("/users", url.Values{
		"id": {fmt.Sprint(approver.ID)}, "name": {"Ceil Approver"}, "role": {"data_entry"},
		"default_approver_id": {"0"}, "role_ids": {s.roleIDByName(t, "Manager")},
	})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403 from the role ceiling", resp.StatusCode)
	}
	if strings.Contains(body, "PR-2026-000988") || strings.Contains(body, "unfinished request") {
		t.Error("the refused editor was shown the approver's waiting requests")
	}
	if u := mustUser(t, s, approver.ID); !u.Active {
		t.Fatal("the approver was deactivated")
	}
}

// ADM-02: a refused role save changes nothing, not even the name.
func TestR1AdminRefusedRoleSaveKeepsTheOldName(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	roleID, err := s.st.CreateRole(s.ctx, admin, "Atomic role", "before")
	if err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	auditBefore := s.countAudit("role", roleID)

	// An invalid data scope is refused by the grants step.
	resp := s.postForm("/roles", url.Values{"role_id": {fmt.Sprint(roleID)}, "name": {"Renamed role"}, "description": {"after"},
		"perm": {"request:view"}, "scope_request": {"bogus"}})
	if resp.StatusCode < 400 {
		t.Fatalf("status = %d, want a refusal", resp.StatusCode)
	}
	role, err := s.st.Role(s.ctx, roleID)
	if err != nil {
		t.Fatal(err)
	}
	if role.Name != "Atomic role" || role.Description != "before" {
		t.Errorf("the refused save still changed the role to %q / %q", role.Name, role.Description)
	}
	if got := s.countAudit("role", roleID); got != auditBefore {
		t.Errorf("the refused save wrote %d audit rows", got-auditBefore)
	}

	// Positive control: a valid save changes both.
	requireStatus(t, s.postForm("/roles", url.Values{"role_id": {fmt.Sprint(roleID)}, "name": {"Renamed role"}, "description": {"after"},
		"perm": {"request:view"}, "scope_request": {"own"}}), http.StatusSeeOther)
	role, _ = s.st.Role(s.ctx, roleID)
	if role.Name != "Renamed role" || role.Description != "after" {
		t.Errorf("the valid save left the role as %q / %q", role.Name, role.Description)
	}
}

// ADM-02 for the ceiling: a non-admin granting more than they hold changes
// nothing; the same editor saving within their ceiling succeeds.
func TestR1AdminRoleSaveOverTheCeilingKeepsTheOldName(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	roleID, err := s.st.CreateRole(s.ctx, admin, "Ceiling role", "")
	if err != nil {
		t.Fatal(err)
	}
	roleGrants := []store.Grant{{Resource: "role", Action: "view"}, {Resource: "role", Action: "edit"}, {Resource: "vendor", Action: "view"}}
	s.seedProbeUser("role.editor@example.test", "Role Editor", "RoleEditor12345", "Role editor", roleGrants, nil)
	s.login("role.editor@example.test", "RoleEditor12345")

	resp := s.postForm("/roles", url.Values{"role_id": {fmt.Sprint(roleID)}, "name": {"Escalated"}, "perm": {"user:edit"}})
	requireStatus(t, resp, http.StatusForbidden)
	if role, _ := s.st.Role(s.ctx, roleID); role.Name != "Ceiling role" {
		t.Errorf("the refused save renamed the role to %q", role.Name)
	}
	requireStatus(t, s.postForm("/roles", url.Values{"role_id": {fmt.Sprint(roleID)}, "name": {"Within ceiling"}, "perm": {"vendor:view"}}), http.StatusSeeOther)
	if role, _ := s.st.Role(s.ctx, roleID); role.Name != "Within ceiling" {
		t.Errorf("the allowed save left the name %q", role.Name)
	}
}

// ADM-06: editing a user writes exactly one audit row, carrying the whole
// before and after.
func TestR1AdminUserEditWritesOneAuditRowWithTheFullDiff(t *testing.T) {
	s := newAppTestServer(t)
	target := s.seedRequester("one.audit@example.test", "One Audit", "OneAudit12345")
	s.loginAdmin()
	before := s.countAudit("user", target.ID)
	requireStatus(t, s.postForm("/users", url.Values{
		"id": {fmt.Sprint(target.ID)}, "name": {"One Audit Renamed"}, "role": {"data_entry"}, "active": {"on"},
		"default_approver_id": {"0"}, "role_ids": {s.roleIDByName(t, "Requester"), s.roleIDByName(t, "Manager")},
	}), http.StatusSeeOther)
	if got := s.countAudit("user", target.ID) - before; got != 1 {
		t.Fatalf("one user edit wrote %d audit rows, want 1", got)
	}
	var beforeJSON, afterJSON string
	if err := s.st.DB().QueryRow(`SELECT before_json, after_json FROM audit_log WHERE entity_type='user' AND entity_id=? ORDER BY id DESC LIMIT 1`, target.ID).Scan(&beforeJSON, &afterJSON); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"name":"One Audit"`, `"role_ids":[`, `"default_approver_id"`, `"email":"one.audit@example.test"`} {
		if !strings.Contains(beforeJSON, key) {
			t.Errorf("audit before lacks %s: %s", key, beforeJSON)
		}
	}
	if !strings.Contains(afterJSON, `"name":"One Audit Renamed"`) {
		t.Errorf("audit after lacks the new name: %s", afterJSON)
	}
}

// ADM-07: a duplicate project name keeps the form with what was typed and a
// field error, instead of a bare 400 page.
func TestR1AdminDuplicateProjectNameKeepsTheForm(t *testing.T) {
	s := newAppTestServer(t)
	s.seedHead("Dup")
	s.loginAdmin()
	resp := s.postForm("/projects", url.Values{"name": {"Operations Dup"}, "sort_order": {"7"}, "active": {"on"}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	for _, want := range []string{`value="Operations Dup"`, `value="7"`, "field-error-message", "already exists", "Add Project"} {
		if !strings.Contains(body, want) {
			t.Errorf("the refused form lacks %q", want)
		}
	}
}

// ADM-07: a duplicate head name keeps the form too.
func TestR1AdminDuplicateHeadNameKeepsTheForm(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("DupHead")
	s.loginAdmin()
	resp := s.postForm("/heads", url.Values{"project_id": {fmt.Sprint(projectOf(t, s, headID))}, "name": {"Rent DupHead"}, "due_day": {"9"}, "sort_order": {"3"}, "active": {"on"}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	for _, want := range []string{`value="Rent DupHead"`, `value="9"`, "field-error-message", "already exists", "Add Head"} {
		if !strings.Contains(body, want) {
			t.Errorf("the refused form lacks %q", want)
		}
	}
}

// ADM-07: names longer than store.MaxNameLength are refused on the server
// (and capped in the form); a name of exactly the limit is accepted.
func TestR1AdminMasterNamesHaveALengthLimit(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Len")
	projectID := projectOf(t, s, headID)
	s.loginAdmin()
	long := strings.Repeat("x", store.MaxNameLength+1)

	resp := s.postForm("/projects", url.Values{"name": {long}, "sort_order": {"0"}, "active": {"on"}})
	requireStatus(t, resp, http.StatusBadRequest)
	if body := responseBody(t, resp); !strings.Contains(body, "field-error-message") {
		t.Error("an over-long project name is not explained on the form")
	}
	requireStatus(t, s.postForm("/heads", url.Values{"project_id": {fmt.Sprint(projectID)}, "name": {long}, "sort_order": {"0"}, "active": {"on"}}), http.StatusBadRequest)
	if _, err := s.st.UpsertRecoverableCategory(s.ctx, s.admin(), 0, long, false, false, true, 0); err == nil {
		t.Error("an over-long recoverable category name was saved")
	}

	exact := strings.Repeat("y", store.MaxNameLength)
	requireStatus(t, s.postForm("/projects", url.Values{"name": {exact}, "sort_order": {"0"}, "active": {"on"}}), http.StatusSeeOther)
	page := s.get("/projects")
	if !strings.Contains(page, fmt.Sprintf(`maxlength="%d"`, store.MaxNameLength)) {
		t.Error("the project form does not cap the name length")
	}
	if !strings.Contains(s.get("/heads"), fmt.Sprintf(`maxlength="%d"`, store.MaxNameLength)) {
		t.Error("the head form does not cap the name length")
	}
}

// ACC-01: a request scope of "all" is not enough on its own; without the
// request:view grant the confirm page still shows only the count.
func TestR1AdminHeadConfirmNeedsTheRequestViewGrantNotJustAScope(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("ScopeOnly")
	requester := s.seedRequester("scopeonly.req@example.test", "ScopeOnly Req", "ScopeOnlyPass12345")
	s.seedPendingRequest(989, requester.ID, admin.ID, headID, 120000)
	s.seedProbeUser("scopeonly.editor@example.test", "ScopeOnly Editor", "ScopeOnly12345", "Scope only", headEditGrants, requestViewAll)
	s.login("scopeonly.editor@example.test", "ScopeOnly12345")

	resp := s.postForm("/heads", url.Values{
		"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectOf(t, s, headID))},
		"name": {"Rent ScopeOnly"}, "due_day": {"5"}, "sort_order": {"1"},
	})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	if !strings.Contains(body, "1 unfinished request") {
		t.Errorf("the confirm page does not give the count: %s", firstLines(body))
	}
	if strings.Contains(body, "PR-2026-000989") {
		t.Error("a scope without the request:view grant still lists the request")
	}
}

// ADM-07: a refusal that is not about the name (a bad due day) is shown for
// the whole form, not under Name, and the typed values are kept.
func TestR1AdminNonNameRefusalIsAFormMessage(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("DueDay")
	s.loginAdmin()
	resp := s.postForm("/heads", url.Values{"project_id": {fmt.Sprint(projectOf(t, s, headID))}, "name": {"Rent New Due"}, "due_day": {"32"}, "sort_order": {"4"}, "active": {"on"}})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	if !strings.Contains(body, `class="alert error"`) || !strings.Contains(strings.ToLower(body), "due day must be a day from 1 to 31") {
		t.Errorf("the due-day refusal is not a form-level message: %s", firstLines(body))
	}
	if strings.Contains(body, "field-error-message") {
		t.Error("the due-day refusal is shown under the Name field")
	}
	for _, want := range []string{`value="Rent New Due"`, `value="32"`, `value="4"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the refused form lost %s", want)
		}
	}
}

// Role and user names share the master-name cap: one over is refused, exactly
// the limit is saved, and the inputs carry the same maxlength.
func TestR1AdminRoleAndUserNamesHaveALengthLimit(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	roleID, err := s.st.CreateRole(s.ctx, admin, "Length role", "")
	if err != nil {
		t.Fatal(err)
	}
	target := s.seedRequester("len.user@example.test", "Len User", "LenUserPass12345")
	s.loginAdmin()
	long := strings.Repeat("r", store.MaxNameLength+1)
	exact := strings.Repeat("e", store.MaxNameLength)

	requireStatus(t, s.postForm("/roles", url.Values{"role_id": {fmt.Sprint(roleID)}, "name": {long}, "perm": {"vendor:view"}}), http.StatusBadRequest)
	if role, _ := s.st.Role(s.ctx, roleID); role.Name != "Length role" {
		t.Errorf("an over-long role name was saved: %d characters", len(role.Name))
	}
	requireStatus(t, s.postForm("/roles", url.Values{"role_id": {fmt.Sprint(roleID)}, "name": {exact}, "perm": {"vendor:view"}}), http.StatusSeeOther)
	if role, _ := s.st.Role(s.ctx, roleID); role.Name != exact {
		t.Error("a role name of exactly the limit was not saved")
	}

	userForm := func(name string) url.Values {
		return url.Values{"id": {fmt.Sprint(target.ID)}, "name": {name}, "role": {"data_entry"}, "active": {"on"},
			"default_approver_id": {"0"}, "role_ids": {s.roleIDByName(t, "Requester")}}
	}
	requireStatus(t, s.postForm("/users", userForm(long)), http.StatusBadRequest)
	if u := mustUser(t, s, target.ID); u.Name != "Len User" {
		t.Errorf("an over-long user name was saved: %d characters", len(u.Name))
	}
	requireStatus(t, s.postForm("/users", userForm(exact)), http.StatusSeeOther)
	if u := mustUser(t, s, target.ID); u.Name != exact {
		t.Error("a user name of exactly the limit was not saved")
	}

	cap := fmt.Sprintf(`maxlength="%d"`, store.MaxNameLength)
	if page := s.get(fmt.Sprintf("/roles?role=%d", roleID)); !strings.Contains(page, `id="rname" name="name"`) || strings.Count(page, cap) < 3 {
		t.Error("the role name inputs (edit, new, copy) do not all cap the length")
	}
	if page := s.get("/users"); !strings.Contains(page, `id="nu-name" name="name"`) || !strings.Contains(between(t, page, `id="nu-name"`, ">"), cap) {
		t.Error("the new-user name input does not cap the length")
	}
}

func (s *appTestServer) countAudit(entityType string, id int64) int {
	s.t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type=? AND entity_id=?`, entityType, id).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}
