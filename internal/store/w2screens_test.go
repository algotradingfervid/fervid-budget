package store

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

// N7: a head goes live in a locked month only if it went live strictly
// before the lock. A publish in the same second as the lock is after it, in
// the grid, its CSV's rows (the same query), the Monthly plans head count and
// the report alike; one second earlier it counts.
func TestW2screensSameSecondPublishStaysOutOfLockedMonth(t *testing.T) {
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
	if err := s.PublishMonth(ctx, actor, "2027-01"); err != nil {
		t.Fatal(err)
	}
	// The existing head went live well before the lock; the two published
	// heads went live in exactly the lock's second.
	for _, q := range []string{
		`UPDATE month_locks SET locked_at=datetime('now','-1 minute')`,
		`UPDATE heads SET created_at=datetime('now','-2 minutes'), live_at=NULL WHERE id=` + strconv.FormatInt(rent, 10),
		`UPDATE heads SET live_at=(SELECT locked_at FROM month_locks WHERE month='2026-06') WHERE live_at IS NOT NULL`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	var published int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM heads h JOIN month_locks ml ON ml.month='2026-06' WHERE datetime(h.live_at)=datetime(ml.locked_at)`).Scan(&published); err != nil || published != 2 {
		t.Fatalf("heads live in the lock's second = %d (%v), want 2", published, err)
	}
	june := func() string {
		g, err := s.Grid(ctx, "2026-06", "", "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range g.Rows {
			out = append(out, r.Project+"/"+r.Head)
		}
		return strings.Join(out, ",")
	}
	headCount := func() int {
		plans, _, _, err := s.ListMonthPlans(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range plans {
			if p.Month == "2026-06" {
				return p.HeadCount
			}
		}
		return -1
	}
	reportRows := func() int {
		rep, err := s.Report(ctx, "2026-06", "2026-06", "heads")
		if err != nil {
			t.Fatal(err)
		}
		return len(rep)
	}
	if got := june(); strings.Contains(got, "Procurement") || strings.Contains(got, "Courier Draft") {
		t.Errorf("locked June grid shows heads published in the lock's second: %q", got)
	}
	if n := headCount(); n != 1 {
		t.Errorf("Monthly plans June head count = %d, want 1", n)
	}
	if n := reportRows(); n != 1 {
		t.Errorf("June report rows = %d, want 1", n)
	}
	// One second before the lock, they were live when it was locked.
	if _, err := s.db.Exec(`UPDATE heads SET live_at=datetime(live_at,'-1 second') WHERE live_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if got := june(); !strings.Contains(got, "Procurement") || !strings.Contains(got, "Courier Draft") {
		t.Errorf("locked June grid lacks heads live a second before the lock: %q", got)
	}
	if n := headCount(); n != 3 {
		t.Errorf("Monthly plans June head count = %d, want 3", n)
	}
}
