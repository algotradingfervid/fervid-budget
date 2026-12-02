package app

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var plannerDraftMonth = regexp.MustCompile(`"draft":\{"month":"([0-9-]+)"`)

// suggestedMonth is the month "Create budget" (/budgets/new) suggests, the
// default the monthly plans screen links to.
func suggestedMonth(t *testing.T, s *appTestServer) string {
	t.Helper()
	page := s.get("/budgets/new")
	m := plannerDraftMonth.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no draft month on /budgets/new: %s", firstLines(page))
	}
	return m[1]
}

// ADM-03 / R1-12: locking a far-off month neither creates a plan for it nor
// moves the month the "new month" form suggests, and unlocking a month that
// is not locked is refused.
func TestR1MonthLockDoesNotMoveTheSuggestedMonth(t *testing.T) {
	s := newAppTestServer(t)
	s.seedHead("Lock suggestion")
	s.loginAdmin()
	before := suggestedMonth(t, s)

	requireStatus(t, s.postForm("/months/2031-05/lock", url.Values{"reason": {"Freeze"}}), http.StatusSeeOther)
	if got := suggestedMonth(t, s); got != before {
		t.Fatalf("locking 2031-05 moved the suggested month from %s to %s", before, got)
	}
	if !strings.Contains(s.get("/months"), "2031-05") {
		t.Fatal("the locked month is not listed, so it could not be found to unlock")
	}
	var plans int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM budget_months WHERE month='2031-05'`).Scan(&plans); err != nil || plans != 0 {
		t.Fatalf("locking created %d month plans (%v)", plans, err)
	}

	// Unlocking it is allowed; unlocking it again, or a month never locked, is not.
	requireStatus(t, s.postForm("/months/2031-05/unlock", url.Values{"reason": {"Lifted"}}), http.StatusSeeOther)
	requireLockRefusal(t, s.postForm("/months/2031-05/unlock", url.Values{"reason": {"Again"}}), "2031-05", "not-locked")
	requireLockRefusal(t, s.postForm("/months/2031-06/unlock", url.Values{"reason": {"Never locked"}}), "2031-06", "not-locked")
	if got := suggestedMonth(t, s); got != before {
		t.Fatalf("suggested month %s after unlock, want %s", got, before)
	}
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM budget_months WHERE month IN ('2031-05','2031-06')`).Scan(&plans); err != nil || plans != 0 {
		t.Fatalf("unlocking created %d month plans (%v)", plans, err)
	}
}

// requireLockRefusal checks that a refused lock or unlock goes back to the
// month's grid carrying the refusal's code, rather than to a bare error page.
func requireLockRefusal(t *testing.T, resp *http.Response, month, code string) {
	t.Helper()
	requireStatus(t, resp, http.StatusSeeOther)
	if want := "/grid?month=" + month + "&lock_error=" + code; resp.Header.Get("Location") != want {
		t.Fatalf("refusal redirect %q, want %q", resp.Header.Get("Location"), want)
	}
}

// A refused unlock (month not locked) and a lock or unlock with no reason go
// back to the grid, which says why; the lock state does not change.
func TestR1MonthLockRefusalsReturnToTheGridWithAMessage(t *testing.T) {
	s := newAppTestServer(t)
	s.seedHead("Lock refusal")
	s.loginAdmin()

	requireLockRefusal(t, s.postForm("/months/2031-06/unlock", url.Values{"reason": {"Never locked"}}), "2031-06", "not-locked")
	if page := s.get("/grid?month=2031-06&lock_error=not-locked"); !strings.Contains(page, "2031-06 is not locked, so there is nothing to unlock.") {
		t.Fatalf("grid does not explain the refused unlock: %s", firstLines(page))
	}

	requireLockRefusal(t, s.postForm("/months/2031-06/lock", url.Values{"reason": {"  "}}), "2031-06", "reason")
	if page := s.get("/grid?month=2031-06&lock_error=reason"); !strings.Contains(page, "Give a reason to lock or unlock 2031-06.") {
		t.Fatalf("grid does not ask for the missing reason: %s", firstLines(page))
	}
	if locked, err := s.st.MonthIsLocked(s.ctx, "2031-06"); err != nil || locked {
		t.Fatalf("a lock with no reason was applied (%v)", err)
	}

	// Positive control: with a reason the lock applies, and an unlock with no
	// reason is refused the same way and leaves it locked.
	requireStatus(t, s.postForm("/months/2031-06/lock", url.Values{"reason": {"Freeze"}}), http.StatusSeeOther)
	requireLockRefusal(t, s.postForm("/months/2031-06/unlock", url.Values{"reason": {""}}), "2031-06", "reason")
	if locked, err := s.st.MonthIsLocked(s.ctx, "2031-06"); err != nil || !locked {
		t.Fatalf("an unlock with no reason was applied (%v)", err)
	}

	// An unknown code shows nothing; the grid itself still loads.
	if page := s.get("/grid?month=2031-06&lock_error=%3Cb%3Ex"); strings.Contains(page, "<b>x") || strings.Contains(page, "nothing to unlock") {
		t.Fatal("an unknown lock_error code reached the page")
	}
}

// A month listed only because it is locked says so on /months, and is not
// offered as a budget to copy from.
func TestR1MonthLockOnlyMonthIsLabelledAndNotACopySource(t *testing.T) {
	s := newAppTestServer(t)
	admin, head := s.seedHead("Lock only label")
	if err := draftSetBudget(s.st, s.ctx, admin, head, "2026-06", 150000); err != nil {
		t.Fatal(err)
	}
	if err := s.st.LockMonth(s.ctx, admin, "2031-05", "Freeze"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()

	page := s.get("/months")
	row := page[strings.Index(page, "<strong>2031-05</strong>"):]
	row = row[:strings.Index(row, "</tr>")]
	if !strings.Contains(row, "Locked only") || strings.Contains(row, "Imported history") || strings.Contains(row, "Manual") {
		t.Fatalf("lock-only row: %s", row)
	}
	planned := page[strings.Index(page, "<strong>2026-06</strong>"):]
	if planned = planned[:strings.Index(planned, "</tr>")]; strings.Contains(planned, "Locked only") {
		t.Fatalf("a planned month is labelled lock-only: %s", planned)
	}

	planner := s.get("/budgets/new")
	if strings.Contains(planner, `{"month":"2031-05"`) {
		t.Fatal("the lock-only month is offered as a copy source")
	}
	if !strings.Contains(planner, `{"month":"2026-06"`) {
		t.Fatal("positive control: the planned month is not offered as a copy source")
	}
}
