package app

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/auth"
)

const passwordChangeOld = "OldPassword1234"

// passwordChangeSetup signs a requester in on s and returns the user.
func passwordChangeSetup(t *testing.T, s *appTestServer) (email string, id int64) {
	t.Helper()
	u := s.seedRoleUser("pw.change@example.test", "Pw Change", passwordChangeOld, "Requester")
	s.login(u.Email, passwordChangeOld)
	return u.Email, u.ID
}

// passwordChangePost posts the change form with the given fields.
func passwordChangePost(s *appTestServer, current, next, confirm string) *http.Response {
	return s.postForm("/account/password", url.Values{"current_password": {current}, "new_password": {next}, "confirm_password": {confirm}})
}

// passwordChangeHash reads the stored password hash.
func passwordChangeHash(t *testing.T, s *appTestServer, id int64) string {
	t.Helper()
	return mustUser(t, s, id).PasswordHash
}

// PASSWORD: every signed-in user has a Change password page, linked from the
// sidebar user block and the More sheet, that works as a plain form.
func TestPasswordChangePageIsLinkedAndPlain(t *testing.T) {
	s := newAppTestServer(t)
	passwordChangeSetup(t, s)
	resp := s.request(http.MethodGet, "/account/password", nil, "")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "change password page", body, `method="post" action="/account/password"`, `name="current_password"`, `name="new_password"`, `name="confirm_password"`, `name="csrf"`)
	if strings.Count(body, `href="/account/password"`) < 2 {
		t.Fatalf("the page should be linked from the sidebar and the More sheet; links: %d", strings.Count(body, `href="/account/password"`))
	}
	// Signed out, the page sends you to sign in and back.
	out := newAppTestClient(t, s)
	resp = out.request(http.MethodGet, "/account/password", nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "/login") {
		t.Fatalf("signed-out GET = %d %q, want a redirect to sign in", resp.StatusCode, resp.Header.Get("Location"))
	}
	if got := s.app.authorizedLoginNext(httpRequestFor(s), mustUser(t, s, 1), "/account/password"); got != "/account/password" {
		t.Fatalf("sign-in return to /account/password = %q", got)
	}
}

// httpRequestFor is a bare request for helpers that need one.
func httpRequestFor(s *appTestServer) *http.Request {
	r, _ := http.NewRequestWithContext(s.ctx, http.MethodGet, "/", nil)
	return r
}

// PASSWORD: each refusal is a sentence on the form drawn again, and changes
// nothing.
func TestPasswordChangeRefusals(t *testing.T) {
	cases := []struct {
		name, current, next, confirm, want string
	}{
		{"wrong current", "WrongPassword123", "NewPassword5678", "NewPassword5678", "Your current password is not correct."},
		{"mismatch", passwordChangeOld, "NewPassword5678", "NewPassword5679", "The new password and its confirmation do not match."},
		{"policy", passwordChangeOld, "short1", "short1", "Password must be at least 12 characters."},
		{"same as current", passwordChangeOld, passwordChangeOld, passwordChangeOld, "Choose a new password that is different from your current one."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newAppTestServer(t)
			_, id := passwordChangeSetup(t, s)
			before := passwordChangeHash(t, s, id)
			resp := passwordChangePost(s, c.current, c.next, c.confirm)
			requireStatus(t, resp, http.StatusUnprocessableEntity)
			body := responseBody(t, resp)
			mustContain(t, c.name, body, c.want, `action="/account/password"`)
			if strings.Contains(body, c.next) || strings.Contains(body, c.current) {
				t.Fatal("a refused form echoed a password")
			}
			if passwordChangeHash(t, s, id) != before {
				t.Fatal("a refused change wrote the password")
			}
		})
	}
}

// PASSWORD: the form needs the session's CSRF token.
func TestPasswordChangeNeedsCSRF(t *testing.T) {
	s := newAppTestServer(t)
	_, id := passwordChangeSetup(t, s)
	before := passwordChangeHash(t, s, id)
	form := url.Values{"current_password": {passwordChangeOld}, "new_password": {"NewPassword5678"}, "confirm_password": {"NewPassword5678"}}
	resp := s.request(http.MethodPost, "/account/password", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	requireStatus(t, resp, http.StatusForbidden)
	resp.Body.Close()
	if passwordChangeHash(t, s, id) != before {
		t.Fatal("a post without CSRF changed the password")
	}
}

// PASSWORD: a change signs every other session out, keeps this browser
// signed in, lets the new password sign in, and writes one audit row.
func TestPasswordChangeRevokesOtherSessionsKeepsThisOne(t *testing.T) {
	s := newAppTestServer(t)
	email, id := passwordChangeSetup(t, s)
	other := newAppTestClient(t, s)
	other.login(email, passwordChangeOld)

	resp := passwordChangePost(s, passwordChangeOld, "NewPassword5678", "NewPassword5678")
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if !auth.CheckPassword(passwordChangeHash(t, s, id), "NewPassword5678") {
		t.Fatal("the new password was not stored")
	}
	// This browser stays signed in and sees the confirmation.
	resp = s.request(http.MethodGet, resp.Header.Get("Location"), nil, "")
	requireStatus(t, resp, http.StatusOK)
	mustContain(t, "after the change", responseBody(t, resp), "Your password has been changed.")
	// It can post again with its re-issued CSRF token.
	resp = passwordChangePost(s, "NewPassword5678", "Another12345678", "Another12345678")
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	// The other browser is signed out.
	resp = other.request(http.MethodGet, "/account/password", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "/login") {
		t.Fatalf("other session after the change = %d %q, want a redirect to sign in", resp.StatusCode, resp.Header.Get("Location"))
	}
	other.login(email, "Another12345678")

	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='password_changed' AND entity_type='user' AND entity_id=? AND actor_id=?`, id, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("password_changed audit rows = %d, want 2", n)
	}
}

// PASSWORD: wrong current passwords are throttled per user, counted against
// the account and audited; a right one does not use the allowance.
func TestPasswordChangeThrottlesWrongCurrent(t *testing.T) {
	s := newAppTestServer(t)
	_, id := passwordChangeSetup(t, s)
	for i := 0; i < 3; i++ {
		resp := passwordChangePost(s, passwordChangeOld, "NewPassword5678", "Mismatch5678xx")
		requireStatus(t, resp, http.StatusUnprocessableEntity)
		resp.Body.Close()
	}
	for i := 0; i < pwChangeLimit; i++ {
		resp := passwordChangePost(s, "WrongPassword123", "NewPassword5678", "NewPassword5678")
		requireStatus(t, resp, http.StatusUnprocessableEntity)
		resp.Body.Close()
	}
	resp := passwordChangePost(s, passwordChangeOld, "NewPassword5678", "NewPassword5678")
	requireStatus(t, resp, http.StatusTooManyRequests)
	// V-adm-02: the refusal is the Change password page with a sentence that
	// names the wait, never a bare line of text.
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("throttled change: Content-Type %q, Retry-After %q; want an HTML page with Retry-After", ct, resp.Header.Get("Retry-After"))
	}
	if body := responseBody(t, resp); !strings.Contains(body, "Too many wrong current passwords. Wait 15 minutes and try again.") || !strings.Contains(body, "Change password") {
		t.Fatalf("throttled change page lacks the sentence or the form: %.400s", body)
	}
	if !auth.CheckPassword(passwordChangeHash(t, s, id), passwordChangeOld) {
		t.Fatal("a throttled change wrote the password")
	}
	var failed, attempts int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='password_change_failed' AND entity_id=?`, id).Scan(&failed); err != nil {
		t.Fatal(err)
	}
	if err := s.st.DB().QueryRow(`SELECT attempt_count FROM users WHERE id=?`, id).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if failed != pwChangeLimit || attempts != pwChangeLimit {
		t.Fatalf("failures audited = %d, attempt_count = %d, want %d each", failed, attempts, pwChangeLimit)
	}
}

// PASSWORD: an administrator who sets their own password on Users → Edit
// stays signed in; their other sessions end.
func TestPasswordChangeAdminSelfEditStaysSignedIn(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	other := newAppTestClient(t, s)
	other.loginAdmin()
	admin := s.admin()
	roles, err := s.st.UserRoles(s.ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"id": {strconvFormat(admin.ID)}, "name": {admin.Name}, "role": {admin.Role}, "active": {"on"}, "password": {"AdminNewPass5678"}}
	for _, role := range roles {
		form.Add("role_ids", strconvFormat(role.ID))
	}
	resp := s.postForm("/users", form)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if !auth.CheckPassword(passwordChangeHash(t, s, admin.ID), "AdminNewPass5678") {
		t.Fatal("the admin's new password was not stored")
	}
	resp = s.request(http.MethodGet, "/users", nil, "")
	requireStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	resp = other.request(http.MethodGet, "/users", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("the admin's other session after the change = %d, want a redirect to sign in", resp.StatusCode)
	}
}
