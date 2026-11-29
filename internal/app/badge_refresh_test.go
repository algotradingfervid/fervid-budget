package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestPaymentLedgerCarriesNoBadgeAfterPayment(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Immediate badge")
	reqID := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 101)
	s.loginAdmin()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", reqID), url.Values{}), http.StatusSeeOther)
	resp := s.postPayment(url.Values{"request_id": {strconvFormat(reqID)}, "head_id": {strconvFormat(headID)}, "paid_on": {"2026-07-23"}, "amount": {"1.01"}, "settlement": {"settled"}, "reference_no": {"BADGE-101"}, "payment_mode": {"cash"}})
	requireStatus(t, resp, http.StatusSeeOther)
	body := s.get(resp.Header.Get("Location"))
	// Ruling R2-13 removed the receipts-missing badge: the ledger carries no
	// count, even with a payment that has no receipt.
	mustContain(t, "ledger nav item without a badge", body, `Payments ledger</a>`)
}

// The navigation badges for pending approvals and the accounts queue show real
// counts: they are the two numbers a person most needs at a glance.
func TestTheTwoDeclaredWorkQueueBadgesArePopulated(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Badges")
	requester := s.seedRequester("badge@example.test", "Badge Requester", "BadgePass12345")
	s.seedPendingRequest(1501, requester.ID, admin.ID, headID, 100000)
	s.seedApprovedRequest(1502, requester.ID, admin.ID, headID, 110000)

	s.loginAdmin()
	body := s.get("/")
	for _, want := range []string{`href="/approvals"`, `href="/accounts-queue"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("the nav item %s is missing", want)
		}
	}
	// One pending approval and one takeable request, so both badges read 1.
	if strings.Count(body, `<span class="n">1</span>`) < 2 {
		t.Fatalf("the approvals and accounts-queue badges are not populated: %s", firstLines(body))
	}
}
