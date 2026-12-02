package app

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"fervidbudget/internal/money"
)

// r2AdmformSeedHeadBudgets gives heads heads under one project a budget of
// ₹100 each in month, and returns the project id.
func r2AdmformSeedHeadBudgets(t *testing.T, s *appTestServer, heads int, month string) int64 {
	t.Helper()
	admin := s.admin()
	projectID, err := s.st.UpsertProject(s.ctx, 0, "Paged Project", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	for i := range heads {
		headID, err := s.st.UpsertHead(s.ctx, 0, projectID, fmt.Sprintf("Head %03d", i), "5", true, i)
		if err != nil {
			t.Fatal(err)
		}
		if err := draftSetBudget(s.st, s.ctx, admin, headID, month, 10000); err != nil {
			t.Fatal(err)
		}
	}
	draftPublishAllApp(t, s)
	return projectID
}

// PERF-11: /reports/heads shows one page of rows and links to the next,
// while the totals still cover every row.
func TestR2AdmformReportHeadsIsPaged(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	const heads = reportPageSize + 30
	r2AdmformSeedHeadBudgets(t, s, heads, "2026-03")

	body := s.get("/reports/heads?from=2026-03&to=2026-03")
	if n := strings.Count(body, `<td data-label="Head">`); n != reportPageSize {
		t.Fatalf("the first page shows %d rows, want %d", n, reportPageSize)
	}
	if !strings.Contains(body, fmt.Sprintf("Showing 1–%d of %d rows", reportPageSize, heads)) {
		t.Fatal("the page does not say how many rows it shows")
	}
	total := money.FormatShort(int64(heads) * 10000)
	if !strings.Contains(body, total) {
		t.Fatalf("the totals do not cover every row: want %s on the page", total)
	}
	next := fmt.Sprintf(`href="/reports/heads?from=2026-03&amp;offset=%d&amp;to=2026-03"`, reportPageSize)
	if !strings.Contains(body, next) {
		t.Fatalf("no Next link to %s", next)
	}

	body = s.get(fmt.Sprintf("/reports/heads?from=2026-03&to=2026-03&offset=%d", reportPageSize))
	if n := strings.Count(body, `<td data-label="Head">`); n != heads-reportPageSize {
		t.Fatalf("the second page shows %d rows, want %d", n, heads-reportPageSize)
	}
	if !strings.Contains(body, "Head 229") || strings.Contains(body, ">Head 000<") {
		t.Fatal("the second page does not hold the remaining rows")
	}
	if !strings.Contains(body, `href="/reports/heads?from=2026-03&amp;offset=0&amp;to=2026-03"`) || !strings.Contains(body, total) {
		t.Fatal("the second page lacks the Previous link or the full totals")
	}
	// Review: the links back from the detail behind a row return to this page,
	// not the first one.
	if !strings.Contains(body, "back=%2Freports%2Fheads%3Ffrom%3D2026-03%26offset%3D200%26to%3D2026-03") {
		t.Fatal("the drill-down links do not carry the current page back")
	}
	if strings.Contains(body, "offset=200&amp;offset") || strings.Contains(body, "offset%3D200%26offset") {
		t.Fatal("a paging link repeats the offset")
	}
}

// Positive control: a short report shows every row and no paging links.
func TestR2AdmformShortReportIsNotPaged(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	r2AdmformSeedHeadBudgets(t, s, 3, "2026-03")
	body := s.get("/reports/heads?from=2026-03&to=2026-03")
	if n := strings.Count(body, `<td data-label="Head">`); n != 3 {
		t.Fatalf("a short report shows %d rows, want 3", n)
	}
	if strings.Contains(body, "rows</span>") || strings.Contains(body, "Next →") {
		t.Fatal("a short report shows paging")
	}
}

// PERF-11: the Users screen reads everyone's roles in one go; a user with no
// role at all still renders, with no role pills.
func TestR2AdmformUsersScreenWithARolelessUser(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	u := s.seedRequester("bare@example.test", "Bare User", "BarePass12345")
	if _, err := s.st.DB().Exec(`DELETE FROM user_roles WHERE user_id=?`, u.ID); err != nil {
		t.Fatal(err)
	}
	resp := s.request(http.MethodGet, "/users", nil, "")
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/users = %d", resp.StatusCode)
	}
	row := body[strings.Index(body, "bare@example.test"):]
	row = row[:strings.Index(row, "</tr>")]
	if strings.Contains(row, `class="pill neutral no-dot"`) {
		t.Fatalf("a role-less user shows a role pill: %s", row)
	}
	if !strings.Contains(body, `<span class="pill neutral no-dot">Admin</span>`) {
		t.Fatal("the administrator's role pill is missing")
	}
}
