package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// loginLockoutReset posts the "email me a reset link" form from ip with a
// fresh CSRF token, carrying cookies, and returns the status.
func loginLockoutReset(t *testing.T, h http.Handler, ip, email string, cookies ...*http.Cookie) int {
	t.Helper()
	get := httptest.NewRequest("GET", "/login/help", nil)
	get.RemoteAddr = ip + ":40000"
	gw := httptest.NewRecorder()
	h.ServeHTTP(gw, get)
	var csrf *http.Cookie
	for _, c := range gw.Result().Cookies() {
		if c.Name == "fervid_csrf" {
			csrf = c
		}
	}
	if csrf == nil {
		t.Fatal("sign-in help page set no CSRF cookie")
	}
	r := httptest.NewRequest("POST", "/login/help", strings.NewReader(url.Values{"email": {email}, "csrf": {csrf.Value}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = ip + ":40000"
	r.AddCookie(csrf)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

// loginLockoutFill fills a's per-client limiter to its cap.
func loginLockoutFill(a *App) {
	now := time.Now()
	for i := 0; i < authLimiterMaxKeys; i++ {
		a.authLimits.allow(fmt.Sprintf("ip:filler-%d", i), 1, now)
	}
}

// R4-2 review (MAJOR 1), decision 22: a burst of concurrent wrong passwords
// cannot overrun a limit. For one account from many addresses, at most the
// per-account limit has its password checked; from one address at many
// accounts, at most the per-address limit.
func TestLoginFailureAllowanceHoldsUnderBurst(t *testing.T) {
	burst := func(h http.Handler, ip func(int) string, email func(int) string) int {
		var wg sync.WaitGroup
		var mu sync.Mutex
		checked := 0
		for i := 0; i < 60; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if loginLockoutPost(h, ip(i), email(i), "WrongPass1234").Code == http.StatusOK {
					mu.Lock()
					checked++
					mu.Unlock()
				}
			}(i)
		}
		wg.Wait()
		return checked
	}
	s, h := loginLockoutHandler(t, 1000, 5, 1000)
	if checked := burst(h, func(i int) string { return fmt.Sprintf("203.0.113.%d", i+1) }, func(int) string { return s.cfg.AdminEmail }); checked > 5 || checked == 0 {
		t.Fatalf("%d concurrent wrong passwords for one account were checked, want 1 to 5", checked)
	}
	_, h = loginLockoutHandler(t, 5, 1000, 1000)
	if checked := burst(h, func(int) string { return "203.0.113.200" }, func(i int) string { return fmt.Sprintf("nobody%d@example.test", i) }); checked > 5 || checked == 0 {
		t.Fatalf("%d concurrent wrong passwords from one address were checked, want 1 to 5", checked)
	}
}

// R4-2 review (MAJOR 2): on a full limiter, known-device attempts share one
// per-minute cap equal to the per-client limit, so a stolen cookie cannot buy
// unlimited password checks. Within the cap a known device still signs in.
func TestLoginFullLimiterCapsKnownDevice(t *testing.T) {
	s := newAppTestServer(t)
	cfg := s.cfg
	cfg.LoginLimitPerIP, cfg.LoginLimitGlobal = 3, 1000
	a, srv, err := build(cfg, s.st)
	if err != nil {
		t.Fatal(err)
	}
	h, admin := srv.Handler, s.cfg.AdminEmail
	device := loginLockoutDevice(loginLockoutPost(h, "198.51.100.7", admin, testAdminPassword))
	if device == nil {
		t.Fatal("no known-device cookie")
	}
	loginLockoutFill(a)

	if code := loginLockoutPost(h, "203.0.113.70", admin, testAdminPassword, device).Code; code != http.StatusSeeOther {
		t.Fatalf("known device on a full limiter, within the cap = %d, want 303", code)
	}
	checked := 1
	for i := 0; i < 12; i++ {
		switch code := loginLockoutPost(h, fmt.Sprintf("203.0.113.%d", 71+i), admin, "WrongPass1234", device).Code; code {
		case http.StatusOK:
			checked++
		case http.StatusTooManyRequests:
		default:
			t.Fatalf("known device attempt %d = %d", i+1, code)
		}
	}
	if checked > 3 {
		t.Fatalf("%d known-device attempts were checked on a full limiter, want at most the cap of 3", checked)
	}
}

// R4-2 review (MINOR 3): a reset request carrying a known-device cookie for
// the email being reset is exempt from the shared reset allowance; others are
// refused once it is used up.
func TestLoginResetKnownDeviceSkipsSharedAllowance(t *testing.T) {
	s, h := loginLockoutHandler(t, 1000, 1000, 3)
	admin := s.cfg.AdminEmail
	device := loginLockoutDevice(loginLockoutPost(h, "198.51.100.7", admin, testAdminPassword))
	if device == nil {
		t.Fatal("no known-device cookie")
	}
	for i := 0; i < 3; i++ {
		if code := loginLockoutReset(t, h, fmt.Sprintf("203.0.113.%d", i+1), fmt.Sprintf("nobody%d@example.test", i)); code != http.StatusOK {
			t.Fatalf("reset request %d within the allowance = %d, want 200", i+1, code)
		}
	}
	if code := loginLockoutReset(t, h, "198.51.100.20", admin); code != http.StatusTooManyRequests {
		t.Fatalf("reset request without a known device after the allowance = %d, want 429", code)
	}
	if code := loginLockoutReset(t, h, "198.51.100.21", "other@example.test", device); code != http.StatusTooManyRequests {
		t.Fatalf("known-device cookie for another email = %d, want 429", code)
	}
	if code := loginLockoutReset(t, h, "198.51.100.22", admin, device); code != http.StatusOK {
		t.Fatalf("reset request from a known device after the allowance = %d, want 200", code)
	}
}

// R4-2 re-review (lead, minor 2): on a full limiter, a reset request from a
// known device for the email being reset goes through, sharing the crowded
// allowance with sign-ins; every other untracked client is refused.
func TestLoginFullLimiterLetsKnownDeviceReset(t *testing.T) {
	s := newAppTestServer(t)
	cfg := s.cfg
	cfg.LoginLimitPerIP, cfg.LoginLimitGlobal = 2, 1000
	a, srv, err := build(cfg, s.st)
	if err != nil {
		t.Fatal(err)
	}
	h, admin := srv.Handler, s.cfg.AdminEmail
	device := loginLockoutDevice(loginLockoutPost(h, "198.51.100.7", admin, testAdminPassword))
	if device == nil {
		t.Fatal("no known-device cookie")
	}
	loginLockoutFill(a)

	if code := loginLockoutReset(t, h, "203.0.113.80", admin); code != http.StatusTooManyRequests {
		t.Fatalf("reset from an untracked client without a cookie = %d, want 429", code)
	}
	if code := loginLockoutReset(t, h, "203.0.113.81", "other@example.test", device); code != http.StatusTooManyRequests {
		t.Fatalf("reset with a cookie for another email = %d, want 429", code)
	}
	if code := loginLockoutReset(t, h, "203.0.113.82", admin, device); code != http.StatusOK {
		t.Fatalf("reset from a known device on a full limiter = %d, want 200", code)
	}
	// The reset used one of the crowded allowance's two slots: one sign-in
	// is left, then known devices are refused too.
	if code := loginLockoutPost(h, "203.0.113.83", admin, testAdminPassword, device).Code; code != http.StatusSeeOther {
		t.Fatalf("known-device sign-in within the crowded cap = %d, want 303", code)
	}
	if code := loginLockoutReset(t, h, "203.0.113.84", admin, device); code != http.StatusTooManyRequests {
		t.Fatalf("known-device reset past the crowded cap = %d, want 429", code)
	}
}

// R4-2 review (MINOR 4): the device cookie is tied to the email in the form
// UserByEmail matches, so an invisible character typed at sign-in still
// gives a cookie that matches the plain address: it is a known device for
// it, which the account limit never stops (decision 22).
func TestLoginDeviceCookieUsesCleanedEmail(t *testing.T) {
	s, h := loginLockoutHandler(t, 1000, 1, 1000)
	first := loginLockoutPost(h, "198.51.100.7", s.cfg.AdminEmail+"​", testAdminPassword)
	device := loginLockoutDevice(first)
	if first.Code != http.StatusSeeOther || device == nil {
		t.Fatalf("sign-in with an invisible character = %d (cookie %v), want 303 with a cookie", first.Code, device != nil)
	}
	if code := loginLockoutPost(h, "203.0.113.1", s.cfg.AdminEmail, "x").Code; code != http.StatusOK {
		t.Fatalf("failure within the account limit = %d, want 200", code)
	}
	if code := loginLockoutPost(h, "198.51.100.9", s.cfg.AdminEmail, testAdminPassword).Code; code != http.StatusTooManyRequests {
		t.Fatalf("new device after the account limit = %d, want 429", code)
	}
	if code := loginLockoutPost(h, "198.51.100.8", s.cfg.AdminEmail, testAdminPassword, device).Code; code != http.StatusSeeOther {
		t.Fatalf("known device with the plain email after the account limit = %d, want 303", code)
	}
}
