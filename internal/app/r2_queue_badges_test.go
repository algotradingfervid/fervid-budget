package app

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// USR-12, ruling R2-14: the Approvals badge is everything /approvals says is
// waiting on the approver: to approve, cancellations to decide and partial
// payments to review.
func TestR2QueueApprovalsBadgeCountsEveryWaitingTab(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("R2Q approvals")
	requester := s.seedRequester("r2q-req@example.test", "R2Q Requester", "R2QueuePass12345")
	s.seedPendingRequest(2101, requester.ID, admin.ID, headID, 100000)
	cancel := s.seedApprovedRequest(2102, requester.ID, admin.ID, headID, 110000)
	partial := s.seedApprovedRequest(2103, requester.ID, admin.ID, headID, 120000)
	for id, status := range map[int64]string{cancel: "cancellation_requested", partial: "partial_review"} {
		if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status=? WHERE id=?`, status, id); err != nil {
			t.Fatal(err)
		}
	}
	s.loginAdmin()
	page := s.get("/approvals")
	mustContain(t, "the approvals page", page, "1 to approve · 1 cancellation to decide · 1 partial payment to review")
	mustContain(t, "the Approvals badge", page, `Approvals<span class="n">3</span>`)

	// Positive control: with the cancellation decided, the badge drops to the
	// two still waiting.
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='approved' WHERE id=?`, cancel); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "the Approvals badge after the decision", s.get("/approvals"), `Approvals<span class="n">2</span>`)
}

// USR-11: the Accounts review badge is counted fresh on every page, never
// from the 15-second badge memo, so it equals the review list it links to.
func TestR2QueueAccountsReviewBadgeEqualsTheListAtOnce(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("R2Q review")
	requester := s.seedRequester("r2q-rev@example.test", "R2Q Reviewee", "R2QueuePass12345")
	first := s.seedApprovedRequest(2201, requester.ID, admin.ID, headID, 100000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='accounts_review' WHERE id=?`, first); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	mustContain(t, "the review badge", s.get("/accounts-review"), `Accounts review<span class="n">1</span>`)

	// Someone else's approval sends a second request to review.
	second := s.seedApprovedRequest(2202, requester.ID, admin.ID, headID, 100000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='accounts_review' WHERE id=?`, second); err != nil {
		t.Fatal(err)
	}
	page := s.get("/accounts-review")
	mustContain(t, "the list", page, requestNumber(2201), requestNumber(2202))
	mustContain(t, "the review badge on the next page", page, `Accounts review<span class="n">2</span>`)
}

// QUA-03, ruling R2-13: the Payments ledger carries no "receipts missing"
// badge. It could never be cleared and counted the whole company.
func TestR2QueueLedgerHasNoReceiptsMissingBadge(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("R2Q ledger")
	if _, err := s.st.CreatePayment(s.ctx, admin, store.PaymentInput{HeadID: headID, PaidOn: "2026-07-10", Amount: 1000, VendorPayee: "No Receipt", PaymentMode: "cash"}); err != nil {
		t.Fatal(err)
	}
	requester := s.seedRequester("r2q-led@example.test", "R2Q Ledger", "R2QueuePass12345")
	s.seedPendingRequest(2301, requester.ID, admin.ID, headID, 100000)
	s.loginAdmin()
	body := s.get("/")
	mustContain(t, "the ledger link", body, `href="/payments"`)
	if !strings.Contains(body, `Payments ledger</a>`) {
		t.Fatalf("the Payments ledger nav item still carries a badge: %s", cut(body, `href="/payments"`, `</a>`))
	}
	// Positive control: the work-queue badges still render.
	mustContain(t, "the Approvals badge", body, `Approvals<span class="n">1</span>`)
}

// r2QueueBannerSum reads the three waiting numbers from the /approvals banner
// and returns their sum.
func r2QueueBannerSum(t *testing.T, page string) int {
	t.Helper()
	m := regexp.MustCompile(`(\d+) to approve · (\d+) cancellations? to decide · (\d+) partial payments? to review`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no approvals banner: %s", firstLines(page))
	}
	sum := 0
	for _, s := range m[1:] {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		sum += n
	}
	return sum
}

// R2-14 (review): the badge is the sum of the three banner numbers, even when
// one request sits in two tabs: a partial review paid on a verbal approval
// that is still to be recorded is in "To approve" and in "Partial review".
// The partial-review tab is shown to every approver, so the badge counts it
// for every approver too, with or without approval:accept_partial.
func TestR2QueueApprovalsBadgeIsTheBannerSum(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("R2Q banner")
	requester := s.seedRequester("r2q-ban@example.test", "R2Q Banner", "R2QueuePass12345")
	s.seedPendingRequest(2401, requester.ID, admin.ID, headID, 100000)
	overlap := s.seedApprovedRequest(2402, requester.ID, admin.ID, headID, 120000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='partial_review', paid_on_verbal=1, approval_recorded_at=NULL WHERE id=?`, overlap); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	page := s.get("/approvals")
	mustContain(t, "the banner", page, "2 to approve · 0 cancellations to decide · 1 partial payment to review")
	if got, want := sideNavBadge(t, page, "/approvals", "Approvals"), r2QueueBannerSum(t, page); got != want {
		t.Fatalf("Approvals badge = %d, banner sum = %d", got, want)
	}

	// An approver without approval:accept_partial still sees the tab, and the
	// badge still equals the banner.
	approver := s.seedProbeUser("r2q-noacc@example.test", "R2Q Approver", "R2QueuePass12345", "R2Q approve only",
		[]store.Grant{{Resource: "approval", Action: "approve"}, {Resource: "request", Action: "view"}},
		[]store.ScopeGrant{{Resource: "request", Scope: store.ScopeAssigned}})
	partial := s.seedApprovedRequest(2403, requester.ID, approver.ID, headID, 130000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='partial_review' WHERE id=?`, partial); err != nil {
		t.Fatal(err)
	}
	other := newAppTestClient(t, s)
	other.login("r2q-noacc@example.test", "R2QueuePass12345")
	page = other.get("/approvals")
	mustContain(t, "the second approver's banner", page, "0 to approve · 0 cancellations to decide · 1 partial payment to review")
	if got, want := sideNavBadge(t, page, "/approvals", "Approvals"), r2QueueBannerSum(t, page); got != want || got != 1 {
		t.Fatalf("second approver: Approvals badge = %d, banner sum = %d, want both 1", got, want)
	}
}
