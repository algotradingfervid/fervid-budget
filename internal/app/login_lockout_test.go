package app

import (
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/config"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// loginLockoutHandler serves a fresh store's app with the given sign-in caps.
func loginLockoutHandler(t *testing.T, perIP, global int) (*appTestServer, http.Handler) {
	t.Helper()
	s := newAppTestServer(t)
	cfg := s.cfg
	cfg.LoginLimitPerIP, cfg.LoginLimitGlobal = perIP, global
	_, srv, err := build(cfg, s.st)
	if err != nil {
		t.Fatal(err)
	}
	return s, srv.Handler
}

// loginLockoutPost posts the sign-in form from ip, carrying cookies, and
// returns the response.
func loginLockoutPost(h http.Handler, ip, email, password string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	form := url.Values{"email": {email}, "password": {password}}
	r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = ip + ":40000"
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// loginLockoutDevice returns the known-device cookie a response set, or nil.
func loginLockoutDevice(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == "fervid_device" && c.Value != "" {
			return c
		}
	}
	return nil
}

// ACC-02 / R4-2: clients that each stay under their own limit can use up the
// global failure allowance. A sign-in from a known device for the email being
// tried still has its password checked; every other attempt is refused, and
// password-reset requests keep their own allowance.
func TestLoginGlobalLockoutSparesKnownDevice(t *testing.T) {
	s, h := loginLockoutHandler(t, 3, 30)
	admin := s.cfg.AdminEmail

	first := loginLockoutPost(h, "198.51.100.7", admin, testAdminPassword)
	if first.Code != http.StatusSeeOther {
		t.Fatalf("first sign-in = %d, want 303", first.Code)
	}
	device := loginLockoutDevice(first)
	if device == nil {
		t.Fatal("a successful sign-in set no known-device cookie")
	}

	// Ten clients, each under its own limit of 3, use up the 30 failures.
	for i := 1; i <= 10; i++ {
		for j := 0; j < 3; j++ {
			if code := loginLockoutPost(h, fmt.Sprintf("203.0.113.%d", i), "nobody@example.test", "").Code; code == http.StatusTooManyRequests {
				t.Fatalf("attacker attempt %d from client %d refused before the allowance was used up", j+1, i)
			}
		}
	}

	// Refused as now: no cookie, a cookie for a different email, a forged one.
	if code := loginLockoutPost(h, "198.51.100.20", admin, testAdminPassword).Code; code != http.StatusTooManyRequests {
		t.Fatalf("sign-in without a known-device cookie after the allowance = %d, want 429", code)
	}
	if code := loginLockoutPost(h, "198.51.100.21", "other@example.test", testAdminPassword, device).Code; code != http.StatusTooManyRequests {
		t.Fatalf("known-device cookie used for another email = %d, want 429", code)
	}
	forged := &http.Cookie{Name: "fervid_device", Value: device.Value + "x"}
	if code := loginLockoutPost(h, "198.51.100.22", admin, testAdminPassword, forged).Code; code != http.StatusTooManyRequests {
		t.Fatalf("forged known-device cookie = %d, want 429", code)
	}

	// The known device still has its password checked: wrong is refused as
	// a wrong password, right signs in.
	wrong := loginLockoutPost(h, "198.51.100.7", admin, "WrongPass1234", device)
	if wrong.Code != http.StatusOK || !strings.Contains(wrong.Body.String(), "Invalid email or password") {
		t.Fatalf("known device, wrong password = %d, want 200 with the wrong-password message", wrong.Code)
	}
	if code := loginLockoutPost(h, "198.51.100.7", strings.ToUpper(admin), testAdminPassword, device).Code; code != http.StatusSeeOther {
		t.Fatalf("known device, right password, during lockout = %d, want 303", code)
	}

	// Password-reset requests have their own allowance.
	r := httptest.NewRequest("POST", "/login/help", strings.NewReader(url.Values{"email": {admin}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = "198.51.100.9:40000"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code == http.StatusTooManyRequests {
		t.Fatal("password-reset request refused because sign-in failures used up the allowance")
	}
}

// R4-2: the global allowance counts failed attempts only, so successful
// sign-ins never use it up; failures past it are refused.
func TestLoginGlobalAllowanceCountsFailuresOnly(t *testing.T) {
	s, h := loginLockoutHandler(t, 1000, 3)
	for i := 0; i < 5; i++ {
		if code := loginLockoutPost(h, fmt.Sprintf("198.51.100.%d", 30+i), s.cfg.AdminEmail, testAdminPassword).Code; code != http.StatusSeeOther {
			t.Fatalf("successful sign-in %d = %d, want 303", i+1, code)
		}
	}
	for i := 0; i < 3; i++ {
		if code := loginLockoutPost(h, "198.51.100.50", "nobody@example.test", "x").Code; code != http.StatusOK {
			t.Fatalf("failure %d within the allowance = %d, want 200", i+1, code)
		}
	}
	if code := loginLockoutPost(h, "198.51.100.51", s.cfg.AdminEmail, testAdminPassword).Code; code != http.StatusTooManyRequests {
		t.Fatalf("sign-in after the failure allowance = %d, want 429", code)
	}
}

// R4-2: one IPv6 host owns a whole /64, so the per-client limit buckets IPv6
// addresses by /64. Another /64, and IPv4, keep their own allowance.
func TestLoginPerClientLimitBucketsIPv6By64(t *testing.T) {
	a := &App{cfg: config.Config{LoginLimitPerIP: 2, LoginLimitGlobal: 1000}}
	h := a.securityBoundary(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	post := func(addr string) int {
		r := httptest.NewRequest("POST", "http://example.test/login", nil)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, addr := range []string{"[2001:db8::1]:1", "[2001:db8::ffff:2]:1"} {
		if code := post(addr); code != 204 {
			t.Fatalf("%s within the /64's limit = %d, want 204", addr, code)
		}
	}
	if code := post("[2001:db8::abcd:3]:1"); code != 429 {
		t.Fatalf("third address in the same /64 = %d, want 429", code)
	}
	if code := post("[2001:db8:0:1::1]:1"); code != 204 {
		t.Fatalf("an address in another /64 = %d, want 204", code)
	}
	if code := post("192.0.2.1:1"); code != 204 {
		t.Fatalf("an IPv4 client = %d, want 204", code)
	}
	if got := limitBucket("::ffff:192.0.2.7"); got != "192.0.2.7" {
		t.Fatalf("IPv4-mapped address bucket = %q, want the IPv4 address", got)
	}
}

// R4-2: the password-reset throttle buckets IPv6 clients by /64 too, so one
// host cannot step round it by changing address within its /64.
func TestLoginResetThrottleBucketsIPv6By64(t *testing.T) {
	s := newAppTestServer(t)
	am, err := auth.New(s.cfg, s.st)
	if err != nil {
		t.Fatal(err)
	}
	mailer := &resetTestMailer{}
	a := &App{cfg: s.cfg, st: s.st, auth: am, log: slog.Default(), mailer: mailer, notify: notify.NewService(s.st, mailer),
		tpl: template.Must(template.New("test").Parse(`{{define "login_help"}}{{.Notice}}{{end}}`))}
	if err := s.st.SetMailSettings(s.ctx, s.admin(), store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test", BaseURL: "https://budget.example.test"}); err != nil {
		t.Fatal(err)
	}
	send := func(addr, email string) {
		req := httptest.NewRequest("POST", "/login/help", strings.NewReader(url.Values{"email": {email}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = addr
		a.passwordResetRequest(httptest.NewRecorder(), req)
	}
	queued := func() int {
		var n int
		if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE event=?`, store.MailEventPasswordReset).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i := 0; i < 6; i++ {
		send(fmt.Sprintf("[2001:db8::%x]:1", i+1), fmt.Sprintf("nobody%d@example.test", i))
	}
	send("[2001:db8::ff]:1", s.cfg.AdminEmail)
	if n := queued(); n != 0 {
		t.Fatalf("a new address in a throttled /64 still got %d reset email(s)", n)
	}
	send("[2001:db8:0:1::1]:1", s.cfg.AdminEmail)
	if n := queued(); n != 1 {
		t.Fatalf("a client in another /64 got %d reset emails, want 1", n)
	}
}

// R4-2 (lead, Q1): a limiter already tracking its cap of client keys refuses
// new clients, but not a known device for the email being tried: its password
// is checked and a failure is recorded, and the map does not grow past the cap.
func TestLoginFullLimiterSparesKnownDevice(t *testing.T) {
	s := newAppTestServer(t)
	cfg := s.cfg
	cfg.LoginLimitPerIP, cfg.LoginLimitGlobal = 1000, 1000
	a, srv, err := build(cfg, s.st)
	if err != nil {
		t.Fatal(err)
	}
	h, admin := srv.Handler, s.cfg.AdminEmail

	first := loginLockoutPost(h, "198.51.100.7", admin, testAdminPassword)
	device := loginLockoutDevice(first)
	if first.Code != http.StatusSeeOther || device == nil {
		t.Fatalf("first sign-in = %d (device cookie %v), want 303 with a cookie", first.Code, device != nil)
	}
	now := time.Now()
	for i := 0; i < authLimiterMaxKeys; i++ { // the last one is refused: the cap is reached
		a.authLimits.allow(fmt.Sprintf("ip:filler-%d", i), 1, now)
	}
	clientKeys := func() int {
		a.authLimits.mu.Lock()
		defer a.authLimits.mu.Unlock()
		n := 0
		for k := range a.authLimits.windows {
			if strings.HasPrefix(k, "ip:") {
				n++
			}
		}
		return n
	}
	failures := func() int {
		a.authLimits.mu.Lock()
		defer a.authLimits.mu.Unlock()
		return a.authLimits.windows[loginFailuresKey].attempts
	}
	if n := clientKeys(); n != authLimiterMaxKeys {
		t.Fatalf("set-up: limiter tracks %d client keys, want the cap %d", n, authLimiterMaxKeys)
	}

	// Refused as now: a new client without a cookie, with a cookie for
	// another email, or asking for a password reset.
	if code := loginLockoutPost(h, "203.0.113.50", admin, testAdminPassword).Code; code != http.StatusTooManyRequests {
		t.Fatalf("new client without a known-device cookie on a full limiter = %d, want 429", code)
	}
	if code := loginLockoutPost(h, "203.0.113.51", "other@example.test", testAdminPassword, device).Code; code != http.StatusTooManyRequests {
		t.Fatalf("known-device cookie for another email on a full limiter = %d, want 429", code)
	}
	if code := loginLockoutReset(t, h, "203.0.113.52", admin); code != http.StatusTooManyRequests {
		t.Fatalf("reset request from a new client on a full limiter = %d, want 429", code)
	}

	// A known device from a new client: password checked, failure recorded.
	before := failures()
	wrong := loginLockoutPost(h, "203.0.113.60", admin, "WrongPass1234", device)
	if wrong.Code != http.StatusOK || !strings.Contains(wrong.Body.String(), "Invalid email or password") {
		t.Fatalf("known device, wrong password, full limiter = %d, want 200 with the wrong-password message", wrong.Code)
	}
	if failures() != before+1 {
		t.Fatalf("failure count = %d, want %d", failures(), before+1)
	}
	if code := loginLockoutPost(h, "203.0.113.61", admin, testAdminPassword, device).Code; code != http.StatusSeeOther {
		t.Fatalf("known device, right password, full limiter = %d, want 303", code)
	}

	// Positive control: a client the limiter already tracks signs in as usual.
	if code := loginLockoutPost(h, "198.51.100.7", admin, testAdminPassword).Code; code != http.StatusSeeOther {
		t.Fatalf("tracked client without a cookie on a full limiter = %d, want 303", code)
	}
	if n := clientKeys(); n != authLimiterMaxKeys {
		t.Fatalf("limiter tracks %d client keys, want the cap %d", n, authLimiterMaxKeys)
	}
}
