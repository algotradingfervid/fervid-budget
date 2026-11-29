package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"fervidbudget/internal/store"
)

// Round-2 ELIGIBLE on the screens: the pickers offer only people who can see
// the request (ruling R2-2), recoverable category grants are checked like
// projects and heads (R2-3), and the Users table flags a default approver
// who can no longer approve.

const r2EligiblePassword = "EligiblePass123"

// r2EligiblePayer is the hunter's "Payer": records payments, sees only the
// requests routed to or raised by them.
func r2EligiblePayer(s *appTestServer) store.User {
	s.t.Helper()
	return s.seedProbeUser("payer@example.test", "Pavan Payer", r2EligiblePassword, "Payer",
		[]store.Grant{{Resource: "payment", Action: "process"}, {Resource: "request", Action: "view"}, {Resource: "reservation", Action: "reserve"}},
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeAssigned}})
}

// ACC-01: the review picker leaves out a payer who cannot see the request,
// and still offers the Accounts colleague who can.
func TestR2EligibleReviewPickerOffersOnlyPeopleWhoCanSeeIt(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	payer := r2EligiblePayer(s)
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	picker := between(t, page, `id="assign-label"`, `</div>`)
	mustNotContain(t, "picker", picker, fmt.Sprintf(`value="%d"`, payer.ID), "Pavan Payer")
	mustContain(t, "picker", picker, fmt.Sprintf(`value="%d"`, f.acc.ID), "Lakshmi Iyer")
}

// ACC-01: the reservation screen offers only people who can see the request,
// and a hand-made POST naming someone else is refused with a sentence. The
// positive control hands it to a colleague who can.
func TestR2EligibleReservationPickerOffersOnlyPeopleWhoCanSeeIt(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	payer := r2EligiblePayer(s)
	colleague := s.seedRoleUser("arun@example.test", "Arun Shah", accPassword, "Accounts")
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP, assigned_by=? WHERE id=?`,
		f.acc.ID, f.am.ID, f.id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	page := s.get(f.path("reservation"))
	choices := between(t, page, `id="to_user_id"`, `</select>`)
	mustNotContain(t, "reassign choices", choices, "Pavan Payer")
	mustContain(t, "reassign choices", choices, "Arun Shah")

	form := url.Values{"to_user_id": {fmt.Sprint(payer.ID)}, "confirm": {"on"}, "reason": {"Lakshmi is on leave"}}
	resp := s.postForm(f.path("reassign"), form)
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	// Review 1: a scope-only refusal says why, in the store's words.
	mustContain(t, "scope refusal", body, "Pavan Payer cannot see this request. Choose someone else to pay it.")
	mustNotContain(t, "scope refusal", body, "cannot work the Accounts queue")

	// Someone with no payment:process keeps the queue sentence.
	resp = s.postForm(f.path("reassign"), url.Values{"to_user_id": {fmt.Sprint(f.requester.ID)}, "confirm": {"on"}, "reason": {"Lakshmi is on leave"}})
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "no-process refusal", body, "That person cannot work the Accounts queue.")

	form.Set("to_user_id", fmt.Sprint(colleague.ID))
	requireStatus(t, s.postForm(f.path("reassign"), form), http.StatusSeeOther)
}

// Review 3: the reservation picker leaves out the requester, as the store
// refuses them: since ruling R3-5 on an ordinary request as well as on one
// paid on a verbal approval. A colleague who neither raised nor approved it
// is offered either way.
func TestR2EligibleReservationPickerLeavesOutTheVerbalRequester(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.assignRole(f.requester.ID, "Accounts")
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP, assigned_by=? WHERE id=?`,
		f.acc.ID, f.am.ID, f.id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	choices := between(t, s.get(f.path("reservation")), `id="to_user_id"`, `</select>`)
	// Ruling R3-5: nobody may be handed a reservation of a request they raised,
	// so the requester is left out even of an ordinary request's picker.
	mustNotContain(t, "ordinary request", choices, "Sneha Pillai")
	mustContain(t, "ordinary request", choices, "Priya Nair")

	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET paid_on_verbal=1 WHERE id=?`, f.id); err != nil {
		t.Fatal(err)
	}
	choices = between(t, s.get(f.path("reservation")), `id="to_user_id"`, `</select>`)
	mustNotContain(t, "paid on verbal", choices, "Sneha Pillai")
	mustContain(t, "paid on verbal", choices, "Priya Nair")
}

// Review 2: re-raising a request whose approver can no longer decide it, with
// no default approver who can, shows the request again with a sentence and an
// approver choice on the re-raise form; choosing one raises it.
func TestR2EligibleReraiseOffersAnApproverChoice(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Reraise eligible")
	kavita := seedSecondApprover(t, s)
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	blind := s.seedProbeUser("own@example.test", "Dept Head Own", r2EligiblePassword, "Dept Head Own",
		[]store.Grant{{Resource: "approval", Action: "approve"}, {Resource: "request", Action: "view"}},
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeOwn}})
	rejected := s.seedPendingRequest(951, requester.ID, admin.ID, headID, 130000)
	s.loginAdmin()
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/reject", rejected),
		url.Values{"reason": {"Wrong month"}}), http.StatusSeeOther)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET manager_id=? WHERE id=?`, blind.ID, rejected); err != nil {
		t.Fatal(err)
	}

	s.login("rhea@example.test", "RheaPass12345")
	path := fmt.Sprintf("/requests/%d/reraise", rejected)
	resp := s.postForm(path, url.Values{})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "refused re-raise", body, "Choose an approver", `action="`+path+`"`, `name="manager_id"`,
		fmt.Sprintf(`value="%d"`, kavita), "Kavita Rao")
	mustNotContain(t, "refused re-raise", body, "Dept Head Own</option>", "error-code")

	resp = s.postForm(path, url.Values{"manager_id": {fmt.Sprint(kavita)}})
	requireStatus(t, resp, http.StatusSeeOther)
	var managerID int64
	if err := s.st.DB().QueryRow(`SELECT manager_id FROM payment_requests WHERE reraised_from_id=?`, rejected).Scan(&managerID); err != nil {
		t.Fatal(err)
	}
	if managerID != kavita {
		t.Fatalf("copy routed to %d, want Kavita %d", managerID, kavita)
	}
}

// r2EligibleRejected plants a request from Rhea that the admin rejected. With
// blind set, its approver is then moved to Dept Head Own, who approves but
// cannot see it. It returns the request and Kavita Rao's id; Rhea is signed in.
func r2EligibleRejected(t *testing.T, s *appTestServer, seq int, blind bool) (int64, int64) {
	t.Helper()
	admin, headID := s.seedHead(fmt.Sprintf("Reraise %d", seq))
	kavita := seedSecondApprover(t, s)
	requester := s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	rejected := s.seedPendingRequest(seq, requester.ID, admin.ID, headID, 130000)
	s.loginAdmin()
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/reject", rejected),
		url.Values{"reason": {"Wrong month"}}), http.StatusSeeOther)
	if blind {
		dh := s.seedProbeUser("own@example.test", "Dept Head Own", r2EligiblePassword, "Dept Head Own",
			[]store.Grant{{Resource: "approval", Action: "approve"}, {Resource: "request", Action: "view"}},
			[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeOwn}})
		if _, err := s.st.DB().Exec(`UPDATE payment_requests SET manager_id=? WHERE id=?`, dh.ID, rejected); err != nil {
			t.Fatal(err)
		}
	}
	s.login("rhea@example.test", "RheaPass12345")
	return rejected, kavita
}

// Review round 2, item 1: with approver choice off, a pick would be refused,
// so the re-raise form offers none and the sentence sends the requester to an
// administrator instead.
func TestR2EligibleReraiseWithChoiceOffSendsToAnAdministrator(t *testing.T) {
	s := newAppTestServer(t)
	rejected, _ := r2EligibleRejected(t, s, 961, true)
	if _, err := s.st.DB().Exec(`INSERT INTO app_settings(key,value) VALUES('allow_approver_choice','0') ON CONFLICT(key) DO UPDATE SET value='0'`); err != nil {
		t.Fatal(err)
	}
	resp := s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{})
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "choice off", body, "Ask an administrator to change your default approver", "Raise it again")
	mustNotContain(t, "choice off", body, `name="manager_id"`, "Choose an approver below", "error-code")
}

// Review round 2, item 2: a re-raise that falls back to the requester's
// default approver says so on the result page; one that keeps its approver
// says nothing of the kind.
func TestR2EligibleReraiseFallbackIsExplained(t *testing.T) {
	s := newAppTestServer(t)
	rejected, kavita := r2EligibleRejected(t, s, 971, true)
	if _, err := s.st.DB().Exec(`UPDATE users SET default_approver_id=? WHERE email='rhea@example.test'`, kavita); err != nil {
		t.Fatal(err)
	}
	resp := s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{})
	requireStatus(t, resp, http.StatusSeeOther)
	mustContain(t, "fallback result", s.get(resp.Header.Get("Location")),
		"Raised again. It goes to Kavita Rao, because Dept Head Own can no longer approve it.")
}

func TestR2EligibleReraiseKeepingItsApproverSaysNothingExtra(t *testing.T) {
	s := newAppTestServer(t)
	rejected, _ := r2EligibleRejected(t, s, 981, false)
	resp := s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{})
	requireStatus(t, resp, http.StatusSeeOther)
	mustNotContain(t, "normal result", s.get(resp.Header.Get("Location")), "Raised again. It goes to")
}

// ACC-02: the request form does not offer an approver whose request scope is
// "own"; one with scope "assigned" is offered.
func TestR2EligibleRequestFormOffersOnlyApproversWhoCanSeeIt(t *testing.T) {
	s := newAppTestServer(t)
	s.seedHead("Eligible")
	requester := s.seedRequester("sneha@example.test", "Sneha Pillai", "RequesterPass123")
	approve := []store.Grant{{Resource: "approval", Action: "approve"}, {Resource: "request", Action: "view"}}
	s.seedProbeUser("own@example.test", "Dept Head Own", r2EligiblePassword, "Dept Head Own", approve,
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeOwn}})
	s.seedProbeUser("assigned@example.test", "Dept Head Assigned", r2EligiblePassword, "Dept Head Assigned", approve,
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeAssigned}})
	s.login(requester.Email, "RequesterPass123")
	page := s.get("/requests/new?type=reimbursement")
	mustNotContain(t, "approver choices", page, "Dept Head Own")
	mustContain(t, "approver choices", page, "Dept Head Assigned")
}

// r2EligibleCategoryUser makes a user who opens Configuration and holds the
// given recoverable_category actions.
func r2EligibleCategoryUser(s *appTestServer, email, role string, actions ...string) store.User {
	s.t.Helper()
	grants := []store.Grant{{Resource: "config", Action: "view"}}
	for _, a := range actions {
		grants = append(grants, store.Grant{Resource: "recoverable_category", Action: a})
	}
	return s.seedProbeUser(email, role+" User", r2EligiblePassword, role, grants, nil)
}

func r2EligibleCategoryCount(t *testing.T, s *appTestServer, name string) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM recoverable_categories WHERE name=?`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ACC-03: creating a category needs recoverable_category:create and changing
// one needs :edit. Each grant works on its own and does not stand in for the
// other.
func TestR2EligibleCategoryCreateAndEditNeedTheirOwnGrants(t *testing.T) {
	s := newAppTestServer(t)
	creator := r2EligibleCategoryUser(s, "creator@example.test", "Cat Creator", "view", "create")
	editor := r2EligibleCategoryUser(s, "editor@example.test", "Cat Editor", "view", "edit")
	emd := categoryIDByCode(t, s, "emd")
	newForm := url.Values{"name": {"Made by"}, "requires": {"none"}, "active": {"on"}, "sort_order": {"0"}}
	editForm := url.Values{"id": {fmt.Sprint(emd)}, "name": {"Renamed EMD"}, "requires": {"project"}, "active": {"on"}, "sort_order": {"0"}}

	s.login(editor.Email, r2EligiblePassword)
	newForm.Set("name", "Made by editor")
	requireStatus(t, s.postForm("/configuration/recoverable-categories", newForm), http.StatusForbidden)
	if n := r2EligibleCategoryCount(t, s, "Made by editor"); n != 0 {
		t.Fatalf("edit alone created %d categories", n)
	}
	requireStatus(t, s.postForm("/configuration/recoverable-categories", editForm), http.StatusSeeOther)
	if n := r2EligibleCategoryCount(t, s, "Renamed EMD"); n != 1 {
		t.Fatal("edit grant could not change a category")
	}

	s.login(creator.Email, r2EligiblePassword)
	newForm.Set("name", "Made by creator")
	requireStatus(t, s.postForm("/configuration/recoverable-categories", newForm), http.StatusSeeOther)
	if n := r2EligibleCategoryCount(t, s, "Made by creator"); n != 1 {
		t.Fatalf("create grant made %d categories, want 1", n)
	}
	editForm.Set("name", "Renamed by creator")
	requireStatus(t, s.postForm("/configuration/recoverable-categories", editForm), http.StatusForbidden)
	if n := r2EligibleCategoryCount(t, s, "Renamed by creator"); n != 0 {
		t.Fatal("create alone changed a category")
	}
}

// ACC-03: the screen shows the list to :view and the add form to :create.
func TestR2EligibleCategoryScreenFollowsTheGrants(t *testing.T) {
	s := newAppTestServer(t)
	none := r2EligibleCategoryUser(s, "none@example.test", "Cat None")
	creator := r2EligibleCategoryUser(s, "creator@example.test", "Cat Creator", "create")
	editor := r2EligibleCategoryUser(s, "editor@example.test", "Cat Editor", "view", "edit")
	const add = `id="nc-name"`
	var emdRow string
	if err := s.st.DB().QueryRow(`SELECT name FROM recoverable_categories WHERE code='emd'`).Scan(&emdRow); err != nil {
		t.Fatal(err)
	}

	s.login(none.Email, r2EligiblePassword)
	page := s.get("/configuration")
	mustNotContain(t, "no category grants", page, "Recoverable categories", emdRow, add)

	s.login(creator.Email, r2EligiblePassword)
	page = s.get("/configuration")
	mustContain(t, "create only", page, "Recoverable categories", add)
	mustNotContain(t, "create only", page, emdRow)

	s.login(editor.Email, r2EligiblePassword)
	page = s.get("/configuration")
	mustContain(t, "view and edit", page, emdRow)
	mustNotContain(t, "view and edit", page, add)
}

// Extra: the Users table flags a default approver who can no longer approve,
// such as one who was deactivated.
func TestR2EligibleUsersTableFlagsADefaultApproverWhoCannotApprove(t *testing.T) {
	s := newAppTestServer(t)
	approverID := seedSecondApprover(t, s)
	requester := s.seedRequester("sneha@example.test", "Sneha Pillai", "RequesterPass123")
	if _, err := s.st.DB().Exec(`UPDATE users SET default_approver_id=? WHERE id=?`, approverID, requester.ID); err != nil {
		t.Fatal(err)
	}
	const flag = `approve now</span>`
	row := func() string {
		page := s.get("/users")
		return between(t, page, `data-label="Name">Sneha Pillai</td>`, `</tr>`)
	}
	s.loginAdmin()
	// Review 1: the edit sheet's hint names the scope rule too.
	mustContain(t, "approver hint", s.get(fmt.Sprintf("/users?edit=%d", requester.ID)), "Only active users who can approve requests and see the requests sent to them are offered.")
	// Positive control: an active approver is not flagged.
	mustContain(t, "active approver", row(), "Kavita Rao")
	mustNotContain(t, "active approver", row(), flag)

	if _, err := s.st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, approverID); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "deactivated approver", row(), "Kavita Rao", `<span class="pill warn">Can't approve now</span>`)
}

// Extra: a user created on the Users screen gets exactly one audit row,
// written by the store with the user.
func TestR2EligibleUserCreateWritesOneAuditRow(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	form := url.Values{"email": {"new.person@example.test"}, "name": {"New Person"}, "password": {"NewPersonPass123"},
		"active": {"on"}, "role_ids": {s.roleIDByName(t, "Requester")}}
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='create' AND entity_type='user' AND summary='Created user new.person@example.test'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("create audit rows = %d, want 1", n)
	}
}
