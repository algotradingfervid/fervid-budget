package app

import (
	"strings"
	"testing"
)

// A locked month can no longer take a payment, so an unpaid head there is
// closed, not overdue.
func TestDuepillLockedMonthShowsNotPaidClosed(t *testing.T) {
	const month = "2026-02"
	if got := dueClass("5", month, "not-paid", true); got != "closed" {
		t.Errorf("locked unpaid class = %q, want closed", got)
	}
	if got := dueText("5", month, "not-paid", true); got != "Not paid (closed)" {
		t.Errorf("locked unpaid text = %q, want Not paid (closed)", got)
	}
	// Open months and paid heads are unchanged.
	if got := dueText("5", month, "not-paid", false); got != "Overdue" {
		t.Errorf("open past unpaid text = %q, want Overdue", got)
	}
	for _, status := range []string{"under", "on-track", "over", "unbudgeted"} {
		if got := dueText("5", month, status, true); got != "Payment recorded" {
			t.Errorf("locked %s text = %q, want Payment recorded", status, got)
		}
	}
	if got := dueText("5", month, "no-activity", true); got != "Usual day 5" {
		t.Errorf("locked no-activity text = %q, want Usual day 5", got)
	}
}

func TestDuepillLockedGridRowShowsNotPaidClosed(t *testing.T) {
	s := newAppTestServer(t)
	admin, head := s.seedHead("DuepillLock")
	const month = "2026-02"
	if err := draftSetBudget(s.st, s.ctx, admin, head, month, 100000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	if err := s.st.LockMonth(s.ctx, admin, month, "Closed"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	row := cut(s.get("/grid?month="+month), `<tr class="head`, `</tr>`)
	if !strings.Contains(row, `duepill closed">Not paid (closed)<`) {
		t.Fatalf("locked unpaid row lacks the closed pill: %s", row)
	}
	if strings.Contains(row, "Overdue") {
		t.Fatalf("locked unpaid row still says Overdue: %s", row)
	}
}
