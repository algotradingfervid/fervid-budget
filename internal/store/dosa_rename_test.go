package store

import (
	"context"
	"testing"
	"time"
)

// DOSA rename: a reminder's new audit row names the product DOSA. Rows already
// written keep their stored actor name.
func TestDosaRenameReminderAuditActor(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedReminderRequest(t, s, "PR-2026-000031", "processing")
	if err := s.MarkReminderSent(ctx, id, time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC), ReminderAudit{
		Label: "Stale-reservation reminder", Recipients: []string{"Anil Kumar"},
	}); err != nil {
		t.Fatal(err)
	}
	entries, err := s.Audit(ctx, "payment_request", id, 50)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if e.Action == "remind" {
			n++
			if e.ActorName != "DOSA" {
				t.Fatalf("reminder audit actor = %q, want DOSA", e.ActorName)
			}
		}
	}
	if n != 1 {
		t.Fatalf("remind audit rows = %d, want 1", n)
	}
}
