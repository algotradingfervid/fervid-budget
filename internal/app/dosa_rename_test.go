package app

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// DOSA rename: what a user or a mail recipient sees names the product DOSA,
// never the old product name "Fervid Budget". Internal names (cookies, env
// vars, file names) are deliberately unchanged and are not checked here.

const dosaRenameOldName = "Fervid Budget"

func TestDosaRenameLoginPageAndTitle(t *testing.T) {
	s := newAppTestServer(t)
	for _, path := range []string{"/login", "/login/help"} {
		resp := s.request(http.MethodGet, path, nil, "")
		requireStatus(t, resp, http.StatusOK)
		body := responseBody(t, resp)
		if strings.Contains(body, dosaRenameOldName) {
			t.Fatalf("%s still names %q", path, dosaRenameOldName)
		}
		if !strings.Contains(body, " - DOSA</title>") {
			t.Fatalf("%s page title does not end in DOSA", path)
		}
		if !strings.Contains(body, `<link rel="icon" type="image/svg+xml" href="/static/dosa-favicon.svg`) {
			t.Fatalf("%s has no DOSA favicon link", path)
		}
		// The logo is a CSS background, so screen readers get its name here.
		if !strings.Contains(body, `<main class="login-card"><p class="sr-only">DOSA</p>`) {
			t.Fatalf("%s gives the logo no accessible name", path)
		}
	}
	if body := s.get("/login"); !strings.Contains(body, "<h1>Sign in</h1>") {
		t.Fatal("login page heading is not \"Sign in\"")
	}
	help := s.get("/login/help")
	if !strings.Contains(help, "the person who installed DOSA") {
		t.Fatal("sign-in help does not name DOSA")
	}
}

func TestDosaRenameShell(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	body := s.get("/")
	if strings.Contains(body, dosaRenameOldName) {
		t.Fatalf("home page still names %q", dosaRenameOldName)
	}
	for _, want := range []string{
		"<b>DOSA</b><small>Crispy finance.</small>",
		` - DOSA</title>`,
		`<img class="sq" src="/static/dosa-favicon.svg`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("shell is missing %q", want)
		}
	}
	if tut := s.get("/help/tutorials"); strings.Contains(tut, dosaRenameOldName) {
		t.Fatalf("setup videos page still names %q", dosaRenameOldName)
	}
	// The favicon is a release asset, so it is served and fingerprinted.
	if !slices.Contains(staticAssets, "dosa-favicon.svg") {
		t.Fatal("dosa-favicon.svg is not in staticAssets")
	}
}

func TestDosaRenameEmailSubjects(t *testing.T) {
	mailer := &r2MailMailer{}
	s, a := r2MailServer(t, mailer, nil)
	r4mailSettings(t, s, store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test"})
	s.loginAdmin()
	_ = responseBody(t, s.postForm("/admin/notifications/test", url.Values{"test_to": {"someone@example.test"}}))
	if mailer.count() != 1 {
		t.Fatalf("test emails sent = %d, want 1", mailer.count())
	}
	if got := mailer.sent[0].Subject; got != "DOSA test email" {
		t.Fatalf("test email subject = %q, want %q", got, "DOSA test email")
	}

	if err := a.sendResetLink(s.ctx, s.cfg.AdminEmail); err != nil {
		t.Fatal(err)
	}
	var subject string
	if err := s.st.DB().QueryRow(`SELECT subject FROM mail_outbox ORDER BY id DESC LIMIT 1`).Scan(&subject); err != nil {
		t.Fatal(err)
	}
	if subject != "Reset your DOSA password" {
		t.Fatalf("reset email subject = %q, want %q", subject, "Reset your DOSA password")
	}
}
