package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// planRow reads month's budget_months row: whether it exists and its status.
func planRow(t *testing.T, s *Store, month string) (exists bool, status string) {
	t.Helper()
	err := s.DB().QueryRow(`SELECT 1, status FROM budget_months WHERE month=?`, month).Scan(&exists, &status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return exists, status
}

func auditCount(t *testing.T, s *Store, action string) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='month_lock' AND action=?`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ADM-03 / R1-12: locking and unlocking a month never creates a plan.
func TestR1MonthLockAndUnlockCreateNoPlan(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	actor, _ := seedActorAndHead(t, s)
	if err := s.LockMonth(ctx, actor, "2027-05", "year-end freeze"); err != nil {
		t.Fatal(err)
	}
	if exists, _ := planRow(t, s, "2027-05"); exists {
		t.Fatal("locking created a month plan")
	}
	plans, _, _, err := s.ListMonthPlans(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 || plans[0].Month != "2027-05" || !plans[0].Locked || !plans[0].LockOnly || plans[0].Status != "locked" {
		t.Fatalf("a locked month with no plan is listed by its lock alone: %+v", plans)
	}
	if err := s.UnlockMonth(ctx, actor, "2027-05", "freeze lifted"); err != nil {
		t.Fatal(err)
	}
	if exists, _ := planRow(t, s, "2027-05"); exists {
		t.Fatal("unlocking created a month plan")
	}
	if plans, _, _, _ := s.ListMonthPlans(ctx, 0); len(plans) != 0 {
		t.Fatalf("unlocked month with nothing in it is still listed: %+v", plans)
	}
}

// Positive control: a month that has a plan still has its status moved by the
// lock and the unlock, and both are audited.
func TestR1MonthLockAndUnlockKeepAnExistingPlanInStep(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	actor, _ := seedActorAndHead(t, s)
	if err := s.CreateMonthPlan(ctx, actor, "2026-03", ""); err != nil {
		t.Fatal(err)
	}
	draftPublishAll(t, s)
	if err := s.LockMonth(ctx, actor, "2026-03", "closed"); err != nil {
		t.Fatal(err)
	}
	if _, status := planRow(t, s, "2026-03"); status != "locked" {
		t.Fatalf("plan status after lock %q", status)
	}
	plans, _, _, _ := s.ListMonthPlans(ctx, 0)
	if len(plans) != 1 || plans[0].LockOnly || !plans[0].Locked {
		t.Fatalf("planned locked month %+v", plans)
	}
	if err := s.UnlockMonth(ctx, actor, "2026-03", "reopened"); err != nil {
		t.Fatal(err)
	}
	if _, status := planRow(t, s, "2026-03"); status != "open" {
		t.Fatalf("plan status after unlock %q", status)
	}
	if auditCount(t, s, "lock") != 1 || auditCount(t, s, "unlock") != 1 {
		t.Fatal("lock and unlock are each audited once")
	}
}

// R1-12: unlocking a month that is not locked is refused and writes nothing.
func TestR1MonthUnlockRefusesAMonthThatIsNotLocked(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	actor, _ := seedActorAndHead(t, s)
	if err := s.UnlockMonth(ctx, actor, "2026-04", "never locked"); !errors.Is(err, ErrMonthNotLocked) {
		t.Fatalf("unlock of an open month: %v", err)
	}
	if exists, _ := planRow(t, s, "2026-04"); exists {
		t.Fatal("refused unlock created a plan")
	}
	if n := auditCount(t, s, "unlock"); n != 0 {
		t.Fatalf("refused unlock wrote %d audit rows", n)
	}
	// A second unlock of a month that was locked once is refused the same way.
	if err := s.LockMonth(ctx, actor, "2026-04", "closed"); err != nil {
		t.Fatal(err)
	}
	if err := s.UnlockMonth(ctx, actor, "2026-04", "reopen"); err != nil {
		t.Fatalf("positive control: %v", err)
	}
	if err := s.UnlockMonth(ctx, actor, "2026-04", "again"); !errors.Is(err, ErrMonthNotLocked) {
		t.Fatalf("second unlock: %v", err)
	}
}
