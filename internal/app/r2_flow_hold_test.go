package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// r2FlowHeld is an approved request Accounts (the admin) put on hold, raised
// by Riya, who is signed in, and approved by Kavita (seedSecondApprover): its
// approver may not hold it (ruling R5-1).
func r2FlowHeld(t *testing.T) (*appTestServer, store.User, store.User, int64) {
	t.Helper()
	s := newAppTestServer(t)
	admin, head := s.seedHead("Flow hold")
	riya := s.seedRequester("flow-hold@example.test", "Riya Requester", "RequesterPass123")
	id := s.seedApprovedRequest(41, riya.ID, seedSecondApprover(t, s), head, 250000)
	if err := s.st.HoldRequest(s.ctx, admin, id, "Please upload the stamped invoice copy."); err != nil {
		t.Fatal(err)
	}
	s.login("flow-hold@example.test", "RequesterPass123")
	return s, admin, riya, id
}

// r2FlowNeedsMe is the requester's Needs me count and whether its list shows
// the request.
func r2FlowNeedsMe(t *testing.T, s *appTestServer, riya store.User, number string) (int, bool) {
	t.Helper()
	n, err := s.st.CountRequests(s.ctx, store.RequestListOptions{Scope: "own", ViewerID: riya.ID, Bucket: "needs-me"})
	if err != nil {
		t.Fatal(err)
	}
	return n, strings.Contains(s.get("/requests?bucket=needs-me"), number)
}

// r2FlowMetric is the number on the Home metric labelled label.
func r2FlowMetric(t *testing.T, home, label string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<span class="metric-label">` + regexp.QuoteMeta(label) + `</span>\s*<span class="metric-value">([^<]*)</span>`).FindStringSubmatch(home)
	if m == nil {
		t.Fatalf("Home has no %q metric", label)
	}
	return m[1]
}

// USR-05: a request on hold waits on its requester, so it is in their Needs
// me tab and Home count; once they answer it waits on Accounts and leaves
// both. USR-06: the answer tells Accounts, and the queue offers "Read reply"
// only once there is one.
func TestR2FlowHoldWaitsOnTheRequesterUntilTheyAnswer(t *testing.T) {
	s, admin, riya, id := r2FlowHeld(t)
	req, _ := s.st.Request(s.ctx, id)
	if n, listed := r2FlowNeedsMe(t, s, riya, req.Number); n != 1 || !listed {
		t.Fatalf("held: Needs me count %d, listed %v; want 1 and listed", n, listed)
	}
	if got := r2FlowMetric(t, s.get("/"), "Needs my action"); got != "1" {
		t.Fatalf("held: Home Needs my action = %q, want 1", got)
	}
	mustContain(t, "held detail", s.get(fmt.Sprintf("/requests/%d", id)), "Waiting on you")

	s.loginAdmin()
	hold := s.get("/accounts-queue?tab=hold")
	mustContain(t, "unanswered hold", hold, req.Number)
	mustNotContain(t, "unanswered hold", hold, "Read reply")

	s.login("flow-hold@example.test", "RequesterPass123")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {"Uploaded the stamped copy to the shared drive."}}), http.StatusSeeOther)
	if !hasEvent(notificationTitles(t, s, admin.ID), notify.EventHoldAnswered) {
		t.Fatal("Accounts was not told the requester answered the hold")
	}
	if n, listed := r2FlowNeedsMe(t, s, riya, req.Number); n != 0 || listed {
		t.Fatalf("answered: Needs me count %d, listed %v; want 0 and not listed", n, listed)
	}
	if got := r2FlowMetric(t, s.get("/"), "Needs my action"); got != "0" {
		t.Fatalf("answered: Home Needs my action = %q, want 0", got)
	}
	mustContain(t, "answered detail", html.UnescapeString(s.get(fmt.Sprintf("/requests/%d", id))), "Waiting on Accounts to read your reply")

	s.loginAdmin()
	mustContain(t, "answered hold", s.get("/accounts-queue?tab=hold"), "Read reply", "On hold · replied")

	// A new hold waits on the requester again.
	if err := s.st.UnholdRequest(s.ctx, admin, id); err != nil {
		t.Fatal(err)
	}
	if err := s.st.HoldRequest(s.ctx, admin, id, "Now the GST number, please."); err != nil {
		t.Fatal(err)
	}
	if n, _ := r2FlowNeedsMe(t, s, riya, req.Number); n != 1 {
		t.Fatalf("held again: Needs me count %d, want 1", n)
	}
}

// r2FlowCountEvent counts userID's in-app notifications for event.
func r2FlowCountEvent(t *testing.T, s *appTestServer, userID int64, event string) int {
	t.Helper()
	n := 0
	for _, entry := range notificationTitles(t, s, userID) {
		if strings.HasPrefix(entry, event+"|") {
			n++
		}
	}
	return n
}

// Review m4: Accounts is told once per hold, on the requester's first reply,
// not on every comment after it. A new hold is answered afresh.
func TestR2FlowOnlyTheFirstReplyTellsAccounts(t *testing.T) {
	s, admin, _, id := r2FlowHeld(t)
	comment := func(body string) {
		t.Helper()
		requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {body}}), http.StatusSeeOther)
	}
	comment("Uploaded the stamped copy to the shared drive.")
	comment("Also the GST number is on page two.")
	body, contentType := attachmentMultipart(t, url.Values{"csrf": {s.csrf()}}, "stamped.pdf", []byte(validTestPDF))
	requireStatus(t, s.request(http.MethodPost, fmt.Sprintf("/requests/%d/attachments", id), body, contentType), http.StatusSeeOther)
	if n := r2FlowCountEvent(t, s, admin.ID, notify.EventHoldAnswered); n != 1 {
		t.Fatalf("Accounts was told %d times about one hold, want once", n)
	}
	if err := s.st.UnholdRequest(s.ctx, admin, id); err != nil {
		t.Fatal(err)
	}
	if err := s.st.HoldRequest(s.ctx, admin, id, "Now the PAN, please."); err != nil {
		t.Fatal(err)
	}
	comment("PAN is AABCS1429B.")
	if n := r2FlowCountEvent(t, s, admin.ID, notify.EventHoldAnswered); n != 2 {
		t.Fatalf("after a second hold and its reply Accounts was told %d times, want 2", n)
	}
}

// Review m1: Home's "Needs my action" equals the Needs me tab it links to for
// a reader whose request scope is wider than their own requests, such as an
// approver who sees everything.
func TestR2FlowNeedsMyActionEqualsTheTabForEveryScope(t *testing.T) {
	s := newAppTestServer(t)
	admin, head := s.seedHead("Flow scope")
	riya := s.seedRequester("flow-scope@example.test", "Riya Requester", "RequesterPass123")
	s.seedPendingRequest(61, riya.ID, admin.ID, head, 120000) // the admin decides it
	s.loginAdmin()
	tab := regexp.MustCompile(`bucket=needs-me[^"]*">Needs me <span class="n">(\d+)</span>`).FindStringSubmatch(s.get("/requests?bucket=needs-me"))
	if tab == nil {
		t.Fatal("no Needs me tab count")
	}
	if tab[1] != "1" {
		t.Fatalf("fixture: Needs me tab = %s, want 1", tab[1])
	}
	if got := r2FlowMetric(t, s.get("/"), "Needs my action"); got != tab[1] {
		t.Fatalf("Home Needs my action = %s, the Needs me tab = %s", got, tab[1])
	}
}

// Someone else's comment is not the requester's answer, and tells nobody.
func TestR2FlowOnlyTheRequesterAnswersAHold(t *testing.T) {
	s, admin, riya, id := r2FlowHeld(t)
	s.loginAdmin()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/comment", id), url.Values{"body": {"Any news?"}}), http.StatusSeeOther)
	if hasEvent(notificationTitles(t, s, admin.ID), notify.EventHoldAnswered) {
		t.Fatal("Accounts' own comment was taken for the requester's answer")
	}
	req, _ := s.st.Request(s.ctx, id)
	if n, _ := r2FlowNeedsMe(t, s, riya, req.Number); n != 1 || req.HoldAnswered {
		t.Fatalf("Needs me count %d, answered %v after Accounts commented; want 1 and unanswered", n, req.HoldAnswered)
	}
}

// A document the requester adds to a held request answers it too.
func TestR2FlowAHoldDocumentTellsAccounts(t *testing.T) {
	s, admin, _, id := r2FlowHeld(t)
	body, contentType := attachmentMultipart(t, url.Values{"csrf": {s.csrf()}}, "stamped.pdf", []byte(validTestPDF))
	requireStatus(t, s.request(http.MethodPost, fmt.Sprintf("/requests/%d/attachments", id), body, contentType), http.StatusSeeOther)
	if !hasEvent(notificationTitles(t, s, admin.ID), notify.EventHoldAnswered) {
		t.Fatal("Accounts was not told about the requester's document")
	}
	if req, _ := s.st.Request(s.ctx, id); !req.HoldAnswered {
		t.Fatal("the document did not answer the hold")
	}
}

// USR-07: the Accounts Manager's Home shows the Accounts review queue, with
// the review list's own count.
func TestR2FlowAccountsManagerHomeShowsTheReviewQueue(t *testing.T) {
	s := newAppTestServer(t)
	admin, head := s.seedHead("Flow review")
	am := s.seedRoleUser("flow-am@example.test", "Arun AcctMgr", "AcctMgrPass123", "Accounts Manager")
	if err := s.st.SetAccountsReviewEnabled(s.ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	riya := s.seedRequester("flow-review@example.test", "Riya Requester", "RequesterPass123")
	id := s.seedPendingRequest(51, riya.ID, admin.ID, head, 120000)
	if err := s.st.ApproveRequest(s.ctx, admin, id, 120000, ""); err != nil {
		t.Fatal(err)
	}
	req, _ := s.st.Request(s.ctx, id)
	if req.Status != "accounts_review" {
		t.Fatalf("fixture: status %q, want accounts_review", req.Status)
	}
	s.login(am.Email, "AcctMgrPass123")
	home := s.get("/")
	if got := r2FlowMetric(t, home, "Waiting for Accounts review"); got != "1" {
		t.Fatalf("Home review metric = %q, want 1", got)
	}
	mustContain(t, "AM Home", home, "Waiting for Accounts review", req.Number, `href="/accounts-review"`)
	// The badge on the list it links to says the same.
	n, err := s.st.AccountsReviewBadge(s.ctx, am.ID, "all")
	if err != nil || n != 1 {
		t.Fatalf("review badge = %d, %v; want 1", n, err)
	}
	// Positive control: a plain requester's Home has no review area.
	s.login("flow-review@example.test", "RequesterPass123")
	mustNotContain(t, "requester Home", s.get("/"), "Waiting for Accounts review")
}

// A statutory request is outside the budget: the Accounts queue and the
// payment screen's "What to transfer" card (shown when deductions were set)
// say so under Charge to, rather than a bare "/". A budget request still
// names its project and head.
func TestR2FlowOutsideBudgetChargeToWithDeductions(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Charge")
	requester := s.seedRequester("flow-tds@example.test", "Tds Requester", "TdsReqPass12345")
	tds := s.insertRequest(t, map[string]any{
		"number": requestNumber(995), "status": "approved", "treatment": "budget", "type": "statutory",
		"statutory_category": "tds", "statutory_period": "2026-10", "amount": int64(100000), "approved_amount": int64(100000),
		"purpose": "TDS for October", "short_title": "TDS for October", "vendor_payee": "Income Tax Department",
		"requester_id": requester.ID, "manager_id": s.accountsR3Approver(), "approved_by": s.accountsR3Approver(), "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	budget := s.seedApprovedRequest(996, requester.ID, s.accountsR3Approver(), headID, 100000)
	s.loginAdmin()
	queue := s.get("/accounts-queue?tab=approved")
	row := func(number string) string {
		i := strings.Index(queue, number)
		if i < 0 {
			t.Fatalf("the queue does not list %s", number)
		}
		return queue[i : i+strings.Index(queue[i:], "</tr>")]
	}
	if got := row(requestNumber(995)); !strings.Contains(got, "Outside the budget") || strings.Contains(got, "> / <") {
		t.Fatalf("queue row for the TDS request: %s", got)
	}
	mustContain(t, "budget queue row", row(requestNumber(996)), "Operations Charge / Rent Charge")
	for _, id := range []int64{tds, budget} {
		if _, err := s.st.DB().Exec(`INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order) VALUES(?,'other','','',1000,'bank charge',0)`, id); err != nil {
			t.Fatal(err)
		}
		if err := s.st.ReserveRequest(s.ctx, admin, id); err != nil {
			t.Fatal(err)
		}
	}
	charge := func(id int64) string {
		page := s.get(fmt.Sprintf("/payments/new?request=%d", id))
		i := strings.Index(page, "<h2>What to transfer</h2>")
		if i < 0 {
			t.Fatalf("payment entry %d has no What to transfer card", id)
		}
		page = page[i:]
		i = strings.Index(page, "<dt>Charge to</dt>")
		return page[i : i+strings.Index(page[i:], "</dd>")]
	}
	if got := charge(tds); !strings.Contains(got, "Outside the budget") || strings.Contains(got, " / ") {
		t.Fatalf("TDS Charge to: %s", got)
	}
	mustContain(t, "budget request Charge to", charge(budget), "Operations Charge / Rent Charge")
}
