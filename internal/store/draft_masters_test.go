package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// draftMIDs returns the ids of the project and head named in a plan made by
// draftNewMastersPlan-style saves.
func draftMIDs(t *testing.T, s *Store, project, head string) (pid, hid int64) {
	t.Helper()
	if err := s.db.QueryRow(`SELECT p.id, h.id FROM heads h JOIN projects p ON p.id=h.project_id WHERE p.name=? AND h.name=?`, project, head).Scan(&pid, &hid); err != nil {
		t.Fatalf("%s / %s: %v", project, head, err)
	}
	return pid, hid
}

// draftMCopyPlan is month's plan as the planner posts a copy of source: the
// source's projects and heads, by id, with their lines.
func draftMCopyPlan(t *testing.T, s *Store, source, month string) BudgetPlan {
	t.Helper()
	p, err := s.BudgetPlan(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	return BudgetPlan{Month: month, SourceMonth: source, Projects: p.Projects}
}

func draftMListed(projects []Project, id int64) (Project, bool) {
	for _, p := range projects {
		if p.ID == id {
			return p, true
		}
	}
	return Project{}, false
}

func draftMHeadListed(heads []Head, id int64) (Head, bool) {
	for _, h := range heads {
		if h.ID == id {
			return h, true
		}
	}
	return Head{}, false
}

// c-L01: a draft's new project and head are draft-only until it is published.
func TestDraftMastersStayInTheDraftUntilPublished(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	if err := draftSetBudget(s, ctx, actor, rent, "2026-12", 10000); err != nil {
		t.Fatal(err)
	}
	draftPublishAll(t, s)
	if err := s.SaveBudgetPlan(ctx, actor, draftNewMastersPlan("2027-03"), false); err != nil {
		t.Fatal(err)
	}
	pid, hid := draftMIDs(t, s, "SRM Chennai", "Procurement")

	active, err := s.ListProjects(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := draftMListed(active, pid); ok {
		t.Error("the request picker's project list offers a draft-only project")
	}
	activeHeads, err := s.ListHeads(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := draftMHeadListed(activeHeads, hid); ok {
		t.Error("the request picker's head list offers a draft-only head")
	}
	all, err := s.ListProjects(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := draftMListed(all, pid); !ok || p.DraftMonth != "2027-03" {
		t.Errorf("the full project list has %+v; want it marked as only in the draft 2027-03", p)
	}
	allHeads, err := s.ListHeads(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if h, ok := draftMHeadListed(allHeads, hid); !ok || h.DraftMonth != "2027-03" {
		t.Errorf("the full head list has %+v; want it marked as only in the draft 2027-03", h)
	}
	if err := validateRequestRefs(ctx, s.db, RequestInput{ManagerID: actor.ID, ProjectID: pid, HeadID: hid}); err == nil {
		t.Error("a request on a draft-only head was accepted")
	}
	if err := validateRequestRefs(ctx, s.db, RequestInput{ManagerID: actor.ID, ProjectID: pid}); err == nil {
		t.Error("a request on a draft-only project was accepted")
	}
	dec, err := s.Grid(ctx, "2026-12", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range dec.Rows {
		if r.HeadID == hid {
			t.Error("December's grid has a row for the draft-only head")
		}
	}
	// The draft's own sheet shows it as an open head, not a retired one.
	mar, err := s.BudgetsGrid(ctx, "2027-03")
	if err != nil {
		t.Fatal(err)
	}
	if len(mar.Rows) != 1 || mar.Rows[0].HeadID != hid || !mar.Rows[0].Active {
		t.Fatalf("March's Budgets sheet rows %+v; want the draft head, open", mar.Rows)
	}
	plan, err := s.BudgetPlan(ctx, "2027-03")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Projects[0].ReadOnly || plan.Projects[0].Heads[0].ReadOnly {
		t.Error("the planner shows the draft's own new project or head as retired")
	}
	// The masters screens refuse to change it.
	if _, err := s.UpsertProject(ctx, pid, "SRM Chennai Site", false, 0, actor); err == nil || !strings.Contains(err.Error(), "only in the draft March 2027") {
		t.Errorf("renaming a draft-only project on the Projects screen: %v", err)
	}
	if _, err := s.UpsertHead(ctx, hid, pid, "Procurement", "5", true, 0, actor); err == nil || !strings.Contains(err.Error(), "only in the draft March 2027") {
		t.Errorf("reactivating a draft-only head on the Heads screen: %v", err)
	}
	if _, err := s.UpsertHead(ctx, 0, pid, "Security", "", true, 0, actor); err == nil || !strings.Contains(err.Error(), "only in the draft March 2027") {
		t.Errorf("adding a head to a draft-only project on the Heads screen: %v", err)
	}
	// A published month's budget cannot use it, from the sheet or the planner.
	if err := s.SetBudget(ctx, actor, hid, "2026-12", 5000); err == nil {
		t.Error("the Budgets sheet set a live budget on a draft-only head")
	}
	decPlan, err := s.BudgetPlan(ctx, "2026-12")
	if err != nil {
		t.Fatal(err)
	}
	decPlan.Projects = append(decPlan.Projects, PlanProject{ID: pid, Heads: []PlanHead{{ID: hid, Lines: []PlanLine{{Description: "x", Amount: 100}}}}})
	if err := s.SaveBudgetPlan(ctx, actor, decPlan, true); err == nil || !strings.Contains(err.Error(), "choose an existing project") {
		t.Errorf("the planner added a draft-only project to a published month: %v", err)
	}

	if err := s.PublishMonth(ctx, actor, "2027-03"); err != nil {
		t.Fatal(err)
	}
	activeHeads, err = s.ListHeads(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if h, ok := draftMHeadListed(activeHeads, hid); !ok || h.DraftMonth != "" {
		t.Error("Publish did not make the draft's new head a normal active head")
	}
	if err := validateRequestRefs(ctx, s.db, RequestInput{ManagerID: actor.ID, ProjectID: pid, HeadID: hid}); err != nil {
		t.Errorf("a request on a published head was refused: %v", err)
	}
}

// c-L03: Delete draft never frees an id, and a stale form holding a removed
// master's id is refused instead of landing on a new record.
func TestDraftMastersIdsAreNeverReused(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	if err := s.SaveBudgetPlan(ctx, actor, draftNewMastersPlan("2027-06"), false); err != nil {
		t.Fatal(err)
	}
	pid, hid := draftMIDs(t, s, "SRM Chennai", "Procurement")
	if err := s.DeleteDraftMonth(ctx, actor, "2027-06"); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListProjects(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := draftMListed(all, pid); ok {
		t.Error("a removed project is still listed")
	}
	allHeads, err := s.ListHeads(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := draftMHeadListed(allHeads, hid); ok {
		t.Error("a removed head is still listed")
	}
	// The name is free again, and the new record gets a new id.
	newPID, err := s.UpsertProject(ctx, 0, "SRM Chennai", true, 0, actor)
	if err != nil {
		t.Fatalf("the removed project's name was not freed: %v", err)
	}
	newHID, err := s.UpsertHead(ctx, 0, newPID, "Procurement", "", true, 0, actor)
	if err != nil {
		t.Fatalf("the removed head's name was not freed: %v", err)
	}
	if newPID == pid || newHID == hid {
		t.Fatalf("ids were reused: project %d->%d, head %d->%d", pid, newPID, hid, newHID)
	}
	// (a) A planner still holding the removed ids.
	stale := BudgetPlan{Month: "2027-07", Projects: []PlanProject{{ID: pid, Heads: []PlanHead{{ID: hid, Lines: []PlanLine{{Description: "Depot rent July", Amount: 1000000}}}}}}}
	if err := s.SaveBudgetPlan(ctx, actor, stale, false); err == nil {
		t.Error("a planner holding a removed project's id saved")
	}
	// (b) A Heads screen Add form with the removed project selected.
	if _, err := s.UpsertHead(ctx, 0, pid, "Yard Security", "", true, 0, actor); err == nil {
		t.Error("a head was filed under a removed project")
	}
	// (c) A request form holding the removed ids.
	if err := validateRequestRefs(ctx, s.db, RequestInput{ManagerID: actor.ID, ProjectID: pid, HeadID: hid}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("a request on a removed head: %v", err)
	}
	// The backstop: no project or head row is ever deleted.
	if _, err := s.db.Exec(`DELETE FROM heads WHERE id=?`, newHID); err == nil {
		t.Error("a head row could be deleted, so its id could be reused")
	}
	empty, err := s.UpsertProject(ctx, 0, "Nothing Filed", true, 0, actor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM projects WHERE id=?`, empty); err == nil {
		t.Error("a project row could be deleted, so its id could be reused")
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM audit_log WHERE summary='Removed project SRM Chennai, created for the deleted draft June 2027'`); n != 1 {
		t.Error("the removal was not audited")
	}
}

// c-L02 and c-L04: masters follow the plans that include them, not a month's
// name.
func TestDraftMastersFollowTheDraftsThatIncludeThem(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	if err := s.SaveBudgetPlan(ctx, actor, draftNewMastersPlan("2027-04"), false); err != nil {
		t.Fatal(err)
	}
	pid, hid := draftMIDs(t, s, "SRM Chennai", "Procurement")
	if err := s.SaveBudgetPlan(ctx, actor, draftMCopyPlan(t, s, "2027-04", "2027-05"), false); err != nil {
		t.Fatalf("copying a draft with its new masters into another draft: %v", err)
	}
	removes, err := s.DraftRemovals(ctx, "2027-04")
	if err != nil {
		t.Fatal(err)
	}
	if len(removes) != 0 {
		t.Errorf("April's delete would remove %v, which May still uses", removes)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-04"); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListProjects(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := draftMListed(all, pid); !ok || p.DraftMonth != "2027-05" {
		t.Fatalf("after April's delete the project is %+v (listed %v); want it only in the draft May 2027", p, ok)
	}
	// L04: a later, unrelated April draft is deleted; May's masters stay.
	later := BudgetPlan{Month: "2027-04", Projects: []PlanProject{{ID: projectOfHead(t, s, rent), Heads: []PlanHead{{ID: rent, Lines: []PlanLine{{Description: "Utilities", Amount: 1500000}}}}}}}
	if err := s.SaveBudgetPlan(ctx, actor, later, false); err != nil {
		t.Fatal(err)
	}
	if removes, err := s.DraftRemovals(ctx, "2027-04"); err != nil || len(removes) != 0 {
		t.Errorf("the later April draft would remove %v (%v)", removes, err)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-04"); err != nil {
		t.Fatal(err)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM projects WHERE id=? AND removed_at IS NULL`, pid); n != 1 {
		t.Fatal("deleting a later draft of the same month removed an earlier draft's project")
	}
	// L02: the last draft that includes them goes, and so do they.
	removes, err = s.DraftRemovals(ctx, "2027-05")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(removes, ", ") != "SRM Chennai, Procurement" {
		t.Errorf("May's delete would remove %q; want SRM Chennai, Procurement", strings.Join(removes, ", "))
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-05"); err != nil {
		t.Fatal(err)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM heads WHERE id=? AND removed_at IS NOT NULL AND active=0`, hid); n != 1 {
		t.Fatal("deleting the last draft that used the head did not remove it")
	}
}

// c-L05: Publish refuses a draft with a budget on a retired head, and the
// retire warning can list draft budgets.
func TestDraftPublishRefusesBudgetsOnRetiredHeads(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	events := seedHead(t, s, "Growth", "Events")
	if err := draftSetBudgets(s, ctx, actor, "2027-01", []BudgetInput{{HeadID: rent, Amount: 10000}, {HeadID: events, Amount: 5000000}}); err != nil {
		t.Fatal(err)
	}
	drafts, err := s.DraftBudgetsOn(ctx, "head", events)
	if err != nil {
		t.Fatal(err)
	}
	if len(drafts) != 1 || drafts[0].Month != "2027-01" || drafts[0].Amount != 5000000 {
		t.Fatalf("draft budgets on Events: %+v", drafts)
	}
	byProject, err := s.DraftBudgetsOn(ctx, "project", projectOfHead(t, s, events))
	if err != nil || len(byProject) != 1 {
		t.Fatalf("draft budgets on Growth: %+v (%v)", byProject, err)
	}
	if _, err := s.UpsertHead(ctx, events, projectOfHead(t, s, events), "Events", "", false, 0, actor); err != nil {
		t.Fatal(err)
	}
	err = s.PublishMonth(ctx, actor, "2027-01")
	if err == nil || !strings.Contains(err.Error(), "Events is retired. Remove its budget or reactivate it before publishing.") {
		t.Fatalf("publishing a draft with a budget on a retired head: %v", err)
	}
	if draftPlanStatus(t, s, "2027-01") != "draft" {
		t.Fatal("a refused publish changed the month")
	}
	if err := draftSetBudget(s, ctx, actor, events, "2027-01", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.PublishMonth(ctx, actor, "2027-01"); err != nil {
		t.Fatalf("publishing once the retired head's budget is released: %v", err)
	}
}

// c-L06: the /months form never merges into a month that has a budget.
func TestDraftCreateMonthPlanRefusesAnExistingMonth(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	if err := draftSetBudget(s, ctx, actor, rent, "2026-12", 10000); err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s, ctx, actor, rent, "2027-03", 7500000); err != nil {
		t.Fatal(err)
	}
	draftPublishAll(t, s)
	for _, source := range []string{"2026-12", ""} {
		err := s.CreateMonthPlan(ctx, actor, "2027-03", source)
		if err == nil || !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "A budget already exists for March 2027.") {
			t.Errorf("creating March 2027 again (source %q): %v", source, err)
		}
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM budgets WHERE month='2027-03'`); n != 1 {
		t.Fatalf("March has %d budgets; the copy merged into it", n)
	}
}

// c-L07: a planner opened on a draft cannot save once the month was
// published, deleted or locked since.
func TestDraftPlannerSaveRefusedAfterTheMonthChanged(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	if err := draftSetBudget(s, ctx, actor, rent, "2027-03", 2000000); err != nil {
		t.Fatal(err)
	}
	open, err := s.BudgetPlan(ctx, "2027-03")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PublishMonth(ctx, actor, "2027-03"); err != nil {
		t.Fatal(err)
	}
	open.Projects[0].Heads[0].Lines = []PlanLine{{Description: "Utilities", Amount: 7500000}}
	err = s.SaveBudgetPlan(ctx, actor, open, true)
	if err == nil || !strings.Contains(err.Error(), "Reload") {
		t.Fatalf("a planner opened on the draft saved after Publish: %v", err)
	}
	var amount int64
	if err := s.db.QueryRow(`SELECT amount FROM budgets WHERE month='2027-03'`).Scan(&amount); err != nil || amount != 2000000 {
		t.Fatalf("March's budget is %d (%v); the stale save went live", amount, err)
	}
}

// c-L10: the planner knows its source draft was deleted.
func TestDraftPlanKnowsItsSourceWasDeleted(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	if err := draftSetBudget(s, ctx, actor, rent, "2026-11", 10000); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMonthPlan(ctx, actor, "2027-02", "2026-11"); err != nil {
		t.Fatal(err)
	}
	before, err := s.BudgetPlan(ctx, "2027-02")
	if err != nil {
		t.Fatal(err)
	}
	if before.SourceGone {
		t.Fatal("a live source is marked deleted")
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2026-11"); err != nil {
		t.Fatal(err)
	}
	after, err := s.BudgetPlan(ctx, "2027-02")
	if err != nil {
		t.Fatal(err)
	}
	if !after.SourceGone {
		t.Error("the planner does not know its source draft was deleted")
	}
	if after.Revision != before.Revision {
		t.Error("deleting the source draft made an open planner stale")
	}
}
