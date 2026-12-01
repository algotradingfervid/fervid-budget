package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

type verbalPayFixture struct {
	s          *appTestServer
	requester  store.User
	approverID int64
	accountant store.User
	id         int64 // pending, urgent, verbal approval recorded by the requester
	headID     int64
}

const verbalAccountantPassword = "AccountsPass123"

func newVerbalPayFixture(t *testing.T) verbalPayFixture {
	t.Helper()
	s := newAppTestServer(t)
	_, headID := s.seedHead("Verbal")
	requester := s.seedRequester("arun@example.test", "Arun Mehta", "RequesterPass123")
	approverID := seedSecondApprover(t, s)
	accountant := s.seedRoleUser("priya@example.test", "Priya Nair", verbalAccountantPassword, "Accounts")
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(26), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, headID), "head_id": headID, "amount": int64(18500000),
		"purpose": "Generator alternator repair", "short_title": "Generator alternator repair", "vendor_payee": "Shakti Power Systems",
		"requester_id": requester.ID, "manager_id": approverID, "urgent": 1, "urgency_reason": "Generator down",
		"submitted_at": time.Now().UTC().AddDate(0, 0, -5).Format("2006-01-02 15:04:05"),
		"verbal_how":   "phone", "verbal_on": time.Now().AddDate(0, 0, -3).Format("2006-01-02"),
		"verbal_note": "approved on call 10:40", "verbal_recorded_by": requester.ID,
	})
	return verbalPayFixture{s: s, requester: requester, approverID: approverID, accountant: accountant, id: id, headID: headID}
}

// sheetRevision is the revision the confirm window shows now.
func (f verbalPayFixture) sheetRevision(t *testing.T) string {
	t.Helper()
	return requestRevisionFromPage(t, f.s.get(fmt.Sprintf("/requests/%d/pay-verbal", f.id)))
}

func TestPayVerbalNeedsTheGrant(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	s.seedProbeUser("noverbal@example.test", "No Verbal", "NoVerbalPass123", "Accounts without verbal",
		[]store.Grant{{Resource: "payment", Action: "process"}, {Resource: "reservation", Action: "reserve"}},
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}})
	s.login("noverbal@example.test", "NoVerbalPass123")

	resp := s.postForm(fmt.Sprintf("/requests/%d/pay-verbal", f.id), url.Values{"checked": {"on"}})
	requireStatus(t, resp, http.StatusForbidden)
	resp.Body.Close()
	resp = s.request(http.MethodGet, fmt.Sprintf("/requests/%d/pay-verbal", f.id), nil, "")
	requireStatus(t, resp, http.StatusForbidden)
	resp.Body.Close()
	if got := requestStatusApp(t, s, f.id); got != "pending" {
		t.Fatalf("status = %q, want pending", got)
	}
	queue := s.get("/accounts-queue")
	mustNotContain(t, "queue without the grant", queue, "Urgent · verbal approval", "tab=verbal")
	// Ruling R3-16: the tab is answered only for those who can pay from it;
	// anyone else is moved to a tab they can use, with the reason, and never
	// sees the verbal rows.
	resp = s.request(http.MethodGet, "/accounts-queue?tab=verbal", nil, "")
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	moved := s.get(resp.Header.Get("Location"))
	mustContain(t, "queue moved off the verbal tab", moved, "You do not have permission to pay on a verbal approval")
	mustNotContain(t, "queue moved off the verbal tab", moved, requestNumber(26))
}

func TestAccountsPaysOnVerbalApproval(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	s.login(f.accountant.Email, verbalAccountantPassword)

	queue := s.get("/accounts-queue")
	mustContain(t, "queue", queue, "Urgent · verbal approval")
	tab := s.get("/accounts-queue?tab=verbal")
	mustContain(t, "verbal tab", tab, requestNumber(26), "Verbal approval from Kavita Rao by phone", "(recorded by Arun Mehta)",
		"Pay on verbal approval", fmt.Sprintf("/requests/%d/pay-verbal", f.id))

	sheet := s.get(fmt.Sprintf("/requests/%d/pay-verbal", f.id))
	mustContain(t, "sheet", sheet, "I've checked this verbal approval", "approved on call 10:40", `name="checked"`)
	mustNotContain(t, "sheet with a recorded verbal approval", sheet, `name="verbal_how"`)

	path := fmt.Sprintf("/requests/%d/pay-verbal", f.id)
	resp := s.postForm(path, url.Values{})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unticked: status = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "unticked sheet", body, "checked this verbal approval")

	resp = s.postForm(path, url.Values{"checked": {"on"}, "revision": {requestRevisionFromPage(t, sheet)}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); loc != fmt.Sprintf("/payments/new?request=%d", f.id) {
		t.Fatalf("redirect = %q, want the payment entry page", loc)
	}
	if got := requestStatusApp(t, s, f.id); got != "processing" {
		t.Fatalf("status = %q, want processing", got)
	}
	// The approver is asked to record it; the requester never is (V-req-27).
	if !hasEvent(notificationTitles(t, s, f.approverID), notify.EventApprovalToRecord) {
		t.Errorf("the approver was not told %s", notify.EventApprovalToRecord)
	}
	if hasEvent(notificationTitles(t, s, f.requester.ID), notify.EventApprovalToRecord) {
		t.Errorf("the requester was told %s", notify.EventApprovalToRecord)
	}

	entry := s.get(fmt.Sprintf("/payments/new?request=%d", f.id))
	mustContain(t, "payment entry", entry, "Kavita Rao hasn't recorded their approval in the app yet", "Verbal approval: by phone")
	mustNotContain(t, "payment entry of a verbal payment", entry, `name="verbal_paid_earlier"`)
}

// Releasing an unpaid verbal reservation sends it back to awaiting approval,
// so the "approved and back in the open queue" release notice would be false:
// nothing is sent.
func TestReleasingAVerbalReservationSendsNoReleaseNotice(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	s.login(f.accountant.Email, verbalAccountantPassword)
	resp := s.postForm(fmt.Sprintf("/requests/%d/pay-verbal", f.id), url.Values{"checked": {"on"}, "revision": {f.sheetRevision(t)}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	resp = s.postForm(fmt.Sprintf("/requests/%d/release", f.id), url.Values{"reason": {"wrong vendor bank"}, "confirm": {"on"}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := requestStatusApp(t, s, f.id); got != "pending" {
		t.Fatalf("status = %q, want pending", got)
	}
	for _, uid := range []int64{f.approverID, f.requester.ID} {
		if hasEvent(notificationTitles(t, s, uid), notify.EventReservationReleased) {
			t.Errorf("user %d was told %s about a request that went back to awaiting approval", uid, notify.EventReservationReleased)
		}
	}
}

// The release form of an unpaid verbal reservation says where the request
// really goes (back to awaiting approval), not "Back to Approved".
func TestReleaseFormOfAVerbalReservationSaysAwaitingApproval(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	s.login(f.accountant.Email, verbalAccountantPassword)
	resp := s.postForm(fmt.Sprintf("/requests/%d/pay-verbal", f.id), url.Values{"checked": {"on"}, "revision": {f.sheetRevision(t)}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	form := s.get(fmt.Sprintf("/requests/%d/reservation", f.id))
	mustContain(t, "release form", form, "Back to Awaiting approval")
	mustNotContain(t, "release form", form, "Back to Approved")
}

func TestPayVerbalSheetAsksForTheVerbalApprovalWhenNoneWasRecorded(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET verbal_how='', verbal_on=NULL, verbal_note='', verbal_recorded_by=NULL WHERE id=?`, f.id); err != nil {
		t.Fatal(err)
	}
	s.login(f.accountant.Email, verbalAccountantPassword)
	mustContain(t, "verbal tab", s.get("/accounts-queue?tab=verbal"), "No verbal approval recorded yet")
	path := fmt.Sprintf("/requests/%d/pay-verbal", f.id)
	sheet := s.get(path)
	mustContain(t, "sheet", sheet, `name="verbal_how"`, `name="verbal_on"`, `name="verbal_note"`)

	day := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	resp := s.postForm(path, url.Values{"checked": {"on"}, "verbal_how": {"in_person"}, "verbal_on": {day}, "revision": {requestRevisionFromPage(t, sheet)}})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	req, err := s.st.Request(s.ctx, f.id)
	if err != nil {
		t.Fatal(err)
	}
	if req.VerbalHow != "in_person" || req.VerbalOn != day || req.VerbalRecordedBy == nil || *req.VerbalRecordedBy != f.accountant.ID {
		t.Errorf("verbal approval = %q %q %v, want in_person %s by the accountant", req.VerbalHow, req.VerbalOn, req.VerbalRecordedBy, day)
	}
}

// B4: the payment entry of an urgent request approved in the app offers
// "Paid earlier on verbal approval" to pay_verbal holders, and the confirm
// POST records it.
func TestPaidEarlierOnVerbalApprovalFromThePaymentEntry(t *testing.T) {
	f := newVerbalPayFixture(t)
	s := f.s
	id := s.seedApprovedRequest(27, f.requester.ID, f.approverID, f.headID, 500000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET urgent=1, submitted_at=? WHERE id=?`,
		time.Now().UTC().AddDate(0, 0, -5).Format("2006-01-02 15:04:05"), id); err != nil {
		t.Fatal(err)
	}
	s.login(f.accountant.Email, verbalAccountantPassword)
	resp := s.postForm(fmt.Sprintf("/requests/%d/record-payment", id), url.Values{})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	mustContain(t, "payment entry", s.get(fmt.Sprintf("/payments/new?request=%d", id)),
		"Paid earlier on verbal approval", `name="verbal_paid_earlier"`)

	day := time.Now().AddDate(0, 0, -3).Format("2006-01-02")
	resp = s.postForm("/payments", url.Values{
		"request_id": {fmt.Sprint(id)}, "amount": {"5000"}, "paid_on": {day}, "payment_mode": {"neft"},
		"reference_no": {"UTR-B4"}, "settlement": {"settled"},
		"verbal_paid_earlier": {"on"}, "verbal_how": {"phone"}, "verbal_on": {day},
	})
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	req, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !req.PaidOnVerbal || req.VerbalOn != day || req.ApprovalRecordedAt == nil || req.Status != "completed" {
		t.Errorf("request = paid_on_verbal %v, verbal_on %q, recorded %v, status %q", req.PaidOnVerbal, req.VerbalOn, req.ApprovalRecordedAt, req.Status)
	}
}
