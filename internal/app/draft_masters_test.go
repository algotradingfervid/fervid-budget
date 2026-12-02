package app

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// draftMNewMasters saves a March 2027 Draft through the planner that creates
// the project SRM Chennai with the head Procurement.
func draftMNewMasters(t *testing.T, s *appTestServer, month string) {
	t.Helper()
	p := store.BudgetPlan{Month: month, Projects: []store.PlanProject{{Name: "SRM Chennai", Heads: []store.PlanHead{{Name: "Procurement", Lines: []store.PlanLine{{Description: "Steel", Amount: 15000000}}}}}}}
	requireStatus(t, s.postForm("/budgets/plan", plannerForm(t, p, "create")), http.StatusSeeOther)
}

// c-L01: a Draft's new project and head reach nobody else until it is
// published: not the request pickers, the masters lists or another month's
// grid. Budget editors see them marked with their Draft.
func TestDraftMastersReachNobodyOutsideTheDraft(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, "2026-12", 10000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	draftMNewMasters(t, s, "2027-03")
	for _, path := range []string{"/projects", "/heads"} {
		if page := s.get(path); !strings.Contains(page, "Only in the draft March 2027") || !strings.Contains(page, "SRM Chennai") {
			t.Errorf("a budget editor's %s does not mark the draft-only master", path)
		}
	}
	if march := s.get("/budgets?month=2027-03"); !strings.Contains(march, "Removes: SRM Chennai, Procurement") {
		t.Error("the Delete draft sheet does not list what it removes")
	}

	s.seedProbeUser("viewer@example.test", "Viewer", "ViewerPass12345", "masters-viewer",
		[]store.Grant{{Resource: "project", Action: "view"}, {Resource: "head", Action: "view"}, {Resource: "grid", Action: "view"}, {Resource: "request", Action: "create"}, {Resource: "request", Action: "view"}}, nil)
	s.login("viewer@example.test", "ViewerPass12345")
	for _, path := range []string{"/projects", "/heads", "/grid?month=2026-12", "/requests/new?type=vendor_invoice"} {
		if page := s.get(path); strings.Contains(page, "SRM Chennai") || strings.Contains(page, "Procurement") {
			t.Errorf("%s shows a draft-only master to someone who cannot edit budgets", path)
		}
	}

	s.loginAdmin()
	requireStatus(t, s.postForm("/months/2027-03/publish", url.Values{"confirm": {"1"}}), http.StatusSeeOther)
	s.login("viewer@example.test", "ViewerPass12345")
	if page := s.get("/requests/new?type=vendor_invoice"); !strings.Contains(page, "SRM Chennai") {
		t.Error("a published Draft's new project is not offered for requests")
	}
}

// c-L05: retiring a head with a draft budget warns and names the draft, and
// Publish then refuses with a sentence.
func TestDraftRetireWarnsAboutDraftBudgets(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, "2027-01", 5000000); err != nil {
		t.Fatal(err)
	}
	rent, err := s.st.UpsertHead(s.ctx, 0, projectOf(t, s, head), "Rent", "", true, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s.st, s.ctx, s.admin(), rent, "2027-01", 10000); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"id": {strconv.FormatInt(head, 10)}, "project_id": {strconv.FormatInt(projectOf(t, s, head), 10)}, "name": {"Draft Head"}, "due_day": {"5"}, "sort_order": {"1"}}
	resp := s.postForm("/heads", form)
	requireStatus(t, resp, http.StatusOK)
	if body := responseBody(t, resp); !strings.Contains(body, "a budget in the draft January 2027 (₹50,000.00)") || !strings.Contains(body, "cannot be published until the budget is removed") {
		t.Fatalf("retiring a head with a draft budget does not warn about the draft")
	}
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/heads", form), http.StatusSeeOther)
	resp = s.postForm("/months/2027-01/publish", url.Values{"confirm": {"1"}})
	requireStatus(t, resp, http.StatusBadRequest)
	if body := responseBody(t, resp); !strings.Contains(body, "Draft Head is retired. Remove its budget or reactivate it before publishing.") {
		t.Error("Publish with a budget on a retired head is not refused with a sentence")
	}
}

// c-L06: the /months form refuses a month that already has a budget.
func TestDraftMonthsFormRefusesAnExistingMonth(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, "2026-12", 10000); err != nil {
		t.Fatal(err)
	}
	draftCreateMonth(t, s, "2027-03")
	resp := s.postForm("/months", url.Values{"target_month": {"2027-03"}, "source_mode": {"copy"}, "source_month": {"2026-12"}})
	requireStatus(t, resp, http.StatusBadRequest)
	if body := responseBody(t, resp); !strings.Contains(body, "A budget already exists for March 2027.") {
		t.Error("the /months copy into an existing month is not refused with a sentence")
	}
	if b, _ := s.st.Budget(s.ctx, head, "2027-03"); b.ID != 0 {
		t.Fatal("the copy merged a budget into the existing month")
	}
}

// c-L08: someone who cannot edit budgets reads a Draft month's grid as a
// month with no budget, as Budgets says, with no mention of a draft.
func TestDraftGridForReadersSaysNoBudget(t *testing.T) {
	s := newAppTestServer(t)
	head := draftHead(t, s)
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, "2027-02", 500000); err != nil {
		t.Fatal(err)
	}
	s.seedProbeUser("closer@example.test", "Closer", "CloserPass12345", "closer",
		[]store.Grant{{Resource: "grid", Action: "view"}, {Resource: "month", Action: "lock"}}, nil)
	s.login("closer@example.test", "CloserPass12345")
	page := s.get("/grid?month=2027-02")
	if !strings.Contains(page, "There is no budget for February 2027.") || strings.Contains(page, "is a draft") || strings.Contains(page, "data-month-draft") || strings.Contains(page, "data-lock-draft") {
		t.Error("the grid tells a reader about a Draft that Budgets says does not exist")
	}
	s.loginAdmin()
	if page := s.get("/grid?month=2027-02"); !strings.Contains(page, "is a draft") {
		t.Error("the grid no longer tells a budget editor the month is a draft")
	}
}

// c-L09: the Budgets sheet lists, read-only, spend on heads outside the plan.
func TestDraftBudgetsListsSpendOutsideThePlan(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	other, err := s.st.UpsertHead(s.ctx, 0, projectOf(t, s, head), "Courier", "", true, 2)
	if err != nil {
		t.Fatal(err)
	}
	month := currentMonth()
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, month, 4000000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,entered_by) VALUES(?,?,?,?)`, other, month+"-01", 2500000, s.admin().ID); err != nil {
		t.Fatal(err)
	}
	page := s.get("/budgets?month=" + month)
	i := strings.Index(page, "Spending on heads outside this plan")
	if i < 0 || !strings.Contains(page[i:], "Courier") || !strings.Contains(page[i:], "25,000.00") {
		t.Error("the Budgets sheet hides spend on a head outside the plan")
	}
	if strings.Contains(page[:max(i, 0)], `name="budget_`+strconv.FormatInt(other, 10)+`"`) {
		t.Error("the head outside the plan became an editable sheet row")
	}
}

// c-L10: the planner of a month copied from a deleted Draft says so.
func TestDraftPlannerSaysItsSourceWasDeleted(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, "2026-11", 10000); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, s.postForm("/months", url.Values{"target_month": {"2027-02"}, "source_mode": {"copy"}, "source_month": {"2026-11"}}), http.StatusSeeOther)
	requireStatus(t, s.postForm("/months/2026-11/delete-draft", url.Values{"confirm": {"1"}}), http.StatusSeeOther)
	if page := s.get("/budgets/plan?month=2027-02"); !strings.Contains(page, `"sourceGone":true`) {
		t.Error("the planner does not know its source draft was deleted")
	}
}
