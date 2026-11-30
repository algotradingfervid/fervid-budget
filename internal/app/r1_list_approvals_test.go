package app

import (
	"fmt"
	"strings"
	"testing"
)

// QUA-01 (R1-5): the approver's Decided tab pages through every decision,
// newest first, instead of showing only the oldest 200.
func TestR1ListDecidedTabPagesNewestFirst(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("QUA01")
	requester := s.seedRequester("qua01@example.test", "Kiran Rao", "KiranPass12345")
	const n = 205
	ids := make([]int64, n) // ids[0] is the oldest decision
	for i := range n {
		ids[i] = s.insertRequest(t, map[string]any{
			"number": requestNumber(5000 + i), "status": "rejected", "decision_reason": "no", "treatment": "budget", "type": "reimbursement",
			"project_id": projectOf(t, s, headID), "head_id": headID, "amount": int64(1000 + i),
			"purpose": "Decided", "short_title": "Decided", "expense_date": "2026-07-01",
			"vendor_payee": "Payee", "requester_id": requester.ID, "manager_id": admin.ID,
			"submitted_at": sqlNow, "created_at": fmt.Sprintf("2026-01-01 00:%02d:%02d", i/60, i%60),
		})
		decidedAuditRow(t, s, ids[i], admin.ID, "reject")
	}
	s.loginAdmin()

	first := s.get("/approvals?bucket=decided")
	mustContain(t, "decided page 1", first, "Showing 1–200 of 205", `href="/approvals?bucket=decided&amp;q=&amp;offset=200"`)
	newest, oldest := fmt.Sprintf(`href="/requests/%d"`, ids[n-1]), fmt.Sprintf(`href="/requests/%d"`, ids[0])
	if !strings.Contains(first, newest) || strings.Contains(first, oldest) {
		t.Fatalf("page 1 should start at the newest decision and leave out the oldest")
	}
	if strings.Index(first, newest) > strings.Index(first, fmt.Sprintf(`href="/requests/%d"`, ids[n-2])) {
		t.Errorf("page 1 is not newest first")
	}

	second := s.get("/approvals?bucket=decided&offset=200")
	mustContain(t, "decided page 2", second, "Showing 201–205 of 205", oldest, "← Previous")
	if strings.Contains(second, newest) || strings.Contains(second, "Next →") {
		t.Errorf("page 2 should hold only the five oldest decisions, with no next page")
	}
}

// Positive control: a short tab shows no pager and keeps longest-waiting first.
func TestR1ListShortApprovalTabHasNoPager(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("QUA01 short")
	requester := s.seedRequester("qua01s@example.test", "Kiran Rao", "KiranPass12345")
	older := s.seedPendingRequest(6001, requester.ID, admin.ID, headID, 1000)
	newer := s.seedPendingRequest(6002, requester.ID, admin.ID, headID, 2000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET created_at='2026-01-01 00:00:00' WHERE id=?`, older); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := s.get("/approvals?bucket=to-approve")
	if strings.Contains(body, "Showing ") || strings.Contains(body, "Next →") {
		t.Errorf("a two-row tab shows a pager")
	}
	if strings.Index(body, fmt.Sprintf(`href="/requests/%d"`, older)) > strings.Index(body, fmt.Sprintf(`href="/requests/%d"`, newer)) {
		t.Errorf("To approve should keep the longest-waiting request first")
	}
}
