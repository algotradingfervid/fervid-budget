package store

import (
	"errors"
	"testing"
)

// ADM-03: a reviewer whose request scope reaches no request in review does
// not count as someone who can review: the switch refuses and the dashboard
// count warns. The positive control is the same user with scope all.
func TestStrandReviewerMustSeeTheRequests(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	requester, manager, headID := seedRequestActors(t, s)
	insertRequestRow(t, s, requestRow{"number": "PR-2026-000021", "status": "accounts_review", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(100000),
		"purpose": "Rent", "vendor_payee": "Acme", "requester_id": requester.ID, "manager_id": manager.ID,
		"approved_amount": int64(100000), "approved_by": manager.ID, "approved_at": sqlNow})

	role, err := s.CreateRole(ctx, admin, "Review Lite", "")
	if err != nil {
		t.Fatal(err)
	}
	grants := []Grant{{Resource: "accounts_review", Action: "approve"}, {Resource: "accounts_review", Action: "return"}, {Resource: "request", Action: "view"}}
	if err := s.UpdateRolePermissions(ctx, admin, role, grants, []ScopeGrant{{Resource: "request", Scope: ScopeOwn}}); err != nil {
		t.Fatal(err)
	}
	rl := seedUser(t, s, "rl@example.com", "Review Lite", "data_entry")
	if err := s.SetUserRoles(ctx, admin, rl.ID, []int64{role}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAccountsReviewEnabled(ctx, admin, true); !errors.Is(err, ErrValidation) {
		t.Fatalf("switch on with a reviewer who sees nothing = %v, want refusal", err)
	}
	if n, err := s.UnreviewedWithoutAccountsManager(ctx); err != nil || n != 1 {
		t.Fatalf("waiting with no reviewer who sees them = %d, %v; want 1", n, err)
	}

	if err := s.UpdateRolePermissions(ctx, admin, role, grants, []ScopeGrant{{Resource: "request", Scope: ScopeAll}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAccountsReviewEnabled(ctx, admin, true); err != nil {
		t.Fatalf("switch on with a reviewer who sees every request: %v", err)
	}
	if n, err := s.UnreviewedWithoutAccountsManager(ctx); err != nil || n != 0 {
		t.Fatalf("with a reviewer who sees them = %d, %v; want 0", n, err)
	}
}

// QUA-01: a send-back to an approver who can no longer approve is refused
// until a new approver is chosen, and the choice is checked like any
// approver: not the requester, not the reviewer, and able to approve.
func TestStrandSendBackChoosesANewApprover(t *testing.T) {
	f := newReviewFixture(t)
	f.enable(t, true)
	id := f.inReview(t, nil)
	if _, err := f.s.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, f.manager.ID); err != nil {
		t.Fatal(err)
	}
	rescuer := seedUser(t, f.s, "rakesh@example.com", "Rakesh Iyer", "admin")
	const comment = "Invoice is for Block D, not C"
	for _, choice := range []int64{0, f.requester.ID, f.am.ID, f.acc1.ID} {
		if err := f.s.AccountsSendBack(t.Context(), f.am, id, comment, f.revision(t, id), choice, true); !errors.Is(err, ErrValidation) {
			t.Fatalf("send-back choosing %d = %v, want a refusal", choice, err)
		}
	}
	if req, _ := f.s.Request(t.Context(), id); req.Status != "accounts_review" || req.ManagerID != f.manager.ID {
		t.Fatalf("a refused send-back changed the request: status=%q manager=%d", req.Status, req.ManagerID)
	}
	if err := f.s.AccountsSendBack(t.Context(), f.am, id, comment, f.revision(t, id), rescuer.ID, true); err != nil {
		t.Fatal(err)
	}
	if req, _ := f.s.Request(t.Context(), id); req.Status != "pending" || req.ManagerID != rescuer.ID {
		t.Fatalf("after send back: status=%q manager=%d, want pending with %d", req.Status, req.ManagerID, rescuer.ID)
	}
}

// ADM-13: deactivating a user keeps their stored default approver and
// ignores the posted one, so a crafted deactivation cannot store a person who
// cannot approve, or the user themselves.
func TestStrandDeactivationKeepsTheStoredDefaultApprover(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	requester, manager, _ := seedRequestActors(t, s)
	if err := s.SetUserDefaultApprover(ctx, admin, requester.ID, manager.ID); err != nil {
		t.Fatal(err)
	}
	clerk := seedUser(t, s, "clerk@example.com", "Cleo Clerk", "data_entry")
	roles, err := s.UserRoles(ctx, requester.ID)
	if err != nil {
		t.Fatal(err)
	}
	roleIDs := []int64{roles[0].ID}
	for _, posted := range []int64{clerk.ID, requester.ID, 999999, 0} {
		if err := s.SaveUser(ctx, admin, UserSaveInput{ID: requester.ID, Name: requester.Name, Role: "data_entry", Active: false,
			RoleIDs: roleIDs, DefaultApproverID: posted}); err != nil {
			t.Fatalf("deactivating with default approver %d posted: %v", posted, err)
		}
		if u, _ := s.UserByID(ctx, requester.ID); u.Active || u.DefaultApproverID != manager.ID {
			t.Fatalf("after deactivating with %d posted: active=%v default approver=%d, want inactive and %d", posted, u.Active, u.DefaultApproverID, manager.ID)
		}
	}
	// The positive control: an active save still takes and checks the posted value.
	if err := s.SaveUser(ctx, admin, UserSaveInput{ID: requester.ID, Name: requester.Name, Role: "data_entry", Active: true,
		RoleIDs: roleIDs, DefaultApproverID: clerk.ID}); !errors.Is(err, ErrValidation) {
		t.Fatalf("active save with an ineligible default approver = %v, want refusal", err)
	}
	if err := s.SaveUser(ctx, admin, UserSaveInput{ID: requester.ID, Name: requester.Name, Role: "data_entry", Active: true,
		RoleIDs: roleIDs, DefaultApproverID: 0}); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.UserByID(ctx, requester.ID); !u.Active || u.DefaultApproverID != 0 {
		t.Fatalf("active save clearing the approver: active=%v default approver=%d", u.Active, u.DefaultApproverID)
	}
}

// ADM-01: a role save lists a holder who could decide their queue before it
// and cannot after it; saving the role again leaves alone the work that was
// already stuck, so it does not ask a second time.
func TestStrandRoleSaveListsOnlyWhatItStrands(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	requester, _, headID := seedRequestActors(t, s)
	role, err := s.CreateRole(ctx, admin, "Decider", "")
	if err != nil {
		t.Fatal(err)
	}
	approve := []Grant{{Resource: "approval", Action: "approve"}, {Resource: "request", Action: "view"}}
	assigned := []ScopeGrant{{Resource: "request", Scope: ScopeAssigned}}
	if err := s.UpdateRolePermissions(ctx, admin, role, approve, assigned); err != nil {
		t.Fatal(err)
	}
	decider := seedUser(t, s, "decider@example.com", "Dev Decider", "data_entry")
	if err := s.SetUserRoles(ctx, admin, decider.ID, []int64{role}); err != nil {
		t.Fatal(err)
	}
	id := insertRequestRow(t, s, requestRow{"number": "PR-2026-000031", "status": "pending", "treatment": "budget", "type": "reimbursement",
		"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(100000),
		"purpose": "Taxi", "requester_id": requester.ID, "manager_id": decider.ID})

	st, err := s.RoleChangeStrands(ctx, admin, role, "Decider", "", approve, assigned)
	if err != nil || st.Any() {
		t.Fatalf("saving the role unchanged strands %+v, %v; want nothing", st, err)
	}
	st, err = s.RoleChangeStrands(ctx, admin, role, "Decider", "", approve[:1], assigned)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Users) != 1 || st.Users[0].ID != decider.ID || st.Users[0].Waiting.Total != 1 || st.Users[0].Waiting.Rows[0].ID != id {
		t.Fatalf("removing request:view strands %+v, want the decider's request %d", st, id)
	}
	if grants, _, _ := s.RolePermissions(ctx, role); len(grants) != 2 {
		t.Fatalf("the preview saved the role: %+v", grants)
	}
	if err := s.UpdateRolePermissions(ctx, admin, role, approve[:1], assigned); err != nil {
		t.Fatal(err)
	}
	if st, err := s.RoleChangeStrands(ctx, admin, role, "Decider", "", nil, nil); err != nil || st.Any() {
		t.Fatalf("a save after the queue was already stuck strands %+v, %v; want nothing", st, err)
	}
}
