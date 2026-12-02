package app

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// monthsDraftWithZeroHead saves month as a Draft with the existing head at
// ₹100 and the new project SRM Chennai / Procurement at ₹0, through the
// planner.
func monthsDraftWithZeroHead(t *testing.T, s *appTestServer, month string, head int64) {
	t.Helper()
	var project int64
	if err := s.st.DB().QueryRow(`SELECT project_id FROM heads WHERE id=?`, head).Scan(&project); err != nil {
		t.Fatal(err)
	}
	p := store.BudgetPlan{Month: month, Projects: []store.PlanProject{
		{ID: project, Heads: []store.PlanHead{{ID: head, Lines: []store.PlanLine{{Description: "Rent", Amount: 10000}}}}},
		{Name: "SRM Chennai", Heads: []store.PlanHead{{Name: "Procurement", Lines: []store.PlanLine{{Description: "Steel", Amount: 0}}}}},
	}}
	requireStatus(t, s.postForm("/budgets/plan", plannerForm(t, p, "create")), http.StatusSeeOther)
}

// r2c-L02: the Publish sheet lists the new masters that go live, the ₹0 head
// with its ₹0, on the Budgets screen and the planner; after publishing, the
// request form offers the project.
func TestMonthsPublishSheetListsWhatGoesLive(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	monthsDraftWithZeroHead(t, s, "2027-07", head)
	for _, path := range []string{"/budgets?month=2027-07", "/budgets/plan?month=2027-07"} {
		page := s.get(path)
		mustContain(t, path, page, "data-draft-going-live", "Project SRM Chennai", "SRM Chennai / Procurement · ₹0.00", "A head at ₹0 still goes live, as a ₹0 line.")
	}
	requireStatus(t, s.postForm("/months/2027-07/publish", url.Values{"confirm": {"1"}}), http.StatusSeeOther)
	if page := s.get("/requests/new?type=vendor_invoice"); !strings.Contains(page, "SRM Chennai") {
		t.Error("the published ₹0 project is not offered for requests")
	}
}

// r2c-L03: a budget editor renames a draft-only project from the Projects
// screen; the draft's own Budgets sheet then shows the new name.
func TestMonthsDraftProjectRenamedOnProjectsScreen(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	draftMNewMasters(t, s, "2027-03")
	var pid int64
	var order int
	if err := s.st.DB().QueryRow(`SELECT id, sort_order FROM projects WHERE name='SRM Chennai'`).Scan(&pid, &order); err != nil {
		t.Fatal(err)
	}
	page := s.get("/projects")
	mustContain(t, "projects", page, `<form id="project-`+strconv.FormatInt(pid, 10)+`"`, "Save name", "Only in the draft March 2027")
	projects, err := s.st.ListProjects(s.ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var revision string
	for _, p := range projects {
		if p.ID == pid {
			revision = p.Revision
		}
	}
	resp := s.postForm("/projects", url.Values{"id": {strconv.FormatInt(pid, 10)}, "revision": {revision}, "name": {"SRM Chennai Phase 1"}, "sort_order": {strconv.Itoa(order)}})
	requireStatus(t, resp, http.StatusSeeOther)
	mustContain(t, "draft budgets", s.get("/budgets?month=2027-03"), "SRM Chennai Phase 1")
	mustContain(t, "projects after", s.get("/projects"), "SRM Chennai Phase 1", "Only in the draft March 2027")
}

// r2c-U1 + r2c-L06 through the screens: Delete draft goes through when the
// moved-aside name is taken, and the head's audit history names its project
// by its own name.
func TestMonthsDeleteDraftCollisionAndAuditName(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	var next int64
	if err := s.st.DB().QueryRow(`SELECT COALESCE(MAX(id),0)+2 FROM projects`).Scan(&next); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.UpsertProject(s.ctx, 0, "SRM Chennai (removed "+strconv.FormatInt(next, 10)+")", true, 5); err != nil {
		t.Fatal(err)
	}
	draftMNewMasters(t, s, "2027-04")
	var hid int64
	if err := s.st.DB().QueryRow(`SELECT id FROM heads WHERE name='Procurement'`).Scan(&hid); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, s.postForm("/months/2027-04/delete-draft", url.Values{"confirm": {"1"}}), http.StatusSeeOther)
	audit := s.get("/audit?entity=head&id=" + strconv.FormatInt(hid, 10))
	mustContain(t, "head audit", audit, "SRM Chennai (removed)")
	mustNotContain(t, "head audit", audit, "(removed "+strconv.FormatInt(next, 10))
}

// r2c-L05 on the screens: the locked month's CSV keeps its rows after a
// later publish.
func TestMonthsLockedMonthCSVKeepsItsRows(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, "2026-06", 10000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	monthsDraftWithZeroHead(t, s, "2027-01", head)
	requireStatus(t, s.postForm("/months/2026-06/lock", url.Values{"reason": {"June closed"}}), http.StatusSeeOther)
	for _, q := range []string{`UPDATE heads SET created_at=datetime('now','-2 minutes')`, `UPDATE month_locks SET locked_at=datetime('now','-1 minute')`} {
		if _, err := s.st.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	csvBefore := s.get("/export.csv?month=2026-06")
	mustContain(t, "csv before", csvBefore, "Draft Head")
	requireStatus(t, s.postForm("/months/2027-01/publish", url.Values{"confirm": {"1"}}), http.StatusSeeOther)
	csvAfter := s.get("/export.csv?month=2026-06")
	if csvAfter != csvBefore || strings.Contains(csvAfter, "Procurement") {
		t.Errorf("the locked June CSV changed on publish:\n%s\nwas\n%s", csvAfter, csvBefore)
	}
	mustNotContain(t, "locked grid", s.get("/grid?month=2026-06"), "Procurement")
	mustContain(t, "open grid", s.get("/grid?month=2026-07"), "Procurement")
}

// r2c-L04: Home says a locked month with no budget is locked, and doesn't
// offer Create budget for it.
func TestMonthsHomeLockedMonthWithNoBudget(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	month := time.Now().Format("2006-01")
	requireStatus(t, s.postForm("/months/"+month+"/lock", url.Values{"reason": {"Closed early"}}), http.StatusSeeOther)
	home := s.get("/")
	mustContain(t, "home", home, " is locked with no budget", "Unlock it with a reason before creating its budget")
	mustNotContain(t, "home", home, "/budgets/new?month="+month)
}

// r2c-U3: Month history on Budgets opens the month's own audit rows.
func TestMonthsMonthHistoryLinksToTheMonthsAudit(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	monthsDraftWithZeroHead(t, s, "2027-05", head)
	page := s.get("/budgets?month=2027-05")
	mustContain(t, "budgets", page, `href="/audit?entity=budget_month&amp;id=202705">Month history<`)
	mustContain(t, "month history", s.get("/audit?entity=budget_month&id=202705"), "Saved budget plan 2027-05")
}
