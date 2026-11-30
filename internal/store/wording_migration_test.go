package store

import (
	"context"
	"testing"
)

// v55: the hold-lifted notice names the Accounts queue. A row still holding
// v9's seeded subject is rewritten; a row an administrator worded is kept;
// a fresh database seeds the new subject.
func TestWordingV55RenamesTheQueueInTheHoldLiftedSubject(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	const want = "{{number}} is off hold and back in the Accounts queue"
	subject := func() string {
		t.Helper()
		n, err := s.NotificationSetting(ctx, "request_unheld")
		if err != nil {
			t.Fatal(err)
		}
		return n.SubjectTemplate
	}
	if got := subject(); got != want {
		t.Fatalf("fresh database subject %q, want %q", got, want)
	}
	old := v9UnheldTemplate["request_unheld"]
	if _, err := s.DB().Exec(`UPDATE notification_settings SET subject_template=?, body_template=? WHERE event='request_unheld'`, old.Subject, old.Body); err != nil {
		t.Fatal(err)
	}
	apply := func() {
		t.Helper()
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upAccountsQueueWording(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	if got := subject(); got != want {
		t.Fatalf("migrated subject %q, want %q", got, want)
	}
	const ours = "{{number}} is payable again (our wording)"
	if _, err := s.DB().Exec(`UPDATE notification_settings SET subject_template=? WHERE event='request_unheld'`, ours); err != nil {
		t.Fatal(err)
	}
	apply()
	if got := subject(); got != ours {
		t.Fatalf("administrator's subject became %q, want it kept", got)
	}
}
