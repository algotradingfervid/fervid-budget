package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/notify"
)

// markUrgentParty is a pending request raised by Arun Mehta (Requester role)
// for Kavita Rao (Manager), plus an Accounts user. It returns the request id
// and the three user ids.
func markUrgentParty(t *testing.T, s *appTestServer) (id, requesterID, approverID, accountsID int64) {
	t.Helper()
	_, headID := s.seedHead("Mark urgent")
	requester := s.seedRequester("arun@example.test", "Arun Mehta", "ArunPass12345")
	approverID = seedSecondApprover(t, s)
	accounts := s.seedRoleUser("priya@example.test", "Priya Nair", "PriyaPass12345", "Accounts")
	id = s.seedPendingRequest(26, requester.ID, approverID, headID, 18500000)
	return id, requester.ID, approverID, accounts.ID
}

func countMarkUrgentEvent(titles []string, event string) int {
	n := 0
	for _, e := range titles {
		if strings.HasPrefix(e, event+"|") {
			n++
		}
	}
	return n
}

func TestMarkUrgentButtonOnlyForTheRequesterOnAPendingRequest(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _, _ := markUrgentParty(t, s)
	page := fmt.Sprintf("/requests/%d", id)
	button := `href="/requests/` + strconvFormat(id) + `/mark-urgent" data-open="mark-urgent-sheet"`

	s.login("arun@example.test", "ArunPass12345")
	body := s.get(page)
	mustContain(t, "requester's pending request", body, button, ">Mark as urgent<", `id="mark-urgent-sheet" hidden`,
		"Kavita Rao is unavailable and approved this verbally")

	// The approver and an administrator see the request but not the button.
	s.login("kavita@example.test", "ApproverPass123")
	mustNotContain(t, "approver's view", s.get(page), button, `id="mark-urgent-sheet"`)
	s.loginAdmin()
	mustNotContain(t, "admin's view", s.get(page), button, `id="mark-urgent-sheet"`)

	// Already urgent: the same window, relabelled.
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET urgent=1, urgency_reason='Generator down' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.login("arun@example.test", "ArunPass12345")
	body = s.get(page)
	mustContain(t, "urgent request", body, button, ">Record verbal approval<")
	mustNotContain(t, "urgent request", body, ">Mark as urgent<")

	// The urgency policy switched off: no button.
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", "disabled"); err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, "urgency disabled", s.get(page), button, `id="mark-urgent-sheet"`)
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "urgency_mode", "reason"); err != nil {
		t.Fatal(err)
	}

	// Once approved it is no longer offered.
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='approved', approved_amount=amount, approved_by=manager_id, approved_at=CURRENT_TIMESTAMP WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, "approved request", s.get(page), button, `id="mark-urgent-sheet"`)
}

func TestMarkUrgentGetOpensTheSheet(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _, _ := markUrgentParty(t, s)
	s.login("arun@example.test", "ArunPass12345")
	resp := s.request(http.MethodGet, fmt.Sprintf("/requests/%d/mark-urgent", id), nil, "")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	today := time.Now().Format("2006-01-02")
	mustContain(t, "mark-urgent page", body, `id="mark-urgent-sheet" data-open-on-load`,
		`name="verbal_on" type="date" value="`+today+`"`, `max="`+today+`"`,
		`<option value="phone"`, `<option value="in_person"`, `<option value="message"`,
		`href="/requests/`+strconvFormat(id)+`/edit"`)
}

func TestMarkUrgentWithVerbalApprovalTellsApproverAndAccounts(t *testing.T) {
	s := newAppTestServer(t)
	id, _, approverID, accountsID := markUrgentParty(t, s)
	today := time.Now().Format("2006-01-02")

	s.login("arun@example.test", "ArunPass12345")
	resp := s.postForm(fmt.Sprintf("/requests/%d/mark-urgent", id), url.Values{
		"urgency_reason": {"Generator down, site stopped"}, "verbal": {"on"},
		"verbal_how": {"phone"}, "verbal_on": {today}, "verbal_note": {"Approved on call 10:40"}})
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != fmt.Sprintf("/requests/%d", id) {
		t.Fatalf("redirect = %q", loc)
	}

	var urgent int
	var how, on, note string
	if err := s.st.DB().QueryRow(`SELECT urgent, verbal_how, COALESCE(verbal_on,''), verbal_note FROM payment_requests WHERE id=?`, id).
		Scan(&urgent, &how, &on, &note); err != nil {
		t.Fatal(err)
	}
	if urgent != 1 || how != "phone" || on != today || note != "Approved on call 10:40" {
		t.Fatalf("saved urgent=%d how=%q on=%q note=%q", urgent, how, on, note)
	}
	for who, uid := range map[string]int64{"approver": approverID, "accounts": accountsID} {
		if !hasEvent(notificationTitles(t, s, uid), notify.EventRequestVerbalApproval) {
			t.Errorf("the %s was not told about the verbal approval", who)
		}
	}
	if hasEvent(notificationTitles(t, s, approverID), notify.EventRequestUrgent) {
		t.Error("request_urgent fired as well as request_verbal_approval")
	}
}

func TestMarkUrgentWithoutVerbalAlertsTheApproverOnce(t *testing.T) {
	s := newAppTestServer(t)
	id, _, approverID, accountsID := markUrgentParty(t, s)
	path := fmt.Sprintf("/requests/%d/mark-urgent", id)

	s.login("arun@example.test", "ArunPass12345")
	requireStatus(t, s.postForm(path, url.Values{"urgency_reason": {"Generator down"}}), http.StatusSeeOther)
	if n := countMarkUrgentEvent(notificationTitles(t, s, approverID), notify.EventRequestUrgent); n != 1 {
		t.Fatalf("request_urgent rows for the approver = %d, want 1", n)
	}
	if hasEvent(notificationTitles(t, s, accountsID), notify.EventRequestUrgent) {
		t.Error("Accounts was told about an urgent request still awaiting approval")
	}
	if hasEvent(notificationTitles(t, s, approverID), notify.EventRequestVerbalApproval) {
		t.Error("request_verbal_approval fired without a verbal approval")
	}

	// Changing the reason of a request that is already urgent is not news.
	requireStatus(t, s.postForm(path, url.Values{"urgency_reason": {"Generator down, crane idle"}}), http.StatusSeeOther)
	if n := countMarkUrgentEvent(notificationTitles(t, s, approverID), notify.EventRequestUrgent); n != 1 {
		t.Fatalf("request_urgent rows after a second save = %d, want still 1", n)
	}
}

func TestMarkUrgentRefusedInputReopensTheSheet(t *testing.T) {
	s := newAppTestServer(t)
	id, _, approverID, _ := markUrgentParty(t, s)
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")

	s.login("arun@example.test", "ArunPass12345")
	resp := s.postForm(fmt.Sprintf("/requests/%d/mark-urgent", id), url.Values{
		"urgency_reason": {"Generator down"}, "verbal": {"on"}, "verbal_how": {"phone"}, "verbal_on": {tomorrow},
		"verbal_note": {"typed note"}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refused mark-urgent", body, `id="mark-urgent-sheet" data-open-on-load`,
		"The verbal approval date cannot be in the future", `value="Generator down"`, `value="typed note"`,
		`name="verbal" checked`, `value="`+tomorrow+`"`)

	// A missing reason ties the message to the reason field.
	resp = s.postForm(fmt.Sprintf("/requests/%d/mark-urgent", id), url.Values{"urgency_reason": {"  "}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "missing reason", responseBody(t, resp), "Say why this is urgent.", `id="mu-reason" name="urgency_reason"`, `aria-invalid="true"`)

	var urgent int
	if err := s.st.DB().QueryRow(`SELECT urgent FROM payment_requests WHERE id=?`, id).Scan(&urgent); err != nil {
		t.Fatal(err)
	}
	if urgent != 0 || len(notificationTitles(t, s, approverID)) != 0 {
		t.Fatal("a refused mark-urgent changed the request or notified somebody")
	}
}

func TestMarkUrgentIsForTheRequesterOnly(t *testing.T) {
	s := newAppTestServer(t)
	id, _, _, _ := markUrgentParty(t, s)
	path := fmt.Sprintf("/requests/%d/mark-urgent", id)

	// The administrator can see and edit requests generally, but did not raise this one.
	s.loginAdmin()
	requireStatus(t, s.request(http.MethodGet, path, nil, ""), http.StatusForbidden)
	requireStatus(t, s.postForm(path, url.Values{"urgency_reason": {"Not mine"}}), http.StatusForbidden)

	var urgent int
	if err := s.st.DB().QueryRow(`SELECT urgent FROM payment_requests WHERE id=?`, id).Scan(&urgent); err != nil {
		t.Fatal(err)
	}
	if urgent != 0 {
		t.Fatal("a non-requester marked the request urgent")
	}
}

// B2: saving the Edit page with "Marked urgent" newly ticked alerts the
// approver with request_urgent as well as request_edited; saving it again
// while it stays urgent does not alert them a second time.
func TestEditingAPendingRequestIntoUrgentAlertsTheApprover(t *testing.T) {
	s := newAppTestServer(t)
	id, _, approverID, _ := markUrgentParty(t, s)
	_, headID := s.seedHead("Mark urgent edit")
	edit := url.Values{"type": {"reimbursement"}, "treatment": {"budget"},
		"short_title": {"Site visit"}, "project_id": {strconvFormat(projectOf(t, s, headID))},
		"head_id": {strconvFormat(headID)}, "amount": {"1,85,000.00"},
		"purpose": {"Generator repair"}, "expense_date": {"2026-07-01"}, "manager_id": {strconvFormat(approverID)}}

	s.login("arun@example.test", "ArunPass12345")
	// A plain edit (0 → 0) is not urgent news.
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/edit", id), edit), http.StatusSeeOther)
	if hasEvent(notificationTitles(t, s, approverID), notify.EventRequestUrgent) {
		t.Fatal("a non-urgent edit fired request_urgent")
	}

	urgent := cloneForm(edit)
	urgent.Set("urgent", "on")
	urgent.Set("urgency_reason", "Generator down")
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/edit", id), urgent), http.StatusSeeOther)
	titles := notificationTitles(t, s, approverID)
	if countMarkUrgentEvent(titles, notify.EventRequestUrgent) != 1 || !hasEvent(titles, notify.EventRequestEdited) {
		t.Fatalf("after the 0→1 edit the approver has %v, want one request_urgent and request_edited", titles)
	}

	urgent.Set("amount", "1,90,000.00")
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/edit", id), urgent), http.StatusSeeOther)
	if n := countMarkUrgentEvent(notificationTitles(t, s, approverID), notify.EventRequestUrgent); n != 1 {
		t.Fatalf("request_urgent rows after a 1→1 edit = %d, want still 1", n)
	}
}
