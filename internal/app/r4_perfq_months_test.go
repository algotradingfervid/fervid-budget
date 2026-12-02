package app

import (
	"testing"
)

// ADM-07 (R4-9): on /months a month listed for a payment alone shows a "No
// plan" pill, not Open, and the nav badge counts only the Open pills.
func TestR4PerfqMonthsPaymentOnlyMonthShowsNoPlan(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Months")
	if err := s.st.CreateMonthPlan(s.ctx, admin, "2026-06", ""); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`, headID, "2026-11-30", 5000, "Payee", admin.ID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := s.get("/months")
	mustContain(t, "months", body, `<span class="pill noplan">No plan</span>`, `<span class="pill open">Published</span>`)
	if got := sideNavBadge(t, body, "/months", "Monthly plans"); got != 1 {
		t.Fatalf("Monthly plans badge = %d, want 1 (the one Open pill)", got)
	}
}
