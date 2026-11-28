package app

import (
	"net/http"
	"testing"
)

// POLISH-B 6: the Assigned to me tab's "₹X to transfer" covers every request
// the reader holds, not only the 200 rows one page of the queue shows (R1-5).
func TestR1PolishBAssignedTotalCoversMoreThanOnePage(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	const n = queuePageSize + 5
	for i := 0; i < n; i++ {
		s.insertRequest(t, map[string]any{
			"number": requestNumber(5000 + i), "status": "processing", "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(100000),
			"purpose": "Bulk", "vendor_payee": "Bulk Supplier", "requester_id": f.requester.ID, "manager_id": f.approverID,
			"approved_amount": int64(100000), "approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
			"processing_by": f.acc.ID, "processing_at": sqlNow,
		})
	}
	s.login(f.acc.Email, accPassword)
	page := s.get("/accounts-queue?tab=mine")
	// 205 requests of ₹1,000 each.
	mustContain(t, "assigned subtitle", page, "205 assigned to you · ₹2,05,000.00 to transfer")
}

// r1PolishBHeldRequest inserts one request held for payment by holderID.
func r1PolishBHeldRequest(t *testing.T, f reviewAppFixture, seq int, holderID int64) int64 {
	t.Helper()
	return f.s.insertRequest(t, map[string]any{
		"number": requestNumber(seq), "status": "processing", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, f.s, f.headID), "head_id": f.headID, "amount": int64(100000),
		"purpose": "Held", "vendor_payee": "Held Supplier", "requester_id": f.requester.ID, "manager_id": f.approverID,
		"approved_amount": int64(100000), "approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
		"processing_by": holderID, "processing_at": sqlNow,
	})
}

// POLISH-B review: when a held request's deduction lines cannot be read, the
// Assigned to me tab answers with an error rather than showing the whole
// amount as the net to transfer.
func TestR1PolishBAssignedTabRefusesUnreadableDeductions(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := r1PolishBHeldRequest(t, f, 6000, f.acc.ID)
	s.login(f.acc.Email, accPassword)

	// Positive control: a readable TDS line comes off the net.
	if _, err := s.st.DB().Exec(`INSERT INTO request_deductions(request_id,kind,section,rate,amount) VALUES(?,'tds','194C','2',2000)`, id); err != nil {
		t.Fatal(err)
	}
	resp := s.request(http.MethodGet, "/accounts-queue?tab=mine", nil, "")
	requireStatus(t, resp, http.StatusOK)
	mustContain(t, "readable deduction", responseBody(t, resp), "₹980.00")

	// A line whose stored amount is not a number cannot be read.
	if _, err := s.st.DB().Exec(`UPDATE request_deductions SET amount='not a number' WHERE request_id=?`, id); err != nil {
		t.Fatal(err)
	}
	resp = s.request(http.MethodGet, "/accounts-queue?tab=mine", nil, "")
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500\n%s", resp.StatusCode, firstLines(body))
	}
	mustNotContain(t, "unreadable deduction", body, "₹1,000.00")
}
