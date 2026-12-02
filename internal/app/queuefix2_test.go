package app

// Round 2 leak fixes, group queue, through the screens: the Accounts queue
// badge and Home count verbal work once (r2e-L01), a split request's queue
// row says it is split (r2e-L03), and an accepted cancellation still tells the
// accountant who held it after the reservation is cleared (br1-U6).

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

// r2e-L01: with Accounts review on, the admin (who may review and pay on a
// verbal approval) sees a verbal request in the Accounts review badge and
// Home's review area only; the queue badge equals the tabs it adds up and
// Home has no second "Urgent · verbal approval" area. With review off it is
// the queue's.
func TestQueueFix2VerbalWorkShownOnceOnTheScreens(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Verbal once")
	s.insertRequest(t, map[string]any{
		"number": requestNumber(931), "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOf(t, s, headID), "head_id": headID, "amount": 900000,
		"purpose": "Crane", "short_title": "Crane", "vendor_payee": "Crane Hire",
		"requester_id": s.accountsR3Raiser(), "manager_id": s.accountsR3Approver(),
		"urgent": 1, "urgency_reason": "Crane down", "verbal_how": "phone", "verbal_on": time.Now().Format(time.DateOnly), "submitted_at": sqlNow,
	})
	const verbalArea = "Open the Urgent · verbal approval tab"
	for _, on := range []string{"1", "0"} {
		if err := s.st.SetAppSetting(s.ctx, admin, store.SettingAccountsReview, on); err != nil {
			t.Fatal(err)
		}
		s.loginAdmin()
		home := s.get("/")
		queue, review := accountsQueueBadge(t, home), sideNavBadge(t, home, "/accounts-review", "Accounts review")
		if on == "1" {
			if queue != 0 || review != 1 || strings.Contains(home, verbalArea) {
				t.Fatalf("review on: queue badge %d, review badge %d, Home verbal area %v; want 0, 1, none",
					queue, review, strings.Contains(home, verbalArea))
			}
			continue
		}
		if queue != 1 || review != 0 || !strings.Contains(home, verbalArea) {
			t.Fatalf("review off: queue badge %d, review badge %d, Home verbal area %v; want 1, 0, shown",
				queue, review, strings.Contains(home, verbalArea))
		}
	}
}

// r2e-L03: a split statutory request's queue row says it is split across its
// heads, as the ledger does, rather than naming its first line's head.
func TestQueueFix2SplitRowSaysSplit(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Split row")
	_, payroll := s.seedHead("Split payroll")
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(932), "status": "approved", "treatment": "budget", "type": "statutory",
		"statutory_category": "epf", "statutory_period": "2026-11",
		"project_id": projectOf(t, s, headID), "head_id": headID, "amount": 684000,
		"purpose": "EPF", "short_title": "EPF", "vendor_payee": "EPFO",
		"requester_id": s.accountsR3Raiser(), "manager_id": s.accountsR3Approver(),
		"approved_amount": 684000, "approved_by": s.accountsR3Approver(), "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	for i, sp := range []struct{ head, amount int64 }{{headID, 400000}, {payroll, 284000}} {
		if _, err := s.st.DB().Exec(`INSERT INTO request_splits(request_id,project_id,head_id,amount,sort_order) VALUES(?,?,?,?,?)`,
			id, projectOf(t, s, sp.head), sp.head, sp.amount, i); err != nil {
			t.Fatal(err)
		}
	}
	_ = admin
	s.loginAdmin()
	body := s.get("/accounts-queue?tab=approved&q=Split+payroll")
	mustContain(t, "queue searched by the second line's head", body, requestNumber(932), "Split across 2 heads")
}

// br1-U6: accepting a cancellation clears the reservation, and the accountant
// who held it is still the one told, not every accountant.
func TestQueueFix2AcceptedCancellationTellsThePreviousHolder(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Cancel holder")
	requester := s.seedRequester("cxl@example.test", "Cancel Requester", "CancelPass1234")
	holder := s.seedColleague("holder@example.test", "Hari Holder", "HolderPass1234")
	bystander := s.seedColleague("bystander@example.test", "Bina Bystander", "BystandPass123")
	id := s.seedApprovedRequest(933, requester.ID, admin.ID, headID, 220000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP WHERE id=?`, holder.ID, id); err != nil {
		t.Fatal(err)
	}
	s.login("cxl@example.test", "CancelPass1234")
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/cancel-request", id), url.Values{"reason": {"Order withdrawn"}}), http.StatusSeeOther)
	s.loginAdmin()
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/cancellation", id),
		url.Values{"decision": {"accept"}, "note": {"Agreed"}}), http.StatusSeeOther)
	req, err := s.st.Request(s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "cancelled" || req.ProcessingBy != nil {
		t.Fatalf("after accepting: status %s, holder %v; want cancelled, none", req.Status, req.ProcessingBy)
	}
	if !hasEvent(notificationTitles(t, s, holder.ID), notify.EventCancellationAccepted) {
		t.Error("the accountant who held the request was not told the cancellation was accepted")
	}
	if hasEvent(notificationTitles(t, s, bystander.ID), notify.EventCancellationAccepted) {
		t.Error("an accountant who never held the request was told the cancellation was accepted")
	}
}
