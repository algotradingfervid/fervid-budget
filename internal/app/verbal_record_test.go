package app

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// verbalRecordFixture plants a request Accounts paid on Kavita Rao's verbal
// approval (W1-B builds that path): urgent, completed, the stand-in approval
// set and one payment on 18 Nov. Arun Mehta raised it; the administrator is
// the accountant who checked and paid. A blank paidOn leaves it in processing
// with no payment.
func verbalRecordFixture(t *testing.T, s *appTestServer, seq int, paidOn string) (id, requesterID, approverID int64) {
	t.Helper()
	admin, headID := s.seedHead(fmt.Sprint("V", seq))
	requester := s.seedRequester(fmt.Sprintf("arun%d@example.test", seq), "Arun Mehta", "RequesterPass123")
	approverID = mustUserByEmail(t, s, "kavita@example.test")
	status := "completed"
	if paidOn == "" {
		status = "processing"
	}
	id = s.insertRequest(t, map[string]any{
		"number": requestNumber(seq), "status": status, "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, headID), "head_id": headID, "amount": int64(18500000),
		"purpose": "Generator alternator repair", "short_title": "Generator alternator repair", "vendor_payee": "Shakti Power Systems",
		"requester_id": requester.ID, "manager_id": approverID, "urgent": 1, "urgency_reason": "Site stopped",
		"approved_amount": int64(18500000), "approved_by": approverID, "approved_at": sqlNow,
		"processing_by": admin.ID, "processing_at": sqlNow, "submitted_at": sqlNow,
		"verbal_how": "phone", "verbal_on": "2026-11-18", "verbal_note": "Away at Pune audit till 21 Nov",
		"verbal_recorded_by": requester.ID, "verbal_checked_by": admin.ID, "paid_on_verbal": 1,
	})
	if paidOn != "" {
		if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'settled')`,
			headID, paidOn, int64(18500000), "Shakti Power Systems", admin.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	return id, requester.ID, approverID
}

func mustUserByEmail(t *testing.T, s *appTestServer, email string) int64 {
	t.Helper()
	if u, err := s.st.UserByEmail(s.ctx, email); err == nil {
		return u.ID
	}
	return seedSecondApprover(t, s)
}

func approvalRecordedAt(t *testing.T, s *appTestServer, id int64) sql.NullTime {
	t.Helper()
	var at sql.NullTime
	if err := s.st.DB().QueryRowContext(s.ctx, `SELECT approval_recorded_at FROM payment_requests WHERE id=?`, id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

func TestRecordApprovalFromTheRequestPage(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _ := verbalRecordFixture(t, s, 26, "2026-11-18")
	s.login("kavita@example.test", "ApproverPass123")
	path := fmt.Sprintf("/requests/%d", id)

	page := s.get(path)
	mustContain(t, "approver's request page", page,
		"Paid ₹1,85,000.00 on 18 November 2026 on your verbal approval",
		"Arun Mehta recorded that you approved by phone on 18 November 2026",
		"Away at Pune audit till 21 Nov",
		"Test Admin checked it and paid.",
		`data-open="record-approval-sheet"`, `id="record-approval-sheet"`,
		`action="/requests/`+fmt.Sprint(id)+`/record-approval"`)
	// Record approval joins the approver's action bar with "I did not
	// approve this" (decision 9); reassigning is not offered, since only
	// the person who gave the verbal approval records it (decision 7).
	bar := between(t, page, `<div class="action-bar">`, `<div class="overlay"`)
	mustContain(t, "approver's action bar", bar, `data-open="record-approval-sheet"`, `data-open="dispute-verbal-sheet"`, "I did not approve this")
	mustNotContain(t, "approver's action bar", bar, "Reassign approval")

	resp := s.postForm(path+"/record-approval", url.Values{"note": {"Confirmed on my return."}, "revision": {requestRevisionFromPage(t, page)}})
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != path {
		t.Fatalf("redirect = %q, want %q", loc, path)
	}
	if !approvalRecordedAt(t, s, id).Valid {
		t.Fatal("approval_recorded_at not set")
	}
	after := s.get(path)
	mustNotContain(t, "page after recording", after, `id="record-approval-sheet"`, "on your verbal approval</b>")

	// A second post is refused: there is nothing left to record.
	requireStatus(t, s.postForm(path+"/record-approval", url.Values{}), http.StatusBadRequest)
}

// A verbal request in partial review still needs the approver's partial
// decision: Record approval is added beside it, and the pill says partial
// review, not "Paid · approval to be recorded".
func TestRecordApprovalKeepsThePartialReviewDecision(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _ := verbalRecordFixture(t, s, 30, "2026-11-18")
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE payment_requests SET status='partial_review' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	bar := between(t, page, `<div class="action-bar">`, `<div class="overlay"`)
	mustContain(t, "approver's action bar in partial review", bar, "Decide the partial payment", `data-open="record-approval-sheet"`)
	mustContain(t, "page", page, `id="record-approval-sheet"`)
	mustNotContain(t, "partial review pill", page, "Paid · approval to be recorded")

	// On the Approvals page the verbal card is the "To approve" tab's; the
	// partial review tab shows the ordinary card.
	mustContain(t, "to-approve tab", s.get("/approvals?bucket=to-approve"), "on your verbal approval. Record your approval.")
	partial := s.get("/approvals?bucket=partial-review")
	mustContain(t, "partial review tab", partial, requestNumber(30))
	mustNotContain(t, "partial review tab", partial, "Record your approval.")
}

func TestRecordApprovalBeforePaymentBanner(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _ := verbalRecordFixture(t, s, 27, "")
	s.login("kavita@example.test", "ApproverPass123")
	mustContain(t, "approver's page before payment", s.get(fmt.Sprintf("/requests/%d", id)),
		"Accounts is paying this on your verbal approval", `data-open="record-approval-sheet"`)
}

func TestRecordApprovalRefusesEveryoneButTheApprover(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _ := verbalRecordFixture(t, s, 28, "2026-11-18")
	path := fmt.Sprintf("/requests/%d", id)

	// The requester holds no approval:approve: the route refuses.
	requester := newAppTestClient(t, s)
	requester.login("arun28@example.test", "RequesterPass123")
	mustNotContain(t, "requester's page", requester.get(path), `data-open="record-approval-sheet"`, "on your verbal approval")
	requireStatus(t, requester.postForm(path+"/record-approval", url.Values{}), http.StatusForbidden)

	// The administrator may approve and may see the request, but is not its
	// approver: the store refuses.
	admin := newAppTestClient(t, s)
	admin.loginAdmin()
	mustNotContain(t, "administrator's page", admin.get(path), `data-open="record-approval-sheet"`, "on your verbal approval")
	requireStatus(t, admin.postForm(path+"/record-approval", url.Values{}), http.StatusForbidden)

	if approvalRecordedAt(t, s, id).Valid {
		t.Fatal("a refused post recorded the approval")
	}
}

func TestApprovalsPageListsAnApprovalToRecord(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _ := verbalRecordFixture(t, s, 29, "2026-11-18")
	s.login("kavita@example.test", "ApproverPass123")

	page := s.get("/approvals")
	mustContain(t, "approvals page", page,
		requestNumber(29),
		"Paid on 18 November 2026 on your verbal approval. Record your approval.",
		fmt.Sprintf(`href="/requests/%d"`, id), ">Record approval<")

	req, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.st.RequestEditRevision(s.ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.RecordApproval(s.ctx, mustUser(t, s, mustUserByEmail(t, s, "kavita@example.test")), id, "", rev, true); err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, "approvals page after recording", s.get("/approvals"), requestNumber(29))
}
