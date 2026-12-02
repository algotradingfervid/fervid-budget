package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// Leak fix, group notices (a-L07, b-L07, d-L03). Each test acts on one screen
// and checks the others: the bell, the centre's Unread tab and count, and
// the retired row's "No longer needs you".

// noticesSend writes event's notices for request id, as the workflow would.
func noticesSend(t *testing.T, s *appTestServer, event string, id int64) {
	t.Helper()
	req, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.app.notify.Notify(s.ctx, event, req); err != nil {
		t.Fatal(err)
	}
}

// noticesLive counts uid's live (not retired) notices of event about id.
func noticesLive(t *testing.T, s *appTestServer, uid int64, event string, id int64) int {
	t.Helper()
	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=? AND request_id=? AND superseded_at IS NULL`,
		uid, event, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// noticesBadgeAgrees checks that the bell, the Unread tab's count and the
// rows it lists are one number for uid, and returns it.
func noticesBadgeAgrees(t *testing.T, s *appTestServer, uid int64) int {
	t.Helper()
	bell, err := s.st.UnreadNotificationCount(s.ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := s.st.NotificationCounts(s.ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.st.ListNotifications(s.ctx, store.NotificationFilter{UserID: uid, Scope: "unread"})
	if err != nil {
		t.Fatal(err)
	}
	if bell != counts.Unread || bell != len(rows) {
		t.Fatalf("user %d: bell %d, Unread tab count %d, Unread rows %d; they must agree", uid, bell, counts.Unread, len(rows))
	}
	for _, r := range rows {
		if r.SupersededAt != nil {
			t.Fatalf("user %d: the Unread tab lists retired notice %q", uid, r.Title)
		}
	}
	return bell
}

// a-L07, withdraw: the approver's "needs your approval" is retired; the
// centre shows it greyed, and the bell counts only the withdrawal notice.
func TestNoticesWithdrawRetiresTheApprovalAsk(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 500000)
	noticesSend(t, p.s, notify.EventRequestSubmitted, id)
	if got := noticesBadgeAgrees(t, p.s, p.kavita); got != 1 {
		t.Fatalf("Kavita's bell before = %d, want 1", got)
	}
	p.asRita()
	requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/withdraw", id), url.Values{}), http.StatusSeeOther)

	if n := noticesLive(t, p.s, p.kavita, notify.EventRequestSubmitted, id); n != 0 {
		t.Fatalf("Kavita's needs-your-approval notice is still live after the withdrawal (%d)", n)
	}
	if got := noticesBadgeAgrees(t, p.s, p.kavita); got != 1 {
		t.Fatalf("Kavita's bell after = %d, want 1 (the withdrawal notice only)", got)
	}
	p.asKavita()
	page := p.s.get("/notifications")
	row := cut(page, "needs your approval", "</a>")
	mustContain(t, "retired row", row, "No longer needs you")
	mustContain(t, "centre", page, `class="notif is-retired"`)
	unread := p.s.get("/notifications?scope=unread")
	mustNotContain(t, "Unread tab", unread, "needs your approval")
	mustContain(t, "bell", unread, `Notifications<span class="n">1</span>`)
}

// a-L07, reassign: the old approver's ask is retired; the new approver's
// is live; the requester is untouched.
func TestNoticesApproverReassignRetiresTheOldAsk(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 500000)
	noticesSend(t, p.s, notify.EventRequestSubmitted, id)
	p.s.loginAdmin()
	requireStatus(t, p.s.reassignForm(id, p.rakesh, "Kavita on leave"), http.StatusSeeOther)

	if n := noticesLive(t, p.s, p.kavita, notify.EventRequestSubmitted, id); n != 0 {
		t.Fatal("Kavita's ask is still live after the request moved to Rakesh")
	}
	if n := noticesLive(t, p.s, p.kavita, notify.EventApprovalMovedAway, id); n != 1 {
		t.Fatalf("Kavita's moved-away notice live = %d, want 1 (it reports, it does not ask)", n)
	}
	if n := noticesLive(t, p.s, p.rakesh, notify.EventApproverReassigned, id); n != 1 {
		t.Fatalf("Rakesh's ask live = %d, want 1", n)
	}
	noticesBadgeAgrees(t, p.s, p.kavita)
	noticesBadgeAgrees(t, p.s, p.rakesh)

	// Undo: back to Kavita. Rakesh's ask retires; Kavita's new one is live.
	requireStatus(t, p.s.reassignForm(id, p.kavita, "Kavita is back"), http.StatusSeeOther)
	if n := noticesLive(t, p.s, p.rakesh, notify.EventApproverReassigned, id); n != 0 {
		t.Fatal("Rakesh's ask is still live after the request went back to Kavita")
	}
	if n := noticesLive(t, p.s, p.kavita, notify.EventApproverReassigned, id); n != 1 {
		t.Fatalf("Kavita's fresh ask live = %d, want 1", n)
	}
}

// a-L07, edit: an edit that changes the amount retires the ask quoting the
// old amount; the "edited and re-sent" notice with the new amount is live.
// An edit that changes neither amount nor payee leaves the ask live.
func TestNoticesEditOfTheAmountRetiresTheOldAsk(t *testing.T) {
	p := newReqflowParty(t)
	id := p.s.seedPendingRequest(1, p.rita.ID, p.kavita, p.head, 50000)
	// A reimbursement's payee is the requester; the fixture's placeholder
	// would otherwise change on the first save.
	if _, err := p.s.st.DB().Exec(`UPDATE payment_requests SET vendor_payee=? WHERE id=?`, p.rita.Name, id); err != nil {
		t.Fatal(err)
	}
	noticesSend(t, p.s, notify.EventRequestSubmitted, id)
	p.asRita()
	edit := func(amount, purpose string) {
		t.Helper()
		requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/edit", id), url.Values{
			"type": {"reimbursement"}, "treatment": {"budget"}, "short_title": {"Site visit"}, "amount": {amount},
			"purpose": {purpose}, "expense_date": {time.Now().AddDate(0, 0, -1).Format(time.DateOnly)},
			"project_id": {strconvFormat(projectOf(t, p.s, p.head))}, "head_id": {strconvFormat(p.head)},
			"manager_id": {strconvFormat(p.kavita)}, "revision": {decidedRevision(t, p.s, id)},
		}), http.StatusSeeOther)
	}
	edit("500", "Site visit, with the cab")
	if n := noticesLive(t, p.s, p.kavita, notify.EventRequestSubmitted, id); n != 1 {
		t.Fatalf("an edit that kept amount and payee retired the ask (live %d, want 1)", n)
	}
	edit("650", "Site visit, with the cab")
	if n := noticesLive(t, p.s, p.kavita, notify.EventRequestSubmitted, id); n != 0 {
		t.Fatal("the ask quoting ₹500.00 is still live after the amount became ₹650.00")
	}
	if n := noticesLive(t, p.s, p.kavita, notify.EventRequestEdited, id); n != 1 {
		t.Fatalf("live edited notices = %d, want only the newest", n)
	}
	var body string
	if err := p.s.st.DB().QueryRow(`SELECT body FROM notifications WHERE user_id=? AND event=? AND superseded_at IS NULL`,
		p.kavita, notify.EventRequestEdited).Scan(&body); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "live edited notice", body, "650.00")
	noticesBadgeAgrees(t, p.s, p.kavita)
}

// a-L07, decided by someone else: Rita's "returned for correction" asks her
// to correct it; an administrator rejects the returned request instead, so
// her notice is retired and her bell counts only the rejection.
func TestNoticesDecisionBySomeoneElseRetiresTheAsk(t *testing.T) {
	p := newReqflowParty(t)
	id := p.returned(1, p.kavita)
	noticesSend(t, p.s, notify.EventRequestReturned, id)
	if n := noticesLive(t, p.s, p.rita.ID, notify.EventRequestReturned, id); n != 1 {
		t.Fatalf("Rita's returned notice live = %d, want 1", n)
	}
	p.s.loginAdmin()
	requireStatus(t, p.s.postForm(fmt.Sprintf("/requests/%d/reject", id), url.Values{
		"reason": {"Raised twice"}, "revision": {decidedRevision(t, p.s, id)},
	}), http.StatusSeeOther)
	if got := reqflowStatus(t, p.s, id); got != "rejected" {
		t.Fatalf("status = %q, want rejected", got)
	}
	if n := noticesLive(t, p.s, p.rita.ID, notify.EventRequestReturned, id); n != 0 {
		t.Fatal("Rita's returned-for-correction notice is still live after an administrator rejected the request")
	}
	if got := noticesBadgeAgrees(t, p.s, p.rita.ID); got != 1 {
		t.Fatalf("Rita's bell = %d, want 1 (the rejection)", got)
	}
}

// b-L07: a reservation handed from Carl to Deepak tells Deepak it is his to
// pay, tells Carl it was reassigned to Deepak, and retires Carl's "assigned
// to you to pay". The requester and approver hear it changed hands.
func TestNoticesReservationReassignTellsBothHolders(t *testing.T) {
	s := newAppTestServer(t)
	_, head := s.seedHead("NoticesHold")
	raiser, approver := s.accountsR3Raiser(), s.accountsR3Approver()
	id := s.seedApprovedRequest(1, raiser, approver, head, 700000)
	carl := s.seedRoleUser("carl@example.test", "Carl Accounts", "CarlPass12345", "Accounts")
	deepak := s.seedRoleUser("deepak@example.test", "Deepak Menon", "DeepakPass1234", "Accounts")
	if err := s.st.ReserveRequest(s.ctx, carl, id); err != nil {
		t.Fatal(err)
	}
	noticesSend(t, s, notify.EventRequestAssigned, id) // as an Accounts Manager's assignment would
	if n := noticesLive(t, s, carl.ID, notify.EventRequestAssigned, id); n != 1 {
		t.Fatalf("Carl's assignment notice = %d, want 1", n)
	}

	s.loginAdmin()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reassign", id), url.Values{
		"action": {"reassign"}, "to_user_id": {strconvFormat(deepak.ID)}, "reason": {"Carl is on leave"}, "confirm": {"on"},
	}), http.StatusSeeOther)

	if n := noticesLive(t, s, carl.ID, notify.EventRequestAssigned, id); n != 0 {
		t.Fatal("Carl's \"assigned to you to pay\" is still live after the reservation went to Deepak")
	}
	carlTitles := notificationTitles(t, s, carl.ID)
	if !hasEvent(carlTitles, notify.EventReservationMovedAway) {
		t.Fatalf("Carl was not told the reservation moved: %v", carlTitles)
	}
	mustContain(t, "Carl's notices", strings.Join(carlTitles, "\n"), "was reassigned to Deepak Menon")
	deepakTitles := strings.Join(notificationTitles(t, s, deepak.ID), "\n")
	mustContain(t, "Deepak's notices", deepakTitles, "is assigned to you to pay")
	mustNotContain(t, "Deepak's notices", deepakTitles, "being processed by someone else", notify.EventReservationMovedAway)
	for _, who := range []int64{raiser, approver} {
		if n := reqflowNotices(t, s, who, notify.EventReservationReassigned, id); n != 1 {
			t.Errorf("user %d got %d changed-hands notices, want 1", who, n)
		}
	}
	if got := noticesBadgeAgrees(t, s, carl.ID); got != 1 {
		t.Fatalf("Carl's bell = %d, want 1 (reassigned to Deepak)", got)
	}
	if got := noticesBadgeAgrees(t, s, deepak.ID); got != 1 {
		t.Fatalf("Deepak's bell = %d, want 1 (assigned to you to pay)", got)
	}
	// Carl's request page now names Deepak: the retired notice still opens it.
	s.login("carl@example.test", "CarlPass12345")
	mustContain(t, "Carl's centre", s.get("/notifications"), "No longer needs you", "was reassigned to Deepak Menon")
}

// d-L03: an Accounts Manager's bank-change notice has no link to the vendor
// page they cannot open, opening it does not answer 403, and it disappears
// when they lose the role. The administrator's notice links to the vendor.
func TestNoticesVendorBankNoticeLinksOnlyWhereTheReaderMayGo(t *testing.T) {
	f := newBankAppFixture(t)
	s := f.s
	v, err := s.st.Vendor(s.ctx, f.vendorID, nil)
	if err != nil {
		t.Fatal(err)
	}
	other := s.seedColleague("other.admin@example.test", "Other Admin", "OtherAdmin1234")
	if err := s.app.notify.NotifyVendorBankChanged(s.ctx, v, other); err != nil {
		t.Fatal(err)
	}
	var noteID int64
	if err := s.st.DB().QueryRow(`SELECT id FROM notifications WHERE user_id=? AND event='vendor_bank_changed'`, f.am.ID).Scan(&noteID); err != nil {
		t.Fatalf("the Accounts Manager got no bank-change notice: %v", err)
	}

	s.login(f.am.Email, "BankAmPass123")
	page := s.get("/notifications")
	row := cut(page, "Sahyadri Traders", "</a>")
	mustContain(t, "AM's bank-change row", row, "Sahyadri Traders")
	mustNotContain(t, "AM's bank-change row", row, "Open →", fmt.Sprintf("/vendors/%d", f.vendorID))
	resp := s.request(http.MethodGet, fmt.Sprintf("/notifications/%d/open", noteID), nil, "")
	requireStatus(t, resp, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/notifications" {
		t.Fatalf("opening the AM's notice goes to %q, want /notifications (not the vendor page, which is 403 for them)", loc)
	}
	_ = responseBody(t, resp)

	s.loginAdmin()
	mustContain(t, "admin's centre", s.get("/notifications"), "Open →")
	var adminNote int64
	if err := s.st.DB().QueryRow(`SELECT id FROM notifications WHERE user_id=? AND event='vendor_bank_changed'`, s.admin().ID).Scan(&adminNote); err != nil {
		t.Fatal(err)
	}
	resp = s.request(http.MethodGet, fmt.Sprintf("/notifications/%d/open", adminNote), nil, "")
	if loc := resp.Header.Get("Location"); loc != fmt.Sprintf("/vendors/%d", f.vendorID) {
		t.Fatalf("the admin's notice opens %q, want the vendor page", loc)
	}
	_ = responseBody(t, resp)

	// The AM's role is swapped for Requester: the notice is gone from the
	// list and the bell.
	if _, err := s.st.DB().Exec(`DELETE FROM user_roles WHERE user_id=?`, f.am.ID); err != nil {
		t.Fatal(err)
	}
	s.assignRole(f.am.ID, "Requester")
	if got := noticesBadgeAgrees(t, s, f.am.ID); got != 0 {
		t.Fatalf("the former AM's bell = %d, want 0", got)
	}
	if _, err := s.st.Notification(s.ctx, f.am.ID, noteID); err == nil {
		t.Fatal("the former AM can still open the vendor bank-change notice")
	}
}
