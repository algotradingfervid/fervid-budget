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

// fix2budRetire retires head id.
func fix2budRetire(t *testing.T, s *appTestServer, headID int64) {
	t.Helper()
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE heads SET active=0 WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
}

// V-bud-02 / decision 15: a retired head is shown to the approver (with the
// approval still offered), on the Accounts queue (no Take for processing), on
// the request page and on the pay form; Take for processing is refused with a
// sentence and no reservation is left.
func TestFix2BudRetiredHeadIsMarkedEverywhere(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Retired")
	approver := s.accountsR3Approver()
	pending := s.seedPendingRequest(1, admin.ID, approver, headID, 50000)
	approved := s.seedApprovedRequest(2, s.accountsR3Raiser(), approver, headID, 70000)
	// One the payer holds already, to see the pay form.
	held := s.seedApprovedRequest(3, s.accountsR3Raiser(), approver, headID, 30000)
	payer := s.accountsR3LoginPayer()
	resp := s.postForm(fmt.Sprintf("/requests/%d/record-payment", held), url.Values{})
	if resp.StatusCode >= 400 {
		t.Fatalf("reserve before retiring: %d %s", resp.StatusCode, responseBody(t, resp))
	}
	_ = payer
	fix2budRetire(t, s, headID)

	s.accountsR3LoginApprover()
	page := s.get(fmt.Sprintf("/requests/%d", pending))
	mustContain(t, "approver's request page", page, "This request charges something that was retired",
		"The head Operations Retired / Rent Retired was retired.", "It can still be approved", "Approve request")
	mustContain(t, "approve sheet", page, "You can still approve it, but Accounts cannot pay it until an administrator reactivates it.")

	s.accountsR3LoginPayer()
	queue := s.get("/accounts-queue")
	mustContain(t, "queue", queue, "Retired head", "an administrator must reactivate it first")
	if strings.Contains(queue, fmt.Sprintf(`action="/requests/%d/record-payment"`, approved)) {
		t.Errorf("the queue still offers Take for processing on a retired head")
	}
	resp = s.postForm(fmt.Sprintf("/requests/%d/record-payment", approved), url.Values{})
	body := responseBody(t, resp)
	if resp.StatusCode < 400 {
		t.Fatalf("Take for processing on a retired head answered %d", resp.StatusCode)
	}
	mustContain(t, "refusal", body, "The head Operations Retired / Rent Retired was retired. An administrator must reactivate it before this request can be taken for processing.")
	var status string
	if err := s.st.DB().QueryRowContext(s.ctx, `SELECT status FROM payment_requests WHERE id=?`, approved).Scan(&status); err != nil || status != "approved" {
		t.Fatalf("status after refused take = %q (%v), want approved", status, err)
	}
	mustContain(t, "request page", s.get(fmt.Sprintf("/requests/%d", approved)), "This request charges something that was retired")
	pay := s.get(fmt.Sprintf("/payments/new?request=%d", held))
	mustContain(t, "pay form", pay, "This payment cannot be saved yet", "release the reservation")
	_ = http.StatusOK
}

// V-bud-11 / decision 20: the approve sheet shows the head's budget, paid and
// approved-but-unpaid, as information.
func TestFix2BudApproveSheetShowsCommitment(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Commit")
	approver := s.accountsR3Approver()
	if err := draftSetBudget(s.st, s.ctx, admin, headID, currentMonthForTest(), 500000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	s.seedApprovedRequest(2, s.accountsR3Raiser(), approver, headID, 120000)
	pending := s.seedPendingRequest(1, admin.ID, approver, headID, 50000)
	s.accountsR3LoginApprover()
	page := s.get(fmt.Sprintf("/requests/%d", pending))
	mustContain(t, "approve sheet", page, "₹5,000.00 budget in", "₹0.00 paid", "₹1,200.00 approved this month, not yet paid", "₹0.00 approved in earlier months, still unpaid", "it does not stop the approval")
}

// V-bud-06 / decision 18: on the Budgets screen this month's budget of a
// retired head is releasable while nothing is paid against it.
func TestFix2BudRetiredHeadCurrentMonthRelease(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Retiring")
	month := currentMonthForTest()
	if err := draftSetBudget(s.st, s.ctx, admin, headID, month, 129000000); err != nil {
		t.Fatal(err)
	}
	fix2budRetire(t, s, headID)
	s.loginAdmin()
	release := fmt.Sprintf(`type="checkbox" name="budget_%d" value="0"`, headID)
	mustContain(t, "this month", s.get("/budgets?month="+month), release, "Retired, with nothing paid against it in "+monthLong(month))
	requireStatus(t, s.postForm("/budgets", url.Values{"month": {month}, fmt.Sprintf("budget_%d", headID): {"0"}}), http.StatusSeeOther)
	if b, err := s.st.Budget(s.ctx, headID, month); err != nil || b.Amount != 0 {
		t.Fatalf("budget after release = %+v (%v), want 0", b, err)
	}
}

// V-bud-16: a save that changes one box says one change was saved, and
// only that box says "Saved".
func TestFix2BudSummaryCountsOnlyChangedBoxes(t *testing.T) {
	s := newAppTestServer(t)
	admin, a := s.seedHead("Same")
	_, b := s.seedHead("Moved")
	_, c := s.seedHead("Typo")
	for _, h := range []int64{a, b} {
		if err := draftSetBudget(s.st, s.ctx, admin, h, "2026-04", 50000); err != nil {
			t.Fatal(err)
		}
	}
	draftPlanHeads(t, s, "2026-04", c)
	s.loginAdmin()
	resp := s.postForm("/budgets", url.Values{"month": {"2026-04"},
		fmt.Sprintf("budget_%d", a): {"500.00"}, fmt.Sprintf("budget_%d", b): {"600.00"}, fmt.Sprintf("budget_%d", c): {"1e"}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "summary", body, "1 budget change was saved. 1 invalid budget amount was not saved; correct the marked field below.",
		"Not saved. Enter the budget in rupees")
	if n := strings.Count(body, `class="budget-saved">Saved`); n != 1 {
		t.Errorf("%d boxes say Saved, want 1 (only the changed one)", n)
	}
}

// V-bud-04: with every head detailed into lines, Save Budgets is disabled and
// says why.
func TestFix2BudSaveDisabledWhenNothingEditable(t *testing.T) {
	s := newAppTestServer(t)
	admin, a := s.seedHead("Lines")
	if err := draftSetBudget(s.st, s.ctx, admin, a, "2026-04", 50000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO budget_lines(budget_id,description,amount,sort_order) SELECT id,'Line',amount,0 FROM budgets`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE heads SET active=0 WHERE id<>?`, a); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	page := s.get("/budgets?month=2026-04")
	mustContain(t, "budgets", page, `<button class="primary" disabled>Save Budgets</button>`, "Every budget this month is set by its lines or retired.",
		"This budget is the total of its lines, so it is changed there.")
}

// V-bud-10 / decision 19, V-bud-18, V-bud-21: the running month's lock
// warning counts the approved requests waiting; with JavaScript off the
// form asks for a tick and refuses without one; a running locked month
// reads "Locked", not "Not paid (closed)", and offers no Add payment; the
// Accounts queue says the month is locked.
func TestFix2BudLockRunningMonth(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Running")
	month := currentMonthForTest()
	if err := draftSetBudget(s.st, s.ctx, admin, headID, month, 100000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE heads SET due_day='31' WHERE id=?`, headID); err != nil {
		t.Fatal(err)
	}
	s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 5000)
	s.loginAdmin()
	grid := s.get("/grid?month=" + month)
	mustContain(t, "lock warning", grid, month+" has not ended.</b> 1 approved request is still waiting for payment.",
		`<input type="hidden" name="noscript" value="1">`)

	// JavaScript off: the noscript flag without the tick is refused.
	resp := s.postForm("/months/"+month+"/lock", url.Values{"reason": {"Close"}, "noscript": {"1"}})
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "lock_error=confirm") {
		t.Fatalf("unticked no-JS lock went to %q", loc)
	}
	if locked, _ := s.st.MonthIsLocked(s.ctx, month); locked {
		t.Fatal("an unticked no-JS lock locked the month")
	}
	mustContain(t, "confirm message", s.get("/grid?month="+month+"&lock_error=confirm"), "Tick the box to confirm")
	requireStatus(t, s.postForm("/months/"+month+"/lock", url.Values{"reason": {"Close"}, "noscript": {"1"}, "confirm": {"1"}}), http.StatusSeeOther)
	if locked, _ := s.st.MonthIsLocked(s.ctx, month); !locked {
		t.Fatal("a ticked no-JS lock did not lock the month")
	}

	grid = s.get("/grid?month=" + month)
	row := cut(grid, `<tr class="head`, `</tr>`)
	mustContain(t, "locked row", row, `duepill locked">Locked<`)
	mustNotContain(t, "locked row", row, "Not paid (closed)")
	mustNotContain(t, "toolbar", grid, `id="grid-add" href=`)

	s.accountsR3LoginPayer()
	mustContain(t, "accounts queue", s.get("/accounts-queue"), month+" is locked</b>", "cannot be recorded until an administrator unlocks it")
}

// V-bud-17: a lock outside the budget months is refused as a sentence.
func TestFix2BudLockMonthRange(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	resp := s.postForm("/months/1999-12/lock", url.Values{"reason": {"Old"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("lock 1999-12 = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "refusal", responseBody(t, resp), "Choose a month from January 2000 to five years from now.")
}

// V-bud-21: status=bogus shows every row, as the select reads All; the due
// day is printed as it falls in the month.
func TestFix2BudGridSlips(t *testing.T) {
	if got := usedText(158000, 156420); got != "99%" {
		t.Errorf("usedText just under = %q, want 99%%", got)
	}
	if got := usedText(158000, 158001); got != "101%" {
		t.Errorf("usedText just over = %q, want 101%%", got)
	}
	if got := dueDayIn("31", "2027-02"); got != "28" {
		t.Errorf("dueDayIn(31, Feb 2027) = %q, want 28", got)
	}
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Bogus")
	if err := draftSetBudget(s.st, s.ctx, admin, headID, "2026-04", 100000); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	mustContain(t, "bogus status", s.get("/grid?month=2026-04&status=bogus"), "Rent Bogus")
}

// V-bud-03 / decision 16: the YTD CSV with no dates is the financial year
// to date; a bad year is refused. V-bud-14: empty rows are left out, as on
// screen. V-bud-17: a range over 120 months is explained on the form.
func TestFix2BudYTDAndReportRange(t *testing.T) {
	s := newAppTestServer(t)
	s.seedHead("Empty")
	s.loginAdmin()
	resp := s.request(http.MethodGet, "/reports/ytd.csv", nil, "")
	requireStatus(t, resp, http.StatusOK)
	from, to := statReportDefaultRange(time.Now())
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "report-"+from+"-to-"+to+".csv") {
		t.Errorf("YTD file = %q, want %s to %s", cd, from, to)
	}
	if body := responseBody(t, resp); strings.Contains(body, "Rent Empty") {
		t.Errorf("the CSV lists a head with no budget and no spend")
	}
	resp = s.request(http.MethodGet, "/reports/ytd.csv?year=abc", nil, "")
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "bad year", responseBody(t, resp), "Choose the financial year by the year it starts in")
	resp = s.request(http.MethodGet, "/reports/ytd.csv?year=2025", nil, "")
	requireStatus(t, resp, http.StatusOK)
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "report-2025-04-to-2026-03.csv") {
		t.Errorf("FY 2025 file = %q", cd)
	}
	resp = s.request(http.MethodGet, "/reports/heads?from=2000-01&to=2026-12", nil, "")
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "range refusal", body, "Choose a report range of 120 months or fewer.", `name="from"`)
}

// V-bud-12 / V-bud-13: a custom role with budget:view and budget:edit only
// sees no Month history or View grid links, and a lock-only role cannot lock
// from a grid it cannot see; a head:edit-only role cannot rename heads.
func TestFix2BudLinksAndWriteGates(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Gate")
	s.seedProbeUser("budonly@example.test", "Budget Only", "BudgetOnly123!", "Budget only",
		[]store.Grant{{Resource: "budget", Action: "view"}, {Resource: "budget", Action: "edit"}}, nil)
	s.login("budonly@example.test", "BudgetOnly123!")
	page := s.get("/budgets")
	mustNotContain(t, "budgets links", page, ">Month history<", ">View grid<")

	s.seedProbeUser("lockonly@example.test", "Lock Only", "LockOnly123!", "Lock only",
		[]store.Grant{{Resource: "month", Action: "lock"}}, nil)
	s.login("lockonly@example.test", "LockOnly123!")
	resp := s.postForm("/months/2026-04/lock", url.Values{"reason": {"Sneaky"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("lock-only role locking = %d, want 403", resp.StatusCode)
	}

	s.seedProbeUser("headedit@example.test", "Head Edit", "HeadEdit123!", "Head edit only",
		[]store.Grant{{Resource: "head", Action: "edit"}}, nil)
	s.login("headedit@example.test", "HeadEdit123!")
	resp = s.postForm("/heads", url.Values{"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectOf(t, s, headID))}, "name": {"Renamed"}, "active": {"on"}, "sort_order": {"1"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("head:edit-only rename = %d, want 403", resp.StatusCode)
	}
}

// V-bud-26 / decision 21: the admin's Home lists budget events.
func TestFix2BudHomeBudgetEvents(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Events")
	last := time.Now().AddDate(0, -1, 0).Format("2006-01")
	if err := draftSetBudget(s.st, s.ctx, admin, headID, last, 1000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	s.loginAdmin()
	home := s.get("/")
	mustContain(t, "home", home, "Budget events", monthLong(last)+" is still unlocked", monthLong(currentMonthForTest())+" has no budget", `href="/budgets/new?month=`+currentMonthForTest()+`"`)
}

// V-bud-24: retiring a head from a stale tab says the head changed, without
// first asking to confirm.
func TestFix2BudStaleRetireSkipsConfirmation(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Stale")
	next := time.Now().AddDate(0, 1, 0).Format("2006-01")
	if err := draftSetBudget(s.st, s.ctx, admin, headID, next, 1000); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	resp := s.postForm("/heads", url.Values{"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectOf(t, s, headID))},
		"name": {"Rent Stale"}, "due_day": {"5"}, "sort_order": {"1"}, "revision": {"stale-revision"}})
	body := responseBody(t, resp)
	mustNotContain(t, "stale retire", body, "Deactivate anyway")
	mustContain(t, "stale retire", strings.ToLower(body), "changed since you opened it")
}

// V-bud-19: a head under a retired project is marked on Heads.
func TestFix2BudHeadsMarkRetiredProject(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("ProjGone")
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE projects SET active=0 WHERE id=?`, projectOf(t, s, headID)); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	mustContain(t, "heads", s.get("/heads"), "(project retired)")
}

// V-bud-08: the planner's step 1 can ask whether a month is locked, and a
// save refused for a lock keeps what was typed.
func TestFix2BudPlannerLockedMonth(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Plan")
	month := time.Now().AddDate(0, 3, 0).Format("2006-01")
	if err := s.st.LockMonth(s.ctx, admin, month, "Frozen"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	mustContain(t, "state", s.get("/budgets/plan-data?state=1&month="+month), `"locked":true`, `"exists":false`)
	draft := fmt.Sprintf(`{"month":%q,"sourceMonth":"","revision":"","exists":false,"locked":false,"projects":[{"id":%d,"name":"x","readOnly":false,"heads":[{"id":%d,"name":"y","readOnly":false,"lines":[{"description":"Typed line kept","amount":123400}]}]}]}`,
		month, projectOf(t, s, headID), headID)
	resp := s.postForm("/budgets/plan", url.Values{"draft": {draft}, "mode": {"create"}})
	body := responseBody(t, resp)
	if resp.StatusCode < 400 {
		t.Fatalf("save into a locked month = %d", resp.StatusCode)
	}
	mustContain(t, "kept draft", body, "Typed line kept", "What you entered is shown below, read-only")
	mustContain(t, "max amount", s.get("/budgets/new"), `"maxAmount":100000000000`)
}
