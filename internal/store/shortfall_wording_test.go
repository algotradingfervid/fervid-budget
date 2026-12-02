package store

import (
	"context"
	"strings"
	"testing"
)

// v68 (b-L04): the reversal notices name where the request went. Rows still
// holding v54's and v61's text are rewritten, an administrator's wording is
// kept, and the approver's own rule is added once, required to reach them.
func TestShortfallV68ReversalWording(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	apply := func() {
		t.Helper()
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upReversalWording(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	for event, old := range v68OldReversalTemplates {
		if _, err := s.DB().Exec(`UPDATE notification_settings SET subject_template=?, body_template=? WHERE event=?`, old.Subject, old.Body, event); err != nil {
			t.Fatal(err)
		}
	}
	const ours = "Our own words {{link}}"
	if _, err := s.DB().Exec(`UPDATE notification_settings SET body_template=? WHERE event='payment_reversed_accounts'`, ours); err != nil {
		t.Fatal(err)
	}
	apply()
	apply()
	n, err := s.NotificationSetting(ctx, "payment_reversed")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(n.BodyTemplate, "{{after_reversal}}") || strings.Contains(n.BodyTemplate, "back with Accounts") {
		t.Fatalf("payment_reversed body = %q, want it rewritten", n.BodyTemplate)
	}
	if n, err = s.NotificationSetting(ctx, "payment_reversed_accounts"); err != nil || n.BodyTemplate != ours {
		t.Fatalf("administrator's payment_reversed_accounts body = %q (%v), want it kept", n.BodyTemplate, err)
	}
	var count int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM notification_settings WHERE event='payment_reversed_review'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("payment_reversed_review rows = %d (%v), want 1", count, err)
	}
	if RequiredAudience("payment_reversed_review") != AudienceManager {
		t.Fatal("the approver's reversal notice can be switched off")
	}
}
