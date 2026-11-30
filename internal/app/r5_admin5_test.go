package app

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// admin5RolesScreen is the heading the roles screen draws.
const admin5RolesScreen = "<h1>Roles &amp; permissions</h1>"

// ADM-07 (R5-11): a role somebody holds, or a system role, is refused on the
// roles screen with a sentence, not on an error page.
func TestAdmin5RoleDeleteRefusalIsASentenceOnTheRolesScreen(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.postForm("/roles/"+s.roleIDByName(t, "Requester")+"/copy", url.Values{"name": {"Requester copy"}})
	requireStatus(t, resp, http.StatusSeeOther)
	copyID := s.roleIDByName(t, "Requester copy")
	holder := s.seedRequester("holder@example.test", "Role Holder", "HolderPass123")
	if err := s.st.SetUserRoles(s.ctx, s.admin(), holder.ID, []int64{parseID(copyID)}); err != nil {
		t.Fatal(err)
	}

	resp = s.postForm("/roles/"+copyID+"/delete", url.Values{})
	requireStatus(t, resp, http.StatusForbidden)
	body := responseBody(t, resp)
	for _, want := range []string{admin5RolesScreen, `class="alert error"`, "Requester copy is assigned to 1 user — reassign them before deleting the role."} {
		if !strings.Contains(body, want) {
			t.Fatalf("held-role refusal lacks %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, `name="role_id" value="`+copyID+`"`) {
		t.Fatal("the refusal is not shown on the role it was about")
	}

	resp = s.postForm("/roles/"+s.roleIDByName(t, "Requester")+"/delete", url.Values{})
	requireStatus(t, resp, http.StatusForbidden)
	body = responseBody(t, resp)
	if !strings.Contains(body, admin5RolesScreen) || !strings.Contains(body, "System roles cannot be deleted.") {
		t.Fatalf("system-role refusal is not a sentence on the roles screen:\n%s", body)
	}

	// Positive control: once nobody holds it, the role deletes.
	if err := s.st.SetUserRoles(s.ctx, s.admin(), holder.ID, nil); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, s.postForm("/roles/"+copyID+"/delete", url.Values{}), http.StatusSeeOther)
}

// ADM-07 (R5-11): an unknown ?role= is 404, and Save or Delete on a role that
// is gone says so on the roles screen instead of acting on role 0.
func TestAdmin5UnknownRoleIs404(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.request(http.MethodGet, "/roles?role=999", nil, "")
	requireStatus(t, resp, http.StatusNotFound)
	body := responseBody(t, resp)
	if !strings.Contains(body, "That role no longer exists.") || strings.Contains(body, `action="/roles/0/delete"`) {
		t.Fatalf("/roles?role=999 did not refuse:\n%s", body)
	}

	for _, post := range []struct{ path string }{{"/roles"}, {"/roles/999/delete"}} {
		resp := s.postForm(post.path, url.Values{"role_id": {"999"}, "name": {"Ghost"}})
		requireStatus(t, resp, http.StatusNotFound)
		body := responseBody(t, resp)
		if !strings.Contains(body, admin5RolesScreen) || !strings.Contains(body, "That role no longer exists.") {
			t.Fatalf("POST %s on a gone role:\n%s", post.path, body)
		}
	}

	// Positive control: a real role still draws.
	resp = s.request(http.MethodGet, "/roles?role="+s.roleIDByName(t, "Manager"), nil, "")
	requireStatus(t, resp, http.StatusOK)
	_ = responseBody(t, resp)
}

// ADM-03 (R5-11): adding a user with another user's name is refused on the
// Users screen with the Add user sheet still open.
func TestAdmin5DuplicateUserNameRefusedOnScreen(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	s.seedRequester("priya.sharma@example.test", "Priya Sharma", "PriyaPass12345")
	manager := s.roleIDByName(t, "Manager")
	form := url.Values{"email": {"priya.sharma2@example.test"}, "name": {"priya  sharma"}, "password": {"PriyaPass12345"}, "active": {"on"}, "role_ids": {manager}}
	resp := s.postForm("/users", form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	for _, want := range []string{"<h1>Users</h1>", `id="user-new" data-open-on-load`, "Another user already has this name.", `value="priya  sharma"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("duplicate-name refusal lacks %q:\n%s", want, body)
		}
	}
	// Positive control: a name that tells them apart is created.
	form.Set("name", "Priya Sharma K")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
}

// QUA-05 (R5-11): a stored TDS section the form no longer offers is shown,
// selected and marked; saving it is refused on that field and keeps it.
func TestAdmin5VendorFormShowsAndRefusesAnUnofferedTDSSection(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	id := s.seedVendor(store.VendorInput{Name: "QUA Lease Co", VendorType: "company", Status: "active", TDSSection: "194C", TDSRate: "10"})
	if _, err := s.st.DB().Exec(`UPDATE vendors SET tds_section='194I' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	path := "/vendors/" + strconv.FormatInt(id, 10)
	page := s.get(path)
	if !strings.Contains(page, `<option value="194I" selected>194I (no longer offered)</option>`) {
		t.Fatalf("the stored section is not shown:\n%s", page)
	}
	rev := ""
	if i := strings.Index(page, `name="revision" value="`); i >= 0 {
		rest := page[i+len(`name="revision" value="`):]
		rev = rest[:strings.Index(rest, `"`)]
	}
	form := url.Values{"name": {"QUA Lease Co"}, "vendor_type": {"company"}, "status": {"active"}, "tds_section": {"194I"}, "tds_rate": {"10"}, "phone": {"9876543210"}, "revision": {rev}}
	resp := s.postForm(path, form)
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	if !strings.Contains(body, `id="v-tds-error"`) || !strings.Contains(body, "TDS section from the list") || !strings.Contains(body, `<option value="194I" selected>`) {
		t.Fatalf("the refusal is not on the TDS field:\n%s", body)
	}
	if v, err := s.st.Vendor(s.ctx, id, nil); err != nil || v.TDSSection != "194I" || v.Phone != "" {
		t.Fatalf("after the refused save: %+v %v", v, err)
	}
	// Positive control: choosing an offered section saves.
	form.Set("tds_section", "194J")
	requireStatus(t, s.postForm(path, form), http.StatusSeeOther)
}
