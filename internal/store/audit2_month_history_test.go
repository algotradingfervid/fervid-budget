package store

import (
	"strings"
	"testing"
)

// audit2Row writes one audit row for entity type and id.
func audit2Row(t *testing.T, s *Store, entity string, id int64, summary string) {
	t.Helper()
	if _, err := s.DB().Exec(`INSERT INTO audit_log(actor_name,action,entity_type,entity_id,summary) VALUES('Rhea','update',?,?,?)`, entity, id, summary); err != nil {
		t.Fatal(err)
	}
}

// AUDIT2: one month's history (/audit?entity=budget_month&id=YYYYMM) lists
// that month's plan rows and its lock and unlock rows, and nothing of
// another month or another record that shares the number.
func TestAudit2MonthHistoryIncludesLockRows(t *testing.T) {
	s := newTestStore(t)
	audit2Row(t, s, "budget_month", 202611, "plan")
	audit2Row(t, s, "month_lock", 202611, "lock")
	audit2Row(t, s, "month_lock", 202610, "other month lock")
	audit2Row(t, s, "budget_month", 202610, "other month plan")
	audit2Row(t, s, "vendor", 202611, "vendor with the same id")
	got := r4PerfqAuditSummaries(t, s, AuditQuery{EntityType: "budget_month", EntityID: 202611})
	if got != "lock,plan" {
		t.Fatalf("November's history lists %q, want lock,plan", got)
	}
	page, err := s.AuditPage(t.Context(), AuditQuery{EntityType: "budget_month", EntityID: 202611})
	if err != nil || page.Total != 2 {
		t.Fatalf("November's history counts %d (%v), want 2", page.Total, err)
	}
	// The month_lock filter on its own still lists only lock rows.
	if got := r4PerfqAuditSummaries(t, s, AuditQuery{EntityType: "month_lock", EntityID: 202611}); got != "lock" {
		t.Fatalf("November's lock rows are %q, want lock", got)
	}
}

// AUDIT2: the month history reads that month's rows of both types through
// idx_audit_entity_id_created and never scans the log. It sorts the few rows
// one month has.
func TestAudit2MonthHistorySeeksTheEntityIDIndex(t *testing.T) {
	s := newTestStore(t)
	cond, args := auditWhere(AuditQuery{EntityType: "budget_month", EntityID: 202611}, true)
	for _, query := range []string{
		`SELECT COUNT(*) FROM audit_log WHERE ` + cond,
		auditSelectSQL + ` WHERE ` + cond + ` ORDER BY created_at DESC, id DESC LIMIT 100 OFFSET 0`,
	} {
		plan := strings.Join(vendQueryPlan(t, s, query, args...), "\n")
		if !strings.Contains(plan, "idx_audit_entity_id_created (entity_type=? AND entity_id=?)") || strings.Contains(plan, "SCAN audit_log") {
			t.Errorf("%s\nreads more of the log than one month's rows:\n%s", query, plan)
		}
	}
}
