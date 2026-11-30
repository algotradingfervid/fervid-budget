package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// dashRowPill is the status pill text on the list row (or dashboard row) that
// names number, read off the rendered page.
func dashRowPill(t *testing.T, page, number string) string {
	t.Helper()
	i := strings.Index(page, number)
	if i < 0 {
		t.Fatalf("%s is not on the page", number)
	}
	m := regexp.MustCompile(`<span class="pill (?:hold|approved|processing|paidwait)">([^<]*)</span>`).FindStringSubmatch(page[i:])
	if m == nil {
		t.Fatalf("no status pill after %s", number)
	}
	return html.UnescapeString(m[1])
}

// USR-03 (ruling R4-12): a held request reads "On hold" on every list that
// would otherwise say "Approved — awaiting payment": the requester's list and
// Home, the approver's Decided tab and the CSV export. An approved request
// with no hold keeps its own words (positive control).
func TestDASHHeldRequestReadsOnHoldOnEveryList(t *testing.T) {
	s, _, riya, held := r2FlowHeld(t)
	_, headID := s.seedHead("Flow hold second")
	kavita, err := s.st.UserByEmail(s.ctx, "kavita@example.test") // the approver r2FlowHeld routed it to
	if err != nil {
		t.Fatal(err)
	}
	free := s.seedApprovedRequest(42, riya.ID, kavita.ID, headID, 150000)
	decidedAuditRow(t, s, free, kavita.ID, "approve")
	decidedAuditRow(t, s, held, kavita.ID, "approve")
	heldNo, freeNo := requestNumber(41), requestNumber(42)

	pages := map[string]string{
		"requester's /requests": s.get("/requests?bucket=open"),
		"requester's Home":      s.get("/"),
	}
	// The cancel-request screen's eyebrow agrees with the pill under it.
	mustContain(t, "held cancel screen", s.get(fmt.Sprintf("/requests/%d/cancel", held)), heldNo+" · On hold</div>")
	mustContain(t, "unheld cancel screen", s.get(fmt.Sprintf("/requests/%d/cancel", free)), freeNo+" · Approved — awaiting payment</div>")
	s.login(kavita.Email, "ApproverPass123")
	pages["approver's Decided tab"] = s.get("/approvals?bucket=decided")
	s.loginAdmin()
	pages["all requests"] = s.get("/requests?bucket=all")
	for what, page := range pages {
		if got := dashRowPill(t, page, heldNo); got != "On hold" {
			t.Errorf("%s: the held request's pill reads %q, want On hold", what, got)
		}
		if strings.Contains(page, freeNo) {
			if got := dashRowPill(t, page, freeNo); got != "Approved — awaiting payment" {
				t.Errorf("%s: the unheld request's pill reads %q, want Approved — awaiting payment", what, got)
			}
		}
	}

	csv := s.get("/requests/export.csv?bucket=all")
	for _, line := range strings.Split(csv, "\n") {
		switch {
		case strings.HasPrefix(line, heldNo) && !strings.Contains(line, ",On hold,"):
			t.Errorf("the export's held row does not say On hold: %s", line)
		case strings.HasPrefix(line, freeNo) && !strings.Contains(line, ",Approved — awaiting payment,"):
			t.Errorf("the export's unheld row lost its status: %s", line)
		}
	}
}

// statusPill puts the hold first only while the hold is in effect: a hold on
// a request frozen by a cancellation ask is suspended (activeHold), so that
// row keeps its own pill.
func TestDASHStatusPillHoldOnlyWhileInEffect(t *testing.T) {
	me := int64(7)
	cases := []struct {
		req  store.Request
		want string
	}{
		{store.Request{Status: "approved", OnHold: true}, "On hold"},
		{store.Request{Status: "accounts_review", OnHold: true}, "On hold"},
		{store.Request{Status: "processing", OnHold: true, ProcessingBy: &me, ProcessingByName: "Me"}, "On hold"},
		{store.Request{Status: "approved"}, "Approved — awaiting payment"},
		{store.Request{Status: "cancellation_requested", OnHold: true}, "Cancellation requested"},
	}
	for _, c := range cases {
		if got := statusPill(c.req, me).Text; got != c.want {
			t.Errorf("statusPill(%s, on_hold=%v) = %q, want %q", c.req.Status, c.req.OnHold, got, c.want)
		}
	}
	if got := rowStatusPill(store.RecoverableRow{Status: "approved", OnHold: true}, me); got.Text != "On hold" || got.Class != "hold" {
		t.Errorf("the recoverables register row reads %+v for a held request, want the hold pill", got)
	}
	if got := heldStatusText("approved", true); got != "On hold" {
		t.Errorf("heldStatusText(approved, held) = %q", got)
	}
	if got := heldStatusText("completed", true); got != "Completed" {
		t.Errorf("heldStatusText(completed, stale hold flag) = %q", got)
	}
}

// USR-05: Home shows what is left of an installment request, as the payment
// queue it links to does; an unpaid one still shows its full approved amount.
func TestDASHDashboardShowsTheRemainingAmount(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Dash remaining")
	raiser := s.seedRequester("dash-rem@example.test", "Rem Raiser", "RequesterPass123")
	part := s.seedApprovedRequest(51, raiser.ID, admin.ID, headID, 100000)
	s.seedApprovedRequest(52, raiser.ID, admin.ID, headID, 70000)
	if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'partial')`,
		headID, "2026-07-01", 60000, "Acme Landlord", admin.ID, part); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	home := s.get("/")
	area := between(t, home, `<h2>Approved and unclaimed</h2>`, `</section>`)
	mustContain(t, "installment row", area, `₹400.00 <small>remaining</small>`)
	mustNotContain(t, "installment row", area, `₹1,000.00`)
	mustContain(t, "unpaid row (positive control)", area, `₹700.00</span>`)
	mustContain(t, "the queue it links to", s.get("/accounts-queue?tab=approved"), `₹400.00<span class="t-sub">remaining approved</span>`)
}

// QUA-08: "Concerns to answer" equals the list it links to. The reader holds
// one partial review with a concern and one without; a colleague holds
// another with a concern. The link opens exactly the reader's one, and the
// unfiltered tab still lists all three (positive control).
func TestDASHConcernsToAnswerEqualsItsList(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Dash concerns")
	raiser := s.seedRequester("dash-con@example.test", "Con Raiser", "RequesterPass123")
	colleague := s.seedColleague("dash-col@example.test", "Col League", "ColleaguePass123")
	set := func(id, holder int64, concern int) {
		t.Helper()
		if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='partial_review', processing_by=?, processing_at=CURRENT_TIMESTAMP, concern_open=? WHERE id=?`, holder, concern, id); err != nil {
			t.Fatal(err)
		}
	}
	set(s.seedApprovedRequest(61, raiser.ID, admin.ID, headID, 100000), admin.ID, 1)
	set(s.seedApprovedRequest(62, raiser.ID, admin.ID, headID, 100000), admin.ID, 0)
	set(s.seedApprovedRequest(63, raiser.ID, admin.ID, headID, 100000), colleague.ID, 1)

	s.loginAdmin()
	home := s.get("/")
	area := between(t, home, `<h2>Concerns to answer</h2>`, `</section>`)
	mustContain(t, "concerns area", area, `<span class="n">1</span>`, `href="/accounts-queue?tab=partial_review&amp;concerns=mine"`)

	linked := s.get("/accounts-queue?tab=partial_review&concerns=mine")
	mustContain(t, "linked list", linked, requestNumber(61), "Showing the 1 partial review where a concern waits on your answer")
	mustNotContain(t, "linked list", linked, requestNumber(62), requestNumber(63))

	all := s.get("/accounts-queue?tab=partial_review")
	mustContain(t, "the whole tab", all, requestNumber(61), requestNumber(62), requestNumber(63))
	mustNotContain(t, "the whole tab", all, "where a concern waits on your answer")
}

// QUA-10: "In progress" applies the reader's request scope as the list it
// links to does. A raiser with no request scope reads nothing there, as
// /requests?scope=own does; given the own scope, their request is back
// (positive control).
func TestDASHInProgressUsesTheReadersScope(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Dash scope")
	grants := []store.Grant{{Resource: "request", Action: "create"}, {Resource: "request", Action: "view"}}
	raiser := s.seedProbeUser("dash-noscope@example.test", "Ravi Noscope", "RaiserPass12345", "Raiser no scope", grants, nil)
	s.seedPendingRequest(71, raiser.ID, admin.ID, headID, 100000)

	s.login(raiser.Email, "RaiserPass12345")
	home := s.get("/")
	if got := dashboardTile(t, s, "My open requests"); got != 0 {
		t.Errorf("with no request scope the In-progress tile reads %d, want 0 as its list shows", got)
	}
	mustNotContain(t, "no-scope Home", home, requestNumber(71))

	scoped := s.seedProbeUser("dash-own@example.test", "Ravi Own", "RaiserPass12345", "Raiser own scope", grants,
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeOwn}})
	s.seedPendingRequest(72, scoped.ID, admin.ID, headID, 100000)
	s.login(scoped.Email, "RaiserPass12345")
	if got := dashboardTile(t, s, "My open requests"); got != 1 {
		t.Errorf("with the own scope the In-progress tile reads %d, want 1", got)
	}
	mustContain(t, "own-scope Home", s.get("/"), requestNumber(72))
}

// USR-11: the queue's On hold tile says when a held request's requester has
// replied, so the reply waits on Accounts, not on them.
func TestDASHHoldTileCountsRepliedHolds(t *testing.T) {
	s, _, _, id := r2FlowHeld(t)
	tile := func() string {
		t.Helper()
		s.loginAdmin()
		page := s.get("/accounts-queue?tab=hold")
		return between(t, page, `<span class="metric-label">On hold</span>`, `</div>`)
	}
	mustContain(t, "unanswered hold tile (positive control)", tile(), `<span class="metric-value">1</span>`, "Waiting on the requester")

	s.login("flow-hold@example.test", "RequesterPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {"Uploaded the stamped copy."}}), http.StatusSeeOther)
	got := tile()
	mustContain(t, "answered hold tile", got, `<span class="metric-value">1</span>`, "1 replied · waiting on you")
	mustNotContain(t, "answered hold tile", got, "Waiting on the requester")
}

// USR-03 (ruling R4-12) on the retire confirmation: the list of requests a
// retirement blocks reads "On hold" for a held request, and an unheld
// approved request keeps its own words (positive control). The list of
// requests a user holds to pay carries the hold too.
func TestDASHRetireConfirmationReadsOnHold(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Dash retire")
	projectID := projectOf(t, s, headID)
	requester := s.seedRequester("dash-retire@example.test", "Retire Requester", "RetirePass12345")
	held := s.seedApprovedRequest(81, requester.ID, admin.ID, headID, 100000)
	s.seedApprovedRequest(82, requester.ID, admin.ID, headID, 100000)
	// A colleague holds it: its approver may not (ruling R5-1).
	colleague := s.seedColleague("dash-retire-acc@example.test", "Retire Accounts", "ColleaguePass123")
	if err := s.st.HoldRequest(s.ctx, colleague, held, "Which site?"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	resp := s.postForm("/projects", url.Values{"id": {fmt.Sprint(projectID)}, "name": {"Operations Dash retire"}, "sort_order": {"1"}})
	body := html.UnescapeString(responseBody(t, resp))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retiring the project = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	row := func(number string) string {
		t.Helper()
		return between(t, body, number, "</tr>")
	}
	mustContain(t, "held row", row(requestNumber(81)), `<td data-label="Status">On hold</td>`)
	mustContain(t, "unheld row", row(requestNumber(82)), `<td data-label="Status">Approved — awaiting payment</td>`)

	got, _ := heldForConfirm([]store.Request{{ID: 1, Status: "processing", OnHold: true}})
	if len(got) != 1 || !got[0].OnHold {
		t.Fatalf("heldForConfirm dropped the hold: %+v", got)
	}
}
