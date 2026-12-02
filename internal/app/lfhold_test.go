package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// Leak-fix group "hold": a-L01, a-L04, a-L05, d-L05, b-L06 and the approver
// figure's months (v2). Each test acts on one screen and checks another.

// lfholdUser loads a seeded user by id.
func lfholdUser(t *testing.T, s *appTestServer, id int64) store.User {
	t.Helper()
	u, err := s.st.UserByID(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// lfholdDeactivateForm is the Users form that deactivates u (no "active"
// field) keeping roleName.
func lfholdDeactivateForm(t *testing.T, s *appTestServer, u store.User, roleName string) url.Values {
	t.Helper()
	return url.Values{"id": {fmt.Sprint(u.ID)}, "email": {u.Email}, "name": {u.Name},
		"role": {"data_entry"}, "default_approver_id": {"0"}, "role_ids": {s.roleIDByName(t, roleName)}}
}

// a-L01: while a cancellation waits for a decision, the request still counts
// as approved and unpaid on another request's approve sheet and in the
// grid's lock warning, marked "Cancellation requested". Accepting the
// cancellation takes it out of both.
func TestLFHoldPendingCancellationStillCounts(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Frozen")
	month := currentMonthForTest()
	if err := draftSetBudget(s.st, s.ctx, admin, headID, month, 1000000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	approver := s.accountsR3Approver()
	raiser := lfholdUser(t, s, s.accountsR3Raiser())
	frozen := s.seedApprovedRequest(1, raiser.ID, approver, headID, 700000)
	other := s.seedPendingRequest(2, admin.ID, approver, headID, 30000)
	if err := s.st.RequestCancellation(s.ctx, raiser, frozen, "Changed my mind about this"); err != nil {
		t.Fatal(err)
	}

	s.accountsR3LoginApprover()
	sheet := s.get(fmt.Sprintf("/requests/%d", other))
	mustContain(t, "approve sheet of another request", sheet, "₹7,000.00 approved this month, not yet paid",
		"₹0.00 approved in earlier months, still unpaid", `data-head-frozen>Cancellation requested</span> on ₹7,000.00 of it.`)

	s.loginAdmin()
	grid := s.get("/grid?month=" + month)
	mustContain(t, "lock warning", grid, "1 approved request is still waiting for payment.",
		`data-lock-frozen>Cancellation requested</span> on 1 of them`, "(1 with a cancellation requested)")

	// Accepting cancels it for good: both figures drop it.
	if err := s.st.DecideCancellation(s.ctx, lfholdUser(t, s, approver), frozen, true, ""); err != nil {
		t.Fatal(err)
	}
	s.accountsR3LoginApprover()
	sheet = s.get(fmt.Sprintf("/requests/%d", other))
	mustContain(t, "approve sheet after accept", sheet, "₹0.00 approved this month, not yet paid")
	mustNotContain(t, "approve sheet after accept", sheet, "data-head-frozen")
	s.loginAdmin()
	mustContain(t, "lock warning after accept", s.get("/grid?month="+month), "0 approved requests are still waiting for payment.")
}

// v2: the approver figure keeps this month's approvals apart from earlier
// months' still unpaid, next to this month's budget.
func TestLFHoldApproverFigureSplitsByApprovalMonth(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Months")
	approver := s.accountsR3Approver()
	s.seedApprovedRequest(1, s.accountsR3Raiser(), approver, headID, 100000)
	old := s.seedApprovedRequest(2, s.accountsR3Raiser(), approver, headID, 500000)
	earlier := monthStart(time.Now()).AddDate(0, 0, -15).UTC().Format("2006-01-02 15:04:05")
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE payment_requests SET approved_at=? WHERE id=?`, earlier, old); err != nil {
		t.Fatal(err)
	}
	pending := s.seedPendingRequest(3, admin.ID, approver, headID, 20000)
	s.accountsR3LoginApprover()
	mustContain(t, "approve sheet", s.get(fmt.Sprintf("/requests/%d", pending)),
		"₹1,000.00 approved this month, not yet paid · ₹5,000.00 approved in earlier months, still unpaid")
}

// a-L04 and d-L05: deactivating an accountant whose reservation is frozen by
// a cancellation request lists it on the confirmation. After the approver
// declines, the request page says the holder is inactive and offers
// Reassign, and the administrator's Home and the stranded list show it.
func TestLFHoldFrozenReservationIsListedAndStranded(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Abel")
	approver := s.accountsR3Approver()
	raiser := lfholdUser(t, s, s.accountsR3Raiser())
	abel := s.seedRoleUser("abel@example.test", "Abel Accounts", "AbelPass12345", "Accounts")
	id := s.seedApprovedRequest(41, raiser.ID, approver, headID, 330000)
	if err := s.st.ReserveRequest(s.ctx, abel, id); err != nil {
		t.Fatal(err)
	}
	if err := s.st.RequestCancellation(s.ctx, raiser, id, "Order may be cancelled"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	mustNotContain(t, "Home before", s.get("/"), "Waiting on someone who can&#39;t act")
	form := lfholdDeactivateForm(t, s, abel, "Accounts")
	resp := s.postForm("/users", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deactivating Abel = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, requestNumber(41), "1 unfinished request is reserved by Abel Accounts to pay.",
		"1 of them waits on a cancellation decision and comes back to Abel Accounts if the cancellation is declined.", "Cancellation requested")
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)

	if err := s.st.DecideCancellation(s.ctx, lfholdUser(t, s, approver), id, false, "Order is going ahead after all"); err != nil {
		t.Fatal(err)
	}
	page := s.get(fmt.Sprintf("/requests/%d", id))
	mustContain(t, "request page", page, "Waiting on Abel Accounts (Accounts, inactive). Use Reassign to hand it to someone who can pay it",
		fmt.Sprintf(`href="/requests/%d/reservation" data-reassign-reservation>Reassign</a>`, id))
	home := s.get("/")
	area := between(t, home, "Waiting on someone who can&#39;t act", "</section>")
	mustContain(t, "Home area", area, `<span class="n">1</span>`, requestNumber(41), `href="/requests?bucket=stranded"`)
	mustContain(t, "stranded list", s.get("/requests?bucket=stranded"), requestNumber(41), "1 shown", "data-stranded-list")
	// The requester's own page says the same.
	s.login(raiser.Email, accountsR3StandInPassword)
	mustContain(t, "requester's page", s.get(fmt.Sprintf("/requests/%d", id)), "Waiting on Abel Accounts (Accounts, inactive). Ask an administrator to reassign it")
	mustNotContain(t, "requester's page", s.get(fmt.Sprintf("/requests/%d", id)), "data-reassign-reservation")
}

// a-L05: deactivating a requester whose Accounts hold is suspended by their
// own cancellation request lists it on the confirmation.
func TestLFHoldSuspendedHoldIsListedOnDeactivation(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Rohan")
	approver := s.accountsR3Approver()
	rohan := s.seedRequester("rohan@example.test", "Rohan Requester", "RohanPass12345")
	id := s.seedApprovedRequest(51, rohan.ID, approver, headID, 210000)
	payer := s.accountsR3LoginPayer()
	if err := s.st.HoldRequest(s.ctx, payer, id, "Need the GST invoice copy"); err != nil {
		t.Fatal(err)
	}
	if err := s.st.RequestCancellation(s.ctx, rohan, id, "Might not need this now"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	resp := s.postForm("/users", lfholdDeactivateForm(t, s, rohan, "Requester"))
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deactivating Rohan = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, requestNumber(51), "1 unfinished request raised by Rohan Requester is waiting on them",
		"1 of them waits on a cancellation decision and comes back to Rohan Requester if the cancellation is declined.", "Cancellation requested")
}

// d-L05: an approver who lost the role to approve leaves the request
// stranded. Its page says so and offers the administrator Reassign
// approval, and the administrator's Home area equals the list it links to.
func TestLFHoldApproverWhoLostTheRole(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Maya")
	maya := s.seedManager("maya@example.test", "Maya Manager", "MayaPass12345")
	ravi := s.seedRequester("ravi@example.test", "Ravi Requester", "RaviPass12345")
	id := s.seedPendingRequest(61, ravi.ID, maya.ID, headID, 50000)
	s.loginAdmin()
	mustNotContain(t, "Home while Maya can approve", s.get("/"), "Waiting on someone who can&#39;t act")
	mustNotContain(t, "page while Maya can approve", s.get(fmt.Sprintf("/requests/%d", id)), "(can&#39;t act)")

	if _, err := s.st.DB().ExecContext(s.ctx, `DELETE FROM user_roles WHERE user_id=? AND role_id=(SELECT id FROM roles WHERE name='Manager')`, maya.ID); err != nil {
		t.Fatal(err)
	}
	s.login(ravi.Email, "RaviPass12345")
	mustContain(t, "requester's page", s.get(fmt.Sprintf("/requests/%d", id)), "Waiting on Maya Manager (can&#39;t act). Ask an administrator to reassign it")
	mustContain(t, "requester's list", s.get("/requests?bucket=open&scope=own"), "Waiting on Maya Manager (can&#39;t act)")
	s.loginAdmin()
	mustContain(t, "admin's page", s.get(fmt.Sprintf("/requests/%d", id)), "(can&#39;t act). Use Reassign approval to send it to another approver", "Reassign approval")
	area := between(t, s.get("/"), "Waiting on someone who can&#39;t act", "</section>")
	mustContain(t, "Home area", area, `<span class="n">1</span>`, requestNumber(61))
	mustContain(t, "stranded list", s.get("/requests?bucket=stranded"), requestNumber(61), "1 shown")
}

// b-L06: a held reservation leaves "Assigned to me", its total, the nav badge
// and Home together, and waits under On hold; releasing the hold brings it
// back to all of them.
func TestLFHoldHeldAssignmentLeavesAssignedToMe(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	requireStatus(t, s.postForm(f.path("accounts-approve"), f.approveForm(t, "2,000")), http.StatusSeeOther)

	s.login(f.acc.Email, accPassword)
	queue := s.get("/accounts-queue?tab=mine")
	mustContain(t, "assigned before hold", queue, "1 assigned to you · ₹98,000.00 to transfer", fmt.Sprintf("/payments/new?request=%d", f.id))
	mustContain(t, "nav badge before hold", between(t, queue, `href="/accounts-queue"`, "</a>"), ">1<")

	requireStatus(t, s.postForm(f.path("hold"), url.Values{"reason": {"Need the delivery challan"}}), http.StatusSeeOther)
	queue = s.get("/accounts-queue?tab=mine")
	mustContain(t, "assigned after hold", queue, "0 assigned to you · ₹0.00 to transfer")
	mustNotContain(t, "assigned after hold", queue, fmt.Sprintf("/payments/new?request=%d", f.id))
	mustNotContain(t, "nav badge after hold", between(t, queue, `href="/accounts-queue"`, "</a>"), ">1<")
	mustContain(t, "On hold tab", s.get("/accounts-queue?tab=hold"), requestNumber(141))
	home := s.get("/")
	mustContain(t, "Home metric after hold", between(t, home, `href="/accounts-queue?tab=mine"`, "</a>"), `<span class="metric-value">0</span>`)

	requireStatus(t, s.postForm(f.path("unhold"), url.Values{}), http.StatusSeeOther)
	mustContain(t, "assigned after release", s.get("/accounts-queue?tab=mine"), "1 assigned to you · ₹98,000.00 to transfer")
}

// b-L06, Accounts Manager variant: a request in Accounts review put on hold
// leaves the review list, its count, the nav badge and Home together.
func TestLFHoldHeldReviewLeavesAccountsReview(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	page := s.get("/accounts-review")
	mustContain(t, "review list before hold", page, requestNumber(141))
	mustContain(t, "nav badge before hold", between(t, page, `href="/accounts-review"`, "</a>"), ">1<")

	requireStatus(t, s.postForm(f.path("hold"), url.Values{"reason": {"Need the GST invoice"}}), http.StatusSeeOther)
	page = s.get("/accounts-review")
	mustNotContain(t, "review list after hold", page, requestNumber(141))
	mustNotContain(t, "nav badge after hold", between(t, page, `href="/accounts-review"`, "</a>"), ">1<")
	mustContain(t, "Home metric after hold", between(t, s.get("/"), `class="metric" href="/accounts-review"`, "</a>"), `<span class="metric-value">0</span>`)
	s.login(f.acc.Email, accPassword)
	mustContain(t, "On hold tab", s.get("/accounts-queue?tab=hold"), requestNumber(141))
	if strings.Contains(s.get("/accounts-review"), requestNumber(141)) {
		t.Error("an accountant sees the review list")
	}
}
