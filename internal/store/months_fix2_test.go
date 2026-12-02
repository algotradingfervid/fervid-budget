package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// monthsPlan is a Draft plan for month: Operations / Rent at rent paise
// (rentID), plus the new project and head SRM Chennai / Procurement at proc
// paise, and the new head Courier Draft under Operations at courier paise.
func monthsPlan(month string, opsID, rentID, rent, proc, courier int64) BudgetPlan {
	return BudgetPlan{Month: month, Projects: []PlanProject{
		{ID: opsID, Heads: []PlanHead{
			{ID: rentID, Lines: []PlanLine{{Description: "Rent", Amount: rent}}},
			{Name: "Courier Draft", Lines: []PlanLine{{Description: "Courier", Amount: courier}}},
		}},
		{Name: "SRM Chennai", Heads: []PlanHead{{Name: "Procurement", Lines: []PlanLine{{Description: "Steel", Amount: proc}}}}},
	}}
}

// monthsProjectOf is the project id of head id.
func monthsProjectOf(t *testing.T, s *Store, headID int64) int64 {
	t.Helper()
	var pid int64
	if err := s.db.QueryRow(`SELECT project_id FROM heads WHERE id=?`, headID).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	return pid
}

// r2c-L01: a second draft can't create another draft's new project or head
// under the same name; the refusal names the draft that has it, and nothing
// is written.
func TestMonthsSecondDraftRefusalNamesTheOwningDraft(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	ops := monthsProjectOf(t, s, rent)
	if err := s.SaveBudgetPlan(ctx, actor, monthsPlan("2027-01", ops, rent, 1000, 2000, 300), false); err != nil {
		t.Fatal(err)
	}
	projects := draftCountRows(t, s, `SELECT COUNT(*) FROM projects`)
	heads := draftCountRows(t, s, `SELECT COUNT(*) FROM heads`)

	feb := BudgetPlan{Month: "2027-02", Projects: []PlanProject{{Name: "SRM Chennai", Heads: []PlanHead{{Name: "Steel", Lines: []PlanLine{{Description: "x", Amount: 1}}}}}}}
	err := s.SaveBudgetPlan(ctx, actor, feb, false)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "new in the draft January 2027") || !strings.Contains(err.Error(), "Publish January 2027 first") {
		t.Errorf("new project named like another draft's: err = %v, want the owning draft named", err)
	}
	mar := BudgetPlan{Month: "2027-03", Projects: []PlanProject{{ID: ops, Heads: []PlanHead{
		{ID: rent, Lines: []PlanLine{{Description: "Rent", Amount: 1}}},
		{Name: "courier draft", Lines: []PlanLine{{Description: "x", Amount: 1}}}}}}}
	err = s.SaveBudgetPlan(ctx, actor, mar, false)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), `Head "courier draft" is new in the draft January 2027`) {
		t.Errorf("new head named like another draft's: err = %v, want the owning draft named", err)
	}
	// Another surface: the refusals wrote no master and no month.
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM projects`); n != projects {
		t.Errorf("projects = %d after the refusals, want %d", n, projects)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM heads`); n != heads {
		t.Errorf("heads = %d after the refusals, want %d", n, heads)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM budget_months WHERE month IN ('2027-02','2027-03')`); n != 0 {
		t.Errorf("a refused save left %d month plans", n)
	}
	// A retired master's name points to where it can be reactivated.
	if _, err := s.UpsertProject(ctx, 0, "Old Branch", false, 9, actor); err != nil {
		t.Fatal(err)
	}
	old := BudgetPlan{Month: "2027-04", Projects: []PlanProject{{Name: "old branch", Heads: []PlanHead{{Name: "X", Lines: []PlanLine{{Description: "x", Amount: 1}}}}}}}
	if err := s.SaveBudgetPlan(ctx, actor, old, false); err == nil || !strings.Contains(err.Error(), "is retired. Reactivate it on Projects") {
		t.Errorf("new project named like a retired one: err = %v", err)
	}
}

// r2c-L02 (decision 5): a ₹0 new head still goes live; the Publish sheet's
// list says so beforehand, and the planner's refusal to drop a saved head
// names it and says ₹0 keeps it.
func TestMonthsZeroNewHeadIsListedAndGoesLive(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	ops := monthsProjectOf(t, s, rent)
	if err := s.SaveBudgetPlan(ctx, actor, monthsPlan("2027-07", ops, rent, 1000, 2000, 300), false); err != nil {
		t.Fatal(err)
	}
	// Leaving Courier Draft out is refused, by name.
	plan, err := s.BudgetPlan(ctx, "2027-07")
	if err != nil {
		t.Fatal(err)
	}
	dropped := plan
	dropped.Projects = append([]PlanProject(nil), plan.Projects...)
	for i, p := range dropped.Projects {
		if p.ID == ops {
			dropped.Projects[i].Heads = p.Heads[:1]
		}
	}
	err = s.SaveBudgetPlan(ctx, actor, dropped, true)
	if err == nil || !strings.Contains(err.Error(), "Operations / Courier Draft is missing") || !strings.Contains(err.Error(), "set them to ₹0") || !strings.Contains(err.Error(), "goes live at ₹0") {
		t.Fatalf("dropping a saved head: err = %v", err)
	}
	// Set it to ₹0 instead.
	for i, p := range plan.Projects {
		for j, h := range p.Heads {
			if h.Name == "Courier Draft" {
				plan.Projects[i].Heads[j].Lines = []PlanLine{{Description: "Courier", Amount: 0}}
			}
		}
	}
	if err := s.SaveBudgetPlan(ctx, actor, plan, true); err != nil {
		t.Fatal(err)
	}
	live, err := s.DraftGoingLive(ctx, "2027-07")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range live {
		got = append(got, g.Project+"|"+g.Head+"|"+strconv.FormatInt(g.Amount, 10))
	}
	want := "Operations|Courier Draft|0 SRM Chennai||0 SRM Chennai|Procurement|2000"
	if strings.Join(got, " ") != want {
		t.Errorf("DraftGoingLive = %q, want %q", strings.Join(got, " "), want)
	}
	if err := s.PublishMonth(ctx, actor, "2027-07"); err != nil {
		t.Fatal(err)
	}
	// Another surface: the request pickers' active heads list now has it.
	heads, err := s.ListHeads(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range heads {
		found = found || h.Name == "Courier Draft"
	}
	if !found {
		t.Error("the ₹0 head did not go live on publish")
	}
	if live, err = s.DraftGoingLive(ctx, "2027-07"); err != nil || len(live) != 0 {
		t.Errorf("after publish DraftGoingLive = %v, %v; want none", live, err)
	}
}

// r2c-L03: a draft-only project or head can be renamed on the masters screens
// before publish, keeping its id; nothing else about it can change there.
func TestMonthsDraftOnlyMasterCanBeRenamed(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	ops := monthsProjectOf(t, s, rent)
	if err := s.SaveBudgetPlan(ctx, actor, monthsPlan("2027-01", ops, rent, 1000, 2000, 300), false); err != nil {
		t.Fatal(err)
	}
	pid, hid := draftMIDs(t, s, "SRM Chennai", "Procurement")
	var order int
	if err := s.db.QueryRow(`SELECT sort_order FROM projects WHERE id=?`, pid).Scan(&order); err != nil {
		t.Fatal(err)
	}
	if id, err := s.UpsertProject(ctx, pid, "SRM Chennai Phase 1", false, order, actor); err != nil || id != pid {
		t.Fatalf("renaming a draft-only project: id %d, err %v", id, err)
	}
	var horder int
	if err := s.db.QueryRow(`SELECT sort_order FROM heads WHERE id=?`, hid).Scan(&horder); err != nil {
		t.Fatal(err)
	}
	if id, err := s.UpsertHead(ctx, hid, pid, "Procurement (steel)", "", false, horder, actor); err != nil || id != hid {
		t.Fatalf("renaming a draft-only head: id %d, err %v", id, err)
	}
	// Another surface: the owning draft's planner reads the new names, and
	// the masters stay draft-only.
	plan, err := s.BudgetPlan(ctx, "2027-01")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, p := range plan.Projects {
		names[p.Name] = true
		for _, h := range p.Heads {
			names[p.Name+"/"+h.Name] = true
		}
	}
	if !names["SRM Chennai Phase 1/Procurement (steel)"] {
		t.Errorf("planner names = %v, want the renamed project and head", names)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM projects WHERE id=? AND draft_plan IS NOT NULL AND active=0`, pid); n != 1 {
		t.Error("the rename made the project something other than draft-only")
	}
	// Anything else is refused, with the reason.
	if _, err := s.UpsertProject(ctx, pid, "SRM Chennai Phase 1", true, order, actor); err == nil || !strings.Contains(err.Error(), "only its name can change") {
		t.Errorf("activating a draft-only project: err = %v", err)
	}
	if _, err := s.UpsertProject(ctx, pid, "SRM Chennai Phase 1", false, order+5, actor); err == nil {
		t.Error("reordering a draft-only project was saved")
	}
	if _, err := s.UpsertHead(ctx, hid, pid, "Procurement (steel)", "7", false, horder, actor); err == nil {
		t.Error("changing a draft-only head's due day was saved")
	}
	if _, err := s.UpsertHead(ctx, hid, ops, "Procurement (steel)", "", false, horder, actor); err == nil {
		t.Error("moving a draft-only head was saved")
	}
}

// r2c-U1 + r2c-L06: Delete draft goes through when the moved-aside name is
// taken, and the audit log names the removed project by its own name.
func TestMonthsDeleteDraftWhenMovedAsideNameIsTaken(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	var next int64
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(id),0)+2 FROM projects`).Scan(&next); err != nil {
		t.Fatal(err)
	}
	// The live project takes id next-1, so the draft's new project is next.
	if _, err := s.UpsertProject(ctx, 0, "SRM Chennai (removed "+strconv.FormatInt(next, 10)+")", true, 5, actor); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBudgetPlan(ctx, actor, draftNewMastersPlan("2027-04"), false); err != nil {
		t.Fatal(err)
	}
	pid, _ := draftMIDs(t, s, "SRM Chennai", "Procurement")
	if pid != next {
		t.Fatalf("the draft's project is id %d, want %d", pid, next)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-04"); err != nil {
		t.Fatalf("Delete draft refused: %v", err)
	}
	var aside string
	if err := s.db.QueryRow(`SELECT name FROM projects WHERE id=?`, pid).Scan(&aside); err != nil {
		t.Fatal(err)
	}
	if aside != "SRM Chennai (removed "+strconv.FormatInt(next, 10)+", 2)" {
		t.Errorf("moved-aside name = %q", aside)
	}
	names, err := s.AuditNames(ctx, map[string][]int64{"project": {pid}})
	if err != nil {
		t.Fatal(err)
	}
	if got := names["project"][pid]; got != "SRM Chennai (removed)" {
		t.Errorf("audit name = %q, want %q", got, "SRM Chennai (removed)")
	}
	// The name is free for a new project again.
	if _, err := s.UpsertProject(ctx, 0, "SRM Chennai", true, 6, actor); err != nil {
		t.Errorf("the freed name was refused: %v", err)
	}
}

// r2c-L05 (decision 6): a locked month's grid, its Monthly plans head count
// and its report keep the heads that were live when it was locked; a master
// published later shows there only with budget or spend in it.
func TestMonthsLockedMonthKeepsItsRows(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	ops := monthsProjectOf(t, s, rent)
	if err := draftSetBudget(s, ctx, actor, rent, "2026-06", 10000); err != nil {
		t.Fatal(err)
	}
	draftPublishAll(t, s)
	if err := s.SaveBudgetPlan(ctx, actor, monthsPlan("2027-01", ops, rent, 1000, 2000, 0), false); err != nil {
		t.Fatal(err)
	}
	if err := s.LockMonth(ctx, actor, "2026-06", "June closed"); err != nil {
		t.Fatal(err)
	}
	// The setup ran within one second; put the lock a minute after the
	// existing heads and before the publish, as real time would.
	for _, q := range []string{`UPDATE heads SET created_at=datetime('now','-2 minutes')`,
		`UPDATE month_locks SET locked_at=datetime('now','-1 minute')`} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	rows := func(month string) []string {
		g, err := s.Grid(ctx, month, "", "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range g.Rows {
			out = append(out, r.Project+"/"+r.Head)
		}
		return out
	}
	before := strings.Join(rows("2026-06"), ",")
	if err := s.PublishMonth(ctx, actor, "2027-01"); err != nil {
		t.Fatal(err)
	}
	if after := strings.Join(rows("2026-06"), ","); after != before {
		t.Errorf("locked June rows changed on publish: %q, was %q", after, before)
	}
	// An open month gains them.
	if open := rows("2026-07"); len(open) != 3 {
		t.Errorf("open July rows = %v, want the three live heads", open)
	}
	// Other surfaces: the Monthly plans head count and the report agree.
	plans, _, _, err := s.ListMonthPlans(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range plans {
		if p.Month == "2026-06" && p.HeadCount != 1 {
			t.Errorf("Monthly plans June head count = %d, want 1", p.HeadCount)
		}
	}
	report, err := s.Report(ctx, "2026-06", "2026-06", "heads")
	if err != nil {
		t.Fatal(err)
	}
	if len(report) != 1 {
		t.Errorf("June report rows = %d, want 1", len(report))
	}
	// Unlocking opens the month's books again: every live head shows.
	if err := s.UnlockMonth(ctx, actor, "2026-06", "Reopen"); err != nil {
		t.Fatal(err)
	}
	if open := rows("2026-06"); len(open) != 3 {
		t.Errorf("unlocked June rows = %v, want all three", open)
	}
}

// r2c-L04: a locked month with no budget is said to be locked, not offered
// Create budget.
func TestMonthsLockedNoPlanMonthOnHome(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	e, err := s.BudgetEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !e.NoPlan || e.NoPlanLocked {
		t.Fatalf("before the lock: NoPlan %v NoPlanLocked %v", e.NoPlan, e.NoPlanLocked)
	}
	if err := s.LockMonth(ctx, actor, e.Month, "Closed early"); err != nil {
		t.Fatal(err)
	}
	if e, err = s.BudgetEvents(ctx); err != nil || !e.NoPlan || !e.NoPlanLocked {
		t.Errorf("after the lock: NoPlan %v NoPlanLocked %v err %v", e.NoPlan, e.NoPlanLocked, err)
	}
}

// r2c-U3: month plan and lock audit rows carry the month as their key.
func TestMonthsAuditRowsCarryTheMonth(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	ops := monthsProjectOf(t, s, rent)
	if err := s.SaveBudgetPlan(ctx, actor, monthsPlan("2027-03", ops, rent, 1000, 2000, 1), false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-03"); err != nil {
		t.Fatal(err)
	}
	if err := s.LockMonth(ctx, actor, "2026-05", "Closed"); err != nil {
		t.Fatal(err)
	}
	march, err := s.Audit(ctx, "budget_month", 202703, 10)
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, a := range march {
		actions[a.Action] = true
	}
	if !actions["create"] || !actions["delete"] {
		t.Errorf("March 2027 history actions = %v, want create and delete", actions)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM audit_log WHERE entity_type IN ('budget_month','month_lock') AND entity_id IS NULL`); n != 0 {
		t.Errorf("%d month audit rows have no month key", n)
	}
	if lock, err := s.Audit(ctx, "month_lock", 202605, 10); err != nil || len(lock) != 1 {
		t.Errorf("May 2026 lock rows = %d, %v; want 1", len(lock), err)
	}
}

// br1-B03 + br1-U4 (decision 8): a deleted budget, role or recoverable
// category's id is never handed to a new one, so an id's audit history is
// one record's.
func TestMonthsIdsAreNeverReused(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, rent := seedActorAndHead(t, s)
	if err := s.CreateMonthPlan(ctx, actor, "2027-01", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBudget(ctx, actor, rent, "2027-01", 260000); err != nil {
		t.Fatal(err)
	}
	var jan int64
	if err := s.db.QueryRow(`SELECT id FROM budgets WHERE month='2027-01'`).Scan(&jan); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDraftMonth(ctx, actor, "2027-01"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMonthPlan(ctx, actor, "2027-02", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBudget(ctx, actor, rent, "2027-02", 270000); err != nil {
		t.Fatal(err)
	}
	var feb int64
	if err := s.db.QueryRow(`SELECT id FROM budgets WHERE month='2027-02'`).Scan(&feb); err != nil {
		t.Fatal(err)
	}
	if feb == jan {
		t.Errorf("February's budget reused the deleted January budget's id %d", jan)
	}
	// Another surface: the audit history of January's id names January only.
	hist, err := s.Audit(ctx, "budget", jan, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range hist {
		if strings.Contains(a.Summary, "2027-02") {
			t.Errorf("budget #%d history has February: %q", jan, a.Summary)
		}
	}

	role, err := s.CreateRole(ctx, actor, "Months Temp", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRole(ctx, actor, role); err != nil {
		t.Fatal(err)
	}
	if other, err := s.CreateRole(ctx, actor, "Months Other", ""); err != nil || other == role {
		t.Errorf("a new role took the deleted role's id %d (got %d, %v)", role, other, err)
	}
	cat, err := s.UpsertRecoverableCategory(ctx, actor, 0, "Months Temp", false, false, true, 9)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRecoverableCategory(ctx, actor, cat); err != nil {
		t.Fatal(err)
	}
	if other, err := s.UpsertRecoverableCategory(ctx, actor, 0, "Months Other", false, false, true, 9); err != nil || other == cat {
		t.Errorf("a new category took the deleted category's id %d (got %d, %v)", cat, other, err)
	}
}

// v76 on a database from before it: every row keeps its id and its children,
// the sequences start past the highest id the audit log names, and the
// financial limits still guard budgets.
func TestMonthsMigrationV76RebuildsKeepingRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v73.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.Version > 73 {
			break
		}
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Up(tx); err != nil {
			t.Fatalf("v%d: %v", m.Version, err)
		}
		if _, err := tx.Exec(`PRAGMA user_version = ` + strconv.FormatInt(int64(m.Version), 10)); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO users(id,email,name,password_hash,role) VALUES(50,'m@example.test','M','x','data_entry')`,
		`INSERT INTO roles(id,name) VALUES(40,'Months Custom')`,
		`INSERT INTO role_permissions(role_id,resource,action) VALUES(40,'request','view')`,
		`INSERT INTO role_data_scope(role_id,resource,scope) VALUES(40,'request','own')`,
		`INSERT INTO user_roles(user_id,role_id) VALUES(50,40)`,
		`INSERT INTO projects(id,name) VALUES(7,'P')`,
		`INSERT INTO heads(id,project_id,name) VALUES(8,7,'H')`,
		`INSERT INTO budgets(id,head_id,month,amount) VALUES(30,8,'2026-05',5000)`,
		`INSERT INTO budget_lines(id,budget_id,description,amount,sort_order) VALUES(60,30,'L',5000,0)`,
		`INSERT INTO audit_log(action,entity_type,entity_id,summary) VALUES('delete','role',90,'Deleted role'),('delete','budget',95,'x'),('delete','recoverable_category',97,'x')`,
		`INSERT INTO audit_log(action,entity_type,summary,after_json) VALUES('lock','month_lock','Locked 2026-05','{"month":"2026-05","reason":"r"}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open (v76): %v", err)
	}
	defer s.Close()
	for _, c := range []struct {
		q    string
		want int
	}{
		{`SELECT COUNT(*) FROM roles WHERE id=40 AND name='Months Custom'`, 1},
		{`SELECT COUNT(*) FROM role_permissions WHERE role_id=40`, 1},
		{`SELECT COUNT(*) FROM role_data_scope WHERE role_id=40`, 1},
		{`SELECT COUNT(*) FROM user_roles WHERE role_id=40 AND user_id=50`, 1},
		{`SELECT COUNT(*) FROM budgets WHERE id=30 AND amount=5000`, 1},
		{`SELECT COUNT(*) FROM budget_lines WHERE id=60 AND budget_id=30`, 1},
		{`SELECT COUNT(*) FROM audit_log WHERE entity_type='month_lock' AND entity_id=202605`, 1},
		{`SELECT COUNT(*) FROM sqlite_master WHERE name LIKE '%v76%'`, 0},
		{`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name IN ('idx_roles_name_nocase','idx_budgets_head_month','idx_recoverable_categories_code','idx_recoverable_categories_name_nocase')`, 4},
		{`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name LIKE 'security_limit_budget%'`, 6},
	} {
		if n := draftCountRows(t, s, c.q); n != c.want {
			t.Errorf("%s = %d, want %d", c.q, n, c.want)
		}
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Errorf("foreign key check found %d problems", n)
	}
	for _, c := range []struct {
		insert string
		floor  int64
	}{
		{`INSERT INTO roles(name) VALUES('Months New')`, 90},
		{`INSERT INTO budgets(head_id,month,amount) VALUES(8,'2026-06',1)`, 95},
		{`INSERT INTO recoverable_categories(code,name) VALUES('months_new','Months New')`, 97},
	} {
		res, err := s.db.Exec(c.insert)
		if err != nil {
			t.Fatal(err)
		}
		if id, _ := res.LastInsertId(); id <= c.floor {
			t.Errorf("%s got id %d, want above %d (named in the audit log)", c.insert, id, c.floor)
		}
	}
	// Deleting a role still removes its grants (ON DELETE CASCADE kept).
	if _, err := s.db.Exec(`DELETE FROM user_roles WHERE role_id=40`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM roles WHERE id=40`); err != nil {
		t.Fatal(err)
	}
	if n := draftCountRows(t, s, `SELECT COUNT(*) FROM role_permissions WHERE role_id=40`); n != 0 {
		t.Error("role grants outlived the role")
	}
	if _, err := s.db.Exec(`INSERT INTO budgets(head_id,month,amount) VALUES(8,'2026-07',-1)`); err == nil {
		t.Error("the financial limit no longer guards budgets")
	}
}
