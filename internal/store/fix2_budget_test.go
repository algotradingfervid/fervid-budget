package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// V-bud-02 / decision 15: an approved request whose head was retired cannot be
// taken for processing; the refusal names the head and who must act, and no
// reservation is left behind.
func TestFix2BudReserveRefusedOnRetiredHead(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	accountant, requester, managerID, headID := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, managerID, headID, 50000, 50000)
	if _, err := s.DB().ExecContext(ctx, `UPDATE heads SET active=0 WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
	req, err := s.Request(ctx, id)
	if err != nil || !req.ChargesRetired {
		t.Fatalf("Request.ChargesRetired = %v (%v), want true", req.ChargesRetired, err)
	}
	err = s.ReserveRequest(ctx, accountant, id)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("ReserveRequest on a retired head = %v, want a validation refusal", err)
	}
	for _, want := range []string{"The head Operations / Rent was retired", "An administrator must reactivate it"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q lacks %q", err, want)
		}
	}
	if got := requestStatus(t, s, id); got != "approved" {
		t.Fatalf("status after refused reserve = %q, want approved", got)
	}
	// Reactivated, it can be taken.
	if _, err := s.DB().ExecContext(ctx, `UPDATE heads SET active=1 WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveRequest(ctx, accountant, id); err != nil {
		t.Fatalf("ReserveRequest after reactivation: %v", err)
	}
}

// A retired project counts too, and is named as the project.
func TestFix2BudRetiredProjectIsNamedAsProject(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	accountant, requester, managerID, headID := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, managerID, headID, 50000, 50000)
	if _, err := s.DB().ExecContext(ctx, `UPDATE projects SET active=0 WHERE id=?`, projectOfHead(t, s, headID)); err != nil {
		t.Fatal(err)
	}
	err := s.ReserveRequest(ctx, accountant, id)
	if err == nil || !strings.Contains(err.Error(), "The project Operations was retired") {
		t.Fatalf("ReserveRequest on a retired project = %v, want it to name the project", err)
	}
}

// The payment refusal names the retired head and the remedy.
func TestFix2BudPaymentRefusalNamesHead(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	if _, err := s.DB().ExecContext(ctx, `UPDATE heads SET active=0 WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
	_, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: headID, PaidOn: "2026-07-01", Amount: 10000, VendorPayee: "X"})
	if !errors.Is(err, ErrInactiveHead) || !strings.Contains(err.Error(), "The head Operations / Rent was retired. Ask an administrator to reactivate it before paying.") {
		t.Fatalf("CreatePayment on a retired head = %v", err)
	}
}

// V-bud-11 / decision 20: approved-but-unpaid on a head is the approved
// amount less what is paid, over requests still waiting for payment.
func TestFix2BudHeadApprovedUnpaid(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	_, requester, managerID, headID := seedRequestParty(t, s)
	seedApprovedRequest(t, s, 1, requester.ID, managerID, headID, 50000, 40000)
	seedApprovedRequest(t, s, 2, requester.ID, managerID, headID, 70000, 70000)
	done := seedApprovedRequest(t, s, 3, requester.ID, managerID, headID, 90000, 90000)
	if _, err := s.DB().ExecContext(ctx, `UPDATE payment_requests SET status='completed' WHERE id=?`, done); err != nil {
		t.Fatal(err)
	}
	got, err := s.HeadApprovedUnpaid(ctx, headID, lfholdMonthStart())
	if err != nil || got.ThisMonth+got.Earlier != 110000 {
		t.Fatalf("HeadApprovedUnpaid = %+v (%v), want 110000 in all", got, err)
	}
}

// V-bud-06 / decision 18: a retired head's budget for this month may be
// released while nothing has been paid against it this month, and not once
// something has.
func TestFix2BudReleaseRetiredHeadThisMonth(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	_, paidHead := fix2budHeadNamed(t, s, "Paid")
	month := s.thisMonth()
	for _, h := range []int64{headID, paidHead} {
		if err := draftSetBudget(s, ctx, actor, h, month, 500000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreatePayment(ctx, actor, PaymentInput{HeadID: paidHead, PaidOn: s.now().In(time.Local).Format("2006-01-02"), Amount: 1000, VendorPayee: "X"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE heads SET active=0`); err != nil {
		t.Fatal(err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, month, 0); err != nil {
		t.Fatalf("releasing this month's unspent budget: %v", err)
	}
	if err := draftSetBudget(s, ctx, actor, paidHead, month, 0); !errors.Is(err, ErrValidation) {
		t.Fatalf("releasing a budget with a payment this month = %v, want refused", err)
	}
	var summary string
	if err := s.DB().QueryRowContext(ctx, `SELECT summary FROM audit_log WHERE entity_type='budget' ORDER BY id DESC LIMIT 1`).Scan(&summary); err != nil || !strings.Contains(summary, "(released: the head is retired)") {
		t.Fatalf("release audit = %q (%v)", summary, err)
	}
}

// V-bud-19: a head whose project was retired is refused in the project's
// words, and its release is audited as the project's.
func TestFix2BudRetiredProjectWording(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headID := seedActorAndHead(t, s)
	next := time.Now().AddDate(0, 1, 0).Format("2006-01")
	if err := draftSetBudget(s, ctx, actor, headID, next, 500000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE projects SET active=0`); err != nil {
		t.Fatal(err)
	}
	err := draftSetBudget(s, ctx, actor, headID, next, 600000)
	if err == nil || !strings.Contains(err.Error(), "Operations / Rent is in the retired project Operations. Reactivate the project before changing its budget.") {
		t.Fatalf("refusal = %v", err)
	}
	if err := draftSetBudget(s, ctx, actor, headID, next, 0); err != nil {
		t.Fatal(err)
	}
	var summary string
	if err := s.DB().QueryRowContext(ctx, `SELECT summary FROM audit_log WHERE entity_type='budget' ORDER BY id DESC LIMIT 1`).Scan(&summary); err != nil || !strings.Contains(summary, "(released: the project is retired)") {
		t.Fatalf("release audit = %q (%v)", summary, err)
	}
}

// V-bud-04: saving the planner after detailing one head leaves the other
// heads, shown as a made-up "Monthly allocation" line, as plain amounts.
func TestFix2BudPlannerSaveKeepsUntouchedHeadsPlain(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headA := seedActorAndHead(t, s)
	headB := seedHead(t, s, "Travel Co", "Travel")
	month := "2026-12"
	for _, h := range []int64{headA, headB} {
		if err := draftSetBudget(s, ctx, actor, h, month, 500000); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := s.BudgetPlan(ctx, month)
	if err != nil {
		t.Fatal(err)
	}
	for pi := range plan.Projects {
		for hi := range plan.Projects[pi].Heads {
			h := &plan.Projects[pi].Heads[hi]
			if h.ID == headA {
				h.Lines = []PlanLine{{Description: "Cement", Amount: 300000}, {Description: "Steel", Amount: 260000}}
			}
		}
	}
	if err := s.SaveBudgetPlan(ctx, actor, plan, true); err != nil {
		t.Fatal(err)
	}
	detailed, err := s.DetailedBudgetHeads(ctx, month)
	if err != nil {
		t.Fatal(err)
	}
	if !detailed[headA] || detailed[headB] {
		t.Fatalf("detailed heads = %v, want only %d", detailed, headA)
	}
}

// V-bud-15: a head whose lines add up past money.MaxAmount is refused,
// naming the head.
func TestFix2BudPlannerHeadOverMaxNamed(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headA := seedActorAndHead(t, s)
	plan := BudgetPlan{Month: "2026-12", Projects: []PlanProject{{ID: projectOfHead(t, s, headA), Heads: []PlanHead{{ID: headA,
		Lines: []PlanLine{{Description: "A", Amount: 90_000_000_000}, {Description: "B", Amount: 20_000_000_000}}}}}}}
	err := s.SaveBudgetPlan(ctx, actor, plan, false)
	if err == nil || !strings.Contains(err.Error(), "Operations / Rent comes to ₹1,10,00,00,000.00, but one head can be budgeted at most ₹1,00,00,00,000.00") {
		t.Fatalf("SaveBudgetPlan = %v", err)
	}
}

// V-bud-20: a project and head added in the planner go after the others.
func TestFix2BudPlannerNewItemsGoLast(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor, headA := seedActorAndHead(t, s)
	if _, err := s.DB().ExecContext(ctx, `UPDATE projects SET sort_order=5; UPDATE heads SET sort_order=7`); err != nil {
		t.Fatal(err)
	}
	plan := BudgetPlan{Month: "2026-12", Projects: []PlanProject{
		{ID: projectOfHead(t, s, headA), Heads: []PlanHead{{ID: headA, Lines: []PlanLine{{Description: "A", Amount: 100}}}, {Name: "Brand new head", Lines: []PlanLine{{Description: "B", Amount: 100}}}}},
		{Name: "Brand new project", Heads: []PlanHead{{Name: "Its head", Lines: []PlanLine{{Description: "C", Amount: 100}}}}},
	}}
	if err := s.SaveBudgetPlan(ctx, actor, plan, false); err != nil {
		t.Fatal(err)
	}
	var p, h int
	if err := s.DB().QueryRowContext(ctx, `SELECT (SELECT sort_order FROM projects WHERE name='Brand new project'), (SELECT sort_order FROM heads WHERE name='Brand new head')`).Scan(&p, &h); err != nil {
		t.Fatal(err)
	}
	if p != 6 || h != 8 {
		t.Fatalf("new project order %d, head order %d; want 6 and 8", p, h)
	}
}

// fix2budHeadNamed is seedActorAndHead for a second head in its own project.
func fix2budHeadNamed(t *testing.T, s *Store, name string) (User, int64) {
	t.Helper()
	return User{}, seedHead(t, s, "Project "+name, "Head "+name)
}

// V-bud-21: the grid search collapses spaces and matches "Project / Head".
func TestFix2BudGridSearchLabel(t *testing.T) {
	s := newTestStore(t)
	seedHead(t, s, "Pune Metro", "Cement and steel")
	for _, q := range []string{"pune  metro", "Pune Metro / Cement", "metro cement"} {
		g, err := s.Grid(t.Context(), "2026-04", "", q)
		if err != nil || len(g.Rows) != 1 {
			t.Errorf("search %q found %d rows (%v), want 1", q, len(g.Rows), err)
		}
	}
}
