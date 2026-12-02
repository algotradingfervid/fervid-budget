package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Round 2, task DEACT: the deactivation confirmations list everything the
// change affects (R2-20), and the master, budget and month screens refuse
// what they should with a sentence on the same screen.

// r2DeactSplitRequest plants an approved EPF request split over two heads, the
// way the statutory form saves one: the row names line 1's project and head.
func r2DeactSplitRequest(t *testing.T, s *appTestServer, seq int, requesterID, managerID, lineOne, lineTwo int64) int64 {
	t.Helper()
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(seq), "status": "approved", "treatment": "budget", "type": "statutory",
		"statutory_category": "epf", "statutory_period": "2026-10", "project_id": projectOf(t, s, lineOne), "head_id": lineOne,
		"amount": int64(500000), "approved_amount": int64(500000), "purpose": "EPF for October", "short_title": "EPF for October",
		"vendor_payee": "EPFO", "requester_id": requesterID, "manager_id": managerID,
		"approved_by": managerID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	for i, head := range []int64{lineOne, lineTwo} {
		if _, err := s.st.DB().Exec(`INSERT INTO request_splits(request_id,project_id,head_id,amount,sort_order) VALUES(?,?,?,?,?)`,
			id, projectOf(t, s, head), head, []int64{300000, 200000}[i], i+1); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// ADM-02: retiring a project used only on a split line's second line asks
// first, lists the request and names the line. Line 1's head was already
// asked about before this fix, and is the positive control.
func TestR2DeactRetiringASplitLineProjectAsks(t *testing.T) {
	s := newAppTestServer(t)
	admin, lineOne := s.seedHead("Payroll")
	_, lineTwo := s.seedHead("Travel")
	requester := s.seedRequester("split.req@example.test", "Split Requester", "SplitPass12345")
	r2DeactSplitRequest(t, s, 991, requester.ID, admin.ID, lineOne, lineTwo)
	s.loginAdmin()

	projectTwo := projectOf(t, s, lineTwo)
	form := url.Values{"id": {fmt.Sprint(projectTwo)}, "name": {"Operations Travel"}, "sort_order": {"1"}}
	resp := s.postForm("/projects", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retiring line 2's project = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "project confirmation", body, requestNumber(991), "On split line 2",
		"1 unfinished request is still filed under this project or charged to it on a split line.", `name="confirm"`)
	var active bool
	if err := s.st.DB().QueryRow(`SELECT active FROM projects WHERE id=?`, projectTwo).Scan(&active); err != nil || !active {
		t.Fatalf("the project was retired before anyone confirmed (active=%v, err %v)", active, err)
	}

	headForm := url.Values{"id": {fmt.Sprint(lineTwo)}, "project_id": {fmt.Sprint(projectTwo)}, "name": {"Rent Travel"}, "due_day": {"5"}, "sort_order": {"1"}}
	mustContain(t, "head confirmation", responseBody(t, s.postForm("/heads", headForm)), requestNumber(991), "On split line 2")

	// Positive control: line 1's head is the request's own head.
	lineOneForm := url.Values{"id": {fmt.Sprint(lineOne)}, "project_id": {fmt.Sprint(projectOf(t, s, lineOne))}, "name": {"Rent Payroll"}, "due_day": {"5"}, "sort_order": {"1"}}
	mustContain(t, "line 1 confirmation", responseBody(t, s.postForm("/heads", lineOneForm)), requestNumber(991), "On split line 1")
}

// ADM-04: deactivating an accountant who reserved a request themselves asks
// first and lists it. The assigned case is TestDeactivationListsAssignedRequests.
func TestR2DeactDeactivatingAnAccountantWithASelfReservation(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Reserved")
	requester := s.seedRequester("res.req@example.test", "Res Requester", "ResReqPass12345")
	payer := s.seedRoleUser("asha@example.test", "Asha Accounts", "AshaPass12345", "Accounts")
	id := s.seedApprovedRequest(992, requester.ID, admin.ID, headID, 100000)
	if err := s.st.ReserveRequest(s.ctx, payer, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	form := url.Values{"id": {fmt.Sprint(payer.ID)}, "email": {payer.Email}, "name": {payer.Name},
		"role": {"data_entry"}, "default_approver_id": {"0"}, "role_ids": {s.roleIDByName(t, "Accounts")}}
	resp := s.postForm("/users", form)
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unconfirmed deactivation = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, requestNumber(992), "1 unfinished request is reserved by Asha Accounts to pay.", "Reassign", `name="confirm"`)
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
	if u, _ := s.st.UserByID(s.ctx, payer.ID); u.Active {
		t.Fatal("the confirmed deactivation did not save")
	}
}

// ADM-07: deactivating someone who is another user's default approver asks
// first and names that user. Someone who is nobody's approver and has nothing
// open is deactivated at once (the positive control).
func TestR2DeactDeactivatingADefaultApproverAsks(t *testing.T) {
	s := newAppTestServer(t)
	meera := s.seedManager("meera@example.test", "Meera Manager", "MeeraPass12345")
	kiran := s.seedRequester("kiran@example.test", "Kiran Requester", "KiranPass12345")
	quiet := s.seedManager("quiet@example.test", "Quiet Manager", "QuietPass12345")
	if _, err := s.st.DB().Exec(`UPDATE users SET default_approver_id=? WHERE id=?`, meera.ID, kiran.ID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	form := func(u int64, name string) url.Values {
		return url.Values{"id": {fmt.Sprint(u)}, "name": {name}, "role": {"data_entry"}, "default_approver_id": {"0"},
			"role_ids": {s.roleIDByName(t, "Requester"), s.roleIDByName(t, "Manager")}}
	}
	resp := s.postForm("/users", form(meera.ID, "Meera Manager"))
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unconfirmed deactivation = %d, want 200 with a confirmation page", resp.StatusCode)
	}
	mustContain(t, "confirmation", body, "Meera Manager is the default approver for 1 user.", "Kiran Requester", "kiran@example.test",
		"Give each of them a new default approver.", "I will give these users a new default approver", `name="confirm"`)
	if u, _ := s.st.UserByID(s.ctx, meera.ID); !u.Active {
		t.Fatal("deactivated before anyone confirmed")
	}
	confirmed := form(meera.ID, "Meera Manager")
	confirmed.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", confirmed), http.StatusSeeOther)
	if u, _ := s.st.UserByID(s.ctx, meera.ID); u.Active {
		t.Fatal("the confirmed deactivation did not save")
	}

	requireStatus(t, s.postForm("/users", form(quiet.ID, "Quiet Manager")), http.StatusSeeOther)
	if u, _ := s.st.UserByID(s.ctx, quiet.ID); u.Active {
		t.Fatal("positive control: a user nothing depends on should deactivate without a question")
	}
}

// ADM-10: saving a project or head that does not exist is a 404, not a 500.
func TestR2DeactUnknownProjectOrHeadIs404(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Known")
	s.loginAdmin()
	for _, tc := range []struct {
		path string
		form url.Values
	}{
		{"/projects", url.Values{"id": {"9999"}, "name": {"Ghost"}, "sort_order": {"0"}}},
		{"/projects", url.Values{"id": {"9999"}, "name": {"Ghost"}, "sort_order": {"0"}, "active": {"on"}}},
		{"/heads", url.Values{"id": {"9999"}, "project_id": {fmt.Sprint(projectOf(t, s, headID))}, "name": {"Ghost"}, "sort_order": {"0"}}},
		{"/heads", url.Values{"id": {"9999"}, "project_id": {fmt.Sprint(projectOf(t, s, headID))}, "name": {"Ghost"}, "sort_order": {"0"}, "active": {"on"}}},
	} {
		requireStatus(t, s.postForm(tc.path, tc.form), http.StatusNotFound)
	}
	// Positive control: the real head saves.
	requireStatus(t, s.postForm("/heads", url.Values{"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectOf(t, s, headID))},
		"name": {"Rent Known"}, "due_day": {"5"}, "sort_order": {"1"}, "active": {"on"}}), http.StatusSeeOther)
}

// ADM-12: adding a head under a retired project is refused on the heads screen
// with a sentence, keeping what was typed. A budget change on a retired head
// is refused on the budgets screen.
func TestR2DeactNoHeadOrBudgetOnRetiredMasters(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Depot")
	projectID := projectOf(t, s, headID)
	if err := draftSetBudget(s.st, s.ctx, admin, headID, "2026-10", 50000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.UpsertProject(s.ctx, projectID, "Operations Depot", false, 1); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	resp := s.postForm("/heads", url.Values{"project_id": {fmt.Sprint(projectID)}, "name": {"Tolls typed"}, "due_day": {"7"}, "sort_order": {"2"}, "active": {"on"}})
	body := responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("new head under a retired project = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "heads refusal", body, "Operations Depot is inactive. Reactivate the project before adding heads to it.", `value="Tolls typed"`)

	resp = s.postForm("/budgets", url.Values{"month": {"2026-10"}, fmt.Sprintf("budget_%d", headID): {"600.00"}})
	body = responseBody(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("budget change on a retired head = %d, want 400", resp.StatusCode)
	}
	mustContain(t, "budgets refusal", body, "Operations Depot / Rent Depot is in the retired project Operations Depot. Reactivate the project before changing its budget.")

	// Positive control: an active project takes a new head.
	_, other := s.seedHead("Open")
	requireStatus(t, s.postForm("/heads", url.Values{"project_id": {fmt.Sprint(projectOf(t, s, other))}, "name": {"Water"}, "sort_order": {"0"}, "active": {"on"}}), http.StatusSeeOther)
}

// LEAD-02: a month listed only because it is locked has no plan, so /months
// gives it no head count. A planned month still has one.
func TestR2DeactLockOnlyMonthShowsNoHeadCount(t *testing.T) {
	s := newAppTestServer(t)
	admin, head := s.seedHead("Lock count")
	if err := draftSetBudget(s.st, s.ctx, admin, head, "2026-06", 150000); err != nil {
		t.Fatal(err)
	}
	if err := s.st.LockMonth(s.ctx, admin, "2031-05", "Freeze"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	page := s.get("/months")
	row := func(month string) string {
		r := page[strings.Index(page, "<strong>"+month+"</strong>"):]
		return r[:strings.Index(r, "</tr>")]
	}
	if r := row("2031-05"); strings.Contains(r, " head") {
		t.Fatalf("lock-only month shows a head count: %s", r)
	}
	mustContain(t, "planned month", row("2026-06"), "1 head<")
}

// LEAD-01: the payment screen of a statutory request outside the budget says
// so under Charge to, rather than a bare "/". A budget request still names its
// project and head.
func TestR2DeactOutsideBudgetChargeTo(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Charge")
	requester := s.seedRequester("tds.req@example.test", "Tds Requester", "TdsReqPass12345")
	tds := s.insertRequest(t, map[string]any{
		"number": requestNumber(993), "status": "approved", "treatment": "budget", "type": "statutory",
		"statutory_category": "tds", "statutory_period": "2026-10", "amount": int64(100000), "approved_amount": int64(100000),
		"purpose": "TDS for October", "short_title": "TDS for October", "vendor_payee": "Income Tax Department",
		"requester_id": requester.ID, "manager_id": s.accountsR3Approver(), "approved_by": s.accountsR3Approver(), "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	budget := s.seedApprovedRequest(994, requester.ID, s.accountsR3Approver(), headID, 100000)
	for _, id := range []int64{tds, budget} {
		if err := s.st.ReserveRequest(s.ctx, admin, id); err != nil {
			t.Fatal(err)
		}
	}
	s.loginAdmin()
	charge := func(id int64) string {
		page := s.get(fmt.Sprintf("/payments/new?request=%d", id))
		i := strings.Index(page, "<dt>Charge to</dt>")
		if i < 0 {
			t.Fatalf("payment entry %d has no Charge to line", id)
		}
		return page[i : i+strings.Index(page[i:], "</dd>")]
	}
	if got := charge(tds); !strings.Contains(got, "Outside the budget") || strings.Contains(got, " / ") {
		t.Fatalf("TDS Charge to: %s", got)
	}
	mustContain(t, "budget request Charge to", charge(budget), "Operations Charge / Rent Charge")
}
