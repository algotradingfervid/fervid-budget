package app

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// Round 4, task STALE: a form drawn before a newer change cannot undo it
// (ruling R4-3, ADM-01), and retiring a project asks only about the requests
// it actually stops (ADM-05).

// r4StaleRevision is the revision hidden input that follows the hidden input
// marker on page (for example `name="id" value="3">`).
func r4StaleRevision(t *testing.T, page, marker string) string {
	t.Helper()
	i := strings.Index(page, marker)
	if i < 0 {
		t.Fatalf("no %q on the page", marker)
	}
	m := regexp.MustCompile(`name="revision" value="([0-9a-f]+)"`).FindStringSubmatch(page[i:])
	if m == nil {
		t.Fatalf("no revision after %q", marker)
	}
	return m[1]
}

// r4StaleUserSheet is user id's edit sheet as the Users screen draws it, as a
// browser without JavaScript would post it.
func r4StaleUserSheet(t *testing.T, s *appTestServer, id int64) url.Values {
	t.Helper()
	page := s.get(fmt.Sprintf("/users?edit=%d", id))
	form := r2AdmformNoJSForm(t, page, `<form method="post" action="/users">`)
	if form.Get("revision") == "" {
		t.Fatalf("the edit sheet carries no revision: %v", form)
	}
	// The Active box has no value attribute, so a browser sends "on".
	if _, ticked := form["active"]; ticked {
		form.Set("active", "on")
	}
	return form
}

// r4StaleUserRoles is the set of role ids the user holds.
func r4StaleUserRoles(t *testing.T, s *appTestServer, id int64) []int64 {
	t.Helper()
	roles, err := s.st.UserRoles(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, r := range roles {
		ids = append(ids, r.ID)
	}
	slices.Sort(ids)
	return ids
}

const r4StaleUserRefusal = "This user changed since you opened it. Reload to see the change."

// ADM-01: tab A opens a user who holds Accounts; admin B revokes Accounts and
// gives Requester; tab A then fixes a typo in the name. The save is refused
// with a sentence on the sheet, which keeps the typed name, and B's change
// stands.
func TestR4StaleUserSheetCannotRestoreARevokedRole(t *testing.T) {
	s := newAppTestServer(t)
	user := s.seedRoleUser("acc.one@example.test", "Acc One", "AccOnePass12345", "Accounts")
	s.loginAdmin()
	tabA := r4StaleUserSheet(t, s, user.ID)

	requester := s.roleID(t, "Requester")
	if err := s.st.SaveUser(s.ctx, s.admin(), store.UserSaveInput{ID: user.ID, Name: "Acc One", Active: true, RoleIDs: []int64{requester}}); err != nil {
		t.Fatal(err)
	}

	tabA.Set("name", "Acc One (Finance)")
	resp := s.postForm("/users", tabA)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a stale sheet's save = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refused stale sheet", body, r4StaleUserRefusal, `value="Acc One (Finance)"`, `data-open-on-load`)
	if got := r4StaleUserRoles(t, s, user.ID); !slices.Equal(got, []int64{requester}) {
		t.Fatalf("the stale sheet changed the roles to %v, want only Requester (%d)", got, requester)
	}
	if u := mustUser(t, s, user.ID); u.Name != "Acc One" {
		t.Fatalf("the stale sheet saved the name %q", u.Name)
	}

	// The redrawn sheet keeps the old revision, so saving it again is still
	// refused until the page is reloaded.
	again := r2AdmformNoJSForm(t, body, `<form method="post" action="/users">`)
	if again.Get("revision") != tabA.Get("revision") {
		t.Fatalf("the refused sheet carries revision %q, want the posted %q", again.Get("revision"), tabA.Get("revision"))
	}
	resp = s.postForm("/users", again)
	requireStatus(t, resp, http.StatusBadRequest)
}

// Review: the sheet's revision is the revision of the user and roles it
// draws, worked out from them rather than read again.
func TestR4StaleUserSheetRevisionIsOfTheDrawnValues(t *testing.T) {
	s := newAppTestServer(t)
	user := s.seedRoleUser("drawn.one@example.test", "Drawn One", "DrawnOnePass12345", "Accounts")
	s.loginAdmin()
	sheet := r4StaleUserSheet(t, s, user.ID)
	if want := store.UserRevision(mustUser(t, s, user.ID), r4StaleUserRoles(t, s, user.ID)); sheet.Get("revision") != want {
		t.Fatalf("the sheet carries revision %s, want %s for the values it draws", sheet.Get("revision"), want)
	}
}

// Positive control: a sheet opened after the change saves.
func TestR4StaleUserFreshSheetSaves(t *testing.T) {
	s := newAppTestServer(t)
	user := s.seedRoleUser("acc.two@example.test", "Acc Two", "AccTwoPass12345", "Accounts")
	s.loginAdmin()
	requester := s.roleID(t, "Requester")
	if err := s.st.SaveUser(s.ctx, s.admin(), store.UserSaveInput{ID: user.ID, Name: "Acc Two", Active: true, RoleIDs: []int64{requester}}); err != nil {
		t.Fatal(err)
	}
	fresh := r4StaleUserSheet(t, s, user.ID)
	fresh.Set("name", "Acc Two (Finance)")
	requireStatus(t, s.postForm("/users", fresh), http.StatusSeeOther)
	if u := mustUser(t, s, user.ID); u.Name != "Acc Two (Finance)" || !u.Active {
		t.Fatalf("the fresh sheet did not save as posted: %+v", u)
	}
	if got := r4StaleUserRoles(t, s, user.ID); !slices.Equal(got, []int64{requester}) {
		t.Fatalf("roles after a fresh save = %v, want only Requester", got)
	}
}

// ADM-01: a sheet opened before the user was deactivated cannot reactivate
// them by saving a name change.
func TestR4StaleUserSheetCannotReactivate(t *testing.T) {
	s := newAppTestServer(t)
	user := s.seedRequester("req.one@example.test", "Req One", "ReqOnePass12345")
	s.loginAdmin()
	tabA := r4StaleUserSheet(t, s, user.ID)
	if tabA.Get("active") != "on" {
		t.Fatalf("the sheet does not show the user active: %v", tabA)
	}
	if err := s.st.SaveUser(s.ctx, s.admin(), store.UserSaveInput{ID: user.ID, Name: "Req One", Active: false, RoleIDs: r4StaleUserRoles(t, s, user.ID)}); err != nil {
		t.Fatal(err)
	}
	tabA.Set("name", "Req One (Sales)")
	resp := s.postForm("/users", tabA)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a stale sheet's save = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refused stale sheet", body, r4StaleUserRefusal)
	if mustUser(t, s, user.ID).Active {
		t.Fatal("a sheet opened before the deactivation reactivated the user")
	}
}

const r4StaleRoleRefusal = "This role changed since you opened it. Reload to see the change."

// r4StaleRoleGrants is the role's grants as "resource:action", sorted.
func r4StaleRoleGrants(t *testing.T, s *appTestServer, roleID string) []string {
	t.Helper()
	held := r2AdmformHeld(t, s, roleID)
	var out []string
	for g := range held {
		out = append(out, g)
	}
	slices.Sort(out)
	return out
}

// ADM-01: a matrix opened before another admin cut a role down cannot put
// its grants back.
func TestR4StaleRoleMatrixCannotRestoreGrants(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	roleID := r2AdmformCopyOfManager(t, s)
	tabA := r2AdmformNoJSForm(t, s.get("/roles?role="+roleID), r2AdmformRoleForm)
	if tabA.Get("revision") == "" {
		t.Fatalf("the role form carries no revision: %v", tabA)
	}
	cut := []store.Grant{{Resource: "request", Action: "view"}}
	if err := s.st.UpdateRolePermissions(s.ctx, s.admin(), parseID(roleID), cut, nil); err != nil {
		t.Fatal(err)
	}
	want := r4StaleRoleGrants(t, s, roleID)

	resp := s.postForm("/roles", tabA)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a stale matrix's save = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refused stale matrix", body, r4StaleRoleRefusal, `value="Mgr copy"`)
	if got := r4StaleRoleGrants(t, s, roleID); !slices.Equal(got, want) {
		t.Fatalf("the stale matrix changed the grants to %v, want %v", got, want)
	}
	if again := r2AdmformNoJSForm(t, body, r2AdmformRoleForm); again.Get("revision") != tabA.Get("revision") {
		t.Fatalf("the refused form carries revision %q, want the posted %q", again.Get("revision"), tabA.Get("revision"))
	}
}

// Positive control: a matrix opened after the change saves.
func TestR4StaleRoleFreshMatrixSaves(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	roleID := r2AdmformCopyOfManager(t, s)
	if err := s.st.UpdateRolePermissions(s.ctx, s.admin(), parseID(roleID), []store.Grant{{Resource: "request", Action: "view"}}, nil); err != nil {
		t.Fatal(err)
	}
	fresh := r2AdmformNoJSForm(t, s.get("/roles?role="+roleID), r2AdmformRoleForm)
	fresh.Set("description", "Cut down")
	requireStatus(t, s.postForm("/roles", fresh), http.StatusSeeOther)
	role, err := s.st.Role(s.ctx, parseID(roleID))
	if err != nil || role.Description != "Cut down" {
		t.Fatalf("the fresh matrix did not save: %+v (err %v)", role, err)
	}
}

// ADM-01, projects: a row drawn while the project was active cannot
// reactivate it after someone retired it, and a row drawn after saves.
func TestR4StaleProjectRowCannotUndoARetirement(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Stale")
	projectID := projectOf(t, s, headID)
	s.loginAdmin()
	marker := fmt.Sprintf(`name="id" value="%d">`, projectID)
	old := r4StaleRevision(t, s.get("/projects"), marker)

	if _, err := s.st.UpsertProject(s.ctx, projectID, "Operations Stale", false, 1, s.admin()); err != nil {
		t.Fatal(err)
	}
	row := url.Values{"id": {fmt.Sprint(projectID)}, "revision": {old}, "name": {"Operations Stale (North)"}, "active": {"on"}, "sort_order": {"1"}}
	resp := s.postForm("/projects", row)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a stale row's save = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refused stale project row", body, "This project changed since you opened it. Reload to see the change.",
		`value="Operations Stale (North)"`, `name="revision" value="`+old+`"`)
	active, err := s.st.ProjectIsActive(s.ctx, projectID)
	if err != nil || active {
		t.Fatalf("the stale row reactivated the project (active=%v, err %v)", active, err)
	}

	row.Set("revision", r4StaleRevision(t, s.get("/projects"), marker))
	requireStatus(t, s.postForm("/projects", row), http.StatusSeeOther)
	if active, err := s.st.ProjectIsActive(s.ctx, projectID); err != nil || !active {
		t.Fatalf("a fresh row did not reactivate the project (active=%v, err %v)", active, err)
	}
}

// ADM-01, heads: the same for a head row.
func TestR4StaleHeadRowCannotUndoADeactivation(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Stale")
	projectID := projectOf(t, s, headID)
	s.loginAdmin()
	marker := fmt.Sprintf(`name="id" value="%d">`, headID)
	old := r4StaleRevision(t, s.get("/heads"), marker)

	if _, err := s.st.UpsertHead(s.ctx, headID, projectID, "Rent Stale", "5", false, 1, s.admin()); err != nil {
		t.Fatal(err)
	}
	row := url.Values{"id": {fmt.Sprint(headID)}, "revision": {old}, "project_id": {fmt.Sprint(projectID)}, "name": {"Rent Stale (North)"},
		"due_day": {"5"}, "active": {"on"}, "sort_order": {"1"}}
	resp := s.postForm("/heads", row)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a stale row's save = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refused stale head row", body, "This head changed since you opened it. Reload to see the change.", `value="Rent Stale (North)"`)
	if s.headActive(headID) {
		t.Fatal("the stale row reactivated the head")
	}

	row.Set("revision", r4StaleRevision(t, s.get("/heads"), marker))
	requireStatus(t, s.postForm("/heads", row), http.StatusSeeOther)
	if !s.headActive(headID) {
		t.Fatal("a fresh row did not reactivate the head")
	}
}

// r4StaleVendorForm is the vendor's form fields the test posts, with the
// revision the vendor screen drew.
func r4StaleVendorForm(t *testing.T, s *appTestServer, id int64, status string) url.Values {
	t.Helper()
	page := s.get(fmt.Sprintf("/vendors/%d", id))
	return url.Values{"revision": {r4StaleRevision(t, page, `name="csrf"`)}, "name": {"Stale Traders"}, "vendor_type": {"company"},
		"status": {status}, "notes": {"Edited in tab A"}}
}

// ADM-01, vendors: a form drawn while the vendor was active cannot
// reactivate it after someone deactivated it; a form drawn after saves.
func TestR4StaleVendorFormCannotUndoADeactivation(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	id, err := s.st.CreateVendor(s.ctx, admin, store.VendorInput{Name: "Stale Traders", VendorType: "company", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	tabA := r4StaleVendorForm(t, s, id, "active")
	if err := s.st.UpdateVendor(s.ctx, admin, id, store.VendorInput{Name: "Stale Traders", VendorType: "company", Status: "inactive"}, nil); err != nil {
		t.Fatal(err)
	}
	resp := s.postForm(fmt.Sprintf("/vendors/%d", id), tabA)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a stale vendor form's save = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refused stale vendor form", body, "This vendor changed since you opened it. Reload to see the change.", "Edited in tab A",
		`name="revision" value="`+tabA.Get("revision")+`"`)
	v, err := s.st.Vendor(s.ctx, id, nil)
	if err != nil || v.Status != "inactive" || v.Notes != "" {
		t.Fatalf("the stale form changed the vendor: %+v (err %v)", v, err)
	}

	fresh := r4StaleVendorForm(t, s, id, "active")
	requireStatus(t, s.postForm(fmt.Sprintf("/vendors/%d", id), fresh), http.StatusSeeOther)
	if v, err := s.st.Vendor(s.ctx, id, nil); err != nil || v.Status != "active" || v.Notes != "Edited in tab A" {
		t.Fatalf("a fresh form did not save: %+v (err %v)", v, err)
	}
}

// ADM-05: retiring a project lists only the requests it stops. A recoverable
// filed under the project with no head is paid without a head, so it is not
// listed; the ordinary budget request on the project's head is, and the page
// no longer says every request on the project is blocked.
func TestR4StaleProjectRetirementListsOnlyBlockedRequests(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Growth")
	projectID := projectOf(t, s, headID)
	requester := s.seedRequester("growth.req@example.test", "Growth Requester", "GrowthPass12345")
	s.seedApprovedRequest(3, requester.ID, admin.ID, headID, 100000)
	s.seedHeadlessRecoverable(4, requester.ID, admin.ID, projectID, 500000)
	s.loginAdmin()

	resp := s.postForm("/projects", url.Values{"id": {fmt.Sprint(projectID)}, "name": {"Operations Growth"}, "sort_order": {"1"}})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retiring the project = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "project confirmation", body, requestNumber(3), "1 unfinished request is still filed under this project.",
		"Requests not charged to a head in this project can still be paid, so they are not listed.")
	if strings.Contains(body, requestNumber(4)) {
		t.Fatalf("the confirmation lists the headless recoverable %s, which retiring the project does not stop", requestNumber(4))
	}
	if strings.Contains(body, "A payment needs an active project, so none of these can be paid") {
		t.Fatal("the confirmation still says every listed request is blocked by the project")
	}
}

// ADM-05: a project whose only open request is a headless recoverable
// retires without asking, because nothing it holds is stopped.
func TestR4StaleProjectWithOnlyARecoverableRetiresWithoutAsking(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Deposits")
	projectID := projectOf(t, s, headID)
	requester := s.seedRequester("dep.req@example.test", "Deposit Requester", "DepositPass12345")
	s.seedHeadlessRecoverable(5, requester.ID, admin.ID, projectID, 500000)
	s.loginAdmin()

	requireStatus(t, s.postForm("/projects", url.Values{"id": {fmt.Sprint(projectID)}, "name": {"Operations Deposits"}, "sort_order": {"1"}}), http.StatusSeeOther)
	if active, err := s.st.ProjectIsActive(s.ctx, projectID); err != nil || active {
		t.Fatalf("the project was not retired (active=%v, err %v)", active, err)
	}
}
