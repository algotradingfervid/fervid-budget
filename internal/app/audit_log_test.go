package app

import (
	"fmt"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// floodAudit writes one old "Created project Facilities" row and then n newer
// failed-login rows, so the old row sits beyond any fixed-size window.
func floodAudit(t *testing.T, s *appTestServer, n int) {
	t.Helper()
	if err := s.st.RecordAudit(s.ctx, store.AuditInput{ActorName: "Test Admin", Action: "create", EntityType: "project", Summary: "Created project Facilities"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`UPDATE audit_log SET created_at='2026-01-15 06:30:00' WHERE summary='Created project Facilities'`); err != nil {
		t.Fatal(err)
	}
	tx, err := s.st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if _, err := tx.Exec(`INSERT INTO audit_log(actor_name,action,entity_type,summary) VALUES('Flood Bot','login_failed','user',?)`, fmt.Sprintf("Failed login attempt %04d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// The audit log's filters search the whole log, not just recent rows, and the
// results are paged with a visible total so nothing is silently cut off.
func TestAuditLogFiltersEveryRowAndPages(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	floodAudit(t, s, 1100)

	// Action and actor reach a row older than any 1000-row window.
	for _, path := range []string{"/audit?action=create", "/audit?actor=test+admin&action=create"} {
		body := s.get(path)
		if !strings.Contains(body, "Created project Facilities") {
			t.Fatalf("%s cannot reach the old create row", path)
		}
	}

	// The unfiltered view says what it is not showing and offers the next page.
	first := s.get("/audit")
	if got := strings.Count(first, "Failed login attempt"); got != auditPageSize {
		t.Fatalf("first page rows = %d, want %d", got, auditPageSize)
	}
	total := 1100 + 2 // the flood, the Facilities row, and the admin's login
	if !strings.Contains(first, fmt.Sprintf("of %d", total)) {
		t.Fatalf("first page does not say how many rows there are (want \"of %d\")", total)
	}
	if !strings.Contains(first, fmt.Sprintf("offset=%d", auditPageSize)) || !strings.Contains(first, "Older") {
		t.Fatal("first page offers no way to the older rows")
	}
	// Walking the pages reaches every row, the oldest included.
	last := s.get(fmt.Sprintf("/audit?offset=%d", (total-1)/auditPageSize*auditPageSize))
	if !strings.Contains(last, "Created project Facilities") {
		t.Fatal("the last page does not carry the oldest row")
	}
	if !strings.Contains(last, "Newer") {
		t.Fatal("the last page offers no way back")
	}
	// An offset past the end — a stale or hand-edited URL — lands on that same
	// last page, not on "Showing 0 of N" with a Newer link to another empty
	// page.
	past := s.get("/audit?offset=5000")
	lastOffset := (total - 1) / auditPageSize * auditPageSize
	if !strings.Contains(past, "Created project Facilities") ||
		!strings.Contains(past, fmt.Sprintf("Showing %d–%d of %d", lastOffset+1, total, total)) {
		t.Fatalf("an offset past the end does not land on the last page (want rows %d–%d of %d)", lastOffset+1, total, total)
	}
	if strings.Contains(past, "Showing 0 of") {
		t.Fatal("an offset past the end still shows an empty page")
	}

	// Page links keep every filter, so a page boundary never widens the set.
	filtered := s.get("/audit?action=login_failed&actor=flood&from=2020-01-01&to=2100-12-31")
	for _, want := range []string{"action=login_failed", "actor=flood", "from=2020-01-01", "to=2100-12-31"} {
		if !strings.Contains(filtered, want+"&amp;offset=") && !strings.Contains(filtered, want+"&amp;") {
			t.Errorf("page link drops %s", want)
		}
	}
}

// A scoped reader's log is paged in SQL like everyone else's, so an offset
// past the end lands on their last page with rows, and a request row they may
// not see neither shows nor counts.
func TestScopedAuditReaderClampsAnOffsetPastTheEnd(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Scoped paging")
	reqID := s.seedApprovedRequest(1, admin.ID, admin.ID, headID, 100000)
	if err := s.st.RecordAudit(s.ctx, store.AuditInput{ActorName: "Test Admin", Action: "approve", EntityType: "payment_request",
		EntityID: &reqID, Summary: "HIDDEN-REQUEST-ROW"}); err != nil {
		t.Fatal(err)
	}
	floodAudit(t, s, 2*auditPageSize+48)
	s.seedProbeUser("pager@example.test", "Pager", "PagerPass123", "own-audit",
		[]store.Grant{{Resource: "audit", Action: "view"}, {Resource: "request", Action: "view"}},
		[]store.ScopeGrant{{Resource: "request", Scope: "own"}})
	s.login("pager@example.test", "PagerPass123")
	// Every row but the hidden request row.
	whole, err := s.st.AuditPage(s.ctx, store.AuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	total := whole.Total - 1
	if total <= 2*auditPageSize || total > 3*auditPageSize {
		t.Fatalf("fixture is wrong: %d visible rows do not end on a third page", total)
	}
	lastPage := fmt.Sprintf("Showing %d–%d of %d", 2*auditPageSize+1, total, total)
	for _, offset := range []int{9000, total} {
		body := s.get(fmt.Sprintf("/audit?offset=%d", offset))
		if !strings.Contains(body, lastPage) || !strings.Contains(body, "Created project Facilities") {
			t.Fatalf("offset %d does not land on the last page (want %q)", offset, lastPage)
		}
		if strings.Contains(body, "HIDDEN-REQUEST-ROW") {
			t.Fatal("a request outside the reader's scope shows in the audit log")
		}
	}
	if body := s.get("/audit?offset=-5"); !strings.Contains(body, fmt.Sprintf("Showing 1–%d of %d", auditPageSize, total)) {
		t.Fatal("a negative offset does not show the first page")
	}
}

func TestAuditLogFiltersByDate(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	floodAudit(t, s, 3)

	form := s.get("/audit")
	for _, want := range []string{`type="date" name="from"`, `type="date" name="to"`} {
		if !strings.Contains(form, want) {
			t.Fatalf("the filter form has no %s control", want)
		}
	}

	// Timestamps are stored in UTC and shown in local time, so the day bounds
	// are local days: pick the day the Facilities row falls on locally.
	day := s.get("/audit?from=" + facilitiesLocalDay(t, s) + "&to=" + facilitiesLocalDay(t, s))
	if !strings.Contains(day, "Created project Facilities") || strings.Contains(day, "Failed login attempt") {
		t.Fatal("a one-day range does not select exactly that day's rows")
	}
	if !strings.Contains(day, `value="`+facilitiesLocalDay(t, s)+`"`) {
		t.Fatal("the chosen dates are not kept in the form")
	}
	after := s.get("/audit?from=2026-02-01")
	if strings.Contains(after, "Created project Facilities") || !strings.Contains(after, "Failed login attempt") {
		t.Fatal("from= does not exclude earlier rows")
	}
	before := s.get("/audit?to=2026-01-31")
	if !strings.Contains(before, "Created project Facilities") || strings.Contains(before, "Failed login attempt") {
		t.Fatal("to= does not exclude later rows")
	}
}

func facilitiesLocalDay(t *testing.T, s *appTestServer) string {
	t.Helper()
	entries, err := s.st.Audit(s.ctx, "project", 0, 1)
	if err != nil || len(entries) != 1 {
		t.Fatalf("Facilities row: %v %v", entries, err)
	}
	return entries[0].CreatedAt.Local().Format("2006-01-02")
}
