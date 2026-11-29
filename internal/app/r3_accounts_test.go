package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// Round 3, task ACCOUNTS, through the real HTTP app (no JavaScript: plain
// form posts and the server-drawn pages).

// accountsR3PartlyPaid is an approved ₹10,000 request raised by Riya, routed
// to Kavita, with a live ₹4,000 installment. It returns the server, Kavita
// and the request id.
func accountsR3PartlyPaid(t *testing.T) (*appTestServer, store.User, int64) {
	t.Helper()
	s := newAppTestServer(t)
	admin, head := s.seedHead("R3 close")
	riya := s.seedRequester("r3-riya@example.test", "Riya Requester", "RequesterPass123")
	kavita := s.seedUser("r3-kavita@example.test", "Kavita Rao", "ApproverPass123", "data_entry", "Manager")
	id := s.seedApprovedRequest(301, riya.ID, kavita.ID, head, 1000000)
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id,settlement)
		VALUES(?,date('now'),400000,'Acme Landlord','neft','UTR-R3',?,?,'partial')`, head, admin.ID, id); err != nil {
		t.Fatal(err)
	}
	return s, kavita, id
}

// DAT-01 (R3-3): the approver closes a partly paid request from its page,
// through the popover sheet, with JavaScript off.
func TestAccountsR3CloseBalanceFromTheRequestPage(t *testing.T) {
	s, _, id := accountsR3PartlyPaid(t)
	s.login("r3-kavita@example.test", "ApproverPass123")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "approver's request page", page, "Close: the balance will not be paid")
	mustContain(t, "close sheet", page, `id="close-balance-sheet" popover`)
	mustContain(t, "close sheet figures", page, "₹6,000.00 will not be paid")

	path := fmt.Sprintf("/requests/%d/close-balance", id)
	// A short reason is refused on the same page, the sheet open and the
	// reason kept.
	resp := s.postForm(path, url.Values{"reason": {"too short"}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refused close", body, "in at least 10 characters")
	mustContain(t, "refused close", body, `id="close-balance-sheet" data-open-on-load`)
	mustContain(t, "refused close", body, ">too short</textarea>")

	requireStatus(t, s.postForm(path, url.Values{"reason": {"Vendor cancelled the rest of the order"}}), http.StatusSeeOther)
	r, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "completed_partial" {
		t.Fatalf("status = %s, want completed_partial", r.Status)
	}
	page = s.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "closed request's history", page, "Vendor cancelled the rest of the order")
	mustNotContain(t, "closed request", page, "Close: the balance will not be paid")
}

// DAT-01: the button is offered to Accounts (payment:settle) too, and never
// to the requester.
func TestAccountsR3CloseBalanceOfferedToAccountsNotTheRequester(t *testing.T) {
	s, _, id := accountsR3PartlyPaid(t)
	s.seedRoleUser("r3-acc@example.test", "Asha Accounts", "AccountsPass123", "Accounts")
	s.login("r3-acc@example.test", "AccountsPass123")
	mustContain(t, "Accounts' request page", s.get(fmt.Sprintf("/requests/%d", id)), "Close: the balance will not be paid")
	s.login("r3-riya@example.test", "RequesterPass123")
	mustNotContain(t, "requester's request page", s.get(fmt.Sprintf("/requests/%d", id)), "Close: the balance will not be paid")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/close-balance", id), url.Values{"reason": {"Vendor cancelled the rest"}}), http.StatusForbidden)
}

// ACC-02 (R3-5): the requester is offered no way to take their own request,
// and a posted reservation is refused on the request's page in a sentence.
func TestAccountsR3RequesterCannotTakeTheirOwnRequest(t *testing.T) {
	s := newAppTestServer(t)
	admin, head := s.seedHead("R3 own")
	kavita := s.seedUser("r3-kavita@example.test", "Kavita Rao", "ApproverPass123", "data_entry", "Manager")
	own := s.seedApprovedRequest(311, admin.ID, kavita.ID, head, 500000)
	other := s.seedApprovedRequest(312, kavita.ID, kavita.ID, head, 500000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET requester_id=(SELECT id FROM users WHERE email='r3-kavita@example.test'), manager_id=? WHERE id=?`, admin.ID, other); err != nil {
		t.Fatal(err)
	}
	third := s.seedApprovedRequest(313, kavita.ID, kavita.ID, head, 500000)
	s.loginAdmin()
	queue := s.get("/accounts-queue?tab=approved")
	ownNo, thirdNo := requestNumber(311), requestNumber(313)
	if !strings.Contains(queue, ownNo) || !strings.Contains(queue, thirdNo) {
		t.Fatalf("queue does not list both requests")
	}
	if n := strings.Count(queue, "Take for processing"); n != 1 {
		t.Fatalf("queue offers %d Take buttons, want 1 (only the request the admin neither raised nor approved)", n)
	}
	mustContain(t, "queue", queue, "You raised or approved it")
	mustNotContain(t, "own request page", s.get(fmt.Sprintf("/requests/%d", own)), `/record-payment"`)

	for _, id := range []int64{own, other} {
		resp := s.postForm(fmt.Sprintf("/requests/%d/record-payment", id), url.Values{})
		requireStatus(t, resp, http.StatusForbidden)
		body := responseBody(t, resp)
		if !strings.Contains(strings.ToLower(body), "someone else must pay it") && !strings.Contains(strings.ToLower(body), "you cannot pay a request you raised yourself") {
			t.Fatalf("request %d: the refusal is not on the page: %s", id, body)
		}
		mustContain(t, "refusal page", body, `class="req-head"`)
	}
	// Positive control: the third request is taken.
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", third), url.Values{}), http.StatusSeeOther)
}

// ACC-02: the reassign picker leaves out the requester and the approver.
func TestAccountsR3ReassignPickerLeavesOutRequesterAndApprover(t *testing.T) {
	s := newAppTestServer(t)
	admin, head := s.seedHead("R3 picker")
	riya := s.seedRoleUser("r3-riya@example.test", "Riya Accounts", "AccountsPass123", "Accounts")
	kavita := s.seedUser("r3-kavita@example.test", "Kavita Accounts", "AccountsPass123", "data_entry", "Accounts")
	s.seedRoleUser("r3-omar@example.test", "Omar Accounts", "AccountsPass123", "Accounts")
	id := s.seedApprovedRequest(321, riya.ID, kavita.ID, head, 500000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, admin.ID, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	page := s.get(fmt.Sprintf("/requests/%d/reservation", id))
	mustContain(t, "reassign picker", page, "Omar Accounts")
	mustNotContain(t, "reassign picker", page, "Riya Accounts")
	mustNotContain(t, "reassign picker", page, "Kavita Accounts")
}

// USR-01 (R3-10): with Accounts review on, the assigned accountant sees "Put
// on hold" on a processing request and holds it; the Accounts Manager does
// the same on one in review. With review off, a reservation offers no hold.
func TestAccountsR3HoldButtonWithAccountsReviewOn(t *testing.T) {
	s := newAppTestServer(t)
	admin, head := s.seedHead("R3 hold")
	riya := s.seedRequester("r3-riya@example.test", "Riya Requester", "RequesterPass123")
	acc := s.seedRoleUser("r3-acc@example.test", "Asha Accounts", "AccountsPass123", "Accounts")
	s.seedRoleUser("r3-am@example.test", "Priya Manager", "AccountsPass123", "Accounts Manager")
	assigned := s.seedApprovedRequest(331, riya.ID, admin.ID, head, 500000)
	inReview := s.seedApprovedRequest(332, riya.ID, admin.ID, head, 500000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP, assigned_by=? WHERE id=?`, acc.ID, admin.ID, assigned); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='accounts_review' WHERE id=?`, inReview); err != nil {
		t.Fatal(err)
	}

	s.login("r3-acc@example.test", "AccountsPass123")
	mustNotContain(t, "review off, reservation", s.get(fmt.Sprintf("/requests/%d", assigned)), "Put on hold")
	if err := s.st.SetAppSetting(s.ctx, admin, store.SettingAccountsReview, "1"); err != nil {
		t.Fatal(err)
	}
	page := s.get(fmt.Sprintf("/requests/%d", assigned))
	mustContain(t, "review on, assignee", page, "Put on hold")
	mustContain(t, "review on, assignee", page, `id="hold-sheet" popover`)
	mustNotContain(t, "review on, accountant on a request in review", s.get(fmt.Sprintf("/requests/%d", inReview)), "Put on hold")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/hold", assigned), url.Values{"reason": {"Need the GST invoice"}}), http.StatusSeeOther)
	mustContain(t, "held, assignee", s.get(fmt.Sprintf("/requests/%d", assigned)), "This request is on hold")
	// The payment form says it is on hold instead of taking a payment.
	resp := s.request(http.MethodGet, fmt.Sprintf("/payments/new?request=%d", assigned), nil, "")
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "payment form of a held request", responseBody(t, resp), "Release the hold before recording its payment")

	s.login("r3-am@example.test", "AccountsPass123")
	mustContain(t, "review on, Accounts Manager", s.get(fmt.Sprintf("/requests/%d", inReview)), "Put on hold")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/hold", inReview), url.Values{"reason": {"Which bank account?"}}), http.StatusSeeOther)
	hold := s.get("/accounts-queue?tab=hold")
	mustContain(t, "hold tab", hold, requestNumber(331))
	mustContain(t, "hold tab", hold, requestNumber(332))

	// The requester answers as with review off.
	s.login("r3-riya@example.test", "RequesterPass123")
	mustContain(t, "requester's held request", s.get(fmt.Sprintf("/requests/%d", inReview)), "Which bank account?")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/comment", inReview), url.Values{"body": {"The HDFC account on the invoice."}}), http.StatusSeeOther)
	s.login("r3-am@example.test", "AccountsPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/unhold", inReview), url.Values{}), http.StatusSeeOther)
	if r, _ := s.st.Request(s.ctx, inReview); r.OnHold || r.Status != "accounts_review" {
		t.Fatalf("after unhold: %s on_hold=%v, want accounts_review and not held", r.Status, r.OnHold)
	}
}
