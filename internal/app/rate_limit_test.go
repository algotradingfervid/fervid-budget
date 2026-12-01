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

	"fervidbudget/internal/auth"
	"fervidbudget/internal/config"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// The login limiter reads its per-client and global caps from the
// configuration, so test suites can raise them while production keeps 30/300.
func TestLoginLimiterUsesConfiguredLimits(t *testing.T) {
	postTo := func(h http.Handler, path, ip string) int {
		r := httptest.NewRequest("POST", "http://example.test"+path, nil)
		r.RemoteAddr = ip + ":4567"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	post := func(h http.Handler, ip string) int {
		return postTo(h, "/login", ip)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })

	// The boundary caps raw posts per client at loginFloodFactor times the
	// wrong-password limit (decision 22): 30 a minute here.
	perClient := &App{cfg: config.Config{LoginLimitPerIP: 3, LoginLimitGlobal: 1000}}
	h := perClient.securityBoundary(ok)
	for i := 0; i < 3*loginFloodFactor; i++ {
		if code := post(h, "192.0.2.1"); code != 204 {
			t.Fatalf("attempt %d from one client = %d, want 204", i+1, code)
		}
	}
	if code := post(h, "192.0.2.1"); code != 429 {
		t.Fatalf("attempt over the per-client limit = %d, want 429", code)
	}
	if code := post(h, "192.0.2.2"); code != 204 {
		t.Fatalf("another client after one hit its limit = %d, want 204", code)
	}

	// The global cap holds the reset-link page to the reset pages' own
	// allowance here; reset requests and failed sign-ins are held to theirs
	// by their handlers (R4-2, login_lockout_test.go).
	overall := &App{cfg: config.Config{LoginLimitPerIP: 1000, LoginLimitGlobal: 5}}
	h = overall.securityBoundary(ok)
	for i := 0; i < 5; i++ {
		if code := postTo(h, "/login/reset", fmt.Sprintf("192.0.2.%d", 10+i)); code != 204 {
			t.Fatalf("attempt %d overall = %d, want 204", i+1, code)
		}
	}
	if code := postTo(h, "/login/reset", "192.0.2.99"); code != 429 {
		t.Fatalf("attempt over the global limit = %d, want 429", code)
	}
	if code := post(h, "192.0.2.98"); code != 204 {
		t.Fatalf("sign-in after reset requests used up their allowance = %d, want 204", code)
	}

	generous := &App{cfg: config.Config{LoginLimitPerIP: 1000, LoginLimitGlobal: 5000}}
	h = generous.securityBoundary(ok)
	for i := 0; i < 200; i++ {
		if code := post(h, "127.0.0.1"); code != 204 {
			t.Fatalf("attempt %d with a raised limit = %d, want 204", i+1, code)
		}
	}

	// One noisy client must not use up the shared allowance: its refused
	// attempts are stopped by its own limit before they count globally.
	shared := &App{cfg: config.Config{LoginLimitPerIP: 3, LoginLimitGlobal: 10}}
	h = shared.securityBoundary(ok)
	for i := 0; i < 50; i++ {
		post(h, "192.0.2.200")
	}
	if code := post(h, "192.0.2.201"); code != 204 {
		t.Fatalf("a different client after one client flooded = %d, want 204", code)
	}

	// A Config built without the limits keeps the production defaults.
	if perIP, global := (&App{}).loginLimits(); perIP != 30 || global != 300 {
		t.Fatalf("default limits = %d/%d, want 30/300", perIP, global)
	}
	if perAccount := (&App{}).loginAccountLimit(); perAccount != 10 {
		t.Fatalf("default per-account limit = %d, want 10", perAccount)
	}
}

// Behind a trusted reverse proxy every connection comes from the proxy, so the
// reset throttle must key on the forwarded client address. One client using
// up its allowance must not lock out a different client.
func TestPasswordResetThrottleKeysOnForwardedClient(t *testing.T) {
	s := newAppTestServer(t)
	cfg := s.cfg
	cfg.TrustedProxies = []string{"127.0.0.1"}
	am, err := auth.New(cfg, s.st)
	if err != nil {
		t.Fatal(err)
	}
	mailer := &resetTestMailer{}
	a := &App{cfg: cfg, st: s.st, auth: am, log: slog.Default(), mailer: mailer, notify: notify.NewService(s.st, mailer),
		tpl: template.Must(template.New("test").Parse(`{{define "login_help"}}{{.Notice}}{{end}}`))}
	actor := s.admin()
	if err := s.st.SetMailSettings(s.ctx, actor, store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test", BaseURL: "https://budget.example.test"}); err != nil {
		t.Fatal(err)
	}
	send := func(client, email string) {
		form := url.Values{"email": {email}}
		req := httptest.NewRequest("POST", "/login/help", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Forwarded-For", client)
		a.passwordResetRequest(httptest.NewRecorder(), req)
	}
	// The reset email is queued in the outbox (QUA-01); count what was queued.
	queued := func() int {
		var n int
		if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE event=?`, store.MailEventPasswordReset).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// The first client uses up its allowance on unknown addresses, then asks
	// for a real account: that request is throttled, so no email goes out.
	for i := 0; i < 6; i++ {
		send("203.0.113.10", fmt.Sprintf("nobody%d@example.test", i))
	}
	send("203.0.113.10", s.cfg.AdminEmail)
	if n := queued(); n != 0 {
		t.Fatalf("throttled client still got %d reset email(s)", n)
	}

	// A different client behind the same proxy has its own allowance.
	send("203.0.113.20", s.cfg.AdminEmail)
	if n := queued(); n != 1 {
		t.Fatalf("second client behind the proxy got %d reset emails, want 1 (shared throttle bucket)", n)
	}
}
