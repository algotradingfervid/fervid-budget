package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// budget5Month is the month n months from this one, in the app's local time.
func budget5Month(n int) string {
	now := time.Now().In(time.Local)
	return time.Date(now.Year(), now.Month()+time.Month(n), 1, 0, 0, 0, 0, time.Local).Format("2006-01")
}

// budget5Count counts the rows query finds.
func budget5Count(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ADM-01: saving the budgets screen without changing any amount writes
// nothing: no budget, no audit row. A save that changes an amount is audited.
// (The month is created first: a save never makes one.)
func TestBudget5UnchangedSaveWritesNothing(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	other := seedHead(t, s, "Workshop", "Tools")
	month := budget5Month(3)
	if err := s.CreateMonthPlan(ctx, actor, month, ""); err != nil {
		t.Fatal(err)
	}

	audits := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log`)
	if err := s.SetBudgets(ctx, actor, month, []BudgetInput{{HeadID: headID}, {HeadID: other}}); err != nil {
		t.Fatalf("untouched save: %v", err)
	}
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM budgets WHERE month=?`, month); n != 0 {
		t.Errorf("untouched save wrote %d budgets, want 0", n)
	}
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log`); n != audits {
		t.Errorf("untouched save wrote %d audit rows, want 0", n-audits)
	}

	// Positive control: a real change is saved into the Draft and audited.
	if err := s.SetBudgets(ctx, actor, month, []BudgetInput{{HeadID: headID, Amount: 50000}, {HeadID: other}}); err != nil {
		t.Fatalf("changed save: %v", err)
	}
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM budget_months WHERE month=? AND status='draft'`, month); n != 1 {
		t.Errorf("changed save left %d Draft plans, want 1", n)
	}
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log WHERE entity_type='budget'`); n != 1 {
		t.Errorf("changed save wrote %d budget audit rows, want 1", n)
	}

	// Saving the same amounts again leaves the existing plan untouched.
	if _, err := s.DB().Exec(`UPDATE budget_months SET updated_at='2000-01-01 00:00:00' WHERE month=?`, month); err != nil {
		t.Fatal(err)
	}
	audits = budget5Count(t, s, `SELECT COUNT(*) FROM audit_log`)
	if err := draftSetBudgets(s, ctx, actor, month, []BudgetInput{{HeadID: headID, Amount: 50000}, {HeadID: other}}); err != nil {
		t.Fatalf("resave: %v", err)
	}
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM budget_months WHERE month=? AND updated_at='2000-01-01 00:00:00'`, month); n != 1 {
		t.Error("an unchanged save touched the existing month plan")
	}
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log`); n != audits {
		t.Errorf("unchanged resave wrote %d audit rows, want 0", n-audits)
	}
}

// ADM-01 (R5-10): an edit of the budget planner that changes nothing writes
// no audit row. A real change still writes one.
func TestBudget5UnchangedPlanEditWritesNothing(t *testing.T) {
	s, u, p := plannerFixture(t)
	plannerSave(t, s, u, p, false)
	loaded := plannerRead(t, s, p.Month)
	audits := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log`)
	lines := budget5Count(t, s, `SELECT COALESCE(MAX(id),0) FROM budget_lines`)
	plannerSave(t, s, u, loaded, true)
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log`); n != audits {
		t.Errorf("unchanged plan edit wrote %d audit rows, want 0", n-audits)
	}
	if n := budget5Count(t, s, `SELECT COALESCE(MAX(id),0) FROM budget_lines`); n != lines {
		t.Error("unchanged plan edit rewrote the budget lines")
	}

	// Positive control: a changed line is saved and audited.
	changed := plannerRead(t, s, p.Month)
	changed.Projects[0].Heads[0].Lines[0].Amount++
	plannerSave(t, s, u, changed, true)
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log`); n != audits+1 {
		t.Errorf("changed plan edit wrote %d audit rows, want 1", n-audits)
	}
}

// ADM-02: a retired head's budget in an unlocked future month can be set to
// zero, and only to zero. Past and current months stay history, and a
// locked month stays locked.
func TestBudget5RetiredHeadFutureBudgetCanBeZeroed(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	// "current" is last month: this month may be released while nothing is
	// paid against it (decision 18, TestFix2BudReleaseRetiredHeadThisMonth).
	future, later, current := budget5Month(1), budget5Month(2), budget5Month(-1)
	for _, m := range []string{current, future, later} {
		if err := draftSetBudget(s, ctx, actor, headID, m, 129000000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`UPDATE heads SET active=0 WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
	const refused = "Operations / Rent is inactive. Reactivate it before changing its budget."
	if err := draftSetBudget(s, ctx, actor, headID, future, 1000); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), refused) {
		t.Errorf("non-zero change in a future month = %v, want %q", err, refused)
	}
	if err := draftSetBudget(s, ctx, actor, headID, current, 0); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), refused) {
		t.Errorf("zeroing the current month = %v, want %q", err, refused)
	}
	draftPublishAll(t, s)
	if err := s.LockMonth(ctx, actor, later, "Frozen"); err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, later, 0); !errors.Is(err, ErrLockedMonth) {
		t.Errorf("zeroing a locked future month = %v, want ErrLockedMonth", err)
	}

	audits := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log WHERE entity_type='budget'`)
	if err := draftSetBudget(s, ctx, actor, headID, future, 0); err != nil {
		t.Fatalf("zeroing a retired head's future budget: %v", err)
	}
	if b, err := s.Budget(ctx, headID, future); err != nil || b.Amount != 0 {
		t.Errorf("future budget after zeroing = %+v, %v; want 0", b, err)
	}
	if n := budget5Count(t, s, `SELECT COUNT(*) FROM audit_log WHERE entity_type='budget'`); n != audits+1 {
		t.Errorf("zeroing wrote %d audit rows, want 1", n-audits)
	}

	// A head in a retired project is retired too.
	if _, err := s.DB().Exec(`UPDATE heads SET active=1 WHERE id=?; UPDATE projects SET active=0 WHERE id=?`, headID, projectOfHead(t, s, headID)); err != nil {
		t.Fatal(err)
	}
	if err := s.UnlockMonth(ctx, actor, later, "Reopen"); err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, later, 5); !errors.Is(err, ErrValidation) {
		t.Errorf("non-zero change under a retired project = %v, want a refusal", err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, later, 0); err != nil {
		t.Errorf("zeroing a future budget under a retired project: %v", err)
	}
}

// ADM-02: a retired head whose future budget has detailed lines can be
// zeroed too; its lines keep their descriptions and drop to zero, so they
// still add up to the budget.
func TestBudget5RetiredHeadDetailedFutureBudgetCanBeZeroed(t *testing.T) {
	s, u, p := plannerFixture(t)
	p.Month = budget5Month(1)
	plannerSave(t, s, u, p, false)
	hid := p.Projects[0].Heads[0].ID
	if _, err := s.DB().Exec(`UPDATE heads SET active=0 WHERE id=?`, hid); err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s, t.Context(), u, hid, p.Month, 0); err != nil {
		t.Fatalf("zeroing a detailed future budget: %v", err)
	}
	got := plannerRead(t, s, p.Month)
	lines := got.Projects[0].Heads[0].Lines
	if len(lines) != 2 || lines[0].Description != "Base rent" || lines[0].Amount != 0 || lines[1].Amount != 0 {
		t.Errorf("lines after zeroing = %+v, want both kept at 0", lines)
	}
	if b, _ := s.Budget(t.Context(), hid, p.Month); b.Amount != 0 {
		t.Errorf("budget after zeroing = %d, want 0", b.Amount)
	}

	// The release's audit row keeps every line's amount before and after.
	var beforeJSON, afterJSON string
	if err := s.DB().QueryRow(`SELECT before_json, after_json FROM audit_log WHERE entity_type='budget' ORDER BY id DESC LIMIT 1`).Scan(&beforeJSON, &afterJSON); err != nil {
		t.Fatal(err)
	}
	type snapshot struct {
		Amount int64
		Lines  []PlanLine
	}
	var before, after snapshot
	if err := json.Unmarshal([]byte(beforeJSON), &before); err != nil {
		t.Fatalf("before_json %q: %v", beforeJSON, err)
	}
	if err := json.Unmarshal([]byte(afterJSON), &after); err != nil {
		t.Fatalf("after_json %q: %v", afterJSON, err)
	}
	wantBefore := []PlanLine{{"Base rent", 12345}, {"Maintenance", 6789}}
	wantAfter := []PlanLine{{"Base rent", 0}, {"Maintenance", 0}}
	if before.Amount != 19134 || !reflect.DeepEqual(before.Lines, wantBefore) {
		t.Errorf("audit before = %+v, want 19134 with lines %+v", before, wantBefore)
	}
	if after.Amount != 0 || !reflect.DeepEqual(after.Lines, wantAfter) {
		t.Errorf("audit after = %+v, want 0 with lines %+v", after, wantAfter)
	}
}

// ADM-02: the retire confirmation counts a head's (or a project's) budgets in
// future months; past and current months are history and not counted.
func TestBudget5FutureBudgetsOfAHeadAndProject(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	other := seedHead(t, s, "Workshop", "Tools")
	for m, amount := range map[string]int64{budget5Month(0): 100, budget5Month(1): 200, budget5Month(2): 300, budget5Month(3): 0} {
		if err := draftSetBudget(s, ctx, actor, headID, m, amount); err != nil {
			t.Fatal(err)
		}
	}
	if err := draftSetBudget(s, ctx, actor, other, budget5Month(1), 999); err != nil {
		t.Fatal(err)
	}
	draftPublishAll(t, s) // a Draft's budget does not stay in any live total
	want := FutureBudgets{Months: []MonthAmount{{budget5Month(1), 200}, {budget5Month(2), 300}}, Total: 500}
	got, err := s.FutureBudgetsForHead(ctx, headID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("FutureBudgetsForHead = %+v, %v; want %+v", got, err, want)
	}
	got, err = s.FutureBudgetsForProject(ctx, projectOfHead(t, s, headID))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("FutureBudgetsForProject = %+v, %v; want %+v", got, err, want)
	}
	if got, err := s.FutureBudgetsForHead(ctx, seedHead(t, s, "Empty", "None")); err != nil || got.Any() {
		t.Errorf("FutureBudgetsForHead of an unbudgeted head = %+v, %v", got, err)
	}

	// A locked future month is counted apart: its budget cannot be released
	// until the month is unlocked.
	draftPublishAll(t, s)
	if err := s.LockMonth(ctx, actor, budget5Month(2), "Frozen"); err != nil {
		t.Fatal(err)
	}
	want = FutureBudgets{Months: []MonthAmount{{budget5Month(1), 200}}, Total: 200, Locked: 1}
	if got, err := s.FutureBudgetsForHead(ctx, headID); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("FutureBudgetsForHead with a locked month = %+v, %v; want %+v", got, err, want)
	}
}

// R5-10: "future" is decided on the store's clock in local time. At the last
// second of a month the next month is future; one second later it is the
// current month, so a retired head's budget in it is history.
func TestBudget5FutureMonthRuleAtMonthBoundary(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	this, next := budget5Month(0), budget5Month(1)
	now := time.Now().In(time.Local)
	firstOfNext := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.Local)
	lastOfThis := firstOfNext.Add(-time.Second)
	for _, h := range []int64{headID, seedHead(t, s, "Utilities", "Water")} {
		if err := draftSetBudget(s, ctx, actor, h, next, 5000); err != nil {
			t.Fatal(err)
		}
	}
	draftPublishAll(t, s)
	if _, err := s.DB().Exec(`UPDATE heads SET active=0`); err != nil {
		t.Fatal(err)
	}

	s.now = func() time.Time { return lastOfThis }
	if !s.IsFutureMonth(next) || s.IsFutureMonth(this) {
		t.Errorf("at %v: IsFutureMonth(%s)=%v, IsFutureMonth(%s)=%v; want true, false", lastOfThis, next, s.IsFutureMonth(next), this, s.IsFutureMonth(this))
	}
	if f, err := s.FutureBudgetsForHead(ctx, headID); err != nil || len(f.Months) != 1 {
		t.Errorf("at %v: FutureBudgetsForHead = %+v, %v; want %s", lastOfThis, f, err, next)
	}
	if err := draftSetBudget(s, ctx, actor, headID, next, 0); err != nil {
		t.Errorf("at %v: releasing %s: %v", lastOfThis, next, err)
	}

	s.now = func() time.Time { return firstOfNext }
	if s.IsFutureMonth(next) {
		t.Errorf("at %v: IsFutureMonth(%s) = true, want false", firstOfNext, next)
	}
	water := seedHeadID(t, s, "Water")
	if f, err := s.FutureBudgetsForHead(ctx, water); err != nil || f.Any() {
		t.Errorf("at %v: FutureBudgetsForHead = %+v, %v; want none", firstOfNext, f, err)
	}
	// Now this month, it may still be released while nothing is paid against
	// it (decision 18, V-bud-06).
	if err := draftSetBudget(s, ctx, actor, water, next, 0); err != nil {
		t.Errorf("at %v: releasing %s, now this month with nothing paid = %v, want it released", firstOfNext, next, err)
	}
}

// seedHeadID is the id of the head named name.
func seedHeadID(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	return int64(budget5Count(t, s, `SELECT id FROM heads WHERE name=?`, name))
}

// INP-03: budget-line descriptions are cleaned with CleanLine: control,
// format and bidi characters go, ZWJ and ZWNJ stay.
func TestBudget5PlanLineDescriptionIsCleaned(t *testing.T) {
	s, u, p := plannerFixture(t)
	p.Projects[0].Heads[0].Lines[0].Description = "Rent‮ tnemyap\x00\x07"
	p.Projects[0].Heads[0].Lines[1].Description = "क्‍ष‌ rent"
	plannerSave(t, s, u, p, false)
	var raw []string
	rows, err := s.DB().Query(`SELECT description FROM budget_lines ORDER BY sort_order`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		raw = append(raw, d)
	}
	if len(raw) != 2 || raw[0] != "Rent tnemyap" {
		t.Errorf("stored descriptions = %q, want the first cleaned to %q", raw, "Rent tnemyap")
	}
	if len(raw) == 2 && raw[1] != "क्‍ष‌ rent" {
		t.Errorf("stored description lost its joiners: %q", raw[1])
	}
	// A description that is only control characters is blank and refused.
	p.Month = budget5Month(4)
	p.Projects[0].Heads[0].Lines[0].Description = "‮\x00"
	if err := s.SaveBudgetPlan(t.Context(), u, p, false); !errors.Is(err, ErrValidation) {
		t.Errorf("a description of control characters = %v, want a refusal", err)
	}
}
