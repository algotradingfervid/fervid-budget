package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"fervidbudget/internal/store"
)

// approveAsKavita approves a pending request through the approval handler.
func approveAsKavita(t *testing.T, s *appTestServer, id int64, amount string) {
	t.Helper()
	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	resp := s.postForm(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {amount}, "revision": {requestRevisionFromPage(t, page)}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
}

// countEvent counts one user's in-app notifications for event.
func countEvent(t *testing.T, s *appTestServer, userID int64, event string) int {
	t.Helper()
	n := 0
	for _, e := range notificationTitles(t, s, userID) {
		if hasEvent([]string{e}, event) {
			n++
		}
	}
	return n
}

// With Accounts review on, a manager's approval tells the requester it was
// approved and the Accounts Managers it needs review; the plain Accounts group
// is not told (spec §7.6).
func TestApprovalWithReviewOnSkipsAccountsGroup(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := s.seedPendingRequest(150, f.requester.ID, f.approverID, f.headID, 500000)
	approveAsKavita(t, s, id, "5,000")
	if got := requestStatusApp(t, s, id); got != "accounts_review" {
		t.Fatalf("status = %q", got)
	}
	if countEvent(t, s, f.requester.ID, "request_approved") != 1 {
		t.Errorf("the requester was not told it was approved: %v", notificationTitles(t, s, f.requester.ID))
	}
	if countEvent(t, s, f.am.ID, "accounts_review_needed") != 1 {
		t.Errorf("the Accounts Manager was not told: %v", notificationTitles(t, s, f.am.ID))
	}
	for _, u := range []store.User{f.acc, f.am} {
		if n := countEvent(t, s, u.ID, "request_approved"); n != 0 {
			t.Errorf("%s got %d request_approved notifications, want 0", u.Name, n)
		}
	}
	if n := countEvent(t, s, f.acc.ID, "accounts_review_needed"); n != 0 {
		t.Errorf("plain Accounts got %d accounts_review_needed, want 0", n)
	}
}

// With Accounts review off, approval tells the whole Accounts group as before.
func TestApprovalWithReviewOffTellsAccountsGroup(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	if err := s.st.SetAppSetting(s.ctx, s.admin(), store.SettingAccountsReview, "0"); err != nil {
		t.Fatal(err)
	}
	id := s.seedPendingRequest(150, f.requester.ID, f.approverID, f.headID, 500000)
	approveAsKavita(t, s, id, "5,000")
	if got := requestStatusApp(t, s, id); got != "approved" {
		t.Fatalf("status = %q", got)
	}
	for _, u := range []store.User{f.requester, f.acc, f.am} {
		if n := countEvent(t, s, u.ID, "request_approved"); n != 1 {
			t.Errorf("%s got %d request_approved notifications, want 1", u.Name, n)
		}
	}
	if n := countEvent(t, s, f.am.ID, "accounts_review_needed"); n != 0 {
		t.Errorf("accounts_review_needed fired with review off (%d)", n)
	}
}

// Approve & assign tells only the assignee; send back tells only the approver
// and the requester. Both go through the handlers.
func TestReviewAssignAndSendBackReachOnlyTheirAudience(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	other := s.seedRoleUser("ravi@example.test", "Ravi Menon", "RaviPass123456", "Accounts")
	s.login(f.am.Email, amPassword)
	resp := s.postForm(f.path("accounts-approve"), f.approveForm(t, "2,000"))
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if countEvent(t, s, f.acc.ID, "request_assigned") != 1 {
		t.Errorf("the assignee was not told: %v", notificationTitles(t, s, f.acc.ID))
	}
	for _, u := range []store.User{other, f.am, f.requester, s.admin()} {
		if n := countEvent(t, s, u.ID, "request_assigned"); n != 0 {
			t.Errorf("%s got %d request_assigned, want 0", u.Name, n)
		}
	}
	if n := countEvent(t, s, f.approverID, "request_assigned"); n != 0 {
		t.Errorf("the approver got %d request_assigned, want 0", n)
	}

	second := s.insertRequest(t, map[string]any{
		"number": requestNumber(142), "status": "accounts_review", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, f.headID), "head_id": f.headID, "amount": int64(500000),
		"purpose": "Cable trays", "short_title": "Cable trays", "vendor_id": f.vendorID, "vendor_payee": "",
		"invoice_no": "INV-7782", "requester_id": f.requester.ID, "manager_id": f.approverID,
		"approved_amount": int64(500000), "approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	page := s.get(fmt.Sprintf("/requests/%d/accounts-review", second))
	resp = s.postForm(fmt.Sprintf("/requests/%d/accounts-send-back", second), url.Values{"revision": {requestRevisionFromPage(t, page)}, "comment": {"Wrong block"}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	for _, id := range []int64{f.approverID, f.requester.ID} {
		if countEvent(t, s, id, "request_sent_back") != 1 {
			t.Errorf("user %d was not told of the send-back", id)
		}
	}
	for _, u := range []store.User{f.acc, other, f.am} {
		if n := countEvent(t, s, u.ID, "request_sent_back"); n != 0 {
			t.Errorf("%s got %d request_sent_back, want 0", u.Name, n)
		}
	}
}
