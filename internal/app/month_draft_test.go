package app

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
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
	for _, want := range []string{"Draft — not published", `action="/months/2026-08/publish"`, `action="/months/2026-08/delete-draft"`, "Delete draft"} {
		if !strings.Contains(budgets, want) {
			t.Errorf("Budgets screen of a Draft lacks %q", want)
		}
	}
	months := s.get("/months")
	if !strings.Contains(months, `<span class="pill draft">Draft</span>`) {
		t.Error("Monthly plans does not show the month as Draft")
	}

	// Publishing with no budget is refused with a sentence.
	resp := s.postForm("/months/"+month+"/publish", url.Values{})
	requireStatus(t, resp, http.StatusBadRequest)
	if body := responseBody(t, resp); !strings.Contains(body, "Enter at least one budget before publishing.") {
		t.Errorf("empty publish refusal missing: %s", body)
	}

	if err := s.st.SetBudget(s.ctx, s.admin(), head, month, 900000); err != nil {
		t.Fatal(err)
	}
	grid := s.get("/grid?month=" + month)
	if !strings.Contains(grid, "budget is a draft and is not published yet") {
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

	// JavaScript off, the box not ticked: nothing is deleted.
	resp = s.postForm("/months/"+month+"/delete-draft", url.Values{"noscript": {"1"}})
	requireStatus(t, resp, http.StatusBadRequest)
	if draft, _ := s.st.MonthIsDraft(s.ctx, month); !draft {
		t.Fatal("an unticked JavaScript-off delete removed the Draft")
	}
	resp = s.postForm("/months/"+month+"/delete-draft", url.Values{"noscript": {"1"}, "confirm": {"1"}})
	requireStatus(t, resp, http.StatusSeeOther)
	if draft, _ := s.st.MonthIsDraft(s.ctx, month); draft {
		t.Fatal("Delete draft left the Draft")
	}
	if b, _ := s.st.BudgetsGrid(s.ctx, month); b.Total.Budget != 0 {
		t.Fatalf("Delete draft left budgets: %d", b.Total.Budget)
	}
	if body := s.get(resp.Header.Get("Location")); !strings.Contains(body, "The draft 2026-08 budget was deleted.") {
		t.Error("no notice after deleting the draft")
	}
}

// Once published, a month's budget is live, editable, and cannot be deleted:
// the button is gone and a direct POST is refused with a sentence.
func TestDraftPublishedMonthIsEditableButNotDeletable(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	head := draftHead(t, s)
	const month = "2026-09"
	draftCreateMonth(t, s, month)
	if err := s.st.SetBudget(s.ctx, s.admin(), head, month, 500000); err != nil {
		t.Fatal(err)
	}
	resp := s.postForm("/months/"+month+"/publish", url.Values{"noscript": {"1"}, "confirm": {"1"}})
	requireStatus(t, resp, http.StatusSeeOther)
	page := s.get(resp.Header.Get("Location"))
	if !strings.Contains(page, "budget is published. It can be edited, but not deleted.") {
		t.Error("no notice after publishing")
	}
	if strings.Contains(page, "Delete draft") || strings.Contains(page, "Draft — not published") {
		t.Error("a published month still shows the Draft banner or Delete draft")
	}
	if months := s.get("/months"); !strings.Contains(months, `<span class="pill open">Published</span>`) {
		t.Error("Monthly plans does not show the month as Published")
	}
	if grid := s.get("/grid?month=" + month); strings.Contains(grid, "not published yet") || !strings.Contains(grid, `action="/months/2026-09/lock"`) {
		t.Error("the grid of a published month still reads as a Draft")
	}

	del := s.postForm("/months/"+month+"/delete-draft", url.Values{})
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
	if !strings.Contains(body, "Budget saved as a draft. Publish it to make it live in the grid and reports.") || !strings.Contains(body, "Draft — not published") {
		t.Error("the planner does not say the saved budget is a draft")
	}
}

// draftPublishAllApp publishes every Draft month, for tests written before
// drafts that set budgets up and expect them live.
func draftPublishAllApp(t *testing.T, s *appTestServer) {
	t.Helper()
	if _, err := s.st.DB().Exec(`UPDATE budget_months SET status='open' WHERE status='draft'`); err != nil {
		t.Fatal(err)
	}
}
