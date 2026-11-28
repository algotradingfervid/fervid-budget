package app

import (
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// The rules screen tells the admin how many emails were given up on, with the
// recipient and last error of the newest; with none failed it shows nothing.
func TestR1MailRulesScreenShowsFailedEmails(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	mustNotContain(t, "rules screen with nothing failed", s.get("/admin/notifications"), "could not be delivered")

	now := time.Now().UTC()
	for _, to := range []string{"gone@example.test", "typo@example.test"} {
		if err := s.st.EnqueueMail(s.ctx, store.OutboxMail{To: []string{to}, Subject: "PR-2026-000001 needs you", Event: "request_submitted"}, now); err != nil {
			t.Fatal(err)
		}
		m, ok, err := s.st.ClaimNextMail(s.ctx, now, now)
		if err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
		if err := s.st.MarkMailAttemptFailed(s.ctx, m, now, now, true, "SMTP recipient refused"); err != nil {
			t.Fatal(err)
		}
	}
	page := s.get("/admin/notifications")
	mustContain(t, "rules screen", page, "2 emails could not be delivered",
		"gone@example.test", "typo@example.test", "SMTP recipient refused", "PR-2026-000001 needs you")
}
