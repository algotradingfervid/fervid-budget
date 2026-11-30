package app

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// Round 4, task REQPAGE: the request page and the Accounts review page.

// r4ReqpageSplitInReview plants an EPF request split ₹3,000 / ₹2,000 over the
// heads lineOne and lineTwo, waiting in Accounts review. The row names line
// 1's project and head, as the statutory form saves it.
func r4ReqpageSplitInReview(t *testing.T, f reviewAppFixture, lineOne, lineTwo int64) int64 {
	t.Helper()
	s := f.s
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(246), "status": "accounts_review", "treatment": "budget", "type": "statutory",
		"statutory_category": "epf", "statutory_period": "2026-10", "project_id": projectOf(t, s, lineOne), "head_id": lineOne,
		"amount": int64(500000), "approved_amount": int64(500000), "purpose": "EPF for October", "short_title": "EPF for October",
		"vendor_payee": "EPFO", "requester_id": f.am.ID, "manager_id": f.approverID,
		"approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	for i, head := range []int64{lineOne, lineTwo} {
		if _, err := s.st.DB().Exec(`INSERT INTO request_splits(request_id,project_id,head_id,amount,sort_order) VALUES(?,?,?,?,?)`,
			id, projectOf(t, s, head), head, []int64{300000, 200000}[i], i+1); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// QUA-03 (R4-11): a split statutory request shows every project line, with
// its amount and a budget hint per head, on the request page and on
// Accounts review.
func TestR4ReqpageSplitRequestShowsEveryLine(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	_, lineOne := s.seedHead("Payroll")
	_, lineTwo := s.seedHead("Office")
	id := r4ReqpageSplitInReview(t, f, lineOne, lineTwo)
	s.login(f.am.Email, amPassword)
	noBudget := "No budget set for " + time.Now().Format("January")
	for _, path := range []string{fmt.Sprintf("/requests/%d/accounts-review", id), fmt.Sprintf("/requests/%d", id)} {
		body := s.get(path)
		mustContain(t, path, body, "Operations Payroll / Rent Payroll", "₹3,000.00", "Operations Office / Rent Office", "₹2,000.00")
		if n := strings.Count(body, noBudget); n != 2 {
			t.Errorf("%s: %d budget hints, want one per head", path, n)
		}
	}
	// Positive control: a request with one project and head shows it as before.
	mustContain(t, "unsplit review", s.get(f.path("accounts-review")), "Operations Review / Rent Review", noBudget)
}

// R4-11: the budget hint is the variance grid's figure, so a reader without
// grid:view sees every split line and its amount but no hint, on both pages.
// The Accounts Manager (who holds grid:view) is the positive control above.
func TestR4ReqpageSplitLinesWithoutGridViewHaveNoHint(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	_, lineOne := s.seedHead("Payroll")
	_, lineTwo := s.seedHead("Office")
	id := r4ReqpageSplitInReview(t, f, lineOne, lineTwo)
	roleID, err := s.st.CreateRole(s.ctx, s.admin(), "Gridless reviewer", "reviews without the variance grid")
	if err != nil {
		t.Fatal(err)
	}
	var amRole int64
	if err := s.st.DB().QueryRow(`SELECT id FROM roles WHERE name='Accounts Manager'`).Scan(&amRole); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`INSERT INTO role_permissions(role_id,resource,action) SELECT ?, resource, action FROM role_permissions
		WHERE role_id=? AND NOT (resource='grid' AND action='view')`, roleID, amRole); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`INSERT INTO role_data_scope SELECT ?, resource, scope FROM role_data_scope WHERE role_id=?`, roleID, amRole); err != nil {
		t.Fatal(err)
	}
	reviewer := s.seedRoleUser("gridless@example.test", "Gita Gridless", amPassword, "Gridless reviewer")
	s.login(reviewer.Email, amPassword)
	for _, path := range []string{fmt.Sprintf("/requests/%d/accounts-review", id), fmt.Sprintf("/requests/%d", id)} {
		body := s.get(path)
		mustContain(t, path, body, "Operations Payroll / Rent Payroll", "₹3,000.00", "Operations Office / Rent Office", "₹2,000.00")
		mustNotContain(t, path, body, "No budget set for", " left in ", "over the budget in")
	}
}

// DAT-02: a stored reason for having no document is not shown on a request
// that has a document, as rows saved before the fix may hold both.
func TestR4ReqpageNoDocumentBannerOnlyWithoutDocuments(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET attachment_exception_reason='Original invoice is with the vendor' WHERE id=?`, f.id); err != nil {
		t.Fatal(err)
	}
	s.login(f.am.Email, amPassword)
	// Positive control: without a document the reason is shown.
	mustContain(t, "no document", s.get(fmt.Sprintf("/requests/%d", f.id)), "No document was attached", "Original invoice is with the vendor")
	if _, err := s.st.DB().Exec(`INSERT INTO request_attachments(request_id,original_name,stored_path,mime_type,size_bytes,uploaded_by) VALUES(?,?,?,?,?,?)`,
		f.id, "inv.pdf", "/tmp/inv.pdf", "application/pdf", 9, f.requester.ID); err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, "with a document", s.get(fmt.Sprintf("/requests/%d", f.id)), "No document was attached")
}

// DAT-03: after a returned request is reassigned, the banner names who sent
// it back, from the audit trail, not the new approver.
func TestR4ReqpageSentBackNamesWhoReturnedIt(t *testing.T) {
	s := newAppTestServer(t)
	_, head := s.seedHead("Returns")
	kavita := seedSecondApprover(t, s)
	rakesh := seedThirdApprover(t, s)
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RequesterPass123")
	id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "reimbursement", ShortTitle: "Taxi",
		ProjectID: projectOf(t, s, head), HeadID: head, Amount: 45000, Purpose: "Site visit", ExpenseDate: "2026-11-20", ManagerID: kavita})
	if err != nil {
		t.Fatal(err)
	}
	kav, err := s.st.UserByID(s.ctx, kavita)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.ReturnRequest(s.ctx, kav, id, "Attach the signed invoice copy"); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/requests/%d", id)
	// Positive control: before the reassignment the approver is the one who returned it.
	s.login(requester.Email, "RequesterPass123")
	mustContain(t, "correction form", s.get(path), "Kavita Rao sent this back")
	if err := s.st.ReassignRequest(s.ctx, kav, id, rakesh, "On leave", false); err != nil {
		t.Fatal(err)
	}
	body := s.get(path)
	mustContain(t, "correction form after reassignment", body, "Kavita Rao sent this back")
	mustNotContain(t, "correction form after reassignment", body, "Rakesh Iyer sent this back")
	s.login("rakesh@example.test", "ApproverPass456")
	body = s.get(path)
	mustContain(t, "new approver's page", body, "Kavita Rao sent this back")
	mustNotContain(t, "new approver's page", body, "Rakesh Iyer sent this back")
}

// DAT-03: the same for a concern about a partial payment.
func TestR4ReqpageConcernNamesWhoRaisedIt(t *testing.T) {
	s := newAppTestServer(t)
	_, head := s.seedHead("Concerns")
	kavita := seedSecondApprover(t, s)
	rakesh := seedThirdApprover(t, s)
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RequesterPass123")
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(77), "status": "partial_review", "treatment": "budget", "type": "reimbursement",
		"project_id": projectOf(t, s, head), "head_id": head, "amount": int64(45000), "approved_amount": int64(45000),
		"purpose": "Site visit", "short_title": "Taxi", "expense_date": "2026-11-20", "vendor_payee": "Rhea Requester",
		"requester_id": requester.ID, "manager_id": kavita, "approved_by": kavita, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	kav, err := s.st.UserByID(s.ctx, kavita)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.RaiseConcern(s.ctx, kav, id, "Why was only half paid?"); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/requests/%d", id)
	s.login(requester.Email, "RequesterPass123")
	// Positive control: before the reassignment.
	mustContain(t, "before reassignment", s.get(path), "Kavita Rao raised a concern")
	if err := s.st.ReassignRequest(s.ctx, kav, id, rakesh, "On leave", false); err != nil {
		t.Fatal(err)
	}
	body := s.get(path)
	mustContain(t, "after reassignment", body, "Kavita Rao raised a concern", "Rakesh Iyer then decides")
	mustNotContain(t, "after reassignment", body, "Rakesh Iyer raised a concern")
}

// USR-04: with Accounts review on, the approve sheet says the request goes
// to the Accounts Manager first.
func TestR4ReqpageApproveSheetHintFollowsAccountsReview(t *testing.T) {
	s := newAppTestServer(t)
	admin, head := s.seedHead("Hints")
	kavita := seedSecondApprover(t, s)
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RequesterPass123")
	id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "reimbursement", ShortTitle: "Taxi",
		ProjectID: projectOf(t, s, head), HeadID: head, Amount: 45000, Purpose: "Site visit", ExpenseDate: "2026-11-20", ManagerID: kavita})
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/requests/%d", id)
	s.login("kavita@example.test", "ApproverPass123")
	// Positive control: with review off, Accounts can reserve it at once.
	body := s.get(path)
	mustContain(t, "review off", body, "Accounts will be able to reserve this immediately.")
	if err := s.st.SetAppSetting(s.ctx, admin, store.SettingAccountsReview, "1"); err != nil {
		t.Fatal(err)
	}
	body = s.get(path)
	mustContain(t, "review on", body, "It goes to the Accounts Manager for review before Accounts can pay it.")
	mustNotContain(t, "review on", body, "Accounts will be able to reserve this immediately.")
}

// INP-08: the no-JavaScript redraw of the deduction editor draws at most
// maxDeductionLines lines, and says why when more were posted.
func TestR4ReqpageDeductionRedrawIsCapped(t *testing.T) {
	f := newReviewAppFixture(t)
	f.s.login(f.am.Email, amPassword)
	for _, tc := range []struct {
		name    string
		rows    int
		op      string
		want    int
		refused bool
	}{
		{"refresh 4000", 4000, "refresh", maxDeductionLines, true},
		{"add at the cap", maxDeductionLines, "add", maxDeductionLines, true},
		{"refused approve", maxDeductionLines + 10, "", maxDeductionLines, true},
		// Positive controls.
		{"refresh 3", 3, "refresh", 3, false},
		{"add below the cap", maxDeductionLines - 1, "add", maxDeductionLines, false},
	} {
		full := min(tc.rows, maxDeductionLines+10)
		form := r3TextBDeductionForm(t, f, full)
		// The hunter's form: only the kind, so 4,000 lines fit the form cap.
		for range tc.rows - full {
			form.Add("ded_kind", "tds")
		}
		if tc.op != "" {
			form.Set("ded_op", tc.op)
		}
		resp := f.s.postForm(f.path("accounts-approve"), form)
		body := responseBody(t, resp)
		if resp.StatusCode == http.StatusSeeOther {
			t.Fatalf("%s: the approval was saved", tc.name)
		}
		if n := strings.Count(body, `name="ded_kind"`); n != tc.want {
			t.Errorf("%s: %d deduction lines drawn, want %d", tc.name, n, tc.want)
		}
		if got := strings.Contains(strings.ToLower(body), "at most 50 deduction lines"); got != tc.refused {
			t.Errorf("%s: refusal shown = %v, want %v", tc.name, got, tc.refused)
		}
	}
}
