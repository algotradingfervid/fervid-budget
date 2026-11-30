package app

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"fervidbudget/internal/config"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// r4mailServer is a second server over base's store, built from cfg as a
// restart with a changed environment would be. The caller is not signed in.
func r4mailServer(t *testing.T, base *appTestServer, cfg config.Config) (*appTestServer, *App) {
	t.Helper()
	a, srv, err := build(cfg, base.st)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler)
	t.Cleanup(ts.Close)
	s := *base
	s.cfg, s.server = cfg, ts
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	s.client = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &s, a
}

// r4mailSettings saves the mail settings as the Admin.
func r4mailSettings(t *testing.T, s *appTestServer, in store.MailSettings) {
	t.Helper()
	if err := s.st.SetMailSettings(s.ctx, s.admin(), in); err != nil {
		t.Fatal(err)
	}
}

// INT-02 (R4-7): with FERVID_BASE_URL set and the saved base URL blank, a
// workflow email's link is absolute, on the operator's address, as a reset
// link is.
func TestR4MailWorkflowLinkUsesFERVIDBaseURL(t *testing.T) {
	base := newAppTestServer(t)
	r4mailSettings(t, base, store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test"})
	rule, err := base.st.NotificationSetting(base.ctx, notify.EventRequestSubmitted)
	if err != nil {
		t.Fatal(err)
	}
	rule.EmailEnabled, rule.IncludeManager, rule.BodyTemplate = true, true, "Open it: {{link}}"
	if err := base.st.SetNotificationSetting(base.ctx, base.admin(), rule); err != nil {
		t.Fatal(err)
	}
	requester := base.seedRequester("r4mail-req@example.test", "Rhea", "RequesterPass123")
	manager := base.seedManager("r4mail-mgr@example.test", "Manav", "ManagerPass123")
	_, head := base.seedHead("R4MAIL")
	id := base.seedPendingRequest(401, requester.ID, manager.ID, head, 500000)
	req, err := base.st.Request(base.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	cfg := base.cfg
	cfg.BaseURL = "https://budget.example.test"
	_, a := r4mailServer(t, base, cfg)
	if err := a.notify.Notify(base.ctx, notify.EventRequestSubmitted, req); err != nil {
		t.Fatal(err)
	}
	var body string
	if err := base.st.DB().QueryRow(`SELECT body FROM mail_outbox WHERE event=? AND request_id=?`, notify.EventRequestSubmitted, id).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if want := "Open it: https://budget.example.test/requests/" + strconv.FormatInt(id, 10); body != want {
		t.Fatalf("queued body = %q, want %q", body, want)
	}
}

// INT-05 (R4-7): sign-in help offers an emailed reset link only when the saved
// SMTP host passes the operator allowlist, and the rules screen says why
// nothing is sent when it does not.
func TestR4MailResetNotOfferedForAHostOffTheAllowlist(t *testing.T) {
	base := newAppTestServer(t)
	r4mailSettings(t, base, store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test", BaseURL: "https://budget.example.test"})
	// Positive control: the allowed host offers the form, and no warning shows.
	mustContain(t, "sign-in help, allowed host", base.get("/login/help"), "Send reset link")
	base.loginAdmin()
	mustNotContain(t, "rules screen, allowed host", base.get("/admin/notifications"), "FERVID_SMTP_ALLOWED_HOSTS, so no email")

	cfg := base.cfg
	cfg.SMTPAllowedHosts = []string{"mail.other.example"}
	s, _ := r4mailServer(t, base, cfg)
	help := s.get("/login/help")
	mustNotContain(t, "sign-in help, refused host", help, "Send reset link")
	mustContain(t, "sign-in help, refused host", help, "Email password reset is not enabled")
	resp := s.postForm("/login/help", url.Values{"email": {s.cfg.AdminEmail}})
	_ = responseBody(t, resp)
	var queued int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE event=?`, store.MailEventPasswordReset).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("reset emails queued for a refused host = %d (%v), want 0", queued, err)
	}
	s.loginAdmin()
	mustContain(t, "rules screen, refused host", s.get("/admin/notifications"),
		"the saved SMTP host smtp.example.test is not in FERVID_SMTP_ALLOWED_HOSTS, so no email is sent")
}

// INT-02 (R4-7): with a host saved and no base URL anywhere, the rules screen
// warns that email links are bare paths; FERVID_BASE_URL or a saved base URL
// clears the warning.
func TestR4MailRulesScreenWarnsAboutBareLinks(t *testing.T) {
	base := newAppTestServer(t)
	r4mailSettings(t, base, store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test"})
	base.loginAdmin()
	const warning = "No base URL is set, so links in emails are bare paths"
	mustContain(t, "rules screen, no base URL", base.get("/admin/notifications"), warning)

	cfg := base.cfg
	cfg.BaseURL = "https://budget.example.test"
	s, _ := r4mailServer(t, base, cfg)
	s.loginAdmin()
	mustNotContain(t, "rules screen, FERVID_BASE_URL set", s.get("/admin/notifications"), warning)

	// An unusable FERVID_BASE_URL is named as such, not as "no base URL".
	cfg.BaseURL = "http://budget.example.test"
	bad, _ := r4mailServer(t, base, cfg)
	bad.loginAdmin()
	page := bad.get("/admin/notifications")
	mustContain(t, "rules screen, unusable FERVID_BASE_URL", page, "FERVID_BASE_URL is not a usable site address, and no base URL is saved here")
	mustNotContain(t, "rules screen, unusable FERVID_BASE_URL", page, warning)

	r4mailSettings(t, base, store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test", BaseURL: "https://stored.example.test"})
	mustNotContain(t, "rules screen, base URL saved", base.get("/admin/notifications"), warning)
	mustNotContain(t, "rules screen, base URL saved", bad.get("/admin/notifications"), "FERVID_BASE_URL is not a usable site address")
}

// INT-03 (R4-7): the test email's From is built as workflow emails' is, so a
// sender name with a comma parses as one mailbox.
func TestR4MailTestEmailFromNameIsQuoted(t *testing.T) {
	mailer := &r2MailMailer{}
	s, _ := r2MailServer(t, mailer, nil)
	r4mailSettings(t, s, store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromName: "Fervid Budget, Finance", SMTPFromAddr: "noreply@example.test"})
	s.loginAdmin()
	_ = responseBody(t, s.postForm("/admin/notifications/test", url.Values{"test_to": {"someone@example.test"}}))
	if mailer.count() != 1 {
		t.Fatalf("test emails sent = %d, want 1", mailer.count())
	}
	addr, err := mail.ParseAddress(mailer.sent[0].From)
	if err != nil || addr.Name != "Fervid Budget, Finance" || addr.Address != "noreply@example.test" {
		t.Fatalf("test email From %q parses as %v (%v)", mailer.sent[0].From, addr, err)
	}
	if !strings.Contains(mailer.sent[0].From, `"Fervid Budget, Finance"`) {
		t.Fatalf("test email From %q is not quoted", mailer.sent[0].From)
	}
}
