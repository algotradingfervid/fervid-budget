package app

// canact (round 2 fix) through the real HTTP app: the one can-act test drives
// the request page, the stranded list, the reassign route, the user save's
// confirmation and the notices each surface leaves live.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// r2a-L03, r2d-L03, r2d-L01, decision 3: the giver of a verbal approval paid
// on loses the Manager role. Their "record your approval" ask is retired by
// the user save; the admin's page marks them "(can't act)" and offers
// Reassign approval; the stranded list shows it; the reassignment goes
// through, the new approver is asked and records it in their place.
func TestCanactVerbalGiverWhoLostTheRoleCanBeReassigned(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := walkAPaidOnVerbal(t, f, 801)
	num := requestNumber(801)
	path := fmt.Sprintf("/requests/%d", id)

	walkAStopApprover(t, s, f.approverID, "role")

	if n := walkALiveNotices(t, s, f.approverID, notify.EventApprovalToRecord, id); n != 0 {
		t.Fatalf("the stopped giver's record-your-approval ask is still live (%d)", n)
	}
	s.loginAdmin()
	page := s.get(path)
	mustContain(t, "admin's request page", page, "Kavita Rao (can&#39;t act) to record their approval", "Use Reassign approval", "reassign-approver-sheet")
	mustContain(t, "stranded list", s.get("/requests?bucket=stranded"), num)

	rakesh := seedThirdApprover(t, s)
	requireStatus(t, s.postForm(path+"/reassign-approver", url.Values{"manager_id": {fmt.Sprint(rakesh)}, "reason": {"Kavita moved to Accounts"}}), http.StatusSeeOther)
	mustNotContain(t, "stranded list after the reassignment", s.get("/requests?bucket=stranded"), num)
	if n := walkALiveNotices(t, s, rakesh, notify.EventApproverReassigned, id); n != 1 {
		t.Fatalf("new approver's live approval_reassigned asks = %d, want 1", n)
	}
	mustContain(t, "history", s.get(path), "reassigned request "+num+" to Rakesh Iyer")

	s.login("rakesh@example.test", "ApproverPass456")
	page = s.get(path)
	mustContain(t, "stand-in's page", page, "can no longer act on it, so you record the approval in their place")
	requireStatus(t, s.postForm(path+"/record-approval", url.Values{"revision": {requestRevisionFromPage(t, page)}}), http.StatusSeeOther)
	r, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.ApprovalRecordedAt == nil || r.VerbalGiverID() != f.approverID {
		t.Fatalf("recorded %v giver %d; want recorded, the original giver kept", r.ApprovalRecordedAt, r.VerbalGiverID())
	}
	if n := walkALiveNotices(t, s, rakesh, notify.EventApproverReassigned, id); n != 0 {
		t.Fatalf("new approver's ask is live after recording (%d)", n)
	}
}

// r2a-L04: recording the approval retires "record your approval" at once,
// without any other action.
func TestCanactRecordApprovalRetiresItsAsk(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := walkAPaidOnVerbal(t, f, 811)
	path := fmt.Sprintf("/requests/%d", id)
	s.login("kavita@example.test", "ApproverPass123")
	requireStatus(t, s.postForm(path+"/record-approval", url.Values{"revision": {requestRevisionFromPage(t, s.get(path))}}), http.StatusSeeOther)
	if n := walkALiveNotices(t, s, f.approverID, notify.EventApprovalToRecord, id); n != 0 {
		t.Fatalf("record-your-approval still live after recording (%d)", n)
	}
	mustNotContain(t, "approver's bell", s.get("/notifications"), "approval to record")
}

// decision 4: an administrator may move a pending approval whose approver
// can still act; it is audited and both approvers are told.
func TestCanactAdminReassignsAnApproverWhoCanAct(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := noticeUrgentPending(t, f, 821, false)
	rakesh := seedThirdApprover(t, s)
	s.loginAdmin()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reassign-approver", id),
		url.Values{"manager_id": {fmt.Sprint(rakesh)}, "reason": {"Kavita is on leave"}}), http.StatusSeeOther)
	var audited int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action='approval_reassign'`, id).Scan(&audited); err != nil {
		t.Fatal(err)
	}
	if audited != 1 {
		t.Fatalf("approval_reassign audit rows = %d, want 1", audited)
	}
	if n := noticeCount(t, s, rakesh, notify.EventApproverReassigned, id); n != 1 {
		t.Fatalf("new approver told %d times, want 1", n)
	}
	if n := noticeCount(t, s, f.approverID, notify.EventApprovalMovedAway, id); n != 1 {
		t.Fatalf("old approver told %d times, want 1", n)
	}
}

// br2-B01: taking the Requester role from someone whose request is returned
// to them asks first, and once saved the request is on the stranded list,
// marked, with the way out named.
func TestCanactRequesterRoleChangeAsksAndStrands(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := noticeUrgentPending(t, f, 831, false)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='returned', urgent=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	form := strandUserForm(f.requester, true, s.roleIDByName(t, "Accounts"))
	resp := s.postForm("/users", form)
	requireStatus(t, resp, http.StatusOK)
	mustContain(t, "confirmation", responseBody(t, resp), requestNumber(831), "After this change they cannot correct or answer")
	if r, _ := s.st.Request(s.ctx, id); r.RequesterCannotAct {
		t.Fatal("the change was saved before it was confirmed")
	}
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
	mustContain(t, "stranded list", s.get("/requests?bucket=stranded"), requestNumber(831))
	mustContain(t, "admin's request page", s.get(fmt.Sprintf("/requests/%d", id)), "Sneha Pillai (can&#39;t act). The approver or an administrator can reject it with a reason")
}

// r2a-L09: a reservation frozen by a cancellation request cannot be
// reassigned until the cancellation is declined, so the confirmation does
// not say "use Reassign" for it.
func TestCanactFrozenReservationConfirmDoesNotPromiseReassign(t *testing.T) {
	holder := int64(9)
	st := store.Stranded{Users: []store.StrandedUser{{ID: holder, Name: "Abel",
		Held: []store.Request{{ID: 1, Number: "PR-1", Status: "cancellation_requested", ProcessingBy: &holder}}}}}
	c := strandedConfirm(st, true)
	if strings.Contains(c.Consequence, "use Reassign") {
		t.Fatalf("consequence promises Reassign on a frozen reservation: %q", c.Consequence)
	}
	if !strings.Contains(c.Consequence, "only once the approver declines the cancellation") {
		t.Fatalf("consequence = %q", c.Consequence)
	}
}
