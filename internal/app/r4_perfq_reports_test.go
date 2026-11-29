package app

import (
	"fmt"
	"strings"
	"testing"
)

// QUA-11 (R4-9): a stale offset past the last report row lands on the start
// of the last page, not on a page holding only the last row.
func TestR4PerfqStaleReportOffsetLandsOnLastPage(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	const heads = reportPageSize + 30
	r2AdmformSeedHeadBudgets(t, s, heads, "2026-03")

	body := s.get("/reports/heads?from=2026-03&to=2026-03&offset=600")
	if n := strings.Count(body, `<td data-label="Head">`); n != heads-reportPageSize {
		t.Fatalf("a stale offset shows %d rows, want the last page's %d", n, heads-reportPageSize)
	}
	if want := fmt.Sprintf("Showing %d–%d of %d rows", reportPageSize+1, heads, heads); !strings.Contains(body, want) {
		t.Fatalf("a stale offset does not say %q", want)
	}
	if !strings.Contains(body, `href="/reports/heads?from=2026-03&amp;offset=0&amp;to=2026-03"`) {
		t.Fatal("the last page's Previous link is not the first page")
	}
}

// QUA-11: a short report reached with a stale offset shows every row, with
// no paging.
func TestR4PerfqStaleOffsetOnShortReportShowsEveryRow(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	r2AdmformSeedHeadBudgets(t, s, 3, "2026-03")
	body := s.get("/reports/heads?from=2026-03&to=2026-03&offset=600")
	if n := strings.Count(body, `<td data-label="Head">`); n != 3 {
		t.Fatalf("a stale offset on a short report shows %d rows, want 3", n)
	}
	if strings.Contains(body, "Showing 3–3") || strings.Contains(body, "← Previous") {
		t.Fatal("a stale offset on a short report still shows a one-row page")
	}
}

// Positive control: an offset inside the rows is kept as asked.
func TestR4PerfqReportOffsetInsideRowsIsKept(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	const heads = reportPageSize + 30
	r2AdmformSeedHeadBudgets(t, s, heads, "2026-03")
	body := s.get("/reports/heads?from=2026-03&to=2026-03&offset=210")
	if n := strings.Count(body, `<td data-label="Head">`); n != heads-210 {
		t.Fatalf("offset 210 shows %d rows, want %d", n, heads-210)
	}
}
