package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// A failed password-reset email offers Dismiss only, and a hand-made retry of
// it is refused with a sentence on the rules screen. Mail is set up, so
// other failed emails offer Retry (TestEmailOffRetryIsRefused).
func TestR2MailFailedResetEmailOffersDismissOnly(t *testing.T) {
	s := newAppTestServer(t)
	r4mailSettings(t, s, store.MailSettings{SMTPHost: "smtp.example.test", SMTPFromAddr: "noreply@example.test"})
	s.loginAdmin()
	now := time.Now().UTC()
	if err := s.st.EnqueueMail(s.ctx, store.OutboxMail{To: []string{"x@example.test"}, Subject: "Reset your Fervid Budget password",
		Body: "link", Event: store.MailEventPasswordReset}, now); err != nil {
		t.Fatal(err)
	}
	m, ok, err := s.st.ClaimNextMail(s.ctx, now, now)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.st.MarkMailAttemptFailed(s.ctx, m, now, now, true, "SMTP connection failed"); err != nil {
		t.Fatal(err)
	}
	other := r2MailFailedEmail(t, s.st, "Lost approval")
	page := s.get("/admin/notifications")
	if strings.Contains(page, fmt.Sprintf(`action="/admin/notifications/failed/%d/retry"`, m.ID)) {
		t.Fatal("a failed reset email offers Retry")
	}
	for _, want := range []string{
		fmt.Sprintf(`action="/admin/notifications/failed/%d/dismiss"`, m.ID),
		fmt.Sprintf(`action="/admin/notifications/failed/%d/retry"`, other), // positive control
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("rules screen missing %q", want)
		}
	}
	resp := s.postForm(fmt.Sprintf("/admin/notifications/failed/%d/retry", m.ID), nil)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "cannot be sent again") || !strings.Contains(body, "Notification rules") {
		t.Fatalf("retry of a reset email: status %d", resp.StatusCode)
	}
}

// A refused port that is not a number comes back in the port field exactly
// as typed.
func TestR2MailNonNumericPortIsKeptAsTyped(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.postForm("/admin/notifications/smtp", url.Values{"smtp_host": {"smtp.example.test"}, "smtp_port": {"25abc"}})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", resp.StatusCode)
	}
	if !strings.Contains(body, `name="smtp_port"`) || !strings.Contains(body, `value="25abc"`) {
		t.Fatal("the typed port was not kept")
	}
	// Control: the saved form shows the stored number.
	resp = s.postForm("/admin/notifications/smtp", url.Values{"smtp_port": {"465"}})
	responseBody(t, resp)
	if page := s.get("/admin/notifications"); !strings.Contains(page, `value="465"`) {
		t.Fatal("saved port 465 not shown")
	}
}

// Positive control for INT-08: a blank reminder wait saves, and the reminder
// job reads it as the default.
func TestR2MailBlankReminderWaitMeansTheDefault(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.postForm("/configuration", url.Values{"reminder_pending_days": {"7"}, "reminder_repeat_days": {"2"}, "reminder_stale_days": {"4"}})
	responseBody(t, resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status %d, want 303", resp.StatusCode)
	}
	resp = s.postForm("/configuration", url.Values{"reminder_pending_days": {""}, "reminder_repeat_days": {""}, "reminder_stale_days": {""}})
	responseBody(t, resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("blank waits: status %d, want 303", resp.StatusCode)
	}
	settings, err := s.st.AppSettings(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"reminder_pending_days", "reminder_repeat_days", "reminder_stale_days"} {
		if settings[key] != "" {
			t.Fatalf("%s = %q, want blank saved", key, settings[key])
		}
	}
	th, err := s.st.ReminderThresholds(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if th.PendingAfterDays != 3 || th.RepeatEveryDays != 1 || th.StaleAfterDays != 1 {
		t.Fatalf("thresholds with blank waits = %+v, want the defaults 3, 1, 1", th)
	}
}
