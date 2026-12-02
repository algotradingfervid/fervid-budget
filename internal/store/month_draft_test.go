package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// draftCountRows counts rows matching a query with args.
func draftCountRows(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// draftPlanStatus is the month's plan status, or "" with no plan.
func draftPlanStatus(t *testing.T, s *Store, month string) string {
	t.Helper()
	var status string
	err := s.DB().QueryRow(`SELECT COALESCE((SELECT status FROM budget_months WHERE month=?),'')`, month).Scan(&status)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

// Creating a month makes it a Draft: nothing outside the budget editors'
// screens counts its budget until it is published.
func TestDraftCreatedMonthIsNotLiveUntilPublished(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, head := seedActorAndHead(t, s)
	month := s.thisMonth()

	if err := s.CreateMonthPlan(ctx, actor, month, ""); err != nil {
		t.Fatal(err)
	}
	if got := draftPlanStatus(t, s, month); got != "draft" {
		t.Fatalf("a created month's status = %q, want draft", got)
	}
	if err := s.SetBudget(ctx, actor, head, month, 500000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`, head, month+"-02", 700000, "Payee", actor.ID); err != nil {
		t.Fatal(err)
	}

	live, err := s.Grid(ctx, month, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !live.Draft || live.Total.Budget != 0 || live.Total.Actual != 700000 || live.Over != 0 {
		t.Fatalf("live grid of a Draft month: draft=%v budget=%d actual=%d over=%d; want a Draft with no budget and the spend", live.Draft, live.Total.Budget, live.Total.Actual, live.Over)
	}
	editors, err := s.BudgetsGrid(ctx, month)
	if err != nil {
		t.Fatal(err)
	}
	if editors.Total.Budget != 500000 {
		t.Fatalf("the Budgets screen's grid of a Draft = %d, want the draft budget 500000", editors.Total.Budget)
	}
	if budget, _, err := s.HeadMonthFigures(ctx, head, month); err != nil || budget != 0 {
		t.Fatalf("HeadMonthFigures budget of a Draft = %d, %v; want 0", budget, err)
	}
	rows, err := s.Report(ctx, month, month, "monthly")
	if err != nil || len(rows) != 1 || rows[0].Budget != 0 {
		t.Fatalf("report of a Draft = %+v, %v; want one row with no budget", rows, err)
	}
	events, err := s.BudgetEvents(ctx)
	if err != nil || len(events.DraftMonths) != 1 || events.OverBudget != 0 {
		t.Fatalf("budget events = %+v, %v; want Draft and no over-budget head", events, err)
	}
	if err := s.LockMonth(ctx, actor, month, "close"); !errors.Is(err, ErrLockDraftMonth) {
		t.Fatalf("locking a Draft = %v, want ErrLockDraftMonth", err)
	}

	if err := s.PublishMonth(ctx, actor, month); err != nil {
		t.Fatal(err)
	}
	if got := draftPlanStatus(t, s, month); got != "open" {
		t.Fatalf("published status = %q, want open", got)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM budget_months WHERE month=? AND published_at IS NOT NULL AND published_by=?`, month, actor.ID); n != 1 {
		t.Fatal("publishing did not record who and when")
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM audit_log WHERE entity_type='budget_month' AND action='publish'`); n != 1 {
		t.Fatalf("publish audit rows = %d, want 1", n)
	}
	live, _ = s.Grid(ctx, month, "", "")
	if live.Draft || live.Total.Budget != 500000 || live.Over != 1 {
		t.Fatalf("live grid once published: draft=%v budget=%d over=%d", live.Draft, live.Total.Budget, live.Over)
	}
	if budget, _, _ := s.HeadMonthFigures(ctx, head, month); budget != 500000 {
		t.Fatalf("HeadMonthFigures once published = %d", budget)
	}
	events, _ = s.BudgetEvents(ctx)
	if len(events.DraftMonths) != 0 || len(events.Locks) != 1 || events.Locks[0].Action != "publish" {
		t.Fatalf("budget events once published = %+v; want the publish listed", events)
	}
	// Published: still editable, never deletable.
	if err := s.SetBudget(ctx, actor, head, month, 600000); err != nil {
		t.Fatalf("editing a published budget: %v", err)
	}
	if err := s.DeleteDraftMonth(ctx, actor, month); !errors.Is(err, ErrMonthPublished) {
		t.Fatalf("deleting a published month = %v, want ErrMonthPublished", err)
	} else if !strings.Contains(err.Error(), "It can be edited, but not deleted.") {
		t.Fatalf("refusal = %q", err)
	}
	if err := s.PublishMonth(ctx, actor, month); !errors.Is(err, ErrMonthAlreadyLive) {
		t.Fatalf("publishing twice = %v, want ErrMonthAlreadyLive", err)
	}
	if err := s.LockMonth(ctx, actor, month, "close"); err != nil {
		t.Fatalf("locking a published month: %v", err)
	}
}

// Saving never makes a month: a save into a month with no budget is refused
// with a sentence and writes nothing. A month whose budgets were live before
// plans had a status stays live, and its save gives it a published plan.
func TestDraftSaveNeverCreatesAMonth(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, head := seedActorAndHead(t, s)
	err := s.SetBudget(ctx, actor, head, "2027-01", 1000)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "There is no budget for January 2027. Create it first.") {
		t.Fatalf("saving into a month with no budget = %v", err)
	}
	if n := draftCountRows(t, s, `SELECT (SELECT COUNT(*) FROM budget_months)+(SELECT COUNT(*) FROM budgets)`); n != 0 {
		t.Fatalf("a refused save wrote %d rows", n)
	}
	// Created first, the month is a Draft and takes the save.
	if err := s.CreateMonthPlan(ctx, actor, "2026-08", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBudget(ctx, actor, head, "2026-08", 1000); err != nil {
		t.Fatal(err)
	}
	if got := draftPlanStatus(t, s, "2026-08"); got != "draft" {
		t.Fatalf("created month status %q, want draft", got)
	}
	// A budget with no plan row predates drafts.
	if _, err := s.DB().Exec(`INSERT INTO budgets(head_id,month,amount) VALUES(?,?,?)`, head, "2026-07", 2000); err != nil {
		t.Fatal(err)
	}
	g, _ := s.Grid(ctx, "2026-07", "", "")
	if g.Draft || g.Total.Budget != 2000 {
		t.Fatalf("a budget with no plan row: draft=%v budget=%d; want live", g.Draft, g.Total.Budget)
	}
	if err := s.SetBudget(ctx, actor, head, "2026-07", 3000); err != nil {
		t.Fatal(err)
	}
	if got := draftPlanStatus(t, s, "2026-07"); got != "open" {
		t.Fatalf("saving a month with live budgets made status %q, want open", got)
	}
	// Copying makes a Draft too, and a Draft may be the source.
	if err := s.CreateMonthPlan(ctx, actor, "2026-09", "2026-08"); err != nil {
		t.Fatalf("copying from a Draft: %v", err)
	}
	if got := draftPlanStatus(t, s, "2026-09"); got != "draft" {
		t.Fatalf("copied month status %q, want draft", got)
	}
}

// Publishing a month with no budget above ₹0 is refused.
func TestDraftPublishNeedsABudget(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	if err := s.PublishMonth(ctx, actor, "2026-08"); !errors.Is(err, ErrNoDraftMonth) {
		t.Fatalf("publishing a month with no plan = %v", err)
	}
	if err := s.CreateMonthPlan(ctx, actor, "2026-08", ""); err != nil {
		t.Fatal(err)
	}
	err := s.PublishMonth(ctx, actor, "2026-08")
	if !errors.Is(err, ErrPublishEmptyBudget) || !strings.Contains(err.Error(), "Enter at least one budget on an active head before publishing.") {
		t.Fatalf("publishing an empty Draft = %v", err)
	}
	if got := draftPlanStatus(t, s, "2026-08"); got != "draft" {
		t.Fatalf("status after a refused publish = %q", got)
	}
}

// Deleting a Draft removes that month's plan, budgets and lines only.
func TestDraftDeleteRemovesOnlyThatMonthsPlan(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, head := seedActorAndHead(t, s)
	for _, m := range []string{"2026-07", "2026-08"} {
		if err := draftSetBudget(s, ctx, actor, head, m, 5000); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PublishMonth(ctx, actor, "2026-07"); err != nil {
		t.Fatal(err)
	}
	var bid int64
	if err := s.DB().QueryRow(`SELECT id FROM budgets WHERE month='2026-08'`).Scan(&bid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO budget_lines(budget_id,description,amount,sort_order) VALUES(?,?,?,0)`, bid, "Line", 5000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`, head, "2026-08-03", 900, "Payee", actor.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2026-08"); err != nil {
		t.Fatal(err)
	}
	if n := draftCountRows(t, s, `SELECT (SELECT COUNT(*) FROM budgets WHERE month='2026-08')+(SELECT COUNT(*) FROM budget_months WHERE month='2026-08')+(SELECT COUNT(*) FROM budget_lines)`); n != 0 {
		t.Fatalf("%d rows of the deleted Draft remain", n)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM budgets WHERE month='2026-07'`); n != 1 {
		t.Fatal("deleting one Draft touched another month's budget")
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM payments`); n != 1 {
		t.Fatal("deleting a Draft touched a payment")
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM audit_log WHERE entity_type='budget_month' AND action='delete'`); n != 1 {
		t.Fatalf("delete audit rows = %d, want 1", n)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2026-08"); !errors.Is(err, ErrNoDraftMonth) {
		t.Fatalf("deleting it again = %v", err)
	}
}

// A Publish and a Delete draft racing on the same month: exactly one wins,
// and the month is left consistent with the winner.
func TestDraftPublishAndDeleteRaceHasOneWinner(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, head := seedActorAndHead(t, s)
	for i := 0; i < 5; i++ {
		month := []string{"2026-04", "2026-05", "2026-06", "2026-07", "2026-08"}[i]
		if err := draftSetBudget(s, ctx, actor, head, month, 5000); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var pubErr, delErr error
		wg.Add(2)
		go func() { defer wg.Done(); pubErr = s.PublishMonth(ctx, actor, month) }()
		go func() { defer wg.Done(); delErr = s.DeleteDraftMonth(ctx, actor, month) }()
		wg.Wait()
		switch {
		case pubErr == nil && delErr == nil:
			t.Fatalf("%s: both publish and delete succeeded", month)
		case pubErr == nil:
			if !errors.Is(delErr, ErrMonthPublished) || draftPlanStatus(t, s, month) != "open" {
				t.Fatalf("%s: publish won but delete = %v, status %q", month, delErr, draftPlanStatus(t, s, month))
			}
		case delErr == nil:
			if !errors.Is(pubErr, ErrNoDraftMonth) || draftPlanStatus(t, s, month) != "" {
				t.Fatalf("%s: delete won but publish = %v", month, pubErr)
			}
		default:
			t.Fatalf("%s: neither won: %v / %v", month, pubErr, delErr)
		}
	}
}

// draftPublishAll publishes every Draft month, for tests written before
// drafts that set budgets up and expect them live.
func draftPublishAll(t *testing.T, s *Store) {
	t.Helper()
	// As Publish does: every draft goes live, and with it every draft's own
	// new projects and heads.
	for _, q := range []string{`UPDATE budget_months SET status='open' WHERE status='draft'`,
		`UPDATE projects SET active=1, draft_plan=NULL WHERE draft_plan IS NOT NULL`,
		`UPDATE heads SET active=1, draft_plan=NULL WHERE draft_plan IS NOT NULL`} {
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// draftEnsureMonth creates month as Create budget does when it has no budget
// yet, so tests written before "saving never makes a month" can save into it.
// A month that cannot be created (a locked one, an invalid one) is left for
// the save to refuse.
func draftEnsureMonth(s *Store, ctx context.Context, actor User, month string) {
	if has, err := s.MonthHasBudget(ctx, month); err == nil && !has && validMonth(month) {
		_ = s.CreateMonthPlan(ctx, actor, month, "")
	}
}

// draftSetBudget is SetBudget into a month created first if need be.
func draftSetBudget(s *Store, ctx context.Context, actor User, headID int64, month string, amount int64) error {
	draftEnsureMonth(s, ctx, actor, month)
	return s.SetBudget(ctx, actor, headID, month, amount)
}

// draftSetBudgets is SetBudgets into a month created first if need be.
func draftSetBudgets(s *Store, ctx context.Context, actor User, month string, inputs []BudgetInput) error {
	draftEnsureMonth(s, ctx, actor, month)
	return s.SetBudgets(ctx, actor, month, inputs)
}

// Home reminds of forgotten drafts: the Draft months from this month to two
// months ahead, this month first. Earlier and later drafts, and published
// months, are not listed.
func TestDraftBudgetEventsListUpcomingDrafts(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	at := func(n int) string {
		now := s.now().In(time.Local)
		return now.AddDate(0, n, 1-now.Day()).Format("2006-01")
	}
	for _, n := range []int{3, 2, -1, 1, 0} {
		if err := s.CreateMonthPlan(ctx, actor, at(n), ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`UPDATE budget_months SET status='open' WHERE month=?`, at(1)); err != nil {
		t.Fatal(err)
	}
	e, err := s.BudgetEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{at(0), at(2)}
	if strings.Join(e.DraftMonths, ",") != strings.Join(want, ",") {
		t.Fatalf("DraftMonths = %v, want %v (this month first; no past, published or later drafts)", e.DraftMonths, want)
	}
}

// draftNewMastersPlan is a plan for month that creates the project SRM
// Chennai with the head Procurement, as the planner's "Create a new project"
// and "Create a new head" do.
func draftNewMastersPlan(month string) BudgetPlan {
	return BudgetPlan{Month: month, Projects: []PlanProject{{Name: "SRM Chennai", Heads: []PlanHead{{Name: "Procurement", Lines: []PlanLine{{Description: "Steel", Amount: 500000}}}}}}}
}

// The user's path: the wizard creates a new project and head inside a Draft;
// Delete draft removes them again, with an audit line each, and no other
// month's Budgets sheet ever lists them. Masters made before the Draft stay.
func TestDraftDeleteRemovesTheMastersItCreated(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	if err := draftSetBudget(s, ctx, actor, rent, "2026-12", 10000); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBudgetPlan(ctx, actor, draftNewMastersPlan("2027-03"), false); err != nil {
		t.Fatal(err)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM heads WHERE name='Procurement' AND draft_plan IS NOT NULL AND active=0`); n != 1 {
		t.Fatal("the planner did not make the Draft's new head draft-only")
	}
	dec, err := s.BudgetsGrid(ctx, "2026-12")
	if err != nil {
		t.Fatal(err)
	}
	if len(dec.Rows) != 1 || dec.Rows[0].HeadID != rent {
		t.Fatalf("December's Budgets sheet lists %d rows; want only its own plan's head", len(dec.Rows))
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-03"); err != nil {
		t.Fatal(err)
	}
	if n := draftCountRows(t, s, `SELECT (SELECT COUNT(*) FROM heads WHERE name='Procurement' OR removed_at IS NULL AND name LIKE 'Procurement%')+(SELECT COUNT(*) FROM projects WHERE name='SRM Chennai' OR removed_at IS NULL AND name LIKE 'SRM Chennai%')`); n != 0 {
		t.Fatal("Delete draft left the project or head it created")
	}
	for _, want := range []string{"Removed head Procurement (SRM Chennai), created for the deleted draft March 2027", "Removed project SRM Chennai, created for the deleted draft March 2027"} {
		if n := draftCountRows(t, s, `SELECT COUNT(*) FROM audit_log WHERE summary=?`, want); n != 1 {
			t.Errorf("no audit line %q", want)
		}
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM heads WHERE id=?`, rent); n != 1 {
		t.Fatal("a head made before the Draft was removed")
	}
}

// A project and head created for a Draft but then used elsewhere (copied into
// another month, or charged by a request) are kept when the Draft is deleted.
func TestDraftDeleteKeepsCreatedMastersUsedElsewhere(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	if err := s.SaveBudgetPlan(ctx, actor, draftNewMastersPlan("2027-01"), false); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMonthPlan(ctx, actor, "2027-02", "2027-01"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-01"); err != nil {
		t.Fatal(err)
	}
	if n := draftCountRows(t, s, `SELECT (SELECT COUNT(*) FROM heads WHERE name='Procurement')+(SELECT COUNT(*) FROM projects WHERE name='SRM Chennai')`); n != 2 {
		t.Fatal("a project and head copied into February were removed with January's Draft")
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM audit_log WHERE summary LIKE 'Removed %'`); n != 0 {
		t.Fatal("a kept master was audited as removed")
	}
}

// A reader who may not edit budgets sees a Draft month as a month with no
// budget on Monthly plans: not listed for the Draft alone, listed as "No
// plan" with no budget when it has payments, and not in their badge. An
// editor sees the Draft with its figures.
func TestDraftMonthlyPlansHideDraftsFromReaders(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, head := seedActorAndHead(t, s)
	for _, m := range []string{"2027-01", "2027-02"} {
		if err := draftSetBudget(s, ctx, actor, head, m, 50000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`, head, "2027-02-03", 700, "Payee", actor.ID); err != nil {
		t.Fatal(err)
	}
	byMonth := func(drafts bool) map[string]MonthPlan {
		plans, _, _, err := s.ListMonthPlansAs(ctx, 0, drafts)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]MonthPlan{}
		for _, p := range plans {
			out[p.Month] = p
		}
		return out
	}
	editor, reader := byMonth(true), byMonth(false)
	if editor["2027-01"].Status != "draft" || editor["2027-01"].Budget != 50000 {
		t.Fatalf("editor sees %+v, want the Draft with its budget", editor["2027-01"])
	}
	if _, listed := reader["2027-01"]; listed {
		t.Fatal("a reader is shown a month listed only for its Draft")
	}
	if p := reader["2027-02"]; p.Status != "noplan" || p.Budget != 0 || p.Actual != 700 {
		t.Fatalf("reader sees %+v, want No plan with no budget and the spend", p)
	}
	readerBadge, err := s.BadgeCounts(ctx, actor.ID+1000, NewPermissionSet([]Grant{{Resource: "month", Action: "view"}}, nil))
	if err != nil || readerBadge["open_months"] != 0 {
		t.Fatalf("reader badge = %v, %v; want 0 (their list shows no Draft)", readerBadge, err)
	}
	editorBadge, err := s.BadgeCounts(ctx, actor.ID+2000, NewPermissionSet([]Grant{{Resource: "month", Action: "view"}, {Resource: "budget", Action: "edit"}}, nil))
	if err != nil || editorBadge["open_months"] != 2 {
		t.Fatalf("editor badge = %v, %v; want 2", editorBadge, err)
	}
	if planned, err := s.PlannedMonths(ctx); err != nil || len(planned) != 2 || !planned[0].Draft {
		t.Fatalf("PlannedMonths = %+v, %v; want the Drafts marked", planned, err)
	}
}

// A retired head's budget in a future Draft does not count as staying, and a
// Draft whose only budgets are on retired heads cannot be published.
func TestDraftRetiredHeadsAndFutureBudgets(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, head := seedActorAndHead(t, s)
	now := s.now().In(time.Local)
	next := now.AddDate(0, 1, 1-now.Day()).Format("2006-01")
	if err := draftSetBudget(s, ctx, actor, head, next, 50000); err != nil {
		t.Fatal(err)
	}
	if f, err := s.FutureBudgetsForHead(ctx, head); err != nil || f.Any() {
		t.Fatalf("FutureBudgetsForHead counts a Draft's budget as staying: %+v, %v", f, err)
	}
	if _, err := s.DB().Exec(`UPDATE heads SET active=0 WHERE id=?`, head); err != nil {
		t.Fatal(err)
	}
	if err := s.PublishMonth(ctx, actor, next); !errors.Is(err, ErrPublishEmptyBudget) {
		t.Fatalf("publishing a Draft with budgets only on retired heads = %v", err)
	}
}

// Delete draft, then save the stale wizard again: its new project and head
// are created again cleanly. A second tab saving a create for a month that
// exists is refused with a sentence, and leaves nothing behind.
func TestDraftStaleWizardAfterDelete(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	plan := draftNewMastersPlan("2027-03")
	if err := s.SaveBudgetPlan(ctx, actor, plan, false); err != nil {
		t.Fatal(err)
	}
	err := s.SaveBudgetPlan(ctx, actor, plan, false)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "a budget already exists for 2027-03") {
		t.Fatalf("a second create for the month = %v, want a sentence", err)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-03"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBudgetPlan(ctx, actor, plan, false); err != nil {
		t.Fatalf("saving the stale wizard after Delete draft: %v", err)
	}
	if n := draftCountRows(t, s, `SELECT (SELECT COUNT(*) FROM projects WHERE name='SRM Chennai')+(SELECT COUNT(*) FROM heads WHERE name='Procurement')`); n != 2 {
		t.Fatalf("re-created masters = %d, want one project and one head", n)
	}
}

// A plan copied from a Draft that is deleted names its source as gone.
func TestDraftDeletedSourceIsMarked(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, head := seedActorAndHead(t, s)
	if err := draftSetBudget(s, ctx, actor, head, "2027-03", 50000); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMonthPlan(ctx, actor, "2027-04", "2027-03"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-03"); err != nil {
		t.Fatal(err)
	}
	plans, _, _, err := s.ListMonthPlans(ctx, 0)
	if err != nil || len(plans) != 1 || plans[0].SourceMonth != "2027-03" || !plans[0].SourceGone {
		t.Fatalf("plans = %+v, %v; want April naming its deleted source", plans, err)
	}
}

// Home lists Drafts left behind in past months, newest first, at most three.
func TestDraftBudgetEventsListPastDrafts(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := s.now().In(time.Local)
	at := func(n int) string { return now.AddDate(0, n, 1-now.Day()).Format("2006-01") }
	for _, n := range []int{-1, -2, -3, -4, -14} {
		if err := s.CreateMonthPlan(ctx, actor, at(n), ""); err != nil {
			t.Fatal(err)
		}
	}
	e, err := s.BudgetEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{at(-1), at(-2), at(-3)}; strings.Join(e.PastDraftMonths, ",") != strings.Join(want, ",") {
		t.Fatalf("PastDraftMonths = %v, want %v", e.PastDraftMonths, want)
	}
}
