package app

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// r2AdmformNoJSForm serialises the form whose opening tag matches openTag the
// way a browser without JavaScript submits it: every enabled input with a
// name, checkboxes and radios only when checked. The csrf field is dropped,
// because postForm adds the session's own.
func r2AdmformNoJSForm(t *testing.T, body, openTag string) url.Values {
	t.Helper()
	start := strings.Index(body, openTag)
	if start < 0 {
		t.Fatalf("no form %q on the page", openTag)
	}
	end := strings.Index(body[start:], "</form>")
	if end < 0 {
		t.Fatalf("form %q is not closed", openTag)
	}
	attr := func(tag, name string) (string, bool) {
		m := regexp.MustCompile(`\s` + name + `(?:="([^"]*)")?[\s>]`).FindStringSubmatch(tag)
		if m == nil {
			return "", false
		}
		return html.UnescapeString(m[1]), true
	}
	out := url.Values{}
	for _, tag := range regexp.MustCompile(`<input\b[^>]*>`).FindAllString(body[start:start+end], -1) {
		name, ok := attr(tag, "name")
		if !ok || name == "csrf" {
			continue
		}
		if _, off := attr(tag, "disabled"); off {
			continue
		}
		kind, _ := attr(tag, "type")
		if kind == "checkbox" || kind == "radio" {
			if _, on := attr(tag, "checked"); !on {
				continue
			}
		}
		value, _ := attr(tag, "value")
		out.Add(name, value)
	}
	return out
}

// r2AdmformWithout returns form without the one name=value pair given.
func r2AdmformWithout(form url.Values, name, value string) url.Values {
	out := cloneForm(form)
	out.Del(name)
	for _, v := range form[name] {
		if v != value {
			out.Add(name, v)
		}
	}
	return out
}

// r2AdmformHeld is the set of grants a role holds, as "resource:action".
func r2AdmformHeld(t *testing.T, s *appTestServer, roleID string) map[string]bool {
	t.Helper()
	grants, _, err := s.st.RolePermissions(s.ctx, parseID(roleID))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, g := range grants {
		out[g.Resource+":"+g.Action] = true
	}
	return out
}

// r2AdmformCopyOfManager copies the seeded Manager role (which holds the whole
// Approve cell) and returns the copy's id.
func r2AdmformCopyOfManager(t *testing.T, s *appTestServer) string {
	t.Helper()
	resp := s.postForm("/roles/"+s.roleIDByName(t, "Manager")+"/copy", url.Values{"name": {"Mgr copy"}})
	requireStatus(t, resp, http.StatusSeeOther)
	return s.roleIDByName(t, "Mgr copy")
}

const r2AdmformRoleForm = `<form id="role-form"`

// ADM-06: without JavaScript, unticking a ticked matrix cell revokes every
// permission behind it, although its Advanced boxes are still ticked.
func TestR2AdmformNoJSUntickedCellRevokes(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	roleID := r2AdmformCopyOfManager(t, s)
	if !r2AdmformHeld(t, s, roleID)["approval:approve"] {
		t.Fatal("the Manager copy does not start with approval:approve")
	}
	form := r2AdmformNoJSForm(t, s.get("/roles?role="+roleID), r2AdmformRoleForm)
	requireStatus(t, s.postForm("/roles", r2AdmformWithout(form, "cell", "requests:approve")), http.StatusSeeOther)

	held := r2AdmformHeld(t, s, roleID)
	for _, g := range cellGrants("requests:approve") {
		if held[g.Resource+":"+g.Action] {
			t.Fatalf("unticking the Approve cell without JavaScript left %s:%s granted (%v)", g.Resource, g.Action, held)
		}
	}
	if !held["request:view"] || !held["report:view"] {
		t.Fatalf("unticking one cell revoked other cells' grants: %v", held)
	}
}

// Positive control: the same form saved unchanged keeps every grant.
func TestR2AdmformNoJSUnchangedSaveKeepsGrants(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	roleID := r2AdmformCopyOfManager(t, s)
	before := r2AdmformHeld(t, s, roleID)
	form := r2AdmformNoJSForm(t, s.get("/roles?role="+roleID), r2AdmformRoleForm)
	requireStatus(t, s.postForm("/roles", form), http.StatusSeeOther)
	after := r2AdmformHeld(t, s, roleID)
	if len(after) != len(before) {
		t.Fatalf("an unchanged save changed the grants: before %v, after %v", before, after)
	}
	for g := range before {
		if !after[g] {
			t.Fatalf("an unchanged save dropped %s", g)
		}
	}
}

// Positive control, the JavaScript path: unticking one Advanced box under a
// ticked cell also unticks the cell (fervid-app.js syncCell), and only that
// one permission is revoked.
func TestR2AdmformAdvancedBoxUntickRevokesOnlyThatBox(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	roleID := r2AdmformCopyOfManager(t, s)
	form := r2AdmformNoJSForm(t, s.get("/roles?role="+roleID), r2AdmformRoleForm)
	form = r2AdmformWithout(r2AdmformWithout(form, "cell", "requests:approve"), "perm", "approval:approve")
	requireStatus(t, s.postForm("/roles", form), http.StatusSeeOther)
	held := r2AdmformHeld(t, s, roleID)
	if held["approval:approve"] || !held["approval:reject"] || !held["approval:return"] {
		t.Fatalf("unticking the approval:approve box: grants = %v, want only it revoked", held)
	}
}

// ADM-06, the other direction: without JavaScript, ticking a half-held cell
// grants everything behind it.
func TestR2AdmformNoJSTickedPartialCellGrantsAll(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	requireStatus(t, s.postForm("/roles/new", url.Values{"name": {"Field Staff"}}), http.StatusSeeOther)
	roleID := s.roleIDByName(t, "Field Staff")
	requireStatus(t, s.postForm("/roles", url.Values{"role_id": {roleID}, "name": {"Field Staff"}, "perm": {"request:view"}}), http.StatusSeeOther)

	form := r2AdmformNoJSForm(t, s.get("/roles?role="+roleID), r2AdmformRoleForm)
	if len(form["cell"]) != 0 {
		t.Fatalf("the half-held View cell is drawn ticked: %v", form["cell"])
	}
	form.Add("cell", "requests:view")
	requireStatus(t, s.postForm("/roles", form), http.StatusSeeOther)
	held := r2AdmformHeld(t, s, roleID)
	if !held["request:view"] || !held["attachment:view"] {
		t.Fatalf("ticking the half-held View cell without JavaScript: grants = %v, want request:view + attachment:view", held)
	}
}

// r2AdmformHR signs in as a delegated people admin: user and role management
// without being an administrator, so the role ceiling applies.
func r2AdmformHR(t *testing.T, s *appTestServer) {
	t.Helper()
	grants := []store.Grant{}
	for _, p := range []string{"user:view", "user:create", "user:edit", "role:view", "role:create", "role:edit", "request:view"} {
		res, action, _ := strings.Cut(p, ":")
		grants = append(grants, store.Grant{Resource: res, Action: action})
	}
	s.seedProbeUser("hr@example.test", "Hema HR", "HemaPass12345", "HR", grants, []store.ScopeGrant{{Resource: "request", Scope: "own"}})
	s.login("hr@example.test", "HemaPass12345")
}

// r2AdmformRefusedOnScreen checks a refusal is the named screen again, not the
// bare error page: the status, the sentence, and the typed values.
func r2AdmformRefusedOnScreen(t *testing.T, resp *http.Response, status int, heading, sentence string, typed ...string) string {
	t.Helper()
	body := responseBody(t, resp)
	if resp.StatusCode != status {
		t.Fatalf("status = %d, want %d; body: %s", resp.StatusCode, status, body)
	}
	if strings.Contains(body, "Request could not be completed") || !strings.Contains(body, heading) {
		t.Fatalf("the refusal is a bare error page, not the %q screen: %s", heading, body)
	}
	if !strings.Contains(body, html.EscapeString(sentence)) {
		t.Fatalf("the screen does not say %q: %s", sentence, body)
	}
	for _, v := range typed {
		if !strings.Contains(body, `value="`+html.EscapeString(v)+`"`) {
			t.Fatalf("the typed value %q was lost: %s", v, body)
		}
	}
	return body
}

// ADM-11: an edit naming a role that does not exist comes back to the Users
// screen with the user's sheet open, a sentence, and what was typed.
func TestR2AdmformUserEditUnknownRoleStaysOnScreen(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	ravi := s.seedRequester("ravi@example.test", "Ravi Requester", "RaviPass12345")
	resp := s.postForm("/users", url.Values{"id": {strconv.FormatInt(ravi.ID, 10)}, "email": {ravi.Email}, "name": {"Ravi Renamed"}, "active": {"on"},
		"role_ids": {"999"}, "role": {"data_entry"}, "default_approver_id": {"0"}})
	body := r2AdmformRefusedOnScreen(t, resp, http.StatusBadRequest, "<h1>Users</h1>", "Unknown role 999.", "Ravi Renamed")
	if !regexp.MustCompile(`id="user-` + strconv.FormatInt(ravi.ID, 10) + `" data-open-on-load`).MatchString(body) {
		t.Fatal("the user's edit sheet is not reopened")
	}
	if u := mustUser(t, s, ravi.ID); u.Name != "Ravi Requester" {
		t.Fatalf("a refused edit saved the name: %q", u.Name)
	}
}

// Positive control: a valid edit still saves and redirects.
func TestR2AdmformUserEditValidSaves(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	ravi := s.seedRequester("ravi@example.test", "Ravi Requester", "RaviPass12345")
	resp := s.postForm("/users", url.Values{"id": {strconv.FormatInt(ravi.ID, 10)}, "email": {ravi.Email}, "name": {"Ravi Renamed"}, "active": {"on"},
		"role_ids": {s.roleIDByName(t, "Requester")}, "role": {"data_entry"}, "default_approver_id": {"0"}})
	requireStatus(t, resp, http.StatusSeeOther)
	if u := mustUser(t, s, ravi.ID); u.Name != "Ravi Renamed" {
		t.Fatalf("a valid edit did not save the name: %q", u.Name)
	}
}

// ADM-11: a delegated admin over their role ceiling sees the Users screen
// with the reason, not a bare 403.
func TestR2AdmformDelegatedUserRefusalsStayOnScreen(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	adminRole := s.roleIDByName(t, "Admin")
	r2AdmformHR(t, s)

	resp := s.postForm("/users", url.Values{"email": {"x1@example.test"}, "name": {"Xavier One"}, "password": {"XavierPass12345"},
		"active": {"on"}, "role_ids": {adminRole}})
	body := r2AdmformRefusedOnScreen(t, resp, http.StatusForbidden, "<h1>Users</h1>", userCeilingRefusal, "x1@example.test", "Xavier One")
	if !strings.Contains(body, `id="user-new" data-open-on-load`) {
		t.Fatal("the Add user sheet is not reopened")
	}

	resp = s.postForm("/users", url.Values{"id": {strconv.FormatInt(admin.ID, 10)}, "email": {admin.Email}, "name": {"Admin Renamed"}, "active": {"on"},
		"role_ids": {adminRole}, "role": {"admin"}, "default_approver_id": {"0"}, "password": {"Hijacked12345"}})
	r2AdmformRefusedOnScreen(t, resp, http.StatusForbidden, "<h1>Users</h1>", userCeilingRefusal, "Admin Renamed")
	if u := mustUser(t, s, admin.ID); u.Name == "Admin Renamed" {
		t.Fatal("a refused edit saved the name")
	}
}

// Positive control: the delegated admin may still create a user with a role
// inside their ceiling.
func TestR2AdmformDelegatedUserCreateWithinCeiling(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	requireStatus(t, s.postForm("/roles/new", url.Values{"name": {"Viewer"}}), http.StatusSeeOther)
	viewer := s.roleIDByName(t, "Viewer")
	requireStatus(t, s.postForm("/roles", url.Values{"role_id": {viewer}, "name": {"Viewer"}, "perm": {"request:view"}, "scope_request": {"own"}}), http.StatusSeeOther)
	r2AdmformHR(t, s)
	resp := s.postForm("/users", url.Values{"email": {"x2@example.test"}, "name": {"Xavier Two"}, "password": {"XavierPass12345"},
		"active": {"on"}, "role_ids": {viewer}})
	requireStatus(t, resp, http.StatusSeeOther)
}

// ADM-11: copying a role under a taken name reopens the Copy sheet with the
// reason and the typed name.
func TestR2AdmformRoleCopyTakenNameStaysOnScreen(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	src := s.roleIDByName(t, "Requester")
	resp := s.postForm("/roles/"+src+"/copy", url.Values{"name": {"Manager"}})
	body := r2AdmformRefusedOnScreen(t, resp, http.StatusBadRequest, "Roles &amp; permissions",
		"A role with this name already exists. Choose a different name.", "Manager")
	if !strings.Contains(body, `id="role-copy" data-open-on-load`) {
		t.Fatal("the Copy role sheet is not reopened")
	}
	if !strings.Contains(body, `href="/roles?role=`+src+`" class="is-active"`) && !strings.Contains(body, `class="is-active" href="/roles?role=`+src+`"`) {
		t.Fatal("the screen does not keep the source role selected")
	}
}

// ADM-11: a delegated admin copying or saving a role beyond their ceiling
// sees the Roles screen with the reason.
func TestR2AdmformDelegatedRoleRefusalsStayOnScreen(t *testing.T) {
	s := newAppTestServer(t)
	adminRole := s.roleIDByName(t, "Admin")
	r2AdmformHR(t, s)
	resp := s.postForm("/roles/"+adminRole+"/copy", url.Values{"name": {"Admin Two"}})
	body := r2AdmformRefusedOnScreen(t, resp, http.StatusForbidden, "Roles &amp; permissions", roleCeilingRefusal, "Admin Two")
	if !strings.Contains(body, `id="role-copy" data-open-on-load`) {
		t.Fatal("the Copy role sheet is not reopened")
	}

	hr := s.roleIDByName(t, "HR")
	resp = s.postForm("/roles", url.Values{"role_id": {hr}, "name": {"HR"}, "description": {"people admin"},
		"perm": {"user:view", "request:view", "payment:view"}, "scope_request": {"all"}})
	body = r2AdmformRefusedOnScreen(t, resp, http.StatusForbidden, "Roles &amp; permissions", roleCeilingRefusal, "people admin")
	if !strings.Contains(body, `value="payment:view" data-cell="payments:view" checked`) {
		t.Fatal("the refused matrix was not kept")
	}
	if r2AdmformHeld(t, s, hr)["payment:view"] {
		t.Fatal("a refused save granted payment:view")
	}
}

// Positive control: the delegated admin may still copy a role inside their
// ceiling.
func TestR2AdmformDelegatedRoleCopyWithinCeiling(t *testing.T) {
	s := newAppTestServer(t)
	r2AdmformHR(t, s)
	resp := s.postForm("/roles/"+s.roleIDByName(t, "HR")+"/copy", url.Values{"name": {"HR two"}})
	requireStatus(t, resp, http.StatusSeeOther)
}

// r2AdmformBareRefusal checks a refusal is the error page with the sentence:
// none of the screen behind it, and none of the leaked text.
func r2AdmformBareRefusal(t *testing.T, resp *http.Response, status int, sentence, screen string, leaks ...string) {
	t.Helper()
	body := responseBody(t, resp)
	if resp.StatusCode != status {
		t.Fatalf("status = %d, want %d; body: %s", resp.StatusCode, status, body)
	}
	if strings.Contains(body, screen) {
		t.Fatalf("a caller who may not view the screen was shown it (%q): %s", screen, body)
	}
	for _, leak := range leaks {
		if strings.Contains(body, leak) {
			t.Fatalf("the refusal leaks %q: %s", leak, body)
		}
	}
	if !strings.Contains(body, html.EscapeString(sentence)) {
		t.Fatalf("the refusal does not say %q: %s", sentence, body)
	}
}

// r2AdmformEmptyRole has the admin create a role with no permissions, which
// any delegated admin's ceiling covers, and returns its id.
func r2AdmformEmptyRole(t *testing.T, s *appTestServer) string {
	t.Helper()
	s.loginAdmin()
	requireStatus(t, s.postForm("/roles/new", url.Values{"name": {"Empty"}}), http.StatusSeeOther)
	return s.roleIDByName(t, "Empty")
}

// Review MAJOR: a refused user save from someone who may edit or create users
// but not view the Users screen gets the sentence on the error page, never
// the Users screen with everyone's email.
func TestR2AdmformUserRefusalWithoutUserViewHidesTheScreen(t *testing.T) {
	s := newAppTestServer(t)
	ravi := s.seedRequester("ravi@example.test", "Ravi Requester", "RaviPass12345")
	empty := r2AdmformEmptyRole(t, s)
	weak := auth.ValidatePassword("short").Error()

	s.seedProbeUser("editor@example.test", "Eddie Editor", "EddiePass12345", "Editor", []store.Grant{{Resource: "user", Action: "edit"}}, nil)
	s.login("editor@example.test", "EddiePass12345")
	resp := s.postForm("/users", url.Values{"id": {strconv.FormatInt(ravi.ID, 10)}, "email": {ravi.Email}, "name": {"Ravi"},
		"active": {"on"}, "role_ids": {s.roleIDByName(t, "Requester")}, "role": {"data_entry"}, "password": {"short"}})
	r2AdmformBareRefusal(t, resp, http.StatusBadRequest, weak, "<h1>Users</h1>", ravi.Email, s.cfg.AdminEmail)

	s.seedProbeUser("creator@example.test", "Cara Creator", "CaraPass12345", "Creator", []store.Grant{{Resource: "user", Action: "create"}}, nil)
	s.login("creator@example.test", "CaraPass12345")
	resp = s.postForm("/users", url.Values{"email": {ravi.Email}, "name": {"Ravi Again"}, "password": {"RaviAgain12345"},
		"active": {"on"}, "role_ids": {empty}})
	r2AdmformBareRefusal(t, resp, http.StatusBadRequest, "A user with this email address already exists.", "<h1>Users</h1>", s.cfg.AdminEmail)
}

// Positive control: the same refused password for an administrator, who may
// view users, reopens the sheet on the Users screen.
func TestR2AdmformUserRefusalWithUserViewShowsTheScreen(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	ravi := s.seedRequester("ravi@example.test", "Ravi Requester", "RaviPass12345")
	resp := s.postForm("/users", url.Values{"id": {strconv.FormatInt(ravi.ID, 10)}, "email": {ravi.Email}, "name": {"Ravi"},
		"active": {"on"}, "role_ids": {s.roleIDByName(t, "Requester")}, "role": {"data_entry"}, "password": {"short"}})
	r2AdmformRefusedOnScreen(t, resp, http.StatusBadRequest, "<h1>Users</h1>", auth.ValidatePassword("short").Error(), "Ravi")
}

// Review MAJOR, the roles half: create, copy and save refusals for a caller
// without role:view are the sentence on the error page, not the Roles screen.
func TestR2AdmformRoleRefusalsWithoutRoleViewHideTheScreen(t *testing.T) {
	s := newAppTestServer(t)
	empty := r2AdmformEmptyRole(t, s)
	const taken = "A role with this name already exists. Choose a different name."
	s.seedProbeUser("rolesmith@example.test", "Rohan Rolesmith", "RohanPass12345", "Rolesmith",
		[]store.Grant{{Resource: "role", Action: "create"}, {Resource: "role", Action: "edit"}}, nil)
	s.login("rolesmith@example.test", "RohanPass12345")

	r2AdmformBareRefusal(t, s.postForm("/roles/new", url.Values{"name": {"Manager"}}), http.StatusBadRequest, taken, "Roles &amp; permissions")
	r2AdmformBareRefusal(t, s.postForm("/roles/"+empty+"/copy", url.Values{"name": {"Manager"}}), http.StatusBadRequest, taken, "Roles &amp; permissions")
	r2AdmformBareRefusal(t, s.postForm("/roles", url.Values{"role_id": {empty}, "name": {"Manager"}}), http.StatusBadRequest, taken, "Roles &amp; permissions")
}

// rolesSave applies a changed cell to the grants behind it one cell at a
// time, in no fixed order; that is only sound while no grant sits behind two
// cells.
func TestR2AdmformNoGrantBehindTwoCells(t *testing.T) {
	owner := map[store.Grant]string{}
	for _, group := range permGroups {
		for column, behind := range group.Cells {
			for _, g := range behind {
				cell := group.Key + ":" + column
				if other, ok := owner[g]; ok {
					t.Fatalf("%s:%s is behind both %s and %s", g.Resource, g.Action, other, cell)
				}
				owner[g] = cell
			}
		}
	}
}
