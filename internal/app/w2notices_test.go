package app

// w2notices (round 2 fix) through the real HTTP app: N2, the rejected notice
// names who rejected; N3, an approver who can act again finds their asks
// live, and the bell, the Unread tab and Approvals agree.

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"testing"

	"fervidbudget/internal/notify"
)

// N2: an administrator rejecting a returned request is named in the
// requester's notice, as the request page's banner names them.
func TestW2noticesAdminRejectNoticeNamesWhoRejected(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("W2n")
	requester := s.seedRequester("w2n-req@example.test", "Rhea Requester", "RequesterPass123")
	approverID := seedSecondApprover(t, s)
	approver := mustUser(t, s, approverID)
	id := s.seedPendingRequest(1, requester.ID, approverID, headID, 100000)
	if err := s.st.ReturnRequest(s.ctx, approver, id, "Attach the bill please"); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	path := fmt.Sprintf("/requests/%d", id)
	requireStatus(t, s.postForm(path+"/reject", url.Values{"reason": {"Requester has left; closing it"}, "revision": {requestRevisionFromPage(t, s.get(path))}}), http.StatusSeeOther)

	body := walkANoticeBody(t, s, requester.ID, notify.EventRequestRejected, id)
	mustContain(t, "rejected notice", body, admin.Name+" rejected")
	mustNotContain(t, "rejected notice", body, approver.Name)
	s.login("w2n-req@example.test", "RequesterPass123")
	mustContain(t, "requester's notifications", s.get("/notifications"), admin.Name+" rejected")
	mustContain(t, "requester's request page", s.get(path), admin.Name+" rejected this")
}

// N2 control: the approver rejecting is still the one named.
func TestW2noticesApproverRejectNoticeNamesTheApprover(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("W2n")
	requester := s.seedRequester("w2n-req@example.test", "Rhea Requester", "RequesterPass123")
	approverID := seedSecondApprover(t, s)
	id := s.seedPendingRequest(1, requester.ID, approverID, headID, 100000)
	s.login("kavita@example.test", "ApproverPass123")
	path := fmt.Sprintf("/requests/%d", id)
	requireStatus(t, s.postForm(path+"/reject", url.Values{"reason": {"Not budgeted"}, "revision": {requestRevisionFromPage(t, s.get(path))}}), http.StatusSeeOther)
	mustContain(t, "rejected notice", walkANoticeBody(t, s, requester.ID, notify.EventRequestRejected, id), "Kavita Rao rejected")
}

var w2noticesBell = regexp.MustCompile(`aria-label="Notifications">✉(?:<span class="dot">(\d+)</span>)?`)

// w2noticesBellAndUnread reads the bell and the Unread tab's count from the
// signed-in user's notification centre.
func w2noticesBellAndUnread(t *testing.T, s *appTestServer) (bell, unread string) {
	t.Helper()
	page := s.get("/notifications")
	m := w2noticesBell.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no bell on the notification centre")
	}
	u := regexp.MustCompile(`scope=unread">Unread <span class="n">(\d+)</span>`).FindStringSubmatch(page)
	if u == nil {
		t.Fatal("no Unread tab")
	}
	return m[1], u[1]
}

// N3: the approver is deactivated and reactivated through the Users screen.
// Their approval ask comes back (no second copy is sent); the bell, the
// Unread tab and Approvals agree.
func TestW2noticesReactivatedApproverFindsTheAskLive(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	id := noticeUrgentPending(t, f, 851, false)
	if _, err := s.st.DB().Exec(`INSERT INTO notifications(user_id,event,kind,request_id,title,body,href) VALUES(?,?,?,?,?,?,?)`,
		f.approverID, notify.EventRequestSubmitted, "action", id, requestNumber(851)+" needs your approval", "", fmt.Sprintf("/requests/%d", id)); err != nil {
		t.Fatal(err)
	}
	walkAStopApprover(t, s, f.approverID, "deactivated")
	if n := walkALiveNotices(t, s, f.approverID, notify.EventRequestSubmitted, id); n != 0 {
		t.Fatalf("deactivated approver's ask live (%d)", n)
	}
	kavita := mustUser(t, s, f.approverID)
	form := strandUserForm(kavita, true, s.roleIDByName(t, "Manager"))
	form.Set("confirm", "on")
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)

	if n := walkALiveNotices(t, s, f.approverID, notify.EventRequestSubmitted, id); n != 1 {
		t.Fatalf("reactivated approver's live asks = %d, want 1", n)
	}
	if n := noticeCount(t, s, f.approverID, notify.EventRequestSubmitted, id); n != 1 {
		t.Fatalf("approver holds %d asks, want the one brought back", n)
	}
	s.login("kavita@example.test", "ApproverPass123")
	bell, unread := w2noticesBellAndUnread(t, s)
	if bell == "" || bell != unread {
		t.Fatalf("bell %q, Unread %q; want equal and counting the ask", bell, unread)
	}
	mustContain(t, "approvals", s.get("/approvals"), requestNumber(851))
	mustNotContain(t, "notification centre", s.get("/notifications"), "No longer needs you")
}
