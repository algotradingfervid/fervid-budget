package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// r2MailMailer records what it is asked to send, waits delay first (a slow
// relay) and answers err.
type r2MailMailer struct {
	mu    sync.Mutex
	sent  []notify.Message
	delay time.Duration
	err   error
}

// SetUp is true: this fake stands in for a mail server that is set up.
func (*r2MailMailer) SetUp(store.MailSettings) bool { return true }

func (m *r2MailMailer) Send(_ context.Context, msg notify.Message) error {
	time.Sleep(m.delay)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return m.err
}

func (m *r2MailMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

// r2MailServer is a test server whose App uses mailer, for both the direct
// sends and the outbox, and logs into logs. The caller is not signed in.
func r2MailServer(t *testing.T, mailer notify.Mailer, logs *bytes.Buffer) (*appTestServer, *App) {
	t.Helper()
	base := newAppTestServer(t)
	a, srv, err := build(base.cfg, base.st)
	if err != nil {
		t.Fatal(err)
	}
	a.mailer = mailer
	a.notify = notify.NewService(base.st, mailer)
	if logs != nil {
		a.log = slog.New(slog.NewTextHandler(logs, nil))
	}
	ts := httptest.NewServer(srv.Handler)
	t.Cleanup(ts.Close)
	s := *base
	s.server = ts
	jar, _ := cookiejar.New(nil)
	s.client = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &s, a
}

// QUA-01 / INT-01: the reset link is queued in the outbox, so the response
// never waits on the mail server and takes no longer for a real account. The
// mail worker then sends it, and the sent row drops the link.
func TestR2MailPasswordResetIsQueuedNotSentInTheRequest(t *testing.T) {
	mailer := &r2MailMailer{delay: 2 * time.Second}
	s, a := r2MailServer(t, mailer, nil)
	if err := s.st.SetMailSettings(s.ctx, s.admin(), store.MailSettings{SMTPHost: "smtp.example.test", SMTPPort: 587,
		SMTPFromName: "Fervid", SMTPFromAddr: "no-reply@example.test", BaseURL: "https://budget.example.test"}); err != nil {
		t.Fatal(err)
	}
	s.get("/login/help")
	timeIt := func(email string) time.Duration {
		start := time.Now()
		body := responseBody(t, s.postForm("/login/help", url.Values{"email": {email}}))
		if !strings.Contains(body, "If an active account matches") {
			t.Fatalf("reset notice missing for %s", email)
		}
		return time.Since(start)
	}
	known := timeIt(s.cfg.AdminEmail)
	unknown := timeIt("nobody-here@example.test")
	if known > time.Second {
		t.Fatalf("a registered address took %v (unknown %v): the reset waited on the mail server", known, unknown)
	}
	if mailer.count() != 0 {
		t.Fatalf("the request itself sent %d emails, want 0", mailer.count())
	}
	var to, body string
	if err := s.st.DB().QueryRow(`SELECT to_list, body FROM mail_outbox WHERE event=? AND status='queued'`, store.MailEventPasswordReset).Scan(&to, &body); err != nil {
		t.Fatalf("no queued reset email: %v", err)
	}
	if to != s.cfg.AdminEmail || !strings.Contains(body, "https://budget.example.test/login/reset?token=") {
		t.Fatalf("queued reset email to %q body %q", to, body)
	}
	var rows int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("outbox rows = %d (%v), want 1: nothing for the unknown address", rows, err)
	}
	if err := a.notify.DeliverQueuedMail(s.ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if mailer.count() != 1 || mailer.sent[0].To[0] != s.cfg.AdminEmail {
		t.Fatalf("worker sent %+v, want the one reset email", mailer.sent)
	}
	if err := s.st.DB().QueryRow(`SELECT body FROM mail_outbox WHERE event=?`, store.MailEventPasswordReset).Scan(&body); err != nil || body != "" {
		t.Fatalf("sent reset email still holds %q (%v)", body, err)
	}
}

// QUA-02: a port the mailer cannot use, or one that is not a number, is
// refused on the rules screen with a sentence, keeping what was typed.
func TestR2MailSMTPPortIsRefusedOnTheScreen(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	form := func(port string) url.Values {
		return url.Values{"smtp_host": {"smtp.example.test"}, "smtp_port": {port}, "smtp_from_name": {"Fervid"},
			"smtp_from_addr": {"typed-" + port + "@example.test"}, "base_url": {"https://budget.example.test"}}
	}
	for _, port := range []string{"2525", "25", "70000", "-25", "25abc"} {
		resp := s.postForm("/admin/notifications/smtp", form(port))
		body := responseBody(t, resp)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("port %q: status %d, want 400", port, resp.StatusCode)
		}
		if !strings.Contains(body, "SMTP port must be 587 (STARTTLS) or 465 (TLS)") {
			t.Fatalf("port %q: refusal sentence missing", port)
		}
		if !strings.Contains(body, `value="typed-`+port+`@example.test"`) {
			t.Fatalf("port %q: the typed From address was not kept", port)
		}
		got, _ := s.st.GetMailSettings(s.ctx)
		if got.SMTPHost != "" {
			t.Fatalf("port %q: settings were saved: %+v", port, got)
		}
	}
	// Positive control: 465, and a blank port (587), save.
	for _, port := range []string{"465", ""} {
		resp := s.postForm("/admin/notifications/smtp", form(port))
		responseBody(t, resp)
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("port %q: status %d, want 303", port, resp.StatusCode)
		}
	}
}

// INT-06: when the test email fails, the page says "check server logs", so
// the reason must be in the log.
func TestR2MailTestEmailFailureIsLogged(t *testing.T) {
	var logs bytes.Buffer
	s, _ := r2MailServer(t, &r2MailMailer{err: errors.New("SMTP connection failed")}, &logs)
	s.loginAdmin()
	resp := s.postForm("/admin/notifications/test", url.Values{"test_to": {"a@example.test"}})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(body, "could not be sent") {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if !strings.Contains(logs.String(), "SMTP connection failed") {
		t.Fatalf("log does not carry the SMTP error:\n%s", logs.String())
	}
	// Control: a successful test email logs no failure.
	ok, _ := r2MailServer(t, &r2MailMailer{}, &logs)
	ok.loginAdmin()
	logs.Reset()
	resp = ok.postForm("/admin/notifications/test", url.Values{"test_to": {"a@example.test"}})
	responseBody(t, resp)
	if resp.StatusCode != http.StatusOK || strings.Contains(logs.String(), "test email") {
		t.Fatalf("status %d, log:\n%s", resp.StatusCode, logs.String())
	}
}

// r2MailFailedEmail queues one email and gives up on it, returning its id.
func r2MailFailedEmail(t *testing.T, st *store.Store, subject string) int64 {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	if err := st.EnqueueMail(ctx, store.OutboxMail{To: []string{"x@example.test"}, Subject: subject, Event: "request_submitted"}, now); err != nil {
		t.Fatal(err)
	}
	m, ok, err := st.ClaimNextMail(ctx, now, now)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := st.MarkMailAttemptFailed(ctx, m, now, now, true, "SMTP connection failed"); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

// INT-10 / R2-22: the failed-email banner offers Retry and Dismiss, for one
// email or all of them, and they clear it. Mail is set up: while it is not,
// Retry is refused (TestEmailOffRetryIsRefused).
func TestR2MailFailedEmailsCanBeRetriedAndDismissed(t *testing.T) {
	s := newAppTestServer(t)
	r4mailSettings(t, s, store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test"})
	s.loginAdmin()
	one := r2MailFailedEmail(t, s.st, "Lost one")
	two := r2MailFailedEmail(t, s.st, "Lost two")
	page := s.get("/admin/notifications")
	for _, want := range []string{
		"2 emails were not sent by the app",
		fmt.Sprintf(`action="/admin/notifications/failed/%d/retry"`, one),
		fmt.Sprintf(`action="/admin/notifications/failed/%d/dismiss"`, two),
		`action="/admin/notifications/failed/all/retry"`,
		`action="/admin/notifications/failed/all/dismiss"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("rules screen missing %q", want)
		}
	}
	resp := s.postForm(fmt.Sprintf("/admin/notifications/failed/%d/retry", one), nil)
	responseBody(t, resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("retry status %d, want 303", resp.StatusCode)
	}
	if page := s.get("/admin/notifications"); !strings.Contains(page, "1 email was not sent by the app") {
		t.Fatal("banner count did not drop after a retry")
	}
	// Refused: retrying it again (it is queued now) answers with a sentence
	// on the same screen.
	resp = s.postForm(fmt.Sprintf("/admin/notifications/failed/%d/retry", one), nil)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "no longer in the failed list") || !strings.Contains(body, "Notification rules") {
		t.Fatalf("second retry: status %d", resp.StatusCode)
	}
	resp = s.postForm("/admin/notifications/failed/all/dismiss", nil)
	responseBody(t, resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("dismiss all status %d", resp.StatusCode)
	}
	if page := s.get("/admin/notifications"); strings.Contains(page, "not sent by the app") {
		t.Fatal("banner still shown after dismiss all")
	}
	// A bad id or action is refused, not acted on.
	for _, path := range []string{"/admin/notifications/failed/abc/retry", "/admin/notifications/failed/1/explode"} {
		resp := s.postForm(path, nil)
		responseBody(t, resp)
		if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status %d, want 400 or 404", path, resp.StatusCode)
		}
	}
}

// INT-08: a reminder wait of 0, a word or a negative number is refused with a
// sentence that keeps what was typed, instead of being saved and ignored.
func TestR2MailReminderWaitsAreChecked(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	for _, key := range []string{"reminder_pending_days", "reminder_repeat_days", "reminder_stale_days"} {
		for _, bad := range []string{"0", "abc", "-4", "366"} {
			resp := s.postForm("/configuration", url.Values{key: {bad}})
			body := responseBody(t, resp)
			if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "whole number of days from 1 to 365") {
				t.Fatalf("%s=%q: status %d, want 400 with the sentence", key, bad, resp.StatusCode)
			}
			if !strings.Contains(body, `name="`+key+`"`) || !strings.Contains(body, `value="`+bad+`"`) {
				t.Fatalf("%s=%q: the typed value was not kept", key, bad)
			}
			settings, _ := s.st.AppSettings(s.ctx)
			if settings[key] == bad {
				t.Fatalf("%s=%q was saved", key, bad)
			}
		}
		// Positive control: a whole number in range saves.
		resp := s.postForm("/configuration", url.Values{key: {"5"}})
		responseBody(t, resp)
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("%s=5: status %d, want 303", key, resp.StatusCode)
		}
		if settings, _ := s.st.AppSettings(s.ctx); settings[key] != "5" {
			t.Fatalf("%s=5 not saved: %q", key, settings[key])
		}
	}
}
