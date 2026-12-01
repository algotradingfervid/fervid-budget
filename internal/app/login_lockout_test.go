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
func loginLockoutHandler(t *testing.T, perIP, perAccount, global int) (*appTestServer, http.Handler) {
	t.Helper()
	s := newAppTestServer(t)
	cfg := s.cfg
	cfg.LoginLimitPerIP, cfg.LoginLimitPerAccount, cfg.LoginLimitGlobal = perIP, perAccount, global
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

// Decision 22: the company-wide count of wrong passwords is an alarm only.
// Clients past it refuse nobody (a new device for another account still signs
// in), and crossing it writes one "Sign-in alarm" audit line per minute.
func TestLoginGlobalAllowanceIsAlarmOnly(t *testing.T) {
	s, h := loginLockoutHandler(t, 1000, 1000, 3)
	for i := 1; i <= 8; i++ {
		if code := loginLockoutPost(h, fmt.Sprintf("203.0.113.%d", i), fmt.Sprintf("nobody%d@example.test", i), "x").Code; code != http.StatusOK {
			t.Fatalf("wrong password %d past the alarm level = %d, want 200 (the alarm refuses nobody)", i, code)
		}
	}
	if code := loginLockoutPost(h, "198.51.100.20", s.cfg.AdminEmail, testAdminPassword).Code; code != http.StatusSeeOther {
		t.Fatalf("new device after the alarm = %d, want 303", code)
	}
	var alarms int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='login_alarm'`).Scan(&alarms); err != nil {
		t.Fatal(err)
	}
	if alarms != 1 {
		t.Fatalf("sign-in alarm audit lines = %d, want 1", alarms)
	}
}

// Decision 22 (V-adm-01): only wrong passwords count against a client
// address. An office behind one address signs in 50 times with 10 typos in a
// minute and nobody is refused; past the per-address limit of wrong passwords
// a browser that is not a known device is refused, a known one is not.
func TestLoginPerClientLimitCountsWrongPasswordsOnly(t *testing.T) {
	s, h := loginLockoutHandler(t, 30, 10, 300)
	admin := s.cfg.AdminEmail
	office := "203.0.113.10"
	var device *http.Cookie
	for i := 0; i < 50; i++ {
		w := loginLockoutPost(h, office, admin, testAdminPassword)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("office sign-in %d = %d, want 303", i+1, w.Code)
		}
		device = loginLockoutDevice(w)
		if i < 10 {
			if code := loginLockoutPost(h, office, fmt.Sprintf("typo%d@example.test", i), "x").Code; code != http.StatusOK {
				t.Fatalf("office typo %d = %d, want 200", i+1, code)
			}
		}
	}
	// 20 more wrong passwords use up the address's 30.
	for i := 10; i < 30; i++ {
		if code := loginLockoutPost(h, office, fmt.Sprintf("typo%d@example.test", i), "x").Code; code != http.StatusOK {
			t.Fatalf("wrong password %d within the address limit = %d, want 200", i+1, code)
		}
	}
	refused := loginLockoutPost(h, office, admin, testAdminPassword)
	if refused.Code != http.StatusTooManyRequests || !strings.Contains(refused.Body.String(), "Too many wrong passwords from your network. Wait 15 minutes and try again") {
		t.Fatalf("new device past the address limit = %d %.300s, want 429 with the network sentence", refused.Code, refused.Body.String())
	}
	if code := loginLockoutPost(h, office, admin, testAdminPassword, device).Code; code != http.StatusSeeOther {
		t.Fatalf("known device past the address limit = %d, want 303", code)
	}
	if code := loginLockoutPost(h, "203.0.113.11", admin, testAdminPassword).Code; code != http.StatusSeeOther {
		t.Fatalf("another address = %d, want 303", code)
	}
}

// Decision 22 (V-adm-01, V-adm-03): ten wrong passwords for one account from
// ten addresses stop the eleventh new device for that account, but never a
// device that has signed in to it before, and never another account.
func TestLoginPerAccountLimitStopsNewDevicesOnly(t *testing.T) {
	s, h := loginLockoutHandler(t, 30, 10, 300)
	admin := s.cfg.AdminEmail
	laptop := loginLockoutDevice(loginLockoutPost(h, "198.51.100.7", admin, testAdminPassword))
	if laptop == nil {
		t.Fatal("no known-device cookie")
	}
	for i := 1; i <= 10; i++ {
		if code := loginLockoutPost(h, fmt.Sprintf("203.0.113.%d", i), admin, "WrongPass1234").Code; code != http.StatusOK {
			t.Fatalf("wrong guess %d = %d, want 200", i, code)
		}
	}
	phone := loginLockoutPost(h, "203.0.113.99", admin, testAdminPassword)
	if phone.Code != http.StatusTooManyRequests || !strings.Contains(phone.Body.String(), "Too many wrong passwords for this account") {
		t.Fatalf("new device after 10 wrong guesses = %d %.300s, want 429 with the account sentence", phone.Code, phone.Body.String())
	}
	// An email with no account behaves the same, so the refusal does not
	// reveal which addresses have accounts.
	for i := 1; i <= 10; i++ {
		loginLockoutPost(h, fmt.Sprintf("203.0.114.%d", i), "ghost@example.test", "WrongPass1234")
	}
	if code := loginLockoutPost(h, "203.0.114.99", "ghost@example.test", "WrongPass1234").Code; code != http.StatusTooManyRequests {
		t.Fatalf("eleventh guess at an address with no account = %d, want 429", code)
	}
	if code := loginLockoutPost(h, "203.0.113.50", admin, "WrongPass1234", laptop).Code; code != http.StatusOK {
		t.Fatalf("known device, wrong password, during the account stop = %d, want 200 (password checked)", code)
	}
	if code := loginLockoutPost(h, "203.0.113.50", admin, testAdminPassword, laptop).Code; code != http.StatusSeeOther {
		t.Fatalf("known device, right password, during the account stop = %d, want 303", code)
	}
}

// Decision 22: a known device is capped only by its own wrong passwords, so
// a stolen cookie buys few guesses; the refusal names the device.
func TestLoginKnownDeviceOwnCap(t *testing.T) {
	s, h := loginLockoutHandler(t, 1000, 3, 1000)
	admin := s.cfg.AdminEmail
	device := loginLockoutDevice(loginLockoutPost(h, "198.51.100.7", admin, testAdminPassword))
	for i := 0; i < 3; i++ {
		if code := loginLockoutPost(h, fmt.Sprintf("203.0.113.%d", i+1), admin, "WrongPass1234", device).Code; code != http.StatusOK {
			t.Fatalf("known-device wrong password %d = %d, want 200", i+1, code)
		}
	}
	w := loginLockoutPost(h, "203.0.113.9", admin, testAdminPassword, device)
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "Too many wrong passwords on this device") {
		t.Fatalf("known device past its own cap = %d %.300s, want 429 with the device sentence", w.Code, w.Body.String())
	}
}

// R4-2: one IPv6 host owns a whole /64, so the per-client limit buckets IPv6
// addresses by /64. Another /64, and IPv4, keep their own allowance.
func TestLoginPerClientLimitBucketsIPv6By64(t *testing.T) {
	// The flood cap on posts is loginFloodFactor times the per-client limit:
	// 2 here, so 20 posts a minute per /64.
	a := &App{cfg: config.Config{LoginLimitPerIP: 2, LoginLimitGlobal: 1000}}
	h := a.securityBoundary(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	post := func(addr string) int {
		r := httptest.NewRequest("POST", "http://example.test/login", nil)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 2*loginFloodFactor; i++ {
		addr := []string{"[2001:db8::1]:1", "[2001:db8::ffff:2]:1"}[i%2]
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
			if isClientKey(k) {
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
