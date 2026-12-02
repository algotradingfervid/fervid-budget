package store

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// Round 2, task DEACT: what retiring a project or head, or deactivating a
// user, affects (R2-20), and the master and month-plan refusals around them.

// r2DeactIDs is the request ids of an OpenRequest list.
func r2DeactIDs(open []OpenRequest) []int64 {
	var ids []int64
	for _, o := range open {
		ids = append(ids, o.ID)
	}
	return ids
}

// ADM-02: a head or project used only on a split line of an open statutory
// request is listed, with the line it is on. The request's own head (line 1)
// is the positive control.
func TestR2DeactOpenRequestsIncludeSplitLines(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	f := newSplitFixture(t, s)
	id := seedStatutoryRequest(t, s, f, 1, "epf", 500000, f.line(t, s, f.headA, 300000), f.line(t, s, f.headB, 200000))
	other := seedHead(t, s, "Elsewhere", "Unused")

	for _, tc := range []struct {
		name  string
		list  func() (OpenRequestList, error)
		lines []int
	}{
		{"line 1's head (the request's own)", func() (OpenRequestList, error) { return s.OpenRequestsForHead(ctx, f.headA) }, []int{1}},
		{"line 2's head", func() (OpenRequestList, error) { return s.OpenRequestsForHead(ctx, f.headB) }, []int{2}},
		{"line 2's project", func() (OpenRequestList, error) { return s.OpenRequestsForProject(ctx, projectOfHead(t, s, f.headB)) }, []int{2}},
	} {
		list, err := tc.list()
		if err != nil {
			t.Fatal(err)
		}
		got := list.Rows
		if len(got) != 1 || got[0].ID != id || !reflect.DeepEqual(got[0].SplitLines, tc.lines) {
			t.Fatalf("%s: open requests %+v, want request %d on split lines %v", tc.name, got, id, tc.lines)
		}
	}
	if list, err := s.OpenRequestsForHead(ctx, other); err != nil || len(list.Rows) != 0 {
		t.Fatalf("an unused head lists %v (err %v), want nothing", r2DeactIDs(list.Rows), err)
	}
	// A plain request on its own head carries no split lines.
	plain := seedApprovedRequest(t, s, 2, f.req.ID, f.mgrID, other, 1000, 1000)
	if list, err := s.OpenRequestsForHead(ctx, other); err != nil || len(list.Rows) != 1 || list.Rows[0].ID != plain || list.Rows[0].SplitLines != nil {
		t.Fatalf("plain request: %+v (err %v)", list.Rows, err)
	}
	// A paid request no longer needs the head.
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='paid' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if list, err := s.OpenRequestsForHead(ctx, f.headB); err != nil || len(list.Rows) != 0 {
		t.Fatalf("a paid split request is still listed: %v (err %v)", r2DeactIDs(list.Rows), err)
	}
}

// The listing and its split-line numbering read payment_requests and
// request_splits through the head or project indexes: neither table is
// scanned, and the listing does not walk every open request by status.
func TestR2DeactOpenRequestsWithSplitsUseIndexes(t *testing.T) {
	s := newTestStore(t)
	for column, want := range map[string]map[string][]string{
		"head_id":    {"listing": {"idx_requests_head_status", "idx_request_splits_head"}, "numbering": {"idx_request_splits_head"}},
		"project_id": {"listing": {"idx_requests_project_status", "idx_request_splits_project"}, "numbering": {"idx_request_splits_project"}},
	} {
		for name, query := range map[string]string{
			"listing":   `SELECT id FROM payment_requests WHERE ` + openOnColumnWhere(column),
			"numbering": splitLinesOnColumnSQL(column),
		} {
			rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+query, 1, 1)
			if err != nil {
				t.Fatalf("%s %s: %v", column, name, err)
			}
			var plan []string
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			rows.Close()
			for _, line := range plan {
				if strings.HasPrefix(line, "SCAN payment_requests") || strings.HasPrefix(line, "SCAN request_splits") {
					t.Errorf("%s %s scans a table:\n%s", column, name, strings.Join(plan, "\n"))
					break
				}
			}
			for _, index := range want[name] {
				if !strings.Contains(strings.Join(plan, "\n"), index) {
					t.Errorf("%s %s does not use %s:\n%s", column, name, index, strings.Join(plan, "\n"))
				}
			}
		}
	}
}

func TestR2DeactSplitLineNote(t *testing.T) {
	for lines, want := range map[string]string{"": "", "2": "On split line 2", "1,3": "On split lines 1, 3"} {
		var o OpenRequest
		for _, n := range strings.Split(lines, ",") {
			if n != "" {
				o.SplitLines = append(o.SplitLines, int(n[0]-'0'))
			}
		}
		if got := o.SplitLineNote(); got != want {
			t.Errorf("SplitLineNote(%v) = %q, want %q", o.SplitLines, got, want)
		}
	}
}

// ADM-02 / R2-20: paying a split request whose second line sits on a retired
// project names that line. Reactivating it lets the same payment through.
func TestR2DeactPaymentRefusalNamesTheInactiveSplitLine(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s)
	id := seedStatutoryRequest(t, s, f, 1, "epf", 500000, f.line(t, s, f.headA, 300000), f.line(t, s, f.headB, 200000))
	projectB := projectOfHead(t, s, f.headB)
	// Taken for processing before the project is retired: afterwards Take
	// for processing itself is refused (decision 15).
	if err := s.ReserveRequest(t.Context(), f.acc, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE projects SET active=0 WHERE id=?`, projectB); err != nil {
		t.Fatal(err)
	}
	_, err := payStatutory(t, s, f, id, 500000, "settled")
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "Split line 2 (Headquarters / Staff costs) is on an inactive project or head.") {
		t.Fatalf("payment error = %v, want it to name split line 2", err)
	}
	if _, err := s.DB().Exec(`UPDATE projects SET active=1 WHERE id=?`, projectB); err != nil {
		t.Fatal(err)
	}
	if _, err := payStatutory(t, s, f, id, 500000, "settled"); err != nil {
		t.Fatalf("positive control: payment with every line active: %v", err)
	}
}

// ADM-04 (self-reserved requests are held too) is pinned by
// TestDeactivationListsAssignedRequests in statutory_admin_test.go.

// ADM-07: the active users who have this person as default approver.
func TestR2DeactUsersWithDefaultApprover(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	approver := seedUser(t, s, "meera@example.com", "Meera Manager", "admin")
	kiran := seedUser(t, s, "kiran@example.com", "Kiran Requester", "data_entry")
	asha := seedUser(t, s, "asha@example.com", "Asha Requester", "data_entry")
	gone := seedUser(t, s, "gone@example.com", "Gone Requester", "data_entry")
	seedUser(t, s, "other@example.com", "Other Requester", "data_entry")
	for _, id := range []int64{kiran.ID, asha.ID, gone.ID} {
		if _, err := s.DB().Exec(`UPDATE users SET default_approver_id=? WHERE id=?`, approver.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, gone.ID); err != nil {
		t.Fatal(err)
	}
	got, total, err := s.UsersWithDefaultApprover(ctx, approver.ID)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, u := range got {
		names = append(names, u.Name)
	}
	if !reflect.DeepEqual(names, []string{"Asha Requester", "Kiran Requester"}) || total != 2 {
		t.Fatalf("default approver for %v, want the two active users by name", names)
	}
	if got, total, err := s.UsersWithDefaultApprover(ctx, kiran.ID); err != nil || len(got) != 0 || total != 0 {
		t.Fatalf("nobody has Kiran as approver, got %v (err %v)", got, err)
	}
}

// ADM-10: saving or checking a project or head that does not exist is not
// found, not an internal error.
func TestR2DeactUnknownProjectOrHeadIsNotFound(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	headID := seedHead(t, s, "Operations", "Rent")
	projectID := projectOfHead(t, s, headID)
	if _, err := s.UpsertProject(ctx, 9999, "Ghost", true, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpsertProject unknown id = %v, want ErrNotFound", err)
	}
	if _, err := s.UpsertHead(ctx, 9999, projectID, "Ghost", "", true, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpsertHead unknown id = %v, want ErrNotFound", err)
	}
	if _, err := s.ProjectIsActive(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("ProjectIsActive unknown id = %v, want ErrNotFound", err)
	}
	if _, err := s.HeadIsActive(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("HeadIsActive unknown id = %v, want ErrNotFound", err)
	}
	// Positive control: the real ones save and read.
	if _, err := s.UpsertProject(ctx, projectID, "Operations", true, 1); err != nil {
		t.Errorf("UpsertProject: %v", err)
	}
	if _, err := s.UpsertHead(ctx, headID, projectID, "Rent", "5", true, 1); err != nil {
		t.Errorf("UpsertHead: %v", err)
	}
	if active, err := s.HeadIsActive(ctx, headID); err != nil || !active {
		t.Errorf("HeadIsActive = %v, %v", active, err)
	}
}

// ADM-12: no new head under a retired project, and no head moved into one.
// A head already under a retired project still saves where it is.
func TestR2DeactNoHeadUnderARetiredProject(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	headID := seedHead(t, s, "Old Depot", "Fuel")
	retired := projectOfHead(t, s, headID)
	if _, err := s.UpsertProject(ctx, retired, "Old Depot", false, 1); err != nil {
		t.Fatal(err)
	}
	loose := seedHead(t, s, "Operations", "Rent")
	active := projectOfHead(t, s, loose)

	const want = "Old Depot is inactive. Reactivate the project before adding heads to it."
	if _, err := s.UpsertHead(ctx, 0, retired, "Tolls", "", true, 0); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), want) {
		t.Errorf("new head under a retired project = %v, want %q", err, want)
	}
	if _, err := s.UpsertHead(ctx, loose, retired, "Rent", "5", true, 1); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), want) {
		t.Errorf("head moved into a retired project = %v, want %q", err, want)
	}
	if _, err := s.UpsertHead(ctx, headID, retired, "Fuel and oil", "5", true, 1); err != nil {
		t.Errorf("positive control: renaming a head that is already under the retired project: %v", err)
	}
	if _, err := s.UpsertHead(ctx, 0, active, "Water", "", true, 0); err != nil {
		t.Errorf("positive control: new head under an active project: %v", err)
	}
}

// ADM-12: a budget cannot be set or changed on a retired head, or a head in a
// retired project. Resubmitting its existing amount unchanged is not a change.
func TestR2DeactNoBudgetChangeOnARetiredHead(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	if err := draftSetBudget(s, ctx, actor, headID, "2026-10", 50000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE heads SET active=0 WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
	const want = "Operations / Rent is inactive. Reactivate it before changing its budget."
	if err := draftSetBudget(s, ctx, actor, headID, "2026-10", 60000); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), want) {
		t.Errorf("budget change on a retired head = %v, want %q", err, want)
	}
	if err := draftSetBudget(s, ctx, actor, headID, "2026-11", 60000); !errors.Is(err, ErrValidation) {
		t.Errorf("new budget on a retired head = %v, want a refusal", err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, "2026-10", 50000); err != nil {
		t.Errorf("positive control: the unchanged amount resubmitted: %v", err)
	}
	if _, err := s.DB().Exec(`UPDATE heads SET active=1 WHERE id=?; UPDATE projects SET active=0 WHERE id=?`, headID, projectOfHead(t, s, headID)); err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, "2026-10", 60000); !errors.Is(err, ErrValidation) {
		t.Errorf("budget change on a head in a retired project = %v, want a refusal", err)
	}
	if _, err := s.DB().Exec(`UPDATE projects SET active=1`); err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, "2026-10", 60000); err != nil {
		t.Errorf("positive control: an active head's budget changes: %v", err)
	}
}

// r2DeactMonthAudits counts the budget_month audit rows for month.
func r2DeactMonthAudits(t *testing.T, s *Store, month string) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='budget_month' AND summary LIKE ?`, "%"+month+"%").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ADM-13: creating a month plan that already exists changes nothing and is not
// audited as created again. Copying budgets into it still works, and is
// audited as an update.
func TestR2DeactCreatingAnExistingMonthPlanIsNotAuditedAgain(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	if err := s.CreateMonthPlan(ctx, actor, "2026-03", ""); err != nil {
		t.Fatal(err)
	}
	if n := r2DeactMonthAudits(t, s, "2026-03"); n != 1 {
		t.Fatalf("first create wrote %d audit rows, want 1", n)
	}
	if err := s.CreateMonthPlan(ctx, actor, "2026-03", ""); err != nil {
		t.Fatalf("creating it again: %v", err)
	}
	if n := r2DeactMonthAudits(t, s, "2026-03"); n != 1 {
		t.Fatalf("creating an existing month again wrote %d audit rows, want 1", n)
	}

	// Copying into the existing month adds the budget and says so.
	if err := draftSetBudget(s, ctx, actor, headID, "2026-02", 70000); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMonthPlan(ctx, actor, "2026-03", "2026-02"); err != nil {
		t.Fatalf("copying into the existing month: %v", err)
	}
	var summary, action string
	if err := s.DB().QueryRow(`SELECT summary, action FROM audit_log WHERE entity_type='budget_month' ORDER BY id DESC LIMIT 1`).Scan(&summary, &action); err != nil {
		t.Fatal(err)
	}
	if action != "update" || summary != "Copied 1 budget from 2026-02 into monthly plan 2026-03" {
		t.Fatalf("copy into an existing month audited %q %q", action, summary)
	}
	if b, err := s.Budget(ctx, headID, "2026-03"); err != nil || b.Amount != 70000 {
		t.Fatalf("copied budget %+v (err %v)", b, err)
	}
}

// PERF-07: the planner's months come from plans and budgets alone, newest
// first, with the same budget totals as the monthly plans list; a month with
// only payments or only a lock has no budget to copy.
func TestR2DeactPlannedMonths(t *testing.T) {
	s := figuresFixture(t)
	ctx := t.Context()
	got, err := s.PlannedMonths(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plans, _, _, err := s.ListMonthPlans(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var want []MonthBudget
	for _, p := range plans {
		if p.LockOnly {
			continue
		}
		var exists bool
		if err := s.DB().QueryRow(`SELECT EXISTS(SELECT 1 FROM budget_months WHERE month=?) OR EXISTS(SELECT 1 FROM budgets WHERE month=?)`, p.Month, p.Month).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			want = append(want, MonthBudget{Month: p.Month, Budget: p.Budget})
		}
	}
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("planned months %+v, want %+v", got, want)
	}
}

// PERF-07: the newest month with a plan, a budget or a payment, read without
// aggregating the ledger; a lock alone does not count.
func TestR2DeactLatestPlannedMonth(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	if got, err := s.LatestPlannedMonth(ctx); err != nil || got != "" {
		t.Fatalf("empty store: %q (err %v)", got, err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, "2026-04", 1000); err != nil {
		t.Fatal(err)
	}
	if err := s.LockMonth(ctx, actor, "2031-01", "freeze"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LatestPlannedMonth(ctx); err != nil || got != "2026-04" {
		t.Fatalf("after a budget: %q (err %v), want 2026-04", got, err)
	}
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,entered_by) VALUES(?,?,?,?,?,?)`, headID, "2026-09-30", 500, "Acme", "neft", actor.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LatestPlannedMonth(ctx); err != nil || got != "2026-09" {
		t.Fatalf("after a payment: %q (err %v), want 2026-09", got, err)
	}
}
