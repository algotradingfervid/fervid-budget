package app

import (
	"fmt"
	"html/template"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// mail5ResetApp is an App over s's store that trusts 127.0.0.1 as a proxy, so
// each reset request can come from its own client address, and a send func
// that asks for a reset link for email from client.
func mail5ResetApp(t *testing.T, s *appTestServer, mail store.MailSettings) func(client, email string) {
	t.Helper()
	cfg := s.cfg
	cfg.TrustedProxies = []string{"127.0.0.1"}
	am, err := auth.New(cfg, s.st)
	if err != nil {
		t.Fatal(err)
	}
	mailer := &resetTestMailer{}
	a := &App{cfg: cfg, st: s.st, auth: am, log: slog.Default(), mailer: mailer, notify: notify.NewService(s.st, mailer),
		tpl: template.Must(template.New("test").Parse(`{{define "login_help"}}{{.Notice}}{{end}}`))}
	if err := s.st.SetMailSettings(s.ctx, s.admin(), mail); err != nil {
		t.Fatal(err)
	}
	return func(client, email string) {
		form := url.Values{"email": {email}}
		req := httptest.NewRequest("POST", "/login/help", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Forwarded-For", client)
		a.passwordResetRequest(httptest.NewRecorder(), req)
	}
}

// mail5ResetMail is how many reset emails are queued to addr.
func mail5ResetMail(t *testing.T, s *appTestServer, addr string) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE event=? AND to_list=?`, store.MailEventPasswordReset, addr).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var mail5Settings = store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromName: "Fervid Budget",
	SMTPFromAddr: "noreply@example.test", BaseURL: "https://budget.example.test"}

// INT-07 (R5-4): the reset email is from the configured sender name and
// address, built by notify.FromHeader as every other email's From is.
func TestMAIL5ResetEmailUsesFromHeader(t *testing.T) {
	s := newAppTestServer(t)
	send := mail5ResetApp(t, s, mail5Settings)
	send("203.0.113.1", s.cfg.AdminEmail)
	var from string
	if err := s.st.DB().QueryRow(`SELECT from_header FROM mail_outbox WHERE event=?`, store.MailEventPasswordReset).Scan(&from); err != nil {
		t.Fatal(err)
	}
	if want := notify.FromHeader(mail5Settings); from != want || !strings.Contains(from, "Fervid Budget") {
		t.Fatalf("reset email From = %q, want %q", from, want)
	}
}

// QUA-03 (R5-4): the per-address reset limit counts the account the address
// finds, so adding invisible characters to the address does not buy a fresh
// allowance. Each request comes from its own client, so only the per-address
// limit applies.
func TestMAIL5ResetLimitIgnoresInvisibleCharacters(t *testing.T) {
	s := newAppTestServer(t)
	send := mail5ResetApp(t, s, mail5Settings)
	admin := strings.ToLower(s.cfg.AdminEmail)
	for i := range 7 {
		send(fmt.Sprintf("203.0.113.%d", 10+i), admin)
	}
	if n := mail5ResetMail(t, s, admin); n != 5 {
		t.Fatalf("plain requests queued %d reset emails, want the limit of 5", n)
	}
	for i := 1; i <= 5; i++ {
		send(fmt.Sprintf("198.51.100.%d", 10+i), admin+strings.Repeat("​", i))
		send(fmt.Sprintf("198.51.100.%d", 50+i), "​"+strings.ToUpper(admin))
	}
	if n := mail5ResetMail(t, s, admin); n != 5 {
		t.Fatalf("variants of the address queued %d reset emails in all, want still 5", n)
	}
}

// Positive control: another person's allowance is their own, even while the
// first person's is used up.
func TestMAIL5ResetLimitIsPerAccount(t *testing.T) {
	s := newAppTestServer(t)
	send := mail5ResetApp(t, s, mail5Settings)
	other := s.seedRequester("m5-other@example.test", "Omar", "RequesterPass123")
	admin := strings.ToLower(s.cfg.AdminEmail)
	for i := range 6 {
		send(fmt.Sprintf("203.0.113.%d", 10+i), admin)
	}
	send("192.0.2.7", other.Email+"​")
	if n := mail5ResetMail(t, s, other.Email); n != 1 {
		t.Fatalf("another account got %d reset emails, want 1", n)
	}
}
