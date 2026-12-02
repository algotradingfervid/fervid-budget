package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// budget5Month is the month n months from this one, in the app's local time.
func budget5Month(n int) string {
	now := time.Now()
	return time.Date(now.Year(), now.Month()+time.Month(n), 1, 0, 0, 0, 0, time.Local).Format("2006-01")
}

// budget5Count counts the rows query finds.
func budget5Count(t *testing.T, s *appTestServer, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ADM-01: pressing Save on an untouched budgets screen writes no audit row
// and no budget. Typing an amount still saves. (The month is created first:
// a save never makes one.)
func TestBudget5UntouchedBudgetsSaveOpensNoPlan(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Untouched")
	_, other := s.seedHead("Other")
	s.loginAdmin()
	month := budget5Month(4)
	_ = admin
	draftPlanHeads(t, s, month, headID, other)
	mustContain(t, "budgets screen", s.get("/budgets?month="+month), fmt.Sprintf(`name="budget_%d"`, headID))

	audits := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log`)
	form := url.Values{"month": {month}, fmt.Sprintf("budget_%d", headID): {"₹0.00"}, fmt.Sprintf("budget_%d", other): {"₹0.00"}}
	requireStatus(t, s.postForm("/budgets", form), http.StatusSeeOther)
	if n := budget5Count(t, s, `SELECT COALESCE(SUM(amount),0) FROM budgets WHERE month=?`, month); n != 0 {
		t.Errorf("untouched save wrote %d paise of budget, want 0", n)
	}
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log`); n != audits {
		t.Errorf("untouched save wrote %d audit rows, want 0", n-audits)
	}

	// Positive control: an amount typed in is saved.
	form.Set(fmt.Sprintf("budget_%d", headID), "1,500.00")
	requireStatus(t, s.postForm("/budgets", form), http.StatusSeeOther)
	if n := budget5Count(t, s, `SELECT amount FROM budgets WHERE head_id=? AND month=?`, headID, month); n != 150000 {
		t.Errorf("saved budget = %d, want 150000", n)
	}
}

// ADM-02: on the budgets screen a retired head's budget in a future month
// can be released to ₹0 (with JavaScript off: a checkbox posts the zero). In
// a past month it stays history, not editable. (This month: decision 18,
// TestFix2BudRetiredHeadCurrentMonthRelease.)
func TestBudget5RetiredHeadFutureBudgetReleasedOnBudgetsScreen(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Retiring")
	future, current := budget5Month(1), budget5Month(-1)
	for _, m := range []string{future, current} {
		if err := draftSetBudget(s.st, s.ctx, admin, headID, m, 129000000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.st.DB().Exec(`UPDATE heads SET active=0 WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	release := fmt.Sprintf(`type="checkbox" name="budget_%d" value="0"`, headID)

	page := s.get("/budgets?month=" + current)
	mustContain(t, "current month", page, "Retired: kept for history, not editable.")
	mustNotContain(t, "current month", page, release)
	resp := s.postForm("/budgets", url.Values{"month": {current}, fmt.Sprintf("budget_%d", headID): {"0"}})
	mustContain(t, "current month refusal", responseBody(t, resp), "Operations Retiring / Rent Retiring is inactive. Reactivate it before changing its budget.")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("zeroing the current month = %d, want 400", resp.StatusCode)
	}

	page = s.get("/budgets?month=" + future)
	mustContain(t, "future month", page, release, "Release this budget (set to ₹0)")

	// A raise is still refused, on the same screen.
	resp = s.postForm("/budgets", url.Values{"month": {future}, fmt.Sprintf("budget_%d", headID): {"5.00"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("raising a retired head's future budget = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "future raise refusal", responseBody(t, resp), "is inactive. Reactivate it before changing its budget.")

	requireStatus(t, s.postForm("/budgets", url.Values{"month": {future}, fmt.Sprintf("budget_%d", headID): {"0"}}), http.StatusSeeOther)
	if n := budget5Count(t, s, `SELECT amount FROM budgets WHERE head_id=? AND month=?`, headID, future); n != 0 {
		t.Errorf("future budget after release = %d, want 0", n)
	}
	// Released, there is nothing left to release.
	mustNotContain(t, "released month", s.get("/budgets?month="+future), release)
}

// R5-10: when a save with a release ticked is refused because of another row,
// the screen is drawn again with the retired head's stored budget in its
// disabled box (not the ₹0 that was posted), and the release still ticked.
func TestBudget5RefusedSaveRedrawsTheRetiredHeadsStoredBudget(t *testing.T) {
	s := newAppTestServer(t)
	admin, retired := s.seedHead("Released")
	_, other := s.seedHead("Blocked")
	future := budget5Month(1)
	for _, h := range []int64{retired, other} {
		if err := draftSetBudget(s.st, s.ctx, admin, h, future, 129000000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.st.DB().Exec(`UPDATE heads SET active=0`); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	// Releasing one retired head while raising the other is refused whole.
	resp := s.postForm("/budgets", url.Values{"month": {future},
		fmt.Sprintf("budget_%d", retired): {"0"}, fmt.Sprintf("budget_%d", other): {"5.00"}})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("refused save = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refused redraw", body, "Operations Blocked / Rent Blocked is inactive. Reactivate it before changing its budget.",
		fmt.Sprintf(`id="budget_%d" name="budget_%d"`, retired, retired),
		fmt.Sprintf(`type="checkbox" name="budget_%d" value="0" aria-label="Release Operations Released / Rent Released: set its budget to ₹0" checked>`, retired))
	box := body[strings.Index(body, fmt.Sprintf(`id="budget_%d"`, retired)):]
	box = box[:strings.Index(box, ">")]
	if !strings.Contains(box, `value="₹12,90,000.00"`) {
		t.Errorf("the retired head's disabled box = %s, want its stored ₹12,90,000.00", box)
	}
	if n := budget5Count(t, s, `SELECT amount FROM budgets WHERE head_id=? AND month=?`, retired, future); n != 129000000 {
		t.Errorf("the refused save changed the budget to %d", n)
	}
}

// ADM-02: the confirmation for retiring a head or a project says its
// budgets in future months stay, and how to release them.
func TestBudget5RetireConfirmationMentionsFutureBudgets(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Future")
	requester := s.seedRequester("budget5.req@example.test", "Budget Five Requester", "BudgetFivePass12345")
	s.seedPendingRequest(955, requester.ID, admin.ID, headID, 120000)
	for m, amount := range map[string]int64{budget5Month(0): 100000, budget5Month(1): 129000000, budget5Month(2): 1000000} {
		if err := draftSetBudget(s.st, s.ctx, admin, headID, m, amount); err != nil {
			t.Fatal(err)
		}
	}
	draftPublishAllApp(t, s)
	s.loginAdmin()
	projectID := projectOf(t, s, headID)
	months := budget5Month(1) + " ₹12,90,000.00; " + budget5Month(2) + " ₹10,000.00."
	want := "It also has budgets in 2 future months, ₹13,00,000.00 in all: " + months +
		" They stay in those months&#39; totals until you release them: set each to ₹0 on the Budgets screen."
	headForm := url.Values{"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectID)}, "name": {"Rent Future"}, "due_day": {"5"}, "sort_order": {"1"}}
	mustContain(t, "head confirmation", responseBody(t, s.postForm("/heads", headForm)), want)
	projectForm := url.Values{"id": {fmt.Sprint(projectID)}, "name": {"Operations Future"}, "sort_order": {"1"}}
	mustContain(t, "project confirmation", responseBody(t, s.postForm("/projects", projectForm)),
		"Its heads also have budgets in 2 future months, ₹13,00,000.00 in all: "+months)

	// A locked future month is left out of the list and the total, and named
	// apart: its budget cannot be released until the month is unlocked.
	if err := s.st.LockMonth(s.ctx, admin, budget5Month(2), "Frozen"); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "head confirmation with a locked month", responseBody(t, s.postForm("/heads", headForm)),
		"It also has a budget in 1 future month, ₹12,90,000.00 in all: "+budget5Month(1)+" ₹12,90,000.00. "+
			"1 locked future month also holds a budget; a locked month can&#39;t be changed until it is unlocked.")

	// Positive control: a head with no future budget says nothing about one.
	_, quiet := s.seedHead("NoFuture")
	s.seedPendingRequest(956, requester.ID, admin.ID, quiet, 120000)
	quietForm := url.Values{"id": {fmt.Sprint(quiet)}, "project_id": {fmt.Sprint(projectOf(t, s, quiet))}, "name": {"Rent NoFuture"}, "due_day": {"5"}, "sort_order": {"1"}}
	body := responseBody(t, s.postForm("/heads", quietForm))
	mustContain(t, "quiet confirmation", body, requestNumber(956))
	mustNotContain(t, "quiet confirmation", body, "future months")
}

// R5-10: a head with budgets in future months asks before retiring even
// when no request is open against it, and confirming retires it. A head with
// neither, or with a budget only in this month, retires without a question.
func TestBudget5HeadWithOnlyFutureBudgetsAsksBeforeRetiring(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Planned")
	if err := draftSetBudget(s.st, s.ctx, admin, headID, budget5Month(2), 129000000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s) // a Draft's budget does not stay in any live total
	s.loginAdmin()
	form := url.Values{"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectOf(t, s, headID))}, "name": {"Rent Planned"}, "due_day": {"5"}, "sort_order": {"1"}}
	resp := s.postForm("/heads", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retiring a head with a future budget = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "head confirmation", body, "Deactivate Rent Planned?",
		"This head has a budget in 1 future month, ₹12,90,000.00 in all: "+budget5Month(2)+" ₹12,90,000.00.",
		"It stays in that month&#39;s total until you release it: set it to ₹0 on the Budgets screen.",
		"I understand this budget stays until I release it", `name="confirm"`, `action="/heads"`)
	mustNotContain(t, "head confirmation", body, "unfinished request")
	if !s.headActive(headID) {
		t.Fatal("the head was retired before anyone confirmed")
	}
	confirmed := cloneForm(form)
	confirmed.Set("confirm", "on")
	requireStatus(t, s.postForm("/heads", confirmed), http.StatusSeeOther)
	if s.headActive(headID) {
		t.Fatal("the confirmed retirement did not save")
	}

	// Positive controls: no future budget, no question.
	_, quiet := s.seedHead("Quiet")
	requireStatus(t, s.postForm("/heads", url.Values{"id": {fmt.Sprint(quiet)}, "project_id": {fmt.Sprint(projectOf(t, s, quiet))},
		"name": {"Rent Quiet"}, "due_day": {"5"}, "sort_order": {"1"}}), http.StatusSeeOther)
	if s.headActive(quiet) {
		t.Error("a head with nothing open and no future budget should retire without a question")
	}
	_, current := s.seedHead("Current")
	if err := draftSetBudget(s.st, s.ctx, admin, current, budget5Month(0), 50000); err != nil {
		t.Fatal(err)
	}
	// Published: a draft's budget asks first (c-L05).
	draftPublishAllApp(t, s)
	requireStatus(t, s.postForm("/heads", url.Values{"id": {fmt.Sprint(current)}, "project_id": {fmt.Sprint(projectOf(t, s, current))},
		"name": {"Rent Current"}, "due_day": {"5"}, "sort_order": {"1"}}), http.StatusSeeOther)
	if s.headActive(current) {
		t.Error("a budget in this month is history: the head should retire without a question")
	}
}

// R5-10: a project whose heads have budgets in future months asks before
// retiring even when no request is open against it. A project with neither
// retires without a question.
func TestBudget5ProjectWithOnlyFutureBudgetsAsksBeforeRetiring(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Expansion")
	if err := draftSetBudget(s.st, s.ctx, admin, headID, budget5Month(1), 1000000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s) // a Draft's budget does not stay in any live total
	s.loginAdmin()
	projectID := projectOf(t, s, headID)
	form := url.Values{"id": {fmt.Sprint(projectID)}, "name": {"Operations Expansion"}, "sort_order": {"1"}}
	resp := s.postForm("/projects", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retiring a project with a future budget = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "project confirmation", body, "Deactivate Operations Expansion?",
		"This project&#39;s heads have a budget in 1 future month, ₹10,000.00 in all: "+budget5Month(1)+" ₹10,000.00.",
		"I understand this budget stays until I release it", `action="/projects"`)
	if !budget5ProjectActive(t, s, projectID) {
		t.Fatal("the project was retired before anyone confirmed")
	}
	confirmed := cloneForm(form)
	confirmed.Set("confirm", "on")
	requireStatus(t, s.postForm("/projects", confirmed), http.StatusSeeOther)
	if budget5ProjectActive(t, s, projectID) {
		t.Fatal("the confirmed retirement did not save")
	}

	// Positive control: a project with nothing open and no future budget.
	_, quiet := s.seedHead("Dormant")
	quietProject := projectOf(t, s, quiet)
	requireStatus(t, s.postForm("/projects", url.Values{"id": {fmt.Sprint(quietProject)}, "name": {"Operations Dormant"}, "sort_order": {"1"}}), http.StatusSeeOther)
	if budget5ProjectActive(t, s, quietProject) {
		t.Error("a project with nothing open and no future budget should retire without a question")
	}
}

// budget5ProjectActive reports whether the project is active.
func budget5ProjectActive(t *testing.T, s *appTestServer, id int64) bool {
	t.Helper()
	return budget5Count(t, s, `SELECT active FROM projects WHERE id=?`, id) == 1
}
