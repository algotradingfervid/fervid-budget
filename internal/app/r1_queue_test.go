package app

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"fervidbudget/internal/money"
)

// accountsQueueBadge reads the Accounts queue nav badge from a page; a zero
// count draws no badge and reads as 0.
func accountsQueueBadge(t *testing.T, body string) int {
	t.Helper()
	return sideNavBadge(t, body, "/accounts-queue", "Accounts queue")
}

// sideNavBadge reads the sidebar badge of the nav item linking to href.
func sideNavBadge(t *testing.T, body, href, label string) int {
	t.Helper()
	m := regexp.MustCompile(`href="` + regexp.QuoteMeta(href) + `"[^>]*><span class="ico">[^<]*</span>` + regexp.QuoteMeta(label) + `(?:<span class="n">(\d+)</span>)?`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no %s nav item: %s", label, firstLines(body))
	}
	if m[1] == "" {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// PERF-02 / R1-5: the Paid tab shows the newest 200 and pages through the rest
// with the same Newer / Older controls as the requests list.
func TestR1QueuePaidTabPagesThroughItsRows(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Paid paging")
	for i := 1; i <= 201; i++ {
		s.insertRequest(t, map[string]any{
			"number": requestNumber(i), "status": "completed", "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOf(t, s, headID), "head_id": headID, "amount": 1000,
			"purpose": "Rent", "short_title": "Rent", "vendor_payee": "Landlord",
			"requester_id": admin.ID, "manager_id": admin.ID, "approved_amount": 1000, "approved_by": admin.ID,
			"approved_at": fmt.Sprintf("2026-01-01 %02d:%02d:00", i/60, i%60), "submitted_at": sqlNow,
		})
	}
	s.loginAdmin()
	rowLinks := regexp.MustCompile(`<td class="t-lead" data-label="Request"><a href="/requests/\d+">`)

	first := s.get("/accounts-queue?tab=paid")
	if n := len(rowLinks.FindAllString(first, -1)); n != 200 {
		t.Fatalf("first page lists %d rows, want 200", n)
	}
	mustContain(t, "first page", first, "Showing 1–200 of 201", "offset=200", "Older →", requestNumber(201))
	mustNotContain(t, "first page", first, "← Newer", ">"+requestNumber(1)+"<")

	second := s.get("/accounts-queue?tab=paid&offset=200")
	if n := len(rowLinks.FindAllString(second, -1)); n != 1 {
		t.Fatalf("second page lists %d rows, want 1", n)
	}
	mustContain(t, "second page", second, "Showing 201–201 of 201", "← Newer", ">"+requestNumber(1)+"<")
	mustNotContain(t, "second page", second, "Older →")

	// Positive control: a tab that fits on one page draws no pager.
	approved := s.get("/accounts-queue?tab=approved")
	mustNotContain(t, "single page", approved, "Showing ", "Older →")
}

// USR-02: work assigned to an accountant shows on their Home and in the nav
// badge, next to the approved-and-unclaimed pool.
func TestR1QueueAssignedWorkShowsOnHomeAndBadge(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Assigned home")
	requester := s.seedRequester("assigned@example.test", "Assigned Requester", "AssignedPass123")
	s.seedApprovedRequest(1, requester.ID, admin.ID, headID, 5000) // takeable
	s.insertRequest(t, map[string]any{
		"number": requestNumber(2), "status": "processing", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, headID), "head_id": headID, "amount": 7000, "purpose": "Assigned work",
		"short_title": "Assigned work", "vendor_payee": "Landlord", "requester_id": requester.ID, "manager_id": admin.ID,
		"approved_amount": 7000, "approved_by": admin.ID, "approved_at": sqlNow, "submitted_at": sqlNow,
		"processing_by": admin.ID, "processing_at": sqlNow, "assigned_by": admin.ID,
	})
	s.loginAdmin()
	home := s.get("/")
	mustContain(t, "home", home, "Assigned to you", requestNumber(2)+" · Assigned work", `href="/accounts-queue?tab=mine"`)
	if got := accountsQueueBadge(t, home); got != 2 {
		t.Fatalf("Accounts queue badge = %d, want 2 (one unclaimed, one assigned)", got)
	}
}

// USR-03: Home shows the amount that was approved, not the amount asked for.
func TestR1QueueHomeShowsTheApprovedAmount(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Approved amount")
	s.insertRequest(t, map[string]any{
		"number": requestNumber(1), "status": "approved", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, headID), "head_id": headID, "amount": 123400, "purpose": "Cut down",
		"short_title": "Cut down", "vendor_payee": "Landlord", "requester_id": admin.ID, "manager_id": admin.ID,
		"approved_amount": 98700, "approved_by": admin.ID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	// Positive control: a pending request has no approved amount and shows
	// what was asked for.
	s.seedPendingRequest(2, admin.ID, admin.ID, headID, 45600)
	s.loginAdmin()
	home := s.get("/")
	mustContain(t, "home", home, `<span class="al-amt">`+money.FormatPaise(98700)+`</span>`, `<span class="al-amt">`+money.FormatPaise(45600)+`</span>`)
	mustNotContain(t, "home", home, `<span class="al-amt">`+money.FormatPaise(123400)+`</span>`)
}

// USR-08: the queue's amount caption is a styled design-system sub-line.
func TestR1QueueAmountCaptionUsesTheSubLineClass(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Caption")
	s.seedApprovedRequest(1, admin.ID, admin.ID, headID, 5000)
	s.loginAdmin()
	body := s.get("/accounts-queue?tab=approved")
	mustContain(t, "queue", body, `<span class="t-sub">remaining approved</span>`)
	mustNotContain(t, "queue", body, `class="subline"`)
}

// PERF-03: someone else signing in does not throw away a user's cached badge
// (open_months; the Payments ledger badge was removed by ruling R2-13), but
// the user's own write refreshes their badges at once.
func TestR1QueueSignInKeepsBadgeMemoAndOwnWriteRefreshesIt(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Memo")
	// Raised and approved by others, so the admin may hold it (ruling R5-1).
	held := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 5000)
	openMonth := func(month string) {
		t.Helper()
		if err := draftSetBudget(s.st, s.ctx, admin, headID, month, 50000); err != nil {
			t.Fatal(err)
		}
	}
	openMonth("2026-04")
	s.loginAdmin()
	ledger := func() int { return sideNavBadge(t, s.get("/"), "/months", "Monthly plans") }
	if got := ledger(); got != 1 {
		t.Fatalf("open months badge = %d, want 1", got)
	}
	// A month opens without going through this user's session, then
	// someone else signs in.
	openMonth("2026-05")
	other := newAppTestClient(t, s)
	s.seedRequester("memo@example.test", "Memo Requester", "MemoPassword123")
	other.login("memo@example.test", "MemoPassword123")
	if got := ledger(); got != 1 {
		t.Fatalf("after another user signed in the badge = %d, want the memoised 1", got)
	}
	// The user's own write (a hold) refreshes their badges: both months.
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/hold", held), url.Values{"reason": {"Waiting on invoice"}}), http.StatusSeeOther)
	if got := ledger(); got != 2 {
		t.Fatalf("after the user's own write the badge = %d, want a fresh 2", got)
	}
}

// PERF-04 / USR-02: the Accounts queue badge is counted fresh on every page,
// so another user's approval reaches an accountant's very next page.
func TestR1QueueAccountsBadgeShowsAnotherUsersApprovalAtOnce(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Cross user")
	requester := s.seedRequester("cross@example.test", "Cross Requester", "CrossPass12345")
	s.seedApprovedRequest(1, requester.ID, admin.ID, headID, 5000)
	pending := s.seedPendingRequest(2, requester.ID, admin.ID, headID, 7000)
	s.seedRoleUser("acc@example.test", "Cross Accountant", "AccPass1234567", "Accounts")
	acc := newAppTestClient(t, s)
	acc.login("acc@example.test", "AccPass1234567")
	if got := accountsQueueBadge(t, acc.get("/")); got != 1 {
		t.Fatalf("accountant's badge = %d, want 1", got)
	}
	// The approver (admin, another session) approves the pending request.
	s.loginAdmin()
	page := s.get(fmt.Sprintf("/requests/%d", pending))
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/approve", pending), url.Values{"approved_amount": {"70"}, "revision": {requestRevisionFromPage(t, page)}}), http.StatusSeeOther)
	if got := requestStatusApp(t, s, pending); got != "approved" {
		t.Fatalf("status = %q, want approved", got)
	}
	if got := accountsQueueBadge(t, acc.get("/")); got != 2 {
		t.Fatalf("accountant's next page badge = %d, want 2 at once", got)
	}
}

// Home's "Assigned to you" lists rows in the "Assigned to me" tab's order:
// urgent first, then the earliest approval, then id.
func TestR1QueueHomeAssignedAreaFollowsTheTabOrder(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Assigned order")
	plant := func(seq int, title string, urgent int, approvedAt, submittedAt string) {
		s.insertRequest(t, map[string]any{
			"number": requestNumber(seq), "status": "processing", "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOf(t, s, headID), "head_id": headID, "amount": 1000, "purpose": title, "short_title": title,
			"vendor_payee": "Landlord", "requester_id": admin.ID, "manager_id": admin.ID, "urgent": urgent, "urgency_reason": "x",
			"approved_amount": 1000, "approved_by": admin.ID, "approved_at": approvedAt, "submitted_at": submittedAt, "created_at": submittedAt,
			"processing_by": admin.ID, "processing_at": sqlNow,
		})
	}
	// Submission order is the reverse of the expected order, so a list sorted
	// by submission or creation would fail.
	plant(1, "Second", 0, "2026-01-01 09:00:00", "2026-01-03 09:00:00")
	plant(2, "Third", 0, "2026-01-02 09:00:00", "2026-01-02 09:00:00")
	plant(3, "First", 1, "2026-01-05 09:00:00", "2026-01-01 09:00:00")
	s.loginAdmin()
	area := cut(s.get("/"), "Assigned to you", "Open your assigned work")
	first, second, third := strings.Index(area, "· First"), strings.Index(area, "· Second"), strings.Index(area, "· Third")
	if first < 0 || second < 0 || third < 0 || !(first < second && second < third) {
		t.Fatalf("assigned area order wrong (First %d, Second %d, Third %d): %s", first, second, third, area)
	}
	tab := s.get("/accounts-queue?tab=mine")
	if a, b, c := strings.Index(tab, requestNumber(3)), strings.Index(tab, requestNumber(1)), strings.Index(tab, requestNumber(2)); !(a < b && b < c) {
		t.Fatalf("the Assigned-to-me tab itself is not urgent, then approved_at: %d %d %d", a, b, c)
	}
}

// An offset past the end shows the last page, not "Showing 0 of N".
func TestR1QueueOffsetPastTheEndShowsTheLastPage(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Past end")
	for i := 1; i <= 201; i++ {
		s.insertRequest(t, map[string]any{
			"number": requestNumber(i), "status": "completed", "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOf(t, s, headID), "head_id": headID, "amount": 1000, "purpose": "Rent", "short_title": "Rent",
			"vendor_payee": "Landlord", "requester_id": admin.ID, "manager_id": admin.ID, "approved_amount": 1000,
			"approved_by": admin.ID, "approved_at": fmt.Sprintf("2026-01-01 %02d:%02d:00", i/60, i%60), "submitted_at": sqlNow,
		})
	}
	s.loginAdmin()
	body := s.get("/accounts-queue?tab=paid&offset=5000")
	mustContain(t, "past the end", body, "Showing 201–201 of 201", "← Newer", ">"+requestNumber(1)+"<")
	mustNotContain(t, "past the end", body, "Showing 0", "Nothing in this tab")
}
