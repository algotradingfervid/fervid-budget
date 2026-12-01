package app

import (
	"net/http"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// admDeactivateFixture seeds a requester with one returned request, one on
// hold for their answer and one pending with the approver, all approved by
// approverID.
func admDeactivateFixture(t *testing.T) (s *appTestServer, requesterID, approverID int64) {
	t.Helper()
	s = newAppTestServer(t)
	_, headID := s.seedHead("Site")
	requester := s.seedRequester("vikram@example.test", "Vikram Singh", "RequesterPass123")
	approverID = seedSecondApprover(t, s)
	returned := s.seedPendingRequest(501, requester.ID, approverID, headID, 120000)
	held := s.seedApprovedRequest(502, requester.ID, approverID, headID, 340000)
	s.seedPendingRequest(503, requester.ID, approverID, headID, 560000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='returned' WHERE id=?`, returned); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Send the crane operator licence copy.' WHERE id=?`, held); err != nil {
		t.Fatal(err)
	}
	return s, requester.ID, approverID
}

// V-adm-12: deactivating a requester whose returned and on-hold requests wait
// on them asks first, listing those requests (not the pending one, which
// waits on its approver) and saying how they can be moved on.
func TestAdmDeactivateRequesterListsRequestsWaitingOnThem(t *testing.T) {
	s, requesterID, _ := admDeactivateFixture(t)
	s.loginAdmin()
	vikram := mustUser(t, s, requesterID)
	resp := s.postForm("/users", strandUserForm(vikram, false, s.roleIDByName(t, "Requester")))
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unconfirmed deactivation = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, "Deactivate Vikram Singh?", requestNumber(501), requestNumber(502),
		"2 unfinished requests raised by Vikram Singh are waiting on them: returned for correction, or on hold for their answer.",
		"can reject a returned request with a reason", `name="confirm"`)
	mustNotContain(t, "confirmation", body, requestNumber(503))
	if !strandActive(t, s, requesterID) {
		t.Fatal("the unconfirmed deactivation was saved")
	}
	form := strandUserForm(vikram, false, s.roleIDByName(t, "Requester"))
	form.Set("confirm", "on")
	resp = s.postForm("/users", form)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if strandActive(t, s, requesterID) {
		t.Fatal("the confirmed deactivation was not saved")
	}
}

// V-adm-35: a request returned to its requester is not "waiting on the
// approver to decide"; the warning for deactivating the approver says it
// comes back to them once resubmitted.
func TestAdmDeactivateApproverWordsReturnedRequests(t *testing.T) {
	s, _, approverID := admDeactivateFixture(t)
	s.loginAdmin()
	kavita := mustUser(t, s, approverID)
	body := responseBody(t, s.postForm("/users", strandUserForm(kavita, false, s.roleIDByName(t, "Manager"))))
	mustContain(t, "confirmation", body, "1 unfinished request is waiting on Kavita Rao to decide, and 1 returned for correction will come back to Kavita Rao once resubmitted.")
	if strings.Contains(body, "2 unfinished requests are waiting on Kavita Rao to decide") {
		t.Fatal("the returned request is still counted as waiting on the approver to decide")
	}
}

// Decision 24 (V-adm-18): on the rules screen the approver's switch on
// "Request submitted" is ticked and cannot be changed, the screen no longer
// says only that in-app notices always fire, and a free event's switches stay
// editable.
func TestAdmRequiredAudienceRuleSheet(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	page := s.get("/admin/notifications")
	sheet := page[strings.Index(page, `id="ev-request_submitted"`):]
	sheet = sheet[:strings.Index(sheet, "</form>")]
	mustContain(t, "submitted sheet", sheet, `name="include_manager" checked disabled`, "always: they must act on it")
	mustContain(t, "rules screen", page, "The person who must act next is always told in the app")
	mustNotContain(t, "rules screen", page, "In-app notifications always fire")
	settled := page[strings.Index(page, `id="ev-payment_settled"`):]
	settled = settled[:strings.Index(settled, "</form>")]
	mustNotContain(t, "settled sheet", settled, "disabled")
}

// V-adm-22: an approver whose role lost request:view gets no approvals queue:
// no nav item, no Home card and a refused /approvals, instead of a list whose
// every link answers 403. The positive control, with request:view, keeps all
// three.
func TestAdmApprovalsNeedRequestView(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Ops")
	requester := s.seedRequester("req22@example.test", "Req TwentyTwo", "RequesterPass123")
	scopes := []store.ScopeGrant{{Resource: "request", Scope: store.ScopeAssigned}}
	blind := s.seedProbeUser("blind@example.test", "Blind Approver", "BlindPass12345", "Blind Approver",
		[]store.Grant{{Resource: "approval", Action: "approve"}}, scopes)
	seeing := s.seedProbeUser("seeing@example.test", "Seeing Approver", "SeeingPass1234", "Seeing Approver",
		[]store.Grant{{Resource: "approval", Action: "approve"}, {Resource: "request", Action: "view"}}, scopes)
	s.seedPendingRequest(601, requester.ID, blind.ID, headID, 100000)
	s.seedPendingRequest(602, requester.ID, seeing.ID, headID, 100000)

	s.login(blind.Email, "BlindPass12345")
	home := s.get("/")
	mustNotContain(t, "blind approver's Home", home, "Awaiting your approval", `href="/approvals"`)
	resp := s.request(http.MethodGet, "/approvals", nil, "")
	requireStatus(t, resp, http.StatusForbidden)
	resp.Body.Close()

	s.login(seeing.Email, "SeeingPass1234")
	mustContain(t, "seeing approver's Home", s.get("/"), "Awaiting your approval", `href="/approvals"`)
	mustContain(t, "seeing approver's queue", s.get("/approvals"), requestNumber(602))
}
