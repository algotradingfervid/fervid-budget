package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// reqflowParty is Rita (requester), Kavita and Rakesh (approvers), an
// accountant and a head, on one server.
type reqflowParty struct {
	s                      *appTestServer
	head                   int64
	rita                   store.User
	kavita, rakesh         int64
	accountant             store.User
	ritaPass, accountsPass string
}

func newReqflowParty(t *testing.T) reqflowParty {
	t.Helper()
	s := newAppTestServer(t)
	_, head := s.seedHead("Reqflow")
	p := reqflowParty{s: s, head: head, ritaPass: "RitaPass12345", accountsPass: "AccountsPass123"}
	p.rita = s.seedRequester("rita@example.test", "Rita Requester", p.ritaPass)
	p.kavita = seedSecondApprover(t, s)
	p.rakesh = seedThirdApprover(t, s)
	p.accountant = s.seedRoleUser("acc@example.test", "Asha Accounts", p.accountsPass, "Accounts")
	return p
}

func (p reqflowParty) asRita()   { p.s.login("rita@example.test", p.ritaPass) }
func (p reqflowParty) asKavita() { p.s.login("kavita@example.test", "ApproverPass123") }

// reqflowNotices counts uid's in-app notifications of event about request id.
func reqflowNotices(t *testing.T, s *appTestServer, uid int64, event string, id int64) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=? AND request_id=?`, uid, event, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func reqflowStatus(t *testing.T, s *appTestServer, id int64) string {
	t.Helper()
	req, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return req.Status
}

// returned seeds Rita's request, returned by its approver.
func (p reqflowParty) returned(seq int, approver int64) int64 {
	id := p.s.seedPendingRequest(seq, p.rita.ID, approver, p.head, 50000)
	if _, err := p.s.st.DB().Exec(`UPDATE payment_requests SET status='returned', decision_reason='Attach the bill' WHERE id=?`, id); err != nil {
		p.s.t.Fatal(err)
	}
	return id
}

// Decision 10 (V-req-08, V-req-24): the requester withdraws a returned
// request after confirming it; nobody else is offered Withdraw.
func TestReqflowRequesterWithdrawsAReturnedRequest(t *testing.T) {
	p := newReqflowParty(t)
	id := p.returned(1, p.kavita)
	p.asRita()
	page := html.UnescapeString(p.s.get(fmt.Sprintf("/requests/%d", id)))
	mustContain(t, "returned page", page, `popovertarget="withdraw-sheet"`, `id="withdraw-sheet"`, "Withdraw request", "This cannot be undone")
	requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/withdraw", id), url.Values{}), http.StatusSeeOther)
	if got := reqflowStatus(t, p.s, id); got != "withdrawn" {
		t.Fatalf("status = %q, want withdrawn", got)
	}
	if n := reqflowNotices(t, p.s, p.kavita, notify.EventRequestWithdrawn, id); n != 1 {
		t.Fatalf("the approver got %d withdrawn notices, want 1", n)
	}
}

// Decision 10: the approver, and an administrator, may reject a returned
// request with a reason; the requester is told.
func TestReqflowApproverOrAdminRejectsAReturnedRequest(t *testing.T) {
	p := newReqflowParty(t)
	byApprover := p.returned(1, p.kavita)
	byAdmin := p.returned(2, p.rakesh)

	p.asKavita()
	page := p.s.get(fmt.Sprintf("/requests/%d", byApprover))
	mustContain(t, "approver page", page, `popovertarget="reject-returned-sheet"`, `id="reject-returned-sheet"`)
	resp := p.s.postForm(fmt.Sprintf("/requests/%d/reject", byApprover), url.Values{"reason": {""}, "revision": {decidedRevision(t, p.s, byApprover)}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "blank reason", html.UnescapeString(responseBody(t, resp)), "A reason is required to reject a request.")
	resp = p.s.postForm(fmt.Sprintf("/requests/%d/reject", byApprover), url.Values{"reason": {"Rita has left"}, "revision": {decidedRevision(t, p.s, byApprover)}})
	requireStatus(t, resp, http.StatusSeeOther)
	if got := reqflowStatus(t, p.s, byApprover); got != "rejected" {
		t.Fatalf("status = %q, want rejected", got)
	}
	if n := reqflowNotices(t, p.s, p.rita.ID, notify.EventRequestRejected, byApprover); n != 1 {
		t.Fatalf("the requester got %d rejected notices, want 1", n)
	}
	// Kavita is not Rakesh's request's approver and not an administrator.
	if strings.Contains(p.s.get(fmt.Sprintf("/requests/%d", byAdmin)), `id="reject-returned-sheet"`) {
		t.Fatal("another approver is offered Reject on a returned request")
	}

	p.s.loginAdmin()
	mustContain(t, "admin page", p.s.get(fmt.Sprintf("/requests/%d", byAdmin)), `id="reject-returned-sheet"`)
	requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/reject", byAdmin), url.Values{"reason": {"Nobody will correct this"}, "revision": {decidedRevision(t, p.s, byAdmin)}}), http.StatusSeeOther)
	if got := reqflowStatus(t, p.s, byAdmin); got != "rejected" {
		t.Fatalf("admin reject: status = %q, want rejected", got)
	}
}

// V-req-23: a refused withdraw redraws the request with a sentence, not a
// bare lower-case error page.
func TestReqflowRefusedWithdrawIsASentenceOnTheRequestPage(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedApprovedRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	p.asRita()
	resp := p.s.postForm(fmt.Sprintf("/requests/%d/withdraw", id), url.Values{})
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "refusal", body, "An approved request cannot be withdrawn.", "Office rent")
}

// V-req-10: cancelling an approved request outright tells Accounts, who were
// told it is waiting to be paid.
func TestReqflowOutrightCancelTellsAccounts(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedApprovedRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	p.asKavita()
	resp := p.s.postForm(fmt.Sprintf("/requests/%d/cancel", id), url.Values{"reason": {"Vendor withdrew the quote"}, "revision": {decidedRevision(t, p.s, id)}})
	requireStatus(t, resp, http.StatusSeeOther)
	for _, who := range []int64{p.rita.ID, p.accountant.ID} {
		if n := reqflowNotices(t, p.s, who, notify.EventRequestCancelled, id); n != 1 {
			t.Fatalf("user %d got %d cancelled notices, want 1", who, n)
		}
	}
}

// V-req-17, V-adm-21: a request reassigned away from Kavita tells Rakesh, the
// requester and Kavita; Kavita's open Approve and Return sheets then say
// where it went instead of a bare 404 or 403.
func TestReqflowMovedApproverIsToldAndHerStaleDecisionSaysWhere(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	staleRevision := decidedRevision(t, p.s, id)
	p.s.loginAdmin()
	requireStatus(t, p.s.reassignForm(id, p.rakesh, "Kavita on leave"), http.StatusSeeOther)
	for _, c := range []struct {
		who   int64
		event string
	}{{p.rakesh, notify.EventApproverReassigned}, {p.rita.ID, notify.EventApprovalReassignedRequester}, {p.kavita, notify.EventApprovalMovedAway}} {
		if n := reqflowNotices(t, p.s, c.who, c.event, id); n != 1 {
			t.Errorf("user %d got %d %s notices, want 1", c.who, n, c.event)
		}
	}
	p.asKavita()
	for path, form := range map[string]url.Values{
		"approve": {"approved_amount": {"500"}, "revision": {staleRevision}},
		"return":  {"comment": {"Fix it"}, "revision": {staleRevision}},
		"reject":  {"reason": {"No"}, "revision": {staleRevision}},
	} {
		resp := p.s.postForm(fmt.Sprintf("/requests/%d/%s", id, path), form)
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, path, html.UnescapeString(responseBody(t, resp)), "This request is now with Rakesh Iyer, so nothing was saved.")
	}
	if got := reqflowStatus(t, p.s, id); got != "pending" {
		t.Fatalf("status = %q, want pending", got)
	}
}

// V-req-17: the requester moving a pending request to another approver in
// Edit tells the new approver it was sent to them (not "edited and re-sent")
// and the old one that it left their queue.
func TestReqflowEditToAnotherApproverTellsBoth(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	p.asRita()
	resp := p.s.postForm(fmt.Sprintf("/requests/%d/edit", id), url.Values{
		"type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Site visit"}, "amount": {"500"},
		"purpose": {"Site visit"}, "expense_date": {time.Now().AddDate(0, 0, -1).Format(time.DateOnly)},
		"project_id": {strconvFormat(projectOf(t, p.s, p.head))}, "head_id": {strconvFormat(p.head)},
		"manager_id": {strconvFormat(p.rakesh)}, "revision": {decidedRevision(t, p.s, id)},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	// One action, one notice per person (fix round 2, TC-B-069): the new
	// approver hears "edited and re-sent", not "reassigned to you" as well.
	if n := reqflowNotices(t, p.s, p.rakesh, notify.EventRequestEdited, id); n != 1 {
		t.Fatalf("the new approver got %d edited-and-re-sent notices, want 1", n)
	}
	if n := reqflowNotices(t, p.s, p.rakesh, notify.EventApproverReassigned, id); n != 0 {
		t.Fatalf("the new approver was also told it was reassigned (%d)", n)
	}
	if n := reqflowNotices(t, p.s, p.kavita, notify.EventApprovalMovedAway, id); n != 1 {
		t.Fatalf("the old approver got %d moved-away notices, want 1", n)
	}
	if n := reqflowNotices(t, p.s, p.rita.ID, notify.EventApprovalReassignedRequester, id); n != 0 {
		t.Fatalf("the requester was told of her own change (%d)", n)
	}
}

// V-req-25, V-req-26: reassigning a request that has moved on says why, and
// reassigning to the approver it is already with is refused.
func TestReqflowReassignRefusalsSayTheRealReason(t *testing.T) {
	p := newReqflowParty(t)
	approved := p.s.seedApprovedRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	pending := p.s.seedPendingRequest(2, p.rita.ID, p.kavita, p.head, 50000)
	p.s.loginAdmin()
	resp := p.s.reassignForm(approved, p.rakesh, "Kavita away")
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "moved on", body, "cannot be reassigned")
	mustNotContain(t, "moved on", body, "Only the approver this request was sent to")
	resp = p.s.reassignForm(pending, p.kavita, "Same person")
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "same approver", html.UnescapeString(responseBody(t, resp)), "This request is already with Kavita Rao; choose a different approver.")
	if n := p.s.countAudit("payment_request", pending); n != 0 {
		t.Fatalf("a refused reassign wrote %d audit rows", n)
	}
}

// V-req-18, V-req-22: once the approver is deactivated, the requester's pages
// say so; the correction screen offers another approver and resubmits to them.
func TestReqflowDeactivatedApproverIsShownAndReplacedOnResubmit(t *testing.T) {
	p := newReqflowParty(t)
	pending := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	returned := p.returned(2, p.kavita)
	if _, err := p.s.st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, p.kavita); err != nil {
		t.Fatal(err)
	}
	p.asRita()
	mustContain(t, "pending page", p.s.get(fmt.Sprintf("/requests/%d", pending)), "Waiting on Kavita Rao (inactive). Ask an administrator to reassign it")
	page := html.UnescapeString(p.s.get(fmt.Sprintf("/requests/%d", returned)))
	mustContain(t, "correction screen", page, "Kavita Rao can no longer approve requests.", `name="manager_id" required`, "Rakesh Iyer")
	mustNotContain(t, "correction screen", page, "resubmitting sends it back to Kavita Rao")
	resp := p.s.postForm(fmt.Sprintf("/requests/%d/edit", returned), url.Values{
		"submit_action": {"resubmit"}, "type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Site visit"}, "amount": {"500"},
		"purpose": {"Site visit"}, "expense_date": {time.Now().AddDate(0, 0, -1).Format(time.DateOnly)},
		"project_id": {strconvFormat(projectOf(t, p.s, p.head))}, "head_id": {strconvFormat(p.head)},
		"manager_id": {strconvFormat(p.rakesh)}, "revision": {decidedRevision(t, p.s, returned)},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	req, err := p.s.st.Request(p.s.ctx, returned)
	if err != nil || req.Status != "pending" || req.ManagerID != p.rakesh {
		t.Fatalf("resubmitted: %q to %d (%v), want pending to Rakesh", req.Status, req.ManagerID, err)
	}
}

// V-req-19: with urgent requests switched off, a rejected urgent request is
// raised again as a normal one, and the confirmation says so.
func TestReqflowReraiseDropsUrgencyWhenSwitchedOff(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	if _, err := p.s.st.DB().Exec(`UPDATE payment_requests SET status='rejected', urgent=1, urgency_reason='Crane breakdown', decision_reason='No' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := p.s.st.SetAppSetting(p.s.ctx, p.s.admin(), "urgency_mode", "disabled"); err != nil {
		t.Fatal(err)
	}
	p.asRita()
	resp := p.s.postForm(fmt.Sprintf("/requests/%d/reraise", id), url.Values{})
	requireStatus(t, resp, http.StatusSeeOther)
	copyID := r2ReqinIDFrom(t, resp.Header.Get("Location"))
	cp, err := p.s.st.Request(p.s.ctx, copyID)
	if err != nil || cp.Urgent || cp.UrgencyReason != "" {
		t.Fatalf("copy urgent=%v reason=%q (%v), want a normal request", cp.Urgent, cp.UrgencyReason, err)
	}
	mustContain(t, "submitted", p.s.get(resp.Header.Get("Location")), "Raised as a normal request, because urgent requests are switched off.")
}

// Decision 12 (V-req-20, V-adm-24): the requester may ask to stop a payment
// Accounts has started; the accountant holding it is told at once, and a
// blank reason is asked for again on the same form.
func TestReqflowRequesterStopsAPaymentAccountsStarted(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedApprovedRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	if _, err := p.s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, p.accountant.ID, id); err != nil {
		t.Fatal(err)
	}
	p.asRita()
	mustContain(t, "request page", p.s.get(fmt.Sprintf("/requests/%d", id)), fmt.Sprintf(`href="/requests/%d/cancel"`, id))
	mustContain(t, "cancel form", html.UnescapeString(p.s.get(fmt.Sprintf("/requests/%d/cancel", id))), "Asha Accounts has already started paying it and is told at once")
	resp := p.s.postForm(fmt.Sprintf("/requests/%d/cancel-request", id), url.Values{"reason": {"  "}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "blank reason", html.UnescapeString(responseBody(t, resp)), "Say why it should be cancelled.", "Ask for this to be cancelled")
	requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/cancel-request", id), url.Values{"reason": {"Vendor cancelled the order"}}), http.StatusSeeOther)
	if got := reqflowStatus(t, p.s, id); got != "cancellation_requested" {
		t.Fatalf("status = %q, want cancellation_requested", got)
	}
	if n := reqflowNotices(t, p.s, p.accountant.ID, notify.EventCancellationRequested, id); n != 1 {
		t.Fatalf("the holder got %d notices, want 1", n)
	}
}

// Decision 13 (V-req-21), V-req-29: a comment tells the people on the request
// but not its author; a second press of the same comment adds nothing and
// tells nobody again; bidi overrides are not stored.
func TestReqflowCommentNotifiesThePeopleOnTheRequestOnce(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	p.asKavita()
	for range 2 {
		requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {"Please attach the quote ‮evil‬"}}), http.StatusSeeOther)
	}
	if n := reqflowNotices(t, p.s, p.rita.ID, notify.EventRequestComment, id); n != 1 {
		t.Fatalf("the requester got %d comment notices, want 1", n)
	}
	if n := reqflowNotices(t, p.s, p.kavita, notify.EventRequestComment, id); n != 0 {
		t.Fatalf("the author was told of her own comment (%d)", n)
	}
	if n := reqflowNotices(t, p.s, p.accountant.ID, notify.EventRequestComment, id); n != 0 {
		t.Fatalf("an accountant not holding it was told (%d)", n)
	}
	var count int
	var body string
	if err := p.s.st.DB().QueryRow(`SELECT COUNT(*), MAX(body) FROM request_comments WHERE request_id=?`, id).Scan(&count, &body); err != nil {
		t.Fatal(err)
	}
	if count != 1 || body != "Please attach the quote evil" {
		t.Fatalf("comments = %d, body %q", count, body)
	}
}

// V-req-30: a ₹0 statutory line says what is wrong with it.
func TestReqflowStatutoryZeroLineSaysWhy(t *testing.T) {
	_, err := splitsOf([]statutorySplitRow{{ProjectID: 1, HeadID: 1, Amount: "0"}})
	if err == nil || !strings.Contains(err.Error(), "must be more than ₹0") {
		t.Fatalf("err = %v", err)
	}
	if _, err := splitsOf([]statutorySplitRow{{ProjectID: 1, HeadID: 1, Amount: "abc"}}); err == nil || !strings.Contains(err.Error(), "in rupees") {
		t.Fatalf("err = %v", err)
	}
}
