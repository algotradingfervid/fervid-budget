package store

import (
	"testing"
)

// r4PerfqMonthStatuses maps every month /months lists, over all its pages,
// to the status its pill shows.
func r4PerfqMonthStatuses(t *testing.T, s *Store) map[string]string {
	t.Helper()
	out := map[string]string{}
	for offset := 0; ; offset += MonthPlanPageSize {
		plans, total, _, err := s.ListMonthPlans(t.Context(), offset)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range plans {
			out[p.Month] = p.Status
		}
		if offset+MonthPlanPageSize >= total {
			return out
		}
	}
}

// r4PerfqOpenPills counts the months whose pill reads Open.
func r4PerfqOpenPills(statuses map[string]string) int {
	n := 0
	for _, status := range statuses {
		if status == "open" || status == "draft" {
			n++
		}
	}
	return n
}

// ADM-07 / QUA-09 (R4-9): only a month with an open plan shows the Open pill,
// and the Monthly plans badge counts exactly those pills. A month listed for
// a payment alone shows "No plan" and is not counted; a locked month, with or
// without a plan, shows Locked and is not counted.
func TestR4PerfqMonthsBadgeEqualsTheOpenPills(t *testing.T) {
	s, ctx, actor, headID := newBadgeStore(t)
	perms := NewPermissionSet(AllGrants(), nil)
	restore := badgeCacheTTL
	badgeCacheTTL = 0
	t.Cleanup(func() { badgeCacheTTL = restore })

	for _, month := range []string{"2026-06", "2026-12", "2026-08", "2026-09"} {
		if err := s.CreateMonthPlan(ctx, actor, month, ""); err != nil {
			t.Fatal(err)
		}
	}
	draftPublishAll(t, s)
	// 2026-11 and 2026-09 have payments; 2026-11 has no plan. 2026-08 is
	// planned and locked; 2026-02 is locked with nothing else.
	for _, paidOn := range []string{"2026-11-30", "2026-09-10"} {
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`, headID, paidOn, 5000, "Payee", actor.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, month := range []string{"2026-08", "2026-02"} {
		if err := s.LockMonth(ctx, actor, month, "Closed"); err != nil {
			t.Fatal(err)
		}
	}

	statuses := r4PerfqMonthStatuses(t, s)
	want := map[string]string{"2026-12": "open", "2026-11": "noplan", "2026-09": "open", "2026-08": "locked", "2026-06": "open", "2026-02": "locked"}
	for month, status := range want {
		if statuses[month] != status {
			t.Errorf("%s shows %q, want %q", month, statuses[month], status)
		}
	}
	badge := func() int {
		t.Helper()
		counts, err := s.BadgeCounts(ctx, actor.ID, perms)
		if err != nil {
			t.Fatal(err)
		}
		return counts["open_months"]
	}
	if open := r4PerfqOpenPills(statuses); open != 3 || badge() != open {
		t.Fatalf("Monthly plans badge = %d, the list shows %d Open pills; want 3 and 3", badge(), open)
	}

	// Positive control: unlocking a planned month makes it Open in both.
	if err := s.UnlockMonth(ctx, actor, "2026-08", "Reopened"); err != nil {
		t.Fatal(err)
	}
	statuses = r4PerfqMonthStatuses(t, s)
	if open := r4PerfqOpenPills(statuses); statuses["2026-08"] != "open" || open != 4 || badge() != open {
		t.Fatalf("after unlocking, 2026-08 shows %q, the list shows %d Open pills and the badge says %d; want open, 4 and 4", statuses["2026-08"], open, badge())
	}
}
