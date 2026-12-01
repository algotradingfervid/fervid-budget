package app

import (
	"bytes"
	"database/sql"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/config"
)

// signInLimitsProxied posts the sign-in form through a trusted proxy at
// 127.0.0.1 for the client at client.
func signInLimitsProxied(h http.Handler, client, email, password string) *httptest.ResponseRecorder {
	form := url.Values{"email": {email}, "password": {password}}
	r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = "127.0.0.1:51234"
	r.Header.Set("X-Forwarded-For", client)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// V-adm-02, V-adm-04, V-adm-05, decision 22: behind a trusted proxy the audit
// log stores the real client address (no port) for sign-in, failure and
// refusal; a failed sign-in names an unknown actor, not the account owner;
// a refusal is the sign-in page (HTML, 429, Retry-After) with a sentence and
// leaves one audit line per address and reason a minute; and the audit page
// shows the address.
func TestSignInLimitsAuditClientAddressAndRefusals(t *testing.T) {
	s := newAppTestServer(t, func(c *config.Config) {
		c.TrustedProxies = []string{"127.0.0.1"}
		c.LoginLimitPerIP, c.LoginLimitPerAccount, c.LoginLimitGlobal = 2, 1000, 1000
	})
	admin := s.admin()
	h := s.server.Config.Handler
	if code := signInLimitsProxied(h, "203.0.113.7", admin.Email, testAdminPassword).Code; code != http.StatusSeeOther {
		t.Fatalf("sign-in = %d, want 303", code)
	}
	for i := 0; i < 2; i++ {
		if code := signInLimitsProxied(h, "203.0.113.8", admin.Email, "WrongPass1234").Code; code != http.StatusOK {
			t.Fatalf("wrong password %d = %d, want 200", i+1, code)
		}
	}
	var refused *httptest.ResponseRecorder
	for i := 0; i < 3; i++ {
		refused = signInLimitsProxied(h, "203.0.113.8", admin.Email, testAdminPassword)
	}
	if refused.Code != http.StatusTooManyRequests {
		t.Fatalf("refused sign-in = %d, want 429", refused.Code)
	}
	if ct := refused.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") || refused.Header().Get("Retry-After") == "" {
		t.Fatalf("refusal Content-Type %q Retry-After %q, want an HTML page with Retry-After", ct, refused.Header().Get("Retry-After"))
	}
	if body := refused.Body.String(); !strings.Contains(body, "Too many wrong passwords from your network.") || !strings.Contains(body, `action="/login"`) {
		t.Fatalf("refusal is not the sign-in page with the sentence: %.400s", body)
	}

	rows := map[string][]struct {
		ip    string
		actor string
		id    sql.NullInt64
	}{}
	q, err := s.st.DB().Query(`SELECT action, COALESCE(ip,''), actor_name, actor_id FROM audit_log WHERE action LIKE 'login%' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for q.Next() {
		var action string
		var row struct {
			ip    string
			actor string
			id    sql.NullInt64
		}
		if err := q.Scan(&action, &row.ip, &row.actor, &row.id); err != nil {
			t.Fatal(err)
		}
		rows[action] = append(rows[action], row)
	}
	q.Close()
	if got := rows["login"]; len(got) != 1 || got[0].ip != "203.0.113.7" {
		t.Fatalf("login rows = %+v, want one from 203.0.113.7", got)
	}
	if got := rows["login_failed"]; len(got) != 2 || got[0].ip != "203.0.113.8" || got[0].id.Valid || got[0].actor != "Unknown (sign-in as "+admin.Email+")" {
		t.Fatalf("login_failed rows = %+v, want two from 203.0.113.8 by an unknown actor", got)
	}
	if got := rows["login_refused"]; len(got) != 1 || got[0].ip != "203.0.113.8" || got[0].id.Valid {
		t.Fatalf("login_refused rows = %+v, want one (three refusals in a minute) from 203.0.113.8", got)
	}

	s.loginAdmin()
	page := s.get("/audit?action=login_refused")
	if !strings.Contains(page, "From 203.0.113.8") || !strings.Contains(page, "Sign-in refused") {
		t.Fatalf("audit page does not show the refusal with its address: %.600s", page)
	}
}

// V-adm-06: a request from a loopback or private peer carrying
// X-Forwarded-For while no trusted proxy is configured logs one warning per
// process; with a trusted proxy configured, or from a public peer, none.
func TestSignInLimitsWarnsOnceAboutUntrustedProxy(t *testing.T) {
	send := func(a *App, peer string) {
		h := a.securityBoundary(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		r := httptest.NewRequest("GET", "/login", nil)
		r.RemoteAddr = peer + ":40000"
		r.Header.Set("X-Forwarded-For", "203.0.113.5")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	var out bytes.Buffer
	a := &App{log: slog.New(slog.NewTextHandler(&out, nil))}
	send(a, "127.0.0.1")
	send(a, "10.0.0.2")
	if n := strings.Count(out.String(), "FERVID_TRUSTED_PROXIES is not set"); n != 1 {
		t.Fatalf("warnings = %d, want 1: %s", n, out.String())
	}
	out.Reset()
	trusted := &App{cfg: config.Config{TrustedProxies: []string{"127.0.0.1"}}, log: slog.New(slog.NewTextHandler(&out, nil))}
	send(trusted, "127.0.0.1")
	public := &App{log: slog.New(slog.NewTextHandler(&out, nil))}
	send(public, "198.51.100.1")
	if out.Len() != 0 {
		t.Fatalf("unexpected warning: %s", out.String())
	}
}

// V-adm-33: with emailed reset links off, a bad reset link sends the person
// to the administrator, not to a "new link below" that is not there.
func TestSignInLimitsBadResetLinkWithEmailOff(t *testing.T) {
	s := newAppTestServer(t)
	responseBody(t, s.request("GET", "/login/help", nil, ""))
	page := responseBody(t, s.postForm("/login/reset", url.Values{"token": {strings.Repeat("ab", 32)}, "password": {"NewPassword1234"}, "confirm_password": {"NewPassword1234"}}))
	if !strings.Contains(page, badResetLinkOff) || strings.Contains(page, "Request a new link below") || strings.Contains(page, "Request another reset link") {
		t.Fatalf("bad link with email off: %.500s", page)
	}
}
