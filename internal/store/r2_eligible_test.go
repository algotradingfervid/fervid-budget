package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Round-2 ELIGIBLE (ruling R2-2): people can only be given work on requests
// they can see. ACC-01 is payment work (assignment in Accounts review and a
// reservation handed on); ACC-02 is the approver a request is routed to.

// r2EligibleRoleUser makes a user holding one new role with exactly these
// grants and scopes.
func r2EligibleRoleUser(t *testing.T, s *Store, admin User, email, name string, grants []Grant, scopes []ScopeGrant) User {
	t.Helper()
	roleID, err := s.CreateRole(t.Context(), admin, name+" role", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRolePermissions(t.Context(), admin, roleID, grants, scopes); err != nil {
		t.Fatal(err)
	}
	u := seedUser(t, s, email, name, "data_entry")
	if err := s.SetUserRoles(t.Context(), admin, u.ID, []int64{roleID}); err != nil {
		t.Fatal(err)
	}
	return u
}

// r2EligiblePayer is the hunter's "Payer": records payments and sees requests,
// but only those routed to or raised by them (scope assigned).
func r2EligiblePayer(t *testing.T, f *reviewFixture) User {
	t.Helper()
	return r2EligibleRoleUser(t, f.s, f.admin, "payer@example.com", "Pavan Payer",
		[]Grant{{"payment", "process"}, {"request", "view"}, {"reservation", "reserve"}},
		[]ScopeGrant{{"request", ScopeAssigned}})
}

// ACC-01: approving for payment refuses an assignee who cannot see the
// request, with a sentence naming them, and saves nothing. Someone who can
// see it is accepted.
func TestR2EligibleAccountsApproveRefusesAnAssigneeWhoCannotSeeIt(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	payer := r2EligiblePayer(t, f)
	id := f.inReview(t, nil)

	err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: payer.ID, Revision: f.revision(t, id)}, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "Pavan Payer cannot see this request") {
		t.Fatalf("assign to a payer who cannot see it = %v, want a refusal naming them", err)
	}
	if got, _ := f.s.Request(t.Context(), id); got.Status != "accounts_review" || got.ProcessingBy != nil {
		t.Fatalf("refused approval left status %q, holder %v", got.Status, got.ProcessingBy)
	}

	// Positive control: an Accounts colleague with scope all is accepted.
	if err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: f.acc1.ID, Revision: f.revision(t, id)}, true); err != nil {
		t.Fatalf("assign to Accounts: %v", err)
	}
}

// ACC-01: a reservation can be handed on, assigned or self-reserved, only to
// someone who can see the request.
func TestR2EligibleReassignReservationRefusesAHolderWhoCannotSeeIt(t *testing.T) {
	f := newReviewFixture(t)
	payer := r2EligiblePayer(t, f)
	cases := map[string]requestRow{
		"assigned":      {"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow, "assigned_by": f.am.ID},
		"self-reserved": {"status": "processing", "processing_by": f.acc1.ID, "processing_at": sqlNow},
	}
	for name, row := range cases {
		t.Run(name, func(t *testing.T) {
			id := f.inReview(t, row)
			err := f.s.ReassignReservation(t.Context(), f.admin, id, payer.ID, "Lakshmi is on leave", true, true)
			if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "cannot see this request") {
				t.Fatalf("hand to a payer who cannot see it = %v, want refused", err)
			}
			if got, _ := f.s.Request(t.Context(), id); got.ProcessingBy == nil || *got.ProcessingBy != f.acc1.ID {
				t.Fatalf("refused reassign moved the reservation to %v", got.ProcessingBy)
			}
			// Positive control: a colleague who sees every request takes it.
			if err := f.s.ReassignReservation(t.Context(), f.admin, id, f.acc2.ID, "Lakshmi is on leave", true, true); err != nil {
				t.Fatalf("hand to Accounts: %v", err)
			}
		})
	}
}

// ACC-01: a payer whose scope does reach the request (it was routed to them)
// passes the scope rule. The assigned scope reaches only requests they raised
// or approve, so since ruling R3-5 the assignment is still refused, by the
// raised-or-approved rule rather than the scope.
func TestR2EligiblePayerWithAReachingScopeIsRefusedAsRequester(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	payer := r2EligiblePayer(t, f)
	id := f.inReview(t, requestRow{"requester_id": payer.ID})
	err := f.s.AccountsApprove(t.Context(), f.am, id, AccountsDecision{AssigneeID: payer.ID, Revision: f.revision(t, id)}, true)
	if !errors.Is(err, ErrValidation) || !strings.Contains(strings.ToLower(err.Error()), "raised or approved this request") {
		t.Fatalf("assign to a payer whose scope reaches the request = %v, want the raised-or-approved refusal", err)
	}
}

// r2EligibleApprover makes a user who holds approval:approve, with request:view
// when view is set, and the given request scope ("" for none).
func r2EligibleApprover(t *testing.T, w routingWorld, admin User, email, name string, view bool, scope string) User {
	t.Helper()
	grants := []Grant{{"approval", "approve"}, {"approval", "return"}, {"approval", "reject"}}
	if view {
		grants = append(grants, Grant{"request", "view"})
	}
	var scopes []ScopeGrant
	if scope != "" {
		scopes = []ScopeGrant{{"request", scope}}
	}
	return r2EligibleRoleUser(t, w.s, admin, email, name, grants, scopes)
}

func r2EligibleListed(t *testing.T, s *Store, id int64) bool {
	t.Helper()
	list, err := s.ListApprovers(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range list {
		if u.ID == id {
			return true
		}
	}
	return false
}

// ACC-02: someone who approves but cannot see the requests routed to them
// (scope own, or no request:view) is not offered as an approver and is
// refused by every store path that routes a request: create, reassign and the
// default approver.
func TestR2EligibleApproverMustSeeTheRequestsRoutedToThem(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	admin := w.other
	blind := map[string]User{
		"scope own":       r2EligibleApprover(t, w, admin, "dh-own@example.com", "Dept Head Own", true, ScopeOwn),
		"no request:view": r2EligibleApprover(t, w, admin, "dh-noview@example.com", "Dept Head NoView", false, ScopeAll),
	}
	pending := w.create(t, w.reimbursement(w.def.ID))
	for name, dh := range blind {
		t.Run(name, func(t *testing.T) {
			if r2EligibleListed(t, w.s, dh.ID) {
				t.Fatal("offered as an approver")
			}
			before := requestCount(t, w.s)
			if _, err := w.s.CreateRequest(ctx, w.requester, w.reimbursement(dh.ID)); !errors.Is(err, ErrValidation) {
				t.Fatalf("create routed to them = %v, want ErrValidation", err)
			}
			if n := requestCount(t, w.s); n != before {
				t.Fatalf("refused create left %d requests, want %d", n, before)
			}
			if err := w.s.ReassignRequest(ctx, w.def, pending, dh.ID, "On leave this week", false); !errors.Is(err, ErrValidation) {
				t.Fatalf("reassign to them = %v, want ErrValidation", err)
			}
			if got, _ := w.s.Request(ctx, pending); got.ManagerID != w.def.ID {
				t.Fatalf("refused reassign moved the request to %d", got.ManagerID)
			}
			if err := w.s.SetUserDefaultApprover(ctx, admin, w.requester.ID, dh.ID); !errors.Is(err, ErrValidation) {
				t.Fatalf("default approver = %v, want ErrValidation", err)
			}
		})
	}

	// Positive control: with scope assigned, the same kind of person is offered
	// and accepted everywhere.
	dh := r2EligibleApprover(t, w, admin, "dh-assigned@example.com", "Dept Head Assigned", true, ScopeAssigned)
	if !r2EligibleListed(t, w.s, dh.ID) {
		t.Fatal("approver with scope assigned not offered")
	}
	id := w.create(t, w.reimbursement(dh.ID))
	if err := w.s.ReassignRequest(ctx, w.def, pending, dh.ID, "On leave this week", false); err != nil {
		t.Fatalf("reassign to an approver with scope assigned: %v", err)
	}
	if err := w.s.SetUserDefaultApprover(ctx, admin, w.requester.ID, dh.ID); err != nil {
		t.Fatalf("default approver with scope assigned: %v", err)
	}
	got, _ := w.s.Request(ctx, id)
	if !w.s.UserCanViewRequest(ctx, dh.ID, got) {
		t.Fatal("the accepted approver cannot see the request routed to them")
	}
}

// Extra: creating a user from the Users screen writes its audit row in the
// same transaction as the user, and a refused create writes none.
func TestR2EligibleManagedUserCreateIsAuditedInTheTransaction(t *testing.T) {
	s := newTestStore(t)
	admin := newRoleActor(t, s)
	roleID := roleIDNamed(t, s, "Requester")
	countAudit := func() int {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='create' AND entity_type='user'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	id, err := s.CreateManagedUser(t.Context(), admin, " New.Person@Example.com ", "New Person", "hash", true, []int64{roleID})
	if err != nil {
		t.Fatal(err)
	}
	var summary, actor string
	var entity int64
	if err := s.DB().QueryRow(`SELECT summary, actor_name, entity_id FROM audit_log WHERE action='create' AND entity_type='user'`).Scan(&summary, &actor, &entity); err != nil {
		t.Fatalf("no create audit row: %v", err)
	}
	if summary != "Created user new.person@example.com" || actor != admin.Name || entity != id {
		t.Fatalf("audit = %q by %q on %d, want the new user by %s", summary, actor, entity, admin.Name)
	}
	if _, err := s.CreateManagedUser(t.Context(), admin, "new.person@example.com", "Again", "hash", true, []int64{roleID}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate = %v, want ErrDuplicate", err)
	}
	if n := countAudit(); n != 1 {
		t.Fatalf("create audit rows = %d after a refused create, want 1", n)
	}
}

// Review 1: an approver refusal says why. Someone who can approve but cannot
// see the requests sent to them is told so; someone who cannot approve at all
// keeps the old sentence. Both keep the phrase the audit specs match.
func TestR2EligibleApproverRefusalSaysWhy(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	admin := w.other
	blind := r2EligibleApprover(t, w, admin, "dh-own@example.com", "Dept Head Own", true, ScopeOwn)
	_, err := w.s.CreateRequest(ctx, w.requester, w.reimbursement(blind.ID))
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "that person cannot approve requests they cannot see") {
		t.Fatalf("scope refusal = %v, want the reason", err)
	}
	_, err = w.s.CreateRequest(ctx, w.requester, w.reimbursement(blind.ID+1000))
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "that person cannot approve requests — choose one of the approvers offered") {
		t.Fatalf("no-approver refusal = %v, want the old sentence", err)
	}
	err = w.s.SetUserDefaultApprover(ctx, admin, w.requester.ID, blind.ID)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "cannot see") {
		t.Fatalf("default-approver scope refusal = %v, want the reason", err)
	}
}

// r2EligibleBlindApprover rejects a request routed to a fresh approver and then
// narrows that approver's request scope to "own", so they can no longer
// decide a copy of it. It returns the rejected request.
func r2EligibleBlindApprover(t *testing.T, w routingWorld) int64 {
	t.Helper()
	dh := r2EligibleApprover(t, w, w.other, "dh-was@example.com", "Dept Head Was", true, ScopeAssigned)
	id := w.rejected(t, w.reimbursement(dh.ID))
	if err := w.s.UpdateRolePermissions(t.Context(), w.other, roleIDNamed(t, w.s, "Dept Head Was role"),
		[]Grant{{"approval", "approve"}, {"approval", "reject"}, {"request", "view"}}, []ScopeGrant{{"request", ScopeOwn}}); err != nil {
		t.Fatal(err)
	}
	return id
}

// Review 2: re-raising a request whose approver can no longer decide it goes
// to the requester's default approver when they can.
func TestR2EligibleReraiseFallsBackToTheDefaultApprover(t *testing.T) {
	w := newRoutingWorld(t)
	id := r2EligibleBlindApprover(t, w)
	copyID, created, err := w.s.ReraiseRequest(t.Context(), w.requester, id, 0, "")
	if err != nil || !created {
		t.Fatalf("re-raise = %v, created %v; want a copy for the default approver", err, created)
	}
	if got, _ := w.s.Request(t.Context(), copyID); got.ManagerID != w.def.ID {
		t.Fatalf("copy routed to %d, want the default approver %d", got.ManagerID, w.def.ID)
	}
}

// Review round 2: with approver choice off, choosing is no way forward, so the
// refusal is ErrReraiseNoDefaultApprover (an administrator must change the
// default approver), not ErrReraiseNeedsApprover; nothing is made.
func TestR2EligibleReraiseWithChoiceOffNeedsAnAdministrator(t *testing.T) {
	w := newRoutingWorld(t)
	id := r2EligibleBlindApprover(t, w)
	execSQL(t, w.s, `UPDATE users SET default_approver_id=NULL WHERE id=?`, w.requester.ID)
	setSetting(t, w.s, "allow_approver_choice", "0")
	before := requestCount(t, w.s)
	_, _, err := w.s.ReraiseRequest(t.Context(), w.requester, id, 0, "")
	if !errors.Is(err, ErrReraiseNoDefaultApprover) || errors.Is(err, ErrReraiseNeedsApprover) || !errors.Is(err, ErrValidation) {
		t.Fatalf("re-raise with choice off = %v, want ErrReraiseNoDefaultApprover", err)
	}
	if n := requestCount(t, w.s); n != before {
		t.Fatalf("refused re-raise made %d requests", n-before)
	}
}

// Review 2: with no default approver who can decide it, the re-raise is
// refused with a sentence that says what to do and nothing is made; the
// re-raise with a chosen approver then works. A chosen approver who cannot see
// it is refused too.
func TestR2EligibleReraiseAsksForAnApproverWhenNoneQualifies(t *testing.T) {
	w := newRoutingWorld(t)
	ctx := t.Context()
	id := r2EligibleBlindApprover(t, w)
	execSQL(t, w.s, `UPDATE users SET default_approver_id=NULL WHERE id=?`, w.requester.ID)
	before := requestCount(t, w.s)
	_, _, err := w.s.ReraiseRequest(ctx, w.requester, id, 0, "")
	if !errors.Is(err, ErrReraiseNeedsApprover) || !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "Choose an approver") {
		t.Fatalf("re-raise with no approver who qualifies = %v, want ErrReraiseNeedsApprover", err)
	}
	if n := requestCount(t, w.s); n != before {
		t.Fatalf("refused re-raise made %d requests", n-before)
	}
	blind, err := w.s.Request(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.s.ReraiseRequest(ctx, w.requester, id, blind.ManagerID, ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("re-raise to the blind approver = %v, want ErrValidation", err)
	}
	copyID, created, err := w.s.ReraiseRequest(ctx, w.requester, id, w.other.ID, "")
	if err != nil || !created {
		t.Fatalf("re-raise to a chosen approver = %v, created %v", err, created)
	}
	if got, _ := w.s.Request(ctx, copyID); got.ManagerID != w.other.ID {
		t.Fatalf("copy routed to %d, want the chosen %d", got.ManagerID, w.other.ID)
	}
}

// Review 5: approverSQL (through ListApprovers) agrees with the Go form of the
// rule over a matrix of grants, scopes and activity, including a person whose
// grants and scope come from two different roles.
func TestR2EligibleApproverGoAndSQLAgree(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	goRule := func(u User) bool {
		ps, err := s.EffectivePermissions(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		scope := ps.Scope("request")
		return u.Active && ps.Can("approval", "approve") && ps.Can("request", "view") && (scope == ScopeAssigned || scope == ScopeAll)
	}
	var cast []User
	n := 0
	for _, approve := range []bool{false, true} {
		for _, view := range []bool{false, true} {
			for _, scope := range []string{"", ScopeOwn, ScopeAssigned, ScopeAll} {
				for _, active := range []bool{true, false} {
					n++
					var grants []Grant
					if approve {
						grants = append(grants, Grant{"approval", "approve"})
					}
					if view {
						grants = append(grants, Grant{"request", "view"})
					}
					var scopes []ScopeGrant
					if scope != "" {
						scopes = []ScopeGrant{{"request", scope}}
					}
					u := r2EligibleRoleUser(t, s, admin, fmt.Sprintf("m%d@example.com", n), fmt.Sprintf("Matrix %d", n), grants, scopes)
					if !active {
						execSQL(t, s, `UPDATE users SET active=0 WHERE id=?`, u.ID)
						u.Active = false
					}
					cast = append(cast, u)
				}
			}
		}
	}
	// Split across two roles: approve in one, view and scope in the other.
	split := r2EligibleRoleUser(t, s, admin, "split@example.com", "Split Roles", []Grant{{"approval", "approve"}}, nil)
	viewRole, err := s.CreateRole(ctx, admin, "Split view", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRolePermissions(ctx, admin, viewRole, []Grant{{"request", "view"}}, []ScopeGrant{{"request", ScopeAll}}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, s, `INSERT INTO user_roles(user_id,role_id) VALUES(?,?)`, split.ID, viewRole)
	cast = append(cast, split)

	listed, err := s.ListApprovers(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	inSQL := map[int64]bool{}
	for _, u := range listed {
		inSQL[u.ID] = true
	}
	agreed := 0
	for _, u := range cast {
		if want := goRule(u); inSQL[u.ID] != want {
			t.Errorf("%s: ListApprovers = %v, Go rule = %v", u.Name, inSQL[u.ID], want)
		} else if want {
			agreed++
		}
	}
	// Active, both grants, scope assigned or all: two matrix users and the split one.
	if agreed != 3 {
		t.Fatalf("%d approvers agreed, want 3", agreed)
	}
}
