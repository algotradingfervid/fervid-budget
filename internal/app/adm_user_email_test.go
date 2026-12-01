package app

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// Decision 25 (V-adm-19): an administrator's edit sheet has the sign-in email
// as a field; saving a corrected one changes it, signs the user out and lets
// them sign in with the new address. A refused one (taken) redraws the sheet
// with the typed address and a sentence. The administrator correcting their
// own stays signed in.
func TestAdmEmailSheetCorrectsEmail(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	kav := s.seedRoleUser("kavita.rao@example.test", "Kavitha Rao", "KavithaPass123", "Requester")
	s.seedRoleUser("taken@example.test", "Someone Else", "SomeonePass123", "Requester")
	sheet := s.get("/users?edit=" + strconv.FormatInt(kav.ID, 10))
	if !strings.Contains(sheet, `name="email" type="email"`) || !strings.Contains(sheet, "Sign-in email") {
		t.Fatalf("admin's edit sheet has no email field: %.300s", sheet)
	}
	form := url.Values{"id": {strconv.FormatInt(kav.ID, 10)}, "name": {kav.Name}, "active": {"on"},
		"role_ids": {s.roleIDByName(t, "Requester")}, "default_approver_id": {"0"}}

	form.Set("email", "taken@example.test")
	resp := s.postForm("/users", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "A user with this email address already exists") || !strings.Contains(body, `value="taken@example.test"`) {
		t.Fatalf("taken email = %d, want 400 with the sentence and the typed address: %.400s", resp.StatusCode, body)
	}

	form.Set("email", "Kavitha.Rao@example.test")
	resp = s.postForm("/users", form)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if u := mustUser(t, s, kav.ID); u.Email != "kavitha.rao@example.test" || u.SessionVersion == kav.SessionVersion {
		t.Fatalf("after the save: email %q, session version %d (was %d)", u.Email, u.SessionVersion, kav.SessionVersion)
	}
	if !strings.Contains(s.get("/audit?entity=user&id="+strconv.FormatInt(kav.ID, 10)), "Email: kavita.rao@example.test → kavitha.rao@example.test") {
		t.Fatal("the audit log does not show the email change")
	}

	// The administrator corrects their own and stays signed in.
	admin := s.admin()
	self := url.Values{"id": {strconv.FormatInt(admin.ID, 10)}, "name": {admin.Name}, "active": {"on"}, "email": {"chief@example.test"},
		"role_ids": {s.roleIDByName(t, "Admin")}, "default_approver_id": {"0"}}
	resp = s.postForm("/users", self)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if page := s.get("/users"); !strings.Contains(page, "Kavitha Rao") {
		t.Fatal("the administrator was signed out by correcting their own email")
	}
}
