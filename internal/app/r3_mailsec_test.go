package app

import (
	"html"
	"html/template"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// mailsecSignInMailAdmin signs in a user whose only role holds notification
// view and edit, the delegated "Mail Admin" of ACC-01.
func mailsecSignInMailAdmin(s *appTestServer) store.User {
	s.t.Helper()
	u := s.seedProbeUser("notif@example.test", "Mail Admin", "MailAdminPass123", "Mail Admin",
		[]store.Grant{{Resource: "notification", Action: "view"}, {Resource: "notification", Action: "edit"}}, nil)
	s.login(u.Email, "MailAdminPass123")
	return u
}

// mailsecRuleForm is the event rule's edit sheet as posted, from the stored rule.
func mailsecRuleForm(rule store.NotificationSetting) url.Values {
	form := url.Values{"to_recipients": {rule.ToRecipients}, "cc_recipients": {rule.CcRecipients},
		"subject_template": {rule.SubjectTemplate}, "body_template": {rule.BodyTemplate}}
	for name, on := range map[string]bool{"email_enabled": rule.EmailEnabled, "include_requester": rule.IncludeRequester,
		"include_manager": rule.IncludeManager, "include_accounts": rule.IncludeAccounts} {
		if on {
			form.Set(name, "on")
		}
	}
	return form
}

// mailsecSheet reads the fields of one event's edit sheet out of the rules
// screen, as the browser would post them.
func mailsecSheet(t *testing.T, page, event string) url.Values {
	t.Helper()
	m := regexp.MustCompile(`(?s)<div class="overlay" id="ev-` + event + `".*?</form>`).FindString(page)
	if m == "" {
		t.Fatalf("no %s sheet on the page", event)
	}
	form := url.Values{}
	for _, in := range regexp.MustCompile(`<input[^>]*>`).FindAllString(m, -1) {
		name := regexp.MustCompile(`name="([^"]+)"`).FindStringSubmatch(in)
		if name == nil || name[1] == "csrf" {
			continue
		}
		if strings.Contains(in, `type="checkbox"`) {
			if strings.Contains(in, " checked") {
				form.Set(name[1], "on")
			}
			continue
		}
		if value := regexp.MustCompile(`value="([^"]*)"`).FindStringSubmatch(in); value != nil {
			form.Set(name[1], html.UnescapeString(value[1]))
		} else {
			form.Set(name[1], "")
		}
	}
	if body := regexp.MustCompile(`(?s)<textarea[^>]*name="body_template"[^>]*>(.*?)</textarea>`).FindStringSubmatch(m); body != nil {
		form.Set("body_template", html.UnescapeString(body[1]))
	}
	return form
}

// ACC-01 (R3-1): a non-admin with notification:edit cannot point links at
// their own server or copy themselves on an event. Each refusal is a sentence
// on the rules screen with what was typed; their allowed edit still saves.
func TestMailsecNonAdminRefusedOnTheRulesScreen(t *testing.T) {
	s := newAppTestServer(t)
	stored := store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test", BaseURL: "https://budget.example.test"}
	if err := s.st.SetMailSettings(s.ctx, s.admin(), stored); err != nil {
		t.Fatal(err)
	}
	mailsecSignInMailAdmin(s)

	page := s.get("/admin/notifications")
	mustContain(t, "the rules screen for a non-admin", page, "Only the Admin can change the email delivery settings")
	if strings.Contains(page, "Save email settings") {
		t.Fatal("a non-admin is offered Save email settings")
	}

	resp := s.postForm("/admin/notifications/smtp", url.Values{"smtp_host": {"smtp.example.test"}, "smtp_from_addr": {"noreply@example.test"},
		"base_url": {"https://attacker.example"}, "management_recipients": {"spy@evil.test"}})
	requireStatus(t, resp, http.StatusForbidden)
	body := responseBody(t, resp)
	mustContain(t, "the refused mail settings", body, "Only the Admin can change the email delivery settings",
		`value="https://attacker.example"`, `value="spy@evil.test"`)
	if got, _ := s.st.GetMailSettings(s.ctx); got != stored {
		t.Fatalf("a refused save changed the settings: %#v", got)
	}

	rule, err := s.st.NotificationSetting(s.ctx, "request_submitted")
	if err != nil {
		t.Fatal(err)
	}
	form := mailsecRuleForm(rule)
	form.Set("cc_recipients", "notif@example.test")
	form.Set("subject_template", "Typed {{number}}")
	resp = s.postForm("/admin/notifications/events/request_submitted", form)
	requireStatus(t, resp, http.StatusForbidden)
	body = responseBody(t, resp)
	mustContain(t, "the refused rule sheet", body, "That did not save",
		"Only the Admin can change who an event always emails", `value="Typed {{number}}"`)
	if got, _ := s.st.NotificationSetting(s.ctx, "request_submitted"); got != rule {
		t.Fatalf("a refused rule save changed the rule: %#v", got)
	}
	// The reopened sheet shows the stored To and Cc, not the refused ones, and
	// keeps everything else typed, so posting it again as drawn saves.
	sheet := mailsecSheet(t, body, "request_submitted")
	if sheet.Get("cc_recipients") != rule.CcRecipients || sheet.Get("to_recipients") != rule.ToRecipients {
		t.Fatalf("the reopened sheet shows To %q Cc %q, want the stored %q / %q",
			sheet.Get("to_recipients"), sheet.Get("cc_recipients"), rule.ToRecipients, rule.CcRecipients)
	}
	resp = s.postForm("/admin/notifications/events/request_submitted", sheet)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if got, _ := s.st.NotificationSetting(s.ctx, "request_submitted"); got.SubjectTemplate != "Typed {{number}}" || got.CcRecipients != rule.CcRecipients {
		t.Fatalf("resubmitting the reopened sheet saved %#v", got)
	}

	// Positive control: the same person switches email on and edits the
	// subject, with the recipients as they were.
	form = mailsecRuleForm(rule)
	form.Set("email_enabled", "on")
	form.Set("subject_template", "Edited {{number}}")
	resp = s.postForm("/admin/notifications/events/request_submitted", form)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if got, _ := s.st.NotificationSetting(s.ctx, "request_submitted"); !got.EmailEnabled || got.SubjectTemplate != "Edited {{number}}" {
		t.Fatalf("the allowed edit did not save: %#v", got)
	}
}

// The Admin still saves the mail settings and the rule recipients.
func TestMailsecAdminSavesMailSettingsAndRecipients(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	page := s.get("/admin/notifications")
	mustContain(t, "the Admin's rules screen", page, "Save email settings")
	resp := s.postForm("/admin/notifications/smtp", url.Values{"smtp_host": {"smtp.example.test"}, "base_url": {"https://budget.example.test"}, "management_recipients": {"boss@example.test"}})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	rule, err := s.st.NotificationSetting(s.ctx, "request_submitted")
	if err != nil {
		t.Fatal(err)
	}
	form := mailsecRuleForm(rule)
	form.Set("cc_recipients", "boss@example.test")
	resp = s.postForm("/admin/notifications/events/request_submitted", form)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if got, _ := s.st.NotificationSetting(s.ctx, "request_submitted"); got.CcRecipients != "boss@example.test" {
		t.Fatalf("the Admin's recipient change did not save: %#v", got)
	}
}

// INT-11: an SMTP host the operator has not allowed is refused on the rules
// screen, with everything typed kept. INT-10: so is a plain-http base URL.
func TestMailsecRefusedHostAndHTTPBaseURLRedrawTheScreen(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	typed := url.Values{"smtp_host": {"smtp.gmail.com"}, "smtp_from_addr": {"typed@example.test"},
		"base_url": {"https://budget.example.test"}, "management_recipients": {"typed-boss@example.test"}}
	resp := s.postForm("/admin/notifications/smtp", typed)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "the refused host", responseBody(t, resp), "FERVID_SMTP_ALLOWED_HOSTS", "Save email settings",
		`value="smtp.gmail.com"`, `value="typed-boss@example.test"`, `value="typed@example.test"`)

	typed.Set("smtp_host", "smtp.example.test")
	typed.Set("base_url", "http://budget.example.test")
	resp = s.postForm("/admin/notifications/smtp", typed)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "the refused http base URL", responseBody(t, resp), "Base URL must start with https://",
		`value="http://budget.example.test"`, `value="typed-boss@example.test"`)

	if got, _ := s.st.GetMailSettings(s.ctx); got != (store.MailSettings{}) {
		t.Fatalf("a refused save changed the settings: %#v", got)
	}
	typed.Set("base_url", "https://budget.example.test")
	resp = s.postForm("/admin/notifications/smtp", typed)
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
}

// A FERVID_BASE_URL that the base URL rule refuses is named in a start-up
// warning saying emailed reset is off; a usable one is not warned about.
func TestMailsecStartupWarnsAboutAnUnusableOperatorBaseURL(t *testing.T) {
	s := newAppTestServer(t)
	var logged strings.Builder
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(was)
	for _, tc := range []struct {
		base string
		warn bool
	}{
		{"http://budget.example.test", true},
		{"https://budget.example.test/login", true},
		{"https://budget.example.test", false},
		{"http://localhost:8080", false},
	} {
		logged.Reset()
		cfg := s.cfg
		cfg.BaseURL = tc.base
		if _, err := New(cfg, s.st); err != nil {
			t.Fatal(err)
		}
		warned := strings.Contains(logged.String(), "FERVID_BASE_URL") && strings.Contains(logged.String(), "password reset is off")
		if warned != tc.warn {
			t.Errorf("FERVID_BASE_URL=%q: warned=%v, want %v; log: %s", tc.base, warned, tc.warn, logged.String())
		}
	}
}

// ACC-01: reset links use FERVID_BASE_URL when the operator set it, whatever
// base URL is stored; without it they use the stored one.
func TestMailsecResetLinkUsesTheOperatorBaseURL(t *testing.T) {
	s := newAppTestServer(t)
	if err := s.st.SetMailSettings(s.ctx, s.admin(), store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test", BaseURL: "https://stored.example.test"}); err != nil {
		t.Fatal(err)
	}
	am, _ := auth.New(s.cfg, s.st)
	resetLink := func(operatorBase string) string {
		t.Helper()
		cfg := s.cfg
		cfg.BaseURL = operatorBase
		mailer := &resetTestMailer{}
		a := &App{cfg: cfg, st: s.st, auth: am, log: slog.Default(), mailer: mailer, notify: notify.NewService(s.st, mailer),
			tpl: template.Must(template.New("t").Parse(`{{define "login_help"}}{{.Notice}}{{end}}`))}
		form := url.Values{"email": {s.cfg.AdminEmail}}
		req := httptest.NewRequest("POST", "/login/help", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		a.passwordResetRequest(httptest.NewRecorder(), req)
		var body string
		if err := s.st.DB().QueryRow(`SELECT body FROM mail_outbox WHERE event=? ORDER BY id DESC LIMIT 1`, store.MailEventPasswordReset).Scan(&body); err != nil {
			t.Fatalf("no reset email queued: %v", err)
		}
		return body
	}
	if body := resetLink("https://operator.example.test"); !strings.Contains(body, "https://operator.example.test/login/reset?token=") || strings.Contains(body, "stored.example.test") {
		t.Fatalf("with FERVID_BASE_URL set the link is not the operator's: %s", body)
	}
	if body := resetLink(""); !strings.Contains(body, "https://stored.example.test/login/reset?token=") {
		t.Fatalf("without FERVID_BASE_URL the link is not the stored base URL: %s", body)
	}
}
