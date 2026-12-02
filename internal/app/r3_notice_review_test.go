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

// Round 3, task NOTICE, after review: one management copy per urgent
// request, the holder's urgent marker, the one pay-verbal rule, and banners
// only while their reason holds.

// noticeEmailOn switches email on for events and sets the management copy
// list, so a test can count who each email reached. It saves the test
// server's allowlisted SMTP host: while mail is not set up nothing is queued.
func noticeEmailOn(t *testing.T, s *appTestServer, events ...string) {
	t.Helper()
	if _, err := s.st.DB().Exec(`INSERT INTO app_settings(key,value) VALUES('management_recipients','boss@example.test'),('smtp_host','smtp.example.test')
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`); err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if _, err := s.st.DB().Exec(`UPDATE notification_settings SET email_enabled=1 WHERE event=?`, e); err != nil {
			t.Fatal(err)
		}
	}
}

// noticeManagementCopies counts, by event, the queued emails about request
// id that copy management.
func noticeManagementCopies(t *testing.T, s *appTestServer, id int64) map[string]int {
	t.Helper()
	rows, err := s.st.DB().Query(`SELECT event FROM mail_outbox WHERE request_id=? AND (cc_list LIKE '%boss@example.test%' OR to_list LIKE '%boss@example.test%')`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			t.Fatal(err)
		}
		out[e]++
	}
	return out
}

// noticeTitle is user uid's newest in-app title for event on request id.
func noticeTitle(t *testing.T, s *appTestServer, uid int64, event string, id int64) string {
	t.Helper()
	var title string
	if err := s.st.DB().QueryRow(`SELECT title FROM notifications WHERE user_id=? AND event=? AND request_id=? ORDER BY id DESC LIMIT 1`, uid, event, id).Scan(&title); err != nil {
		t.Fatalf("no %s notice for user %d: %v", event, uid, err)
	}
	return title
}

// noticeAssign has the fixture's Accounts Manager approve request id for
// payment and assign it to assignee.
func noticeAssign(t *testing.T, f reviewAppFixture, id, assignee int64, extra url.Values) {
	t.Helper()
	f.s.login(f.am.Email, amPassword)
	review := f.s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	form := url.Values{"revision": {requestRevisionFromPage(t, review)}, "assignee_id": {fmt.Sprint(assignee)}, "deductions": {"none"},
		"ded_kind": {"tds"}, "ded_section": {""}, "ded_rate": {""}, "ded_amount": {""}, "ded_note": {""}}
	for k, v := range extra {
		form[k] = v
	}
	requireStatus(t, f.s.postForm(fmt.Sprintf("/requests/%d/accounts-approve", id), form), http.StatusSeeOther)
}

// With review on, an urgent request copies management once from approval to
// assignment, also after a release and a second assignment, and the
// assignment email to the assignee is marked urgent.
func TestNoticeR3UrgentCopiesManagementOnceFromApproveToAssign(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	noticeEmailOn(t, s, notify.EventRequestUrgent, notify.EventRequestAssigned, notify.EventAccountsReviewNeeded,
		notify.EventReservationReleased, notify.EventReservationReassigned)
	id := noticeUrgentPending(t, f, 172, false)
	s.login("kavita@example.test", "ApproverPass123")
	page := s.get(fmt.Sprintf("/requests/%d", id))
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"2,500"}, "revision": {requestRevisionFromPage(t, page)}}), http.StatusSeeOther)
	noticeAssign(t, f, id, f.acc.ID, nil)

	s.login(f.acc.Email, accPassword)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/release", id), url.Values{"action": {"release"}, "reason": {"Bank details unconfirmed"}, "confirm": {"on"}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, id); got != "accounts_review" {
		t.Fatalf("status after release = %q, want accounts_review", got)
	}
	noticeAssign(t, f, id, f.acc.ID, nil)
	if copies := noticeManagementCopies(t, s, id); copies[notify.EventRequestUrgent] != 1 || len(copies) != 1 {
		t.Errorf("management copies from approve to assign = %v, want one, on %s", copies, notify.EventRequestUrgent)
	}
	var subject, cc string
	if err := s.st.DB().QueryRow(`SELECT subject, cc_list FROM mail_outbox WHERE request_id=? AND event=? ORDER BY id DESC LIMIT 1`, id, notify.EventRequestAssigned).Scan(&subject, &cc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(subject, "URGENT: ") || cc != "" {
		t.Errorf("assignment email subject %q cc %q, want marked URGENT and nobody copied", subject, cc)
	}
}

// The new holder of a reassigned urgent request sees it is urgent in their
// "assigned to you to pay"; the requester, told it changed hands, is not
// handed it and is not marked.
func TestNoticeR3ReassignedHolderSeesTheUrgentMarker(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	other := s.seedRoleUser("other@example.test", "Omar Other", accPassword, "Accounts")
	id := noticeUrgentPending(t, f, 173, false)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='accounts_review', approved_amount=amount, approved_by=manager_id, approved_at=CURRENT_TIMESTAMP WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	noticeAssign(t, f, id, f.acc.ID, nil)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reassign", id), url.Values{"to_user_id": {fmt.Sprint(other.ID)}, "reason": {"Lakshmi is on leave"}, "confirm": {"on"}}), http.StatusSeeOther)
	// The new holder hears "assigned to you to pay" (b-L07), marked urgent.
	if title := noticeTitle(t, s, other.ID, notify.EventRequestAssigned, id); !strings.HasPrefix(title, "URGENT: ") {
		t.Errorf("new holder's notice = %q, want it marked URGENT", title)
	}
	if title := noticeTitle(t, s, f.requester.ID, notify.EventReservationReassigned, id); strings.HasPrefix(title, "URGENT") {
		t.Errorf("requester's notice = %q, want it unmarked", title)
	}
}

// The Accounts Manager's verbal pay-and-assign stands in for the approval,
// so management is copied once; the assignee's own notice is marked.
func TestNoticeR3VerbalPayAndAssignCopiesManagementOnce(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	noticeEmailOn(t, s, notify.EventRequestUrgent, notify.EventRequestAssigned, notify.EventApprovalToRecord)
	id := noticeUrgentPending(t, f, 174, true)
	noticeAssign(t, f, id, f.acc.ID, url.Values{"checked": {"on"}})
	if got := requestStatusApp(t, s, id); got != "processing" {
		t.Fatalf("status = %q, want processing", got)
	}
	if copies := noticeManagementCopies(t, s, id); copies[notify.EventRequestUrgent] != 1 || len(copies) != 1 {
		t.Errorf("management copies = %v, want one, on %s", copies, notify.EventRequestUrgent)
	}
	if title := noticeTitle(t, s, f.acc.ID, notify.EventRequestAssigned, id); !strings.HasPrefix(title, "URGENT: ") {
		t.Errorf("assignee's assignment notice = %q, want it marked URGENT", title)
	}
	if n := noticeCount(t, s, f.acc.ID, notify.EventRequestUrgent, id); n != 0 {
		t.Errorf("the assignee got a separate urgent notice too (%d rows)", n)
	}
}

// The one rule: under review, a custom role with pay_verbal and
// accounts_review:approve but not reservation:assign cannot take a verbal
// pay-out (it is assigned in the same step), so it is neither told nor
// offered the tab.
func TestNoticeR3VerbalRuleNeedsTheAssignGrantUnderReview(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	half := s.seedProbeUser("half@example.test", "Hari Half", "HalfPass12345", "Reviewer without assign",
		[]store.Grant{{Resource: "request", Action: "view"}, {Resource: "payment", Action: "process"}, {Resource: "payment", Action: "pay_verbal"},
			{Resource: "accounts_review", Action: "approve"}}, []store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}})
	id := s.seedPendingRequest(175, f.requester.ID, f.approverID, f.headID, 250000)
	s.login(f.requester.Email, "RequesterPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/mark-urgent", id), url.Values{
		"urgency_reason": {"Generator down"}, "verbal": {"on"}, "verbal_how": {"phone"},
		"verbal_on": {time.Now().Format("2006-01-02")}, "verbal_note": {"on call"}}), http.StatusSeeOther)
	if n := noticeCount(t, s, half.ID, notify.EventRequestVerbalApproval, id); n != 0 {
		t.Errorf("a reviewer without reservation:assign was told to pay it (%d rows)", n)
	}
	if n := noticeCount(t, s, f.am.ID, notify.EventRequestVerbalApproval, id); n != 1 {
		t.Errorf("positive control: the Accounts Manager's notices = %d, want 1", n)
	}

	s.login("half@example.test", "HalfPass12345")
	mustNotContain(t, "queue without the assign grant", s.get("/accounts-queue?tab=processing"), `href="/accounts-queue?tab=verbal"`)
	resp := s.request(http.MethodGet, "/accounts-queue?tab=verbal", nil, "")
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	s.login(f.am.Email, amPassword)
	mustContain(t, "positive control: the Accounts Manager's queue", s.get("/accounts-queue?tab=processing"), `href="/accounts-queue?tab=verbal"`)
}

// Banners show only while their reason holds; a stale or typed address
// shows none.
func TestNoticeR3VerbalBannersOnlyWhileTheyHold(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	recorded := noticeUrgentPending(t, f, 176, true)
	none := noticeUrgentPending(t, f, 177, false)
	s.login(f.am.Email, amPassword)
	for name, path := range map[string]string{
		"unavailable, for an Accounts Manager":          "/accounts-queue?tab=verbal&verbal=unavailable",
		"unrecorded, for a recorded verbal approval":    fmt.Sprintf("/accounts-queue?tab=verbal&verbal=unrecorded&request=%d", recorded),
		"unrecorded, for a request that is not pending": fmt.Sprintf("/accounts-queue?tab=verbal&verbal=unrecorded&request=%d", f.id),
	} {
		mustNotContain(t, name, s.get(path), `class="alert error"`)
	}
	// Positive control: the real case still says why.
	mustContain(t, "unrecorded, while it holds", s.get(fmt.Sprintf("/accounts-queue?tab=verbal&verbal=unrecorded&request=%d", none)), "has no verbal approval recorded yet")

	// With review off, neither holds for someone with the grant.
	if err := s.st.SetAppSetting(s.ctx, s.admin(), store.SettingAccountsReview, "0"); err != nil {
		t.Fatal(err)
	}
	s.login(f.acc.Email, accPassword)
	for _, path := range []string{"/accounts-queue?verbal=unavailable", fmt.Sprintf("/accounts-queue?tab=verbal&verbal=unrecorded&request=%d", none)} {
		mustNotContain(t, "review off: "+path, s.get(path), `class="alert error"`)
	}
}
