package store

import (
	"strings"
	"testing"
)

// DAT-06: renaming a recoverable category records the before and after
// values in its audit row, like every other master's audit.
func TestR1AdminRecoverableCategoryEditAuditsTheChange(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := seedUser(t, s, "rc.admin@example.test", "RC Admin", "admin")
	id, err := s.UpsertRecoverableCategory(ctx, admin, 0, "Site deposit", true, false, true, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertRecoverableCategory(ctx, admin, id, "Site security deposit", false, true, false, 4); err != nil {
		t.Fatal(err)
	}
	var before, after string
	if err := s.DB().QueryRowContext(ctx, `SELECT COALESCE(before_json,''), COALESCE(after_json,'') FROM audit_log
		WHERE entity_type='recoverable_category' AND entity_id=? AND action='update'`, id).Scan(&before, &after); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name":"Site deposit"`, `"requires_project":true`, `"active":true`, `"sort_order":3`} {
		if !strings.Contains(before, want) {
			t.Errorf("audit before lacks %s: %q", want, before)
		}
	}
	for _, want := range []string{`"name":"Site security deposit"`, `"requires_counterparty":true`, `"active":false`, `"sort_order":4`} {
		if !strings.Contains(after, want) {
			t.Errorf("audit after lacks %s: %q", want, after)
		}
	}
}
