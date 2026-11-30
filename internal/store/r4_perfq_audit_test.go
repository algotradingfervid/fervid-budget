package store

import (
	"strings"
	"testing"
	"time"
)

// R4 PERF-04: the audit filters by entity type and by date seek an index
// instead of reading, or sorting, the whole log. The app runs no ANALYZE, so
// these plans are the plans in production.
func TestR4PerfqAuditFiltersSeekAnIndex(t *testing.T) {
	s := newTestStore(t)
	from := time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local)
	to := from.AddDate(0, 1, 0)
	for name, c := range map[string]struct {
		q    AuditQuery
		want string
	}{
		// The count may read either entity index by its entity_type prefix;
		// the page must read idx_audit_entity_created, or it would sort.
		"entity":       {AuditQuery{EntityType: "payment_request"}, "(entity_type=?)"},
		"date range":   {AuditQuery{From: from, To: to}, "idx_audit_created (created_at>? AND created_at<?)"},
		"entity, date": {AuditQuery{EntityType: "payment_request", From: from, To: to}, "idx_audit_entity_created (entity_type=? AND created_at>? AND created_at<?)"},
	} {
		cond, args := auditWhere(c.q, true)
		for _, query := range []string{
			`SELECT COUNT(*) FROM audit_log WHERE ` + cond,
			`SELECT id FROM audit_log WHERE ` + cond + ` ORDER BY created_at DESC, id DESC LIMIT 100`,
		} {
			r4PerfqRequirePlan(t, s, name, c.want, query, args...)
		}
	}
}

// r4PerfqRequirePlan fails unless query's plan reads want and neither scans
// audit_log nor sorts in a temporary B-tree.
func r4PerfqRequirePlan(t *testing.T, s *Store, name, want, query string, args ...any) {
	t.Helper()
	plan := strings.Join(vendQueryPlan(t, s, query, args...), "\n")
	if !strings.Contains(plan, want) || strings.Contains(plan, "TEMP B-TREE") || strings.Contains(plan, "SCAN audit_log") {
		t.Errorf("%s: %s\nreads more of the log than it needs, want %s:\n%s", name, query, want, plan)
	}
}

// R4 PERF-04 review: one record's history (store.Audit, and AuditPage with an
// EntityID, as the vendor history runs it) reads just that record's rows,
// newest first, through idx_audit_entity_id_created, with or without a page
// window. idx_audit_entity_created alone made SQLite walk the whole entity
// type instead.
func TestR4PerfqAuditHistoryReadsOneRecordsRows(t *testing.T) {
	s := newTestStore(t)
	const want = "idx_audit_entity_id_created (entity_type=? AND entity_id=?)"
	// store.Audit's query, as it builds it.
	r4PerfqRequirePlan(t, s, "Audit", want,
		auditSelectSQL+` WHERE entity_type=? AND entity_id=? ORDER BY created_at DESC, id DESC LIMIT ?`, "payment_request", 42, 50)
	cond, args := auditWhere(AuditQuery{EntityType: "vendor", EntityID: 7}, true)
	r4PerfqRequirePlan(t, s, "AuditPage count", want, `SELECT COUNT(*) FROM audit_log WHERE `+cond, args...)
	page := auditSelectSQL + ` WHERE ` + cond + ` ORDER BY created_at DESC, id DESC`
	r4PerfqRequirePlan(t, s, "AuditPage, no window", want, page, args...)
	r4PerfqRequirePlan(t, s, "AuditPage, window", want, page+` LIMIT ? OFFSET ?`, append(args, 50, 100)...)
	// idx_audit_entity is gone: the new index's prefix serves its lookups.
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_audit_entity'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("idx_audit_entity still exists (%d, %v)", n, err)
	}
}

// r4PerfqAuditRow writes an audit row with created_at spelled as given.
func r4PerfqAuditRow(t *testing.T, s *Store, summary, createdAt string) {
	t.Helper()
	if _, err := s.DB().Exec(`INSERT INTO audit_log(actor_name,action,entity_type,summary,created_at) VALUES('Rhea','update','project',?,?)`, summary, createdAt); err != nil {
		t.Fatal(err)
	}
}

// r4PerfqAuditSummaries lists the summaries AuditPage finds for q.
func r4PerfqAuditSummaries(t *testing.T, s *Store, q AuditQuery) string {
	t.Helper()
	page, err := s.AuditPage(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range page.Entries {
		out = append(out, e.Summary)
	}
	return strings.Join(out, ",")
}

// R4 PERF-04: the raw-column date range keeps the old datetime() answer: a
// row stored in another spelling is rewritten by migration v47 and still
// falls in its day, and the range's ends are where they were.
func TestR4PerfqAuditDateRangeMatchesEverySpelling(t *testing.T) {
	s := newTestStore(t)
	r4PerfqAuditRow(t, s, "before", "2025-01-14 23:59:59")
	r4PerfqAuditRow(t, s, "first", "2025-01-15 00:00:00")
	r4PerfqAuditRow(t, s, "iso", "2025-01-15T06:30:00Z")
	r4PerfqAuditRow(t, s, "offset", "2025-01-15T12:00:00+05:30")
	r4PerfqAuditRow(t, s, "fraction", "2025-01-15 09:00:00.250")
	r4PerfqAuditRow(t, s, "last", "2025-01-15 23:59:59")
	r4PerfqAuditRow(t, s, "after", "2025-01-16 00:00:00")
	r4PerfqAuditRow(t, s, "unreadable", "not a time")
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upAuditFilterIndex(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	q := AuditQuery{From: time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC), To: time.Date(2025, 1, 16, 0, 0, 0, 0, time.UTC), EntityType: "project"}
	if got, want := r4PerfqAuditSummaries(t, s, q), "last,fraction,offset,iso,first"; got != want {
		t.Fatalf("15 Jan lists %q, want %q", got, want)
	}
	var stored string
	if err := s.DB().QueryRow(`SELECT created_at FROM audit_log WHERE summary='unreadable'`).Scan(&stored); err != nil || stored != "not a time" {
		t.Fatalf("an unreadable created_at became %q, %v; want it kept", stored, err)
	}
	if _, err := s.DB().Exec(`DELETE FROM audit_log WHERE summary='unreadable'`); err != nil {
		t.Fatal(err)
	}
	// Positive control: no range lists every row.
	if got := r4PerfqAuditSummaries(t, s, AuditQuery{EntityType: "project"}); strings.Count(got, ",") != 6 {
		t.Fatalf("no range lists %q, want all seven rows", got)
	}
}
