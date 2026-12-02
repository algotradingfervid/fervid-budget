package store

// canact (round 2 fix): one "can act" test drives the stranded list, the
// request's marks, the reassign refusal and notice retirement.

import (
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"
)

// canactSetRoles replaces u's roles with the named one.
func canactSetRoles(t *testing.T, s *Store, uid int64, role string) {
	t.Helper()
	for _, q := range []string{`DELETE FROM user_roles WHERE user_id=?`,
		`INSERT INTO user_roles(user_id, role_id) SELECT ?, id FROM roles WHERE name='` + role + `'`} {
		if _, err := s.DB().Exec(q, uid); err != nil {
			t.Fatal(err)
		}
	}
}

// canactStrandedIDs lists the ids on /requests?bucket=stranded.
func canactStrandedIDs(t *testing.T, s *Store) []int64 {
	t.Helper()
	rows, err := s.ListRequests(t.Context(), RequestListOptions{Bucket: "stranded", Scope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func canactRequest(t *testing.T, s *Store, id int64) Request {
	t.Helper()
	r, err := s.Request(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// r2a-L03, r2d-L03, r2d-L04(a), decision 3: a verbal approval paid on whose
// giver can no longer act (lost the grant, or deactivated) is stranded,
// marked, reassignable, and recorded by the approver it moves to. While the
// giver can act it is not.
func TestCanactVerbalGiverWhoCannotActIsStrandedAndReassignable(t *testing.T) {
	for _, how := range []string{"role", "deactivated"} {
		t.Run(how, func(t *testing.T) {
			ctx := t.Context()
			s := newTestStore(t)
			p := seedVerbalParty(t, s)
			boss := seedUser(t, s, "boss@example.com", "Bina Boss", "admin")
			id := verbalGiverPaidOut(t, s, p, 1)
			r := canactRequest(t, s, id)
			if r.Stranded() || VerbalReassignRefusal(r) == nil || slices.Contains(canactStrandedIDs(t, s), id) {
				t.Fatal("control: a giver who can act is stranded or may be reassigned away")
			}

			walkAStop(t, s, p.manager, how)

			r = canactRequest(t, s, id)
			if !r.ApproverCannotAct || !r.VerbalGiverCannotAct || !r.Stranded() {
				t.Fatalf("ApproverCannotAct %v VerbalGiverCannotAct %v Stranded %v; want all true", r.ApproverCannotAct, r.VerbalGiverCannotAct, r.Stranded())
			}
			if !slices.Contains(canactStrandedIDs(t, s), id) {
				t.Fatal("the stranded list (and the Home tile counting it) leaves the request out")
			}
			if err := VerbalReassignRefusal(r); err != nil || !ReassignableRequest(r) {
				t.Fatalf("reassign refused: %v", err)
			}
			if err := s.ReassignRequest(ctx, boss, id, p.other.ID, "Manav can no longer approve", true); err != nil {
				t.Fatal(err)
			}
			r = canactRequest(t, s, id)
			if r.ManagerID != p.other.ID || r.Stranded() || !r.PaidOnVerbal || r.VerbalGiverID() != p.manager.ID {
				t.Fatalf("after reassign: manager %d stranded %v paidOnVerbal %v giver %d", r.ManagerID, r.Stranded(), r.PaidOnVerbal, r.VerbalGiverID())
			}
			if !r.StandsInForVerbalGiver(p.other.ID) {
				t.Fatal("the new approver may not record it in the giver's place")
			}
			if err := s.RecordApproval(ctx, p.other, id, "", r2VerbalRevision(t, s, id), true); err != nil {
				t.Fatal(err)
			}
			if canactRequest(t, s, id).ApprovalRecordedAt == nil {
				t.Fatal("not recorded")
			}
		})
	}
}

// r2b-L01, br2-B02, r2a-U2, r2e-U1: a request held to pay by an accountant
// who lost the Accounts role is stranded and marked, also while on hold.
func TestCanactHolderWhoLostTheRoleIsStranded(t *testing.T) {
	s := newTestStore(t)
	acc, requester, manager, head := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, manager, head, 100000, 100000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, acc.ID, id); err != nil {
		t.Fatal(err)
	}
	if canactRequest(t, s, id).Stranded() {
		t.Fatal("control: a holder who can pay is stranded")
	}
	canactSetRoles(t, s, acc.ID, "Requester")
	r := canactRequest(t, s, id)
	if !r.HolderCannotAct || r.HolderAccountInactive || !slices.Contains(canactStrandedIDs(t, s), id) {
		t.Fatalf("HolderCannotAct %v HolderAccountInactive %v; want true, false and listed", r.HolderCannotAct, r.HolderAccountInactive)
	}
	if _, err := s.DB().Exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Which invoice?' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(canactStrandedIDs(t, s), id) {
		t.Fatal("a held request whose holder can't act left the stranded list")
	}
}

// br2-B01, r2d-L04(b): a returned request whose requester can no longer
// correct it (lost the role, or deactivated) is stranded and marked.
func TestCanactReturnedRequestWhoseRequesterCannotActIsStranded(t *testing.T) {
	for _, how := range []string{"role", "deactivated"} {
		t.Run(how, func(t *testing.T) {
			s := newTestStore(t)
			_, requester, manager, head := seedRequestParty(t, s)
			id := seedApprovedRequest(t, s, 1, requester.ID, manager, head, 100000, 100000)
			if _, err := s.DB().Exec(`UPDATE payment_requests SET status='returned', approved_amount=NULL, approved_by=NULL, approved_at=NULL WHERE id=?`, id); err != nil {
				t.Fatal(err)
			}
			canactSetRoles(t, s, requester.ID, "Requester") // the fixture's legacy role is Accounts
			if canactRequest(t, s, id).Stranded() {
				t.Fatal("control: a requester who can correct it is stranded")
			}
			if how == "role" {
				canactSetRoles(t, s, requester.ID, "Accounts")
			} else {
				walkAStop(t, s, requester, how)
			}
			r := canactRequest(t, s, id)
			if !r.RequesterCannotAct || !slices.Contains(canactStrandedIDs(t, s), id) {
				t.Fatalf("RequesterCannotAct %v; want true and listed", r.RequesterCannotAct)
			}
		})
	}
}

// br2-B01: a role change that leaves a requester unable to correct their
// returned request asks for confirmation (UserChangeStrands lists it), as a
// deactivation does.
func TestCanactUserRoleChangeListsReturnedRequest(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	_, requester, manager, head := seedRequestParty(t, s)
	boss := seedUser(t, s, "boss@example.com", "Bina Boss", "admin")
	id := seedApprovedRequest(t, s, 1, requester.ID, manager, head, 100000, 100000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='returned', approved_amount=NULL, approved_by=NULL, approved_at=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	canactSetRoles(t, s, requester.ID, "Requester") // the fixture's legacy role is Accounts
	var accounts int64
	if err := s.DB().QueryRow(`SELECT id FROM roles WHERE name='Accounts'`).Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	u, err := s.UserByID(ctx, requester.ID)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.UserChangeStrands(ctx, boss, UserSaveInput{ID: u.ID, Name: u.Name, Role: u.Role, Active: true, RoleIDs: []int64{accounts}})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Users) != 1 || st.Users[0].Raised.Total != 1 || st.Users[0].Raised.Rows[0].ID != id {
		t.Fatalf("stranded = %+v; want the returned request under Raised", st.Users)
	}
}

// r2d-L01: an ask its reader can no longer act on is retired by the sweep a
// user or role save runs, and leaves the unread count; reports stay.
func TestCanactRoleChangeRetiresAsksTheReaderCannotAct(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	_, requester, managerID, head := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, managerID, head, 100000, 100000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='pending', approved_amount=NULL, approved_by=NULL, approved_at=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	const at = "2026-01-01 09:00:00"
	ask := noticesAdd(t, s, managerID, id, "request_submitted", at)
	report := noticesAdd(t, s, managerID, id, "request_rejected", at)
	sweep := func() {
		t.Helper()
		if err := s.RetireNoticesForUsers(ctx, []int64{managerID}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if noticesRetired(t, s, ask) {
		t.Fatal("control: an ask the approver can act on was retired")
	}
	manager, err := s.UserByID(ctx, managerID)
	if err != nil {
		t.Fatal(err)
	}
	canactSetRoles(t, s, managerID, "Accounts")
	sweep()
	if !noticesRetired(t, s, ask) || noticesRetired(t, s, report) {
		t.Fatalf("ask retired %v, report retired %v; want true, false", noticesRetired(t, s, ask), noticesRetired(t, s, report))
	}
	if n, err := s.UnreadNotificationCount(ctx, manager.ID); err != nil || n > 1 {
		t.Fatalf("unread = %d (%v); the retired ask still counts", n, err)
	}
	// r2b-U1: stored in SQLite's own format.
	var stored string
	if err := s.DB().QueryRow(`SELECT CAST(superseded_at AS TEXT) FROM notifications WHERE id=?`, ask).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d$`).MatchString(stored) {
		t.Fatalf("superseded_at stored as %q", stored)
	}
}

// br2-B03, r2a-L10, br2-U1: the asks that were never retired now are, once
// moot, while the requester's copies stay as reports.
func TestCanactMoreAsksAreRetired(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	acc, requester, managerID, head := seedRequestParty(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, managerID, head, 100000, 100000)
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB().Exec(q, id); err != nil {
			t.Fatal(err)
		}
	}
	retire := func() {
		t.Helper()
		if err := s.RetireNotices(ctx, id, false, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	const at = "2026-01-01 09:00:00"
	// Approved: Accounts is asked to pay; the requester is told.
	approvedAcc := noticesAdd(t, s, acc.ID, id, "request_approved", at)
	approvedReq := noticesAdd(t, s, requester.ID, id, "request_approved", at)
	held := noticesAdd(t, s, requester.ID, id, "request_on_hold", at)
	exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Which invoice?' WHERE id=?`)
	retire()
	if noticesRetired(t, s, approvedAcc) || noticesRetired(t, s, approvedReq) || noticesRetired(t, s, held) {
		t.Fatal("control: a live ask or report was retired")
	}
	exec(`UPDATE payment_requests SET on_hold=0 WHERE id=?`)
	exec(`UPDATE payment_requests SET status='processing', processing_by=` + strconv.FormatInt(acc.ID, 10) + ` WHERE id=?`)
	retire()
	if !noticesRetired(t, s, held) || !noticesRetired(t, s, approvedAcc) || noticesRetired(t, s, approvedReq) {
		t.Fatalf("on_hold retired %v, Accounts' approved retired %v, requester's approved retired %v; want true, true, false",
			noticesRetired(t, s, held), noticesRetired(t, s, approvedAcc), noticesRetired(t, s, approvedReq))
	}
	// Sent back to the approver: their ask ends when they decide again.
	exec(`UPDATE payment_requests SET status='pending', processing_by=NULL, approved_amount=NULL, approved_by=NULL, approved_at=NULL WHERE id=?`)
	backMgr := noticesAdd(t, s, managerID, id, "request_sent_back", at)
	backReq := noticesAdd(t, s, requester.ID, id, "request_sent_back", at)
	retire()
	if noticesRetired(t, s, backMgr) || noticesRetired(t, s, backReq) {
		t.Fatal("control: the sent-back notices were retired while it is with the approver")
	}
	exec(`UPDATE payment_requests SET status='approved', approved_amount=amount, approved_by=manager_id, approved_at=CURRENT_TIMESTAMP WHERE id=?`)
	retire()
	if !noticesRetired(t, s, backMgr) || noticesRetired(t, s, backReq) {
		t.Fatal("the approver's sent-back ask is live after they approved, or the requester's report was retired")
	}
	// A concern: live while open.
	exec(`UPDATE payment_requests SET status='partial_review', concern_open=1, processing_by=` + strconv.FormatInt(acc.ID, 10) + ` WHERE id=?`)
	concern := noticesAdd(t, s, acc.ID, id, "payment_partial_concern", at)
	retire()
	if noticesRetired(t, s, concern) {
		t.Fatal("control: an open concern's notice was retired")
	}
	exec(`UPDATE payment_requests SET concern_open=0 WHERE id=?`)
	retire()
	if !noticesRetired(t, s, concern) {
		t.Fatal("the concern notice is live after the concern closed")
	}
}
