package app

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// draftHead makes an active project and head for the draft tests.
func draftHead(t *testing.T, s *appTestServer) int64 {
	t.Helper()
	project, err := s.st.UpsertProject(s.ctx, 0, "Draft Project", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	head, err := s.st.UpsertHead(s.ctx, 0, project, "Draft Head", "5", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	return head
}

// draftCreateMonth posts the Monthly plans "new month" form for month.
func draftCreateMonth(t *testing.T, s *appTestServer, month string) {
	t.Helper()
	requireStatus(t, s.postForm("/months", url.Values{"target_month": {month}, "source_mode": {"blank"}}), http.StatusSeeOther)
}

// A created month is a Draft: the Budgets screen says so and offers Publish
// and Delete draft; the grid shows no budget and a notice; locking is refused.
func TestDraftCreatedMonthShowsTheDraftBannerAndDeletes(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	const month = "2026-08"
	draftCreateMonth(t, s, month)

	budgets := s.get("/budgets?month=" + month)
	for _, want := range []string{"Draft — not published", `action="/months/2026-08/publish"`, `action="/months/2026-08/delete-draft"`,
		`<button class="btn primary" type="button" data-open="publish-sheet" popovertarget="publish-sheet">Publish</button>`,
		`<button class="btn danger-outline" type="button" data-open="delete-draft-sheet" popovertarget="delete-draft-sheet">Delete draft</button>`,
		`<div class="overlay" id="publish-sheet" popover>`, `<div class="overlay" id="delete-draft-sheet" popover>`,
		"Yes, publish the August 2026 budget", "Yes, delete the draft August 2026 budget"} {
		if !strings.Contains(budgets, want) {
			t.Errorf("Budgets screen of a Draft lacks %q", want)
		}
	}
	if strings.Contains(budgets, `data-confirm="Publish`) || strings.Contains(budgets, `data-confirm="Delete the draft`) {
		t.Error("Publish or Delete draft still asks with a browser dialog")
	}
	months := s.get("/months")
	if !strings.Contains(months, `<span class="pill draft">Draft</span>`) {
		t.Error("Monthly plans does not show the month as Draft")
	}

	// Publishing with no budget is refused with a sentence.
	resp := s.postForm("/months/"+month+"/publish", url.Values{"confirm": {"1"}})
	requireStatus(t, resp, http.StatusBadRequest)
	if body := responseBody(t, resp); !strings.Contains(body, "Enter at least one budget on an active head before publishing.") {
		t.Errorf("empty publish refusal missing: %s", body)
	}

	if err := s.st.SetBudget(s.ctx, s.admin(), head, month, 900000); err != nil {
		t.Fatal(err)
	}
	grid := s.get("/grid?month=" + month)
	if !strings.Contains(grid, "The August 2026 budget is a draft and is not published yet") {
		t.Error("the grid of a Draft month has no notice")
	}
	if strings.Contains(grid, `action="/months/2026-08/lock"`) || !strings.Contains(grid, "Publish this month's budget before locking it.") {
		t.Error("the grid of a Draft month still offers Lock Month")
	}
	lock := s.postForm("/months/"+month+"/lock", url.Values{"reason": {"close"}})
	requireStatus(t, lock, http.StatusSeeOther)
	if loc := lock.Header.Get("Location"); !strings.Contains(loc, "lock_error=draft") {
		t.Fatalf("locking a Draft went to %q", loc)
	}
	if locked, _ := s.st.MonthIsLocked(s.ctx, month); locked {
		t.Fatal("a Draft month was locked")
	}

	// The confirm box not ticked: nothing is published or deleted.
	resp = s.postForm("/months/"+month+"/publish", url.Values{})
	requireStatus(t, resp, http.StatusBadRequest)
	if draft, _ := s.st.MonthIsDraft(s.ctx, month); !draft {
		t.Fatal("an unticked Publish published the Draft")
	}
	resp = s.postForm("/months/"+month+"/delete-draft", url.Values{})
	requireStatus(t, resp, http.StatusBadRequest)
	if draft, _ := s.st.MonthIsDraft(s.ctx, month); !draft {
		t.Fatal("an unticked JavaScript-off delete removed the Draft")
	}
	resp = s.postForm("/months/"+month+"/delete-draft", url.Values{"confirm": {"1"}})
	requireStatus(t, resp, http.StatusSeeOther)
	if draft, _ := s.st.MonthIsDraft(s.ctx, month); draft {
		t.Fatal("Delete draft left the Draft")
	}
	if b, _ := s.st.BudgetsGrid(s.ctx, month); b.Total.Budget != 0 {
		t.Fatalf("Delete draft left budgets: %d", b.Total.Budget)
	}
	if loc := resp.Header.Get("Location"); loc != "/months?deleted=2026-08" {
		t.Fatalf("Delete draft went to %q, want Monthly plans", loc)
	}
	months = s.get(resp.Header.Get("Location"))
	if !strings.Contains(months, "The draft August 2026 budget was deleted.") || strings.Contains(months, `href="/grid?month=2026-08"`) {
		t.Error("Monthly plans after Delete draft lacks the notice or still lists the month")
	}
}

// Once published, a month's budget is live, editable, and cannot be deleted:
// the button is gone and a direct POST is refused with a sentence.
func TestDraftPublishedMonthIsEditableButNotDeletable(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	if _, other := s.seedHead("DraftOther"); other == 0 {
		t.Fatal("no second head")
	}
	const month = "2026-09"
	draftCreateMonth(t, s, month)
	if err := s.st.SetBudget(s.ctx, s.admin(), head, month, 500000); err != nil {
		t.Fatal(err)
	}
	resp := s.postForm("/months/"+month+"/publish", url.Values{"confirm": {"1"}})
	requireStatus(t, resp, http.StatusSeeOther)
	page := s.get(resp.Header.Get("Location"))
	if !strings.Contains(page, "The September 2026 budget is published. It can be edited, but not deleted.") {
		t.Error("no notice after publishing")
	}
	if strings.Contains(page, "Delete draft") || strings.Contains(page, "Draft — not published") {
		t.Error("a published month still shows the Draft banner or Delete draft")
	}
	months := s.get("/months")
	if !strings.Contains(months, `<span class="pill open">Published</span>`) {
		t.Error("Monthly plans does not show the month as Published")
	}
	// Two active heads, one budgeted: the list counts the budgeted one.
	if !strings.Contains(months, "<strong>2026-09</strong><br><small>1 head</small>") {
		t.Error("Monthly plans does not count only the budgeted heads")
	}
	if home := s.get("/"); !strings.Contains(home, "Published the September 2026 budget") {
		t.Error("Home budget events do not name the publish by month name")
	}
	if grid := s.get("/grid?month=" + month); strings.Contains(grid, "not published yet") || !strings.Contains(grid, `action="/months/2026-09/lock"`) {
		t.Error("the grid of a published month still reads as a Draft")
	}

	del := s.postForm("/months/"+month+"/delete-draft", url.Values{"confirm": {"1"}})
	requireStatus(t, del, http.StatusBadRequest)
	if body := responseBody(t, del); !strings.Contains(body, "This month&#39;s budget is published. It can be edited, but not deleted.") {
		t.Errorf("delete refusal missing: %s", body)
	}
	if b, _ := s.st.Grid(s.ctx, month, "", ""); b.Total.Budget != 500000 {
		t.Fatalf("published budget after a refused delete = %d", b.Total.Budget)
	}

	// Editing still works.
	revision, err := s.st.BudgetsRevision(s.ctx, month)
	if err != nil {
		t.Fatal(err)
	}
	edit := s.postForm("/budgets", url.Values{"month": {month}, "revision": {revision}, "budget_" + strconv.FormatInt(head, 10): {"7,000"}})
	requireStatus(t, edit, http.StatusSeeOther)
	if b, _ := s.st.Grid(s.ctx, month, "", ""); b.Total.Budget != 700000 {
		t.Fatalf("published budget after an edit = %d, want 700000", b.Total.Budget)
	}
}

// The planner saves a new month as a Draft and says so.
func TestDraftPlannerSaveIsADraft(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	p := plannerFixture("2026-10")
	requireStatus(t, s.postForm("/budgets/plan", plannerForm(t, p, "create")), http.StatusSeeOther)
	if draft, _ := s.st.MonthIsDraft(s.ctx, "2026-10"); !draft {
		t.Fatal("a planner-created month is not a Draft")
	}
	body := s.get("/budgets/plan?month=2026-10&saved=1")
	if !strings.Contains(body, "Draft saved. Publish it when it is ready.") || !strings.Contains(body, "Draft — not published") {
		t.Error("the planner does not say the saved budget is a draft")
	}
}

// draftPublishAllApp publishes every Draft month, for tests written before
// drafts that set budgets up and expect them live.
func draftPublishAllApp(t *testing.T, s *appTestServer) {
	t.Helper()
	// As Publish does: every draft goes live, and with it every draft's own
	// new projects and heads.
	for _, q := range []string{`UPDATE budget_months SET status='open' WHERE status='draft'`,
		`UPDATE projects SET active=1, draft_plan=NULL WHERE draft_plan IS NOT NULL`,
		`UPDATE heads SET active=1, draft_plan=NULL WHERE draft_plan IS NOT NULL`} {
		if _, err := s.st.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// draftSetBudget is SetBudget into a month created first, as Create budget
// would, when it has no budget yet (a save never makes a month).
func draftSetBudget(st *store.Store, ctx context.Context, actor store.User, headID int64, month string, amount int64) error {
	if has, err := st.MonthHasBudget(ctx, month); err == nil && !has {
		_ = st.CreateMonthPlan(ctx, actor, month, "")
	}
	return st.SetBudget(ctx, actor, headID, month, amount)
}

// A month nobody has created shows no sheet on Budgets: an empty state with
// Create budget for that month, and no inputs or Save Budgets. Edit budget
// lines sends it there too. Saving into it is refused with a sentence and
// writes nothing, so only Create budget ever makes a month.
func TestDraftMonthWithNoBudgetShowsNoSheetAndRefusesSaves(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	const month = "2027-01"
	page := s.get("/budgets?month=" + month)
	if !strings.Contains(page, "There is no budget for January 2027.") || !strings.Contains(page, `href="/budgets/new?month=2027-01"`) {
		t.Error("Budgets for a month with no budget lacks the empty state and its Create budget")
	}
	if strings.Contains(page, `name="budget_`) || strings.Contains(page, "Save Budgets") || strings.Contains(page, "Edit budget lines") {
		t.Error("Budgets for a month with no budget still draws the sheet")
	}
	edit := s.request(http.MethodGet, "/budgets/plan?month="+month, nil, "")
	requireStatus(t, edit, http.StatusSeeOther)
	if loc := edit.Header.Get("Location"); loc != "/budgets?month="+month {
		t.Errorf("Edit budget lines on a month with no budget went to %q", loc)
	}
	for _, form := range []url.Values{
		{"month": {month}, "budget_" + strconv.FormatInt(head, 10): {"5,000"}},
		{"month": {month}},
	} {
		resp := s.postForm("/budgets", form)
		requireStatus(t, resp, http.StatusBadRequest)
		if body := responseBody(t, resp); !strings.Contains(body, "There is no budget for January 2027. Create it first.") {
			t.Errorf("save into a month with no budget: refusal missing")
		}
	}
	if has, _ := s.st.MonthHasBudget(s.ctx, month); has {
		t.Fatal("a refused save made the month")
	}
}

// The user's path: Create budget in the wizard makes a Draft with the banner;
// Delete draft removes it everywhere.
func TestDraftWizardMonthDeletedIsGoneEverywhere(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	p := plannerFixture("2027-01")
	requireStatus(t, s.postForm("/budgets/plan", plannerForm(t, p, "create")), http.StatusSeeOther)
	if page := s.get("/budgets?month=2027-01"); !strings.Contains(page, "Draft — not published") || !strings.Contains(page, "The January 2027 budget is a draft.") {
		t.Fatal("a wizard-created month does not show the Draft banner")
	}
	resp := s.postForm("/months/2027-01/delete-draft", url.Values{"confirm": {"1"}})
	requireStatus(t, resp, http.StatusSeeOther)
	if page := s.get("/budgets?month=2027-01"); !strings.Contains(page, "There is no budget for January 2027.") || strings.Contains(page, `name="budget_`) {
		t.Error("Budgets still draws a sheet for the deleted month")
	}
	if months := s.get("/months"); strings.Contains(months, `href="/grid?month=2027-01"`) {
		t.Error("Monthly plans still lists the deleted month")
	}
	if g, _ := s.st.Grid(s.ctx, "2027-01", "", ""); g.Draft || g.Total.Budget != 0 {
		t.Errorf("grid of the deleted month: draft=%v budget=%d", g.Draft, g.Total.Budget)
	}
}

// Home's Budget events tile reminds budget editors of drafts from this month
// to two months ahead, this month's first, linking to its Budgets screen. A
// month closer who cannot edit budgets is not shown drafts; a budget editor
// who cannot close months sees the drafts alone.
func TestDraftHomeRemindsBudgetEditorsOfUpcomingDrafts(t *testing.T) {
	s := newAppTestServer(t)
	admin := s.admin()
	now := time.Now()
	at := func(n int) string { return now.AddDate(0, n, 1-now.Day()).Format("2006-01") }
	for _, n := range []int{2, 0} {
		if err := s.st.CreateMonthPlan(s.ctx, admin, at(n), ""); err != nil {
			t.Fatal(err)
		}
	}
	this := monthLong(at(0)) + " is a draft"
	later := monthLong(at(2)) + " is a draft"

	s.loginAdmin()
	home := s.get("/")
	i, j := strings.Index(home, this), strings.Index(home, later)
	if i < 0 || j < 0 || i > j {
		t.Fatalf("admin Home lacks the draft reminders in order (this month first): %d, %d", i, j)
	}
	tile := home[strings.Index(home, "Budget events"):]
	if !strings.Contains(home, `href="/budgets?month=`+at(0)+`"`) || !strings.Contains(home, "Publish it so it counts") {
		t.Fatal("the draft reminder lacks its link or wording")
	}
	for _, other := range []string{"is still unlocked", "over budget in", "Published the"} {
		if k := strings.Index(tile, other); k >= 0 && k < strings.Index(tile, this) {
			t.Errorf("%q comes before this month's draft", other)
		}
	}

	s.seedProbeUser("closer@example.test", "Closer", "CloserPass12345", "closer",
		[]store.Grant{{Resource: "month", Action: "lock"}, {Resource: "grid", Action: "view"}}, nil)
	s.login("closer@example.test", "CloserPass12345")
	if home := s.get("/"); strings.Contains(home, " is a draft") {
		t.Error("someone who cannot edit budgets is shown drafts")
	}

	s.seedProbeUser("editor@example.test", "Editor", "EditorPass12345", "editor",
		[]store.Grant{{Resource: "budget", Action: "view"}, {Resource: "budget", Action: "edit"}}, nil)
	s.login("editor@example.test", "EditorPass12345")
	if home := s.get("/"); !strings.Contains(home, this) || !strings.Contains(home, later) {
		t.Error("a budget editor who cannot close months is not reminded of drafts")
	}
}

// The user's report: a project and head created in the wizard for a Draft
// showed on every other month's Budgets sheet, and stayed after Delete draft.
// A month's sheet now lists its own plan alone, with Add projects or heads;
// a save naming a head outside the plan is refused; and Delete draft removes
// the masters it created.
func TestDraftSheetIsThePlanAndDeleteRemovesItsNewMasters(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, "2026-12", 10000); err != nil {
		t.Fatal(err)
	}
	p := store.BudgetPlan{Month: "2027-03", Projects: []store.PlanProject{{Name: "SRM Chennai", Heads: []store.PlanHead{{Name: "Procurement", Lines: []store.PlanLine{{Description: "Steel", Amount: 500000}}}}}}}
	requireStatus(t, s.postForm("/budgets/plan", plannerForm(t, p, "create")), http.StatusSeeOther)

	dec := s.get("/budgets?month=2026-12")
	if strings.Contains(dec, "Procurement") || !strings.Contains(dec, "Draft Head") {
		t.Error("December's Budgets sheet is not December's plan alone")
	}
	if !strings.Contains(dec, `<a class="btn outline" href="/budgets/plan?month=2026-12">Add projects or heads</a>`) {
		t.Error("the Budgets sheet offers no way to add projects or heads")
	}
	var procurement int64
	if err := s.st.DB().QueryRow(`SELECT id FROM heads WHERE name='Procurement'`).Scan(&procurement); err != nil {
		t.Fatal(err)
	}
	resp := s.postForm("/budgets", url.Values{"month": {"2026-12"}, "budget_" + strconv.FormatInt(procurement, 10): {"1,000"}})
	requireStatus(t, resp, http.StatusBadRequest)
	if body := responseBody(t, resp); !strings.Contains(body, "not in this month&#39;s plan") {
		t.Error("a save naming a head outside the plan is not refused with a sentence")
	}
	if has, _ := s.st.Budget(s.ctx, procurement, "2026-12"); has.ID != 0 {
		t.Fatal("a head outside the plan was saved into December")
	}

	march := s.get("/budgets?month=2027-03")
	if !strings.Contains(march, "Removes: SRM Chennai, Procurement") {
		t.Error("the Delete draft sheet does not say it removes what the draft created")
	}
	requireStatus(t, s.postForm("/months/2027-03/delete-draft", url.Values{"confirm": {"1"}}), http.StatusSeeOther)
	if heads := s.get("/heads"); strings.Contains(heads, "Procurement") || strings.Contains(heads, "SRM Chennai") {
		t.Error("Delete draft left the project and head it created")
	}
	if dec := s.get("/budgets?month=2026-12"); strings.Contains(dec, "Procurement") {
		t.Error("December's sheet lists the removed head")
	}
}

// draftPlanHeads puts heads into month's plan at ₹0, as the planner's
// "Monthly allocation" line does, creating the month first when it has none:
// the Budgets sheet lists only the heads in the month's plan.
func draftPlanHeads(t *testing.T, s *appTestServer, month string, heads ...int64) {
	t.Helper()
	if has, err := s.st.MonthHasBudget(s.ctx, month); err != nil {
		t.Fatal(err)
	} else if !has {
		if err := s.st.CreateMonthPlan(s.ctx, s.admin(), month, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range heads {
		if _, err := s.st.DB().Exec(`INSERT INTO budgets(head_id,month,amount) VALUES(?,?,0) ON CONFLICT(head_id,month) DO NOTHING`, h, month); err != nil {
			t.Fatal(err)
		}
	}
}

// SUS-01: a Draft is its editors' alone. A reader with budget:view and
// month:view (as the Accounts Manager has) sees a Draft month as a month with
// no budget: no figures on Budgets (and no Create budget), none from
// plan-data, no row on Monthly plans. An editor still sees it all.
func TestDraftReadersSeeNoDraft(t *testing.T) {
	s := newAppTestServer(t)
	head := draftHead(t, s)
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, "2027-02", 500000); err != nil {
		t.Fatal(err)
	}
	s.seedProbeUser("reader@example.test", "Reader", "ReaderPass12345", "budget-reader",
		[]store.Grant{{Resource: "budget", Action: "view"}, {Resource: "month", Action: "view"}, {Resource: "grid", Action: "view"}}, nil)
	s.login("reader@example.test", "ReaderPass12345")
	page := s.get("/budgets?month=2027-02")
	if !strings.Contains(page, "There is no budget for February 2027.") || strings.Contains(page, "5,000.00") || strings.Contains(page, "Draft") {
		t.Error("a reader sees the Draft on Budgets")
	}
	if strings.Contains(page, `href="/budgets/new?month=2027-02"`) {
		t.Error("a reader is offered Create budget")
	}
	resp := s.request(http.MethodGet, "/budgets/plan-data?month=2027-02", nil, "")
	requireStatus(t, resp, http.StatusNotFound)
	if body := responseBody(t, resp); strings.Contains(body, "500000") {
		t.Error("plan-data hands a reader the Draft's figures")
	}
	if months := s.get("/months"); strings.Contains(months, "2027-02") {
		t.Error("Monthly plans lists the Draft to a reader")
	}
	if grid := s.get("/grid?month=2027-02"); strings.Contains(grid, "Open the draft budget") {
		t.Error("the grid links a reader to the Draft")
	}

	s.loginAdmin()
	if page := s.get("/budgets?month=2027-02"); !strings.Contains(page, "₹5,000.00") || !strings.Contains(page, "Draft — not published") {
		t.Error("an editor no longer sees the Draft")
	}
	if months := s.get("/months"); !strings.Contains(months, `<span class="pill draft">Draft</span>`) {
		t.Error("Monthly plans hides the Draft from an editor")
	}
}

// SUS-07/08: Home lists a Draft left in a past month after this month's, and
// Monthly plans names a source that was a deleted Draft.
func TestDraftPastDraftsOnHomeAndDeletedSource(t *testing.T) {
	s := newAppTestServer(t)
	head := draftHead(t, s)
	now := time.Now()
	at := func(n int) string { return now.AddDate(0, n, 1-now.Day()).Format("2006-01") }
	for _, n := range []int{-1, 0} {
		if err := s.st.CreateMonthPlan(s.ctx, s.admin(), at(n), ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := draftSetBudget(s.st, s.ctx, s.admin(), head, at(2), 1000); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	home := s.get("/")
	this, past, later := strings.Index(home, monthLong(at(0))+" is a draft"), strings.Index(home, monthLong(at(-1))+" is still a draft"), strings.Index(home, monthLong(at(2))+" is a draft")
	if this < 0 || past < 0 || later < 0 || !(this < past && past < later) || !strings.Contains(home, "Its spending has no budget") {
		t.Fatalf("Home draft reminders out of order or missing: this %d, past %d, later %d", this, past, later)
	}

	if err := s.st.CreateMonthPlan(s.ctx, s.admin(), at(3), at(2)); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, s.postForm("/months/"+at(2)+"/delete-draft", url.Values{"confirm": {"1"}}), http.StatusSeeOther)
	if months := s.get("/months"); !strings.Contains(months, at(2)+` <span class="muted">(deleted draft)</span>`) {
		t.Error("Monthly plans does not mark a source that was a deleted Draft")
	}
}
