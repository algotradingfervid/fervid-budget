package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// r2AdmformLatestAudit is the newest audit row for an entity type, by id:
// rows written in the same second tie on created_at.
func r2AdmformLatestAudit(t *testing.T, s *Store, entity string) AuditEntry {
	t.Helper()
	var a AuditEntry
	if err := s.DB().QueryRow(`SELECT COALESCE(summary,''),COALESCE(before_json,''),COALESCE(after_json,'') FROM audit_log
		WHERE entity_type=? ORDER BY id DESC LIMIT 1`, entity).Scan(&a.Summary, &a.BeforeJSON, &a.AfterJSON); err != nil {
		t.Fatalf("no %s audit row: %v", entity, err)
	}
	return a
}

// r2AdmformAuditCount counts the audit rows for an entity type.
func r2AdmformAuditCount(t *testing.T, s *Store, entity string) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type=?`, entity).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ADM-14: a configuration save audits only the keys whose values changed.
func TestR2AdmformSettingsAuditOnlyChangedKeys(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _, _ := seedRequestActors(t, s)
	if err := s.SetAppSettings(ctx, actor, map[string]string{"number_prefix": "REQ", "urgency_mode": "free"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAppSettings(ctx, actor, map[string]string{"number_prefix": "PR", "urgency_mode": "free"}); err != nil {
		t.Fatal(err)
	}
	row := r2AdmformLatestAudit(t, s, "app_setting")
	if row.Summary != "Updated configuration: number_prefix" {
		t.Fatalf("summary = %q, want only the changed key", row.Summary)
	}
	if strings.Contains(row.BeforeJSON, "urgency_mode") || strings.Contains(row.AfterJSON, "urgency_mode") {
		t.Fatalf("an unchanged key is in the audit: before %s after %s", row.BeforeJSON, row.AfterJSON)
	}
	if !strings.Contains(row.BeforeJSON, `"REQ"`) || !strings.Contains(row.AfterJSON, `"PR"`) {
		t.Fatalf("the changed key's before/after is missing: before %s after %s", row.BeforeJSON, row.AfterJSON)
	}
	if v, _ := s.AppSetting(ctx, "number_prefix"); v != "PR" {
		t.Fatalf("number_prefix = %q, want PR", v)
	}
}

// ADM-14: a save that changes nothing writes no audit row.
func TestR2AdmformSettingsNoChangeNoAudit(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _, _ := seedRequestActors(t, s)
	values := map[string]string{"number_prefix": "REQ", "urgency_mode": "free"}
	if err := s.SetAppSettings(ctx, actor, values); err != nil {
		t.Fatal(err)
	}
	before := r2AdmformAuditCount(t, s, "app_setting")
	if err := s.SetAppSettings(ctx, actor, values); err != nil {
		t.Fatal(err)
	}
	if after := r2AdmformAuditCount(t, s, "app_setting"); after != before {
		t.Fatalf("an unchanged save wrote %d audit rows", after-before)
	}
}

// r2AdmformSettingRows counts the stored rows for one settings key.
func r2AdmformSettingRows(t *testing.T, s *Store, key string) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM app_settings WHERE key=?`, key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ADM-14: a key with no stored row that gets a value is written and audited
// with "" as its before.
func TestR2AdmformSettingsAbsentKeyGetsValue(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _, _ := seedRequestActors(t, s)
	const key = "r2_admform_probe"
	if r2AdmformSettingRows(t, s, key) != 0 {
		t.Fatalf("%s already has a row", key)
	}
	if err := s.SetAppSettings(ctx, actor, map[string]string{key: "on"}); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.AppSetting(ctx, key); v != "on" {
		t.Fatalf("%s = %q, want on", key, v)
	}
	row := r2AdmformLatestAudit(t, s, "app_setting")
	if row.Summary != "Updated configuration: "+key || !strings.Contains(row.BeforeJSON, `"`+key+`":""`) || !strings.Contains(row.AfterJSON, `"`+key+`":"on"`) {
		t.Fatalf("audit = %q before %s after %s, want %s from \"\" to on", row.Summary, row.BeforeJSON, row.AfterJSON, key)
	}
}

// ADM-14: a save that changes nothing writes no data either: an absent key
// saved as "" (which is how it already reads) gets no row.
func TestR2AdmformSettingsNoChangeWritesNoData(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _, _ := seedRequestActors(t, s)
	const key = "r2_admform_probe"
	if err := s.SetAppSettings(ctx, actor, map[string]string{key: ""}); err != nil {
		t.Fatal(err)
	}
	if n := r2AdmformSettingRows(t, s, key); n != 0 {
		t.Fatalf("a no-change save stored %d rows for %s", n, key)
	}
	if n := r2AdmformAuditCount(t, s, "app_setting"); n != 0 {
		t.Fatalf("a no-change save wrote %d audit rows", n)
	}
}

// ADM-14: a notification rule saved unchanged writes no audit row.
func TestR2AdmformNotificationRuleNoChangeNoAudit(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _, _ := seedRequestActors(t, s)
	rule, err := s.NotificationSetting(ctx, "request_urgent")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetNotificationSetting(ctx, actor, rule); err != nil {
		t.Fatal(err)
	}
	if n := r2AdmformAuditCount(t, s, "notification_setting"); n != 0 {
		t.Fatalf("an unchanged rule save wrote %d audit rows", n)
	}
	// Positive control: an unknown event is still refused.
	rule.Event = "no_such_event"
	if err := s.SetNotificationSetting(ctx, actor, rule); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown event = %v, want ErrNotFound", err)
	}
}

// ADM-14: a notification rule edit records what the rule was and became.
func TestR2AdmformNotificationRuleAuditHasBeforeAfter(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	// The Admin makes the edit: only the Admin may change the Cc (R3-1).
	_, actor, _ := seedRequestActors(t, s)
	rule, err := s.NotificationSetting(ctx, "request_urgent")
	if err != nil {
		t.Fatal(err)
	}
	edited := rule
	edited.EmailEnabled = !rule.EmailEnabled
	edited.CcRecipients = "boss@example.test"
	if err := s.SetNotificationSetting(ctx, actor, edited); err != nil {
		t.Fatal(err)
	}
	row := r2AdmformLatestAudit(t, s, "notification_setting")
	if row.BeforeJSON == "" || row.AfterJSON == "" {
		t.Fatalf("the rule edit has no before/after: before %q after %q", row.BeforeJSON, row.AfterJSON)
	}
	if strings.Contains(row.BeforeJSON, "boss@example.test") || !strings.Contains(row.AfterJSON, "boss@example.test") {
		t.Fatalf("the Cc change is not recorded: before %s after %s", row.BeforeJSON, row.AfterJSON)
	}
	if strings.Contains(row.AfterJSON, "subject_template") {
		t.Fatalf("an unchanged field is in the audit: %s", row.AfterJSON)
	}
}
