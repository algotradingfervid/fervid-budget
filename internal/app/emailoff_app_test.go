package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// emailOffOutbox counts the outbox's emails of event.
func emailOffOutbox(t *testing.T, s *appTestServer, event string) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE event=?`, event).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// While mail is not set up (a blank SMTP host, or a host off the operator's
// FERVID_SMTP_ALLOWED_HOSTS, which is empty by default) the app queues no
// email: an approval notifies the requester in the app only, sign-in help
// shows its usual neutral notice and queues no reset link, whether or not the
// account exists, and the rules screen says email is off. With an allowlisted
// host saved, all of it emails as before.
func TestEmailOffAppQueuesNoMail(t *testing.T) {
	const (
		noHost  = "Email is off: no mail server is set up, so notifications are shown in the app only."
		offList = "Email is off: the saved SMTP host smtp.example.test is not in FERVID_SMTP_ALLOWED_HOSTS, so no email is sent and notifications are shown in the app only."
	)
	cases := []struct {
		name     string
		host     string
		allowed  []string
		on       bool
		sentence string // the one warning shown; the other must not be
	}{
		{name: "blank host", host: "", allowed: []string{"smtp.example.test"}, sentence: noHost},
		{name: "host saved, empty allowlist", host: "smtp.example.test", allowed: nil, sentence: offList},
		{name: "allowlisted host (positive control)", host: "smtp.example.test", allowed: []string{"smtp.example.test"}, on: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := newAppTestServer(t)
			r4mailSettings(t, base, store.MailSettings{SMTPHost: c.host, SMTPFromAddr: "noreply@example.test", BaseURL: "https://budget.example.test"})
			cfg := base.cfg
			cfg.SMTPAllowedHosts = c.allowed
			s, _ := r4mailServer(t, base, cfg)
			rule, err := s.st.NotificationSetting(s.ctx, notify.EventRequestApproved)
			if err != nil {
				t.Fatal(err)
			}
			rule.EmailEnabled, rule.IncludeRequester = true, true
			if err := s.st.SetNotificationSetting(s.ctx, s.admin(), rule); err != nil {
				t.Fatal(err)
			}
			requester := s.seedRequester("emailoff-req@example.test", "Rhea", "RequesterPass123")
			s.seedManager("emailoff-mgr@example.test", "Manav", "ManagerPass123")
			manager, err := s.st.UserByEmail(s.ctx, "emailoff-mgr@example.test")
			if err != nil {
				t.Fatal(err)
			}
			_, head := s.seedHead("EMAILOFF")
			id := s.seedPendingRequest(501, requester.ID, manager.ID, head, 500000)

			// An approval: the requester is told in the app; email only when on.
			s.login("emailoff-mgr@example.test", "ManagerPass123")
			resp := s.submitScreen(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"5,000"}})
			requireStatus(t, resp, http.StatusSeeOther)
			_ = responseBody(t, resp)
			var inApp int
			if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=?`, requester.ID, notify.EventRequestApproved).Scan(&inApp); err != nil {
				t.Fatal(err)
			}
			if inApp != 1 {
				t.Fatalf("in-app approval notices = %d, want 1", inApp)
			}
			wantMail := 0
			if c.on {
				wantMail = 1
			}
			if n := emailOffOutbox(t, s, notify.EventRequestApproved); n != wantMail {
				t.Fatalf("approval emails queued = %d, want %d", n, wantMail)
			}

			// Password reset: the same neutral notice for a real and an
			// unknown address; a link is queued only when mail is on.
			anon, _ := r4mailServer(t, base, cfg)
			_ = anon.get("/login/help")
			known := responseBody(t, anon.postForm("/login/help", url.Values{"email": {"emailoff-req@example.test"}}))
			unknown := responseBody(t, anon.postForm("/login/help", url.Values{"email": {"nobody@example.test"}}))
			// With email off the notice says no link is sent (V-adm-33).
			notice := resetNotice
			if !c.on {
				notice = resetOffNotice
			}
			mustContain(t, "reset notice, real account", known, notice)
			mustContain(t, "reset notice, unknown address", unknown, notice)
			if known != unknown {
				t.Fatal("sign-in help answers a real account differently from an unknown address")
			}
			if n := emailOffOutbox(t, s, store.MailEventPasswordReset); n != wantMail {
				t.Fatalf("reset emails queued = %d, want %d", n, wantMail)
			}

			// The rules screen says email is off, in the one sentence that
			// fits why, and never in the other.
			s.loginAdmin()
			page := s.get("/admin/notifications")
			for _, w := range []string{noHost, offList} {
				if w == c.sentence {
					mustContain(t, "rules screen", page, w)
				} else {
					mustNotContain(t, "rules screen", page, w)
				}
			}
			if !c.on && strings.Count(page, "Email is off:") != 1 {
				t.Fatalf("rules screen says %q %d times, want once", "Email is off:", strings.Count(page, "Email is off:"))
			}
		})
	}
}

// emailOffMailStatus is the outbox status of email id.
func emailOffMailStatus(t *testing.T, s *appTestServer, id int64) string {
	t.Helper()
	var status string
	if err := s.st.DB().QueryRow(`SELECT status FROM mail_outbox WHERE id=?`, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

// While mail is not set up, failed emails offer no Retry, and a retry posted
// by hand, of one or of all, is refused with a sentence and leaves them
// failed. Dismiss still works. With an allowlisted host saved, Retry is
// offered and works.
func TestEmailOffRetryIsRefused(t *testing.T) {
	const (
		noHost    = "Email is off: no mail server is set up, so there is nothing to retry."
		offList   = "Email is off: the saved SMTP host smtp.other.test is not in FERVID_SMTP_ALLOWED_HOSTS, so there is nothing to retry."
		bannerOff = "Email is off, so these can't be retried; dismiss them, or set up a mail server first."
	)
	cases := []struct {
		name, host, refusal string
		on                  bool
	}{
		{name: "no host", host: "", refusal: noHost},
		{name: "host not on the allowlist", host: "smtp.other.test", refusal: offList},
		{name: "allowlisted host (positive control)", host: "smtp.example.test", on: true},
	}
	for _, c := range cases {
		on, refusal := c.on, c.refusal
		t.Run(c.name, func(t *testing.T) {
			s := newAppTestServer(t)
			if c.host != "" {
				r4mailSettings(t, s, store.MailSettings{SMTPHost: c.host, SMTPFromAddr: "noreply@example.test"})
			}
			s.loginAdmin()
			one := r2MailFailedEmail(t, s.st, "Lost one")
			two := r2MailFailedEmail(t, s.st, "Lost two")
			page := s.get("/admin/notifications")
			retryOne := fmt.Sprintf(`action="/admin/notifications/failed/%d/retry"`, one)
			retryAll := `action="/admin/notifications/failed/all/retry"`
			mustContain(t, "failed list", page, fmt.Sprintf(`action="/admin/notifications/failed/%d/dismiss"`, two), `action="/admin/notifications/failed/all/dismiss"`)
			if on {
				mustContain(t, "failed list, mail set up", page, retryOne, retryAll, "Fix the cause, then retry them")
				mustNotContain(t, "failed list, mail set up", page, bannerOff)
				resp := s.postForm(fmt.Sprintf("/admin/notifications/failed/%d/retry", one), nil)
				requireStatus(t, resp, http.StatusSeeOther)
				_ = responseBody(t, resp)
				if got := emailOffMailStatus(t, s, one); got != "queued" {
					t.Fatalf("retried email is %s, want queued", got)
				}
				return
			}
			mustNotContain(t, "failed list, mail not set up", page, retryOne, retryAll, "Fix the cause, then retry them")
			mustContain(t, "failed list, mail not set up", page, bannerOff)
			for _, path := range []string{fmt.Sprintf("/admin/notifications/failed/%d/retry", one), "/admin/notifications/failed/all/retry"} {
				resp := s.postForm(path, nil)
				body := responseBody(t, resp)
				if resp.StatusCode != http.StatusConflict {
					t.Fatalf("%s: status %d, want 409", path, resp.StatusCode)
				}
				mustContain(t, path, body, refusal, "Notification rules")
				for _, other := range []string{noHost, offList} {
					if other != refusal {
						mustNotContain(t, path, body, other)
					}
				}
			}
			if a, b := emailOffMailStatus(t, s, one), emailOffMailStatus(t, s, two); a != "failed" || b != "failed" {
				t.Fatalf("after refused retries: %s, %s; want both failed", a, b)
			}
			resp := s.postForm(fmt.Sprintf("/admin/notifications/failed/%d/dismiss", two), nil)
			requireStatus(t, resp, http.StatusSeeOther)
			_ = responseBody(t, resp)
			var stillFailed int
			if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE id=? AND status='failed'`, two).Scan(&stillFailed); err != nil {
				t.Fatal(err)
			}
			if stillFailed != 0 {
				t.Fatal("dismiss was refused while email is off")
			}
		})
	}
}
