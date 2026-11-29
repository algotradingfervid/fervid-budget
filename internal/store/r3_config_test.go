package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// configAuditCount counts the audit rows with this action on this entity type.
func configAuditCount(t *testing.T, s *Store, action, entity string) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND entity_type=?`, action, entity).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ADM-04: creating a user records what was created, roles included, as the
// edit row does.
func TestConfigCreateUserAuditsTheCreatedUser(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor := newRoleActor(t, s)
	adminRole := roleIDNamed(t, s, "Admin")
	id, err := s.CreateManagedUser(ctx, actor, "New.Person@Example.com", " New Person ", "hash", true, []int64{adminRole})
	if err != nil {
		t.Fatal(err)
	}
	var after string
	if err := s.DB().QueryRow(`SELECT COALESCE(after_json,'') FROM audit_log WHERE action='create' AND entity_type='user' AND entity_id=?`, id).Scan(&after); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Name    string  `json:"name"`
		Email   string  `json:"email"`
		Active  bool    `json:"active"`
		RoleIDs []int64 `json:"role_ids"`
	}
	if err := json.Unmarshal([]byte(after), &got); err != nil {
		t.Fatalf("after_json %q: %v", after, err)
	}
	if got.Name != "New Person" || got.Email != "new.person@example.com" || !got.Active || len(got.RoleIDs) != 1 || got.RoleIDs[0] != adminRole {
		t.Fatalf("create audit after = %s", after)
	}
}

// ADM-10: a project and a head created from the budget planner each get
// their own create row, in the plan's transaction. An existing project and
// head (the positive control) get none.
func TestConfigPlannerCreatesAuditProjectAndHead(t *testing.T) {
	s, actor, plan := plannerFixture(t)
	projectsBefore := configAuditCount(t, s, "create", "project")
	headsBefore := configAuditCount(t, s, "create", "head")
	plan.Projects = append(plan.Projects, PlanProject{Name: "Planner Proj", Heads: []PlanHead{{Name: "Planner Head", Lines: []PlanLine{{Description: "line", Amount: 100000}}}}})
	plannerSave(t, s, actor, plan, false)
	if n := configAuditCount(t, s, "create", "project") - projectsBefore; n != 1 {
		t.Fatalf("project create rows = %d, want 1", n)
	}
	if n := configAuditCount(t, s, "create", "head") - headsBefore; n != 1 {
		t.Fatalf("head create rows = %d, want 1", n)
	}
	var summary, after string
	if err := s.DB().QueryRow(`SELECT summary, after_json FROM audit_log WHERE action='create' AND entity_type='head' ORDER BY id DESC LIMIT 1`).Scan(&summary, &after); err != nil {
		t.Fatal(err)
	}
	if summary != "Created head Planner Head" || !strings.Contains(after, `"name":"Planner Head"`) {
		t.Fatalf("head row = %q %s", summary, after)
	}
}

// ADM-11: switching Accounts review to the state it is already in writes no
// audit row; a real change still does.
func TestConfigAccountsReviewSwitchNoChangeNoAudit(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor := newRoleActor(t, s)
	before := configAuditCount(t, s, "settings", "app_setting")
	if err := s.SetAccountsReviewEnabled(ctx, actor, false); err != nil {
		t.Fatal(err)
	}
	if n := configAuditCount(t, s, "settings", "app_setting") - before; n != 0 {
		t.Fatalf("off→off wrote %d audit rows, want 0", n)
	}
	// Positive control: on, then off, each audited.
	withRole(t, s, actor, "am@example.com", "Acc Manager", "Accounts Manager")
	if err := s.SetAccountsReviewEnabled(ctx, actor, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAccountsReviewEnabled(ctx, actor, false); err != nil {
		t.Fatal(err)
	}
	if n := configAuditCount(t, s, "settings", "app_setting") - before; n != 2 {
		t.Fatalf("on then off wrote %d audit rows, want 2", n)
	}
}

// ADM-11: a statutory category saved unchanged writes no audit row. A real
// change is audited with snake_case keys, like every other row.
func TestConfigStatutoryCategoryNoChangeNoAudit(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor := newRoleActor(t, s)
	cats, err := s.ListStatutoryCategories(ctx, false)
	if err != nil || len(cats) == 0 {
		t.Fatalf("categories: %v %v", cats, err)
	}
	c := cats[0]
	before := configAuditCount(t, s, "update", "statutory_category")
	if _, err := s.UpsertStatutoryCategory(ctx, actor, c.ID, c.Name, c.DefaultAuthority, c.Active, c.SortOrder); err != nil {
		t.Fatal(err)
	}
	if n := configAuditCount(t, s, "update", "statutory_category") - before; n != 0 {
		t.Fatalf("an unchanged save wrote %d audit rows, want 0", n)
	}
	if _, err := s.UpsertStatutoryCategory(ctx, actor, c.ID, c.Name, "New authority", c.Active, c.SortOrder); err != nil {
		t.Fatal(err)
	}
	if n := configAuditCount(t, s, "update", "statutory_category") - before; n != 1 {
		t.Fatalf("a change wrote %d audit rows, want 1", n)
	}
	var beforeJSON, afterJSON string
	if err := s.DB().QueryRow(`SELECT before_json, after_json FROM audit_log WHERE entity_type='statutory_category' ORDER BY id DESC LIMIT 1`).Scan(&beforeJSON, &afterJSON); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(afterJSON, `"default_authority":"New authority"`) || !strings.Contains(beforeJSON, `"sort_order"`) || strings.Contains(afterJSON, `"ID"`) {
		t.Fatalf("audit keys are not snake_case: before %s after %s", beforeJSON, afterJSON)
	}
}

// ADM-11: a role saved with its name and description unchanged writes no
// "Updated role" row; a rename still does.
func TestConfigRoleSaveUnchangedNameNoAudit(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor := newRoleActor(t, s)
	id, err := s.CreateRole(ctx, actor, "User Manager", "desc")
	if err != nil {
		t.Fatal(err)
	}
	before := configAuditCount(t, s, "update", "role")
	if err := s.UpdateRole(ctx, actor, id, "User Manager", "desc"); err != nil {
		t.Fatal(err)
	}
	if n := configAuditCount(t, s, "update", "role") - before; n != 0 {
		t.Fatalf("an unchanged role save wrote %d rows, want 0", n)
	}
	if err := s.UpdateRole(ctx, actor, id, "User Manager", "new desc"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRole(ctx, actor, id, "People Manager", "new desc"); err != nil {
		t.Fatal(err)
	}
	if n := configAuditCount(t, s, "update", "role") - before; n != 2 {
		t.Fatalf("two changes wrote %d rows, want 2", n)
	}
}

// ADM-12: locking a month that is already locked is refused and keeps the
// first lock's actor, time and reason.
func TestConfigRelockIsRefusedAndKeepsTheFirstLock(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	first := newRoleActor(t, s)
	second := seedUser(t, s, "second@example.com", "Second Admin", "admin")
	if err := s.LockMonth(ctx, first, "2026-11", "close Nov"); err != nil {
		t.Fatal(err)
	}
	locks := configAuditCount(t, s, "lock", "month_lock")
	err := s.LockMonth(ctx, second, "2026-11", "second lock overwrites")
	if !errors.Is(err, ErrMonthAlreadyLocked) {
		t.Fatalf("re-lock = %v, want ErrMonthAlreadyLocked", err)
	}
	lock, err := s.MonthLock(ctx, "2026-11")
	if err != nil {
		t.Fatal(err)
	}
	if lock.LockedBy != first.ID || lock.Reason != "close Nov" {
		t.Fatalf("lock = %+v, want the first lock kept", lock)
	}
	if n := configAuditCount(t, s, "lock", "month_lock"); n != locks {
		t.Fatalf("refused re-lock wrote an audit row")
	}
	// Positive control: after an unlock the month locks again.
	if err := s.UnlockMonth(ctx, first, "2026-11", "reopen"); err != nil {
		t.Fatal(err)
	}
	if err := s.LockMonth(ctx, second, "2026-11", "close again"); err != nil {
		t.Fatalf("lock after unlock: %v", err)
	}
}

// ADM-15: the built-in Employee advance category cannot be deleted; another
// unused category still can.
func TestConfigBuiltInEmployeeAdvanceCannotBeDeleted(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor := newRoleActor(t, s)
	cats, err := s.ListRecoverableCategories(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var advance, other RecoverableCategory
	for _, c := range cats {
		if c.Code == "employee_advance" {
			advance = c
		} else if other.ID == 0 {
			other = c
		}
	}
	if advance.ID == 0 || other.ID == 0 || !advance.BuiltIn() || other.BuiltIn() {
		t.Fatalf("categories = %+v", cats)
	}
	err = s.DeleteRecoverableCategory(ctx, actor, advance.ID)
	if !errors.Is(err, ErrForbidden) || !strings.Contains(strings.ToLower(err.Error()), "deactivate") {
		t.Fatalf("delete built-in = %v, want a refusal offering deactivation", err)
	}
	var kept int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM recoverable_categories WHERE code='employee_advance'`).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("the built-in category is gone: %d %v", kept, err)
	}
	if err := s.DeleteRecoverableCategory(ctx, actor, other.ID); err != nil {
		t.Fatalf("delete an unused ordinary category: %v", err)
	}
}
