package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// Decision 14: the Accounts Manager who raised a statutory request sees it in
// the review list as another Accounts Manager's to review, the review page
// offers no decision, and a posted decision is refused with a sentence.
func TestDupesOwnStatutoryReviewScreens(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.seedRoleUser("meera@example.test", "Meera Das", amPassword, "Accounts Manager")
	id := s.insertRequest(t, map[string]any{
		"number": requestNumber(150), "status": "accounts_review", "treatment": "budget", "type": "statutory",
		"statutory_category": "tds", "statutory_period": "2026-10",
		"amount": int64(500000), "purpose": "TDS October", "short_title": "TDS for October 2026", "vendor_payee": "Income Tax Department",
		"requester_id": f.am.ID, "manager_id": f.approverID,
		"approved_amount": int64(500000), "approved_by": f.approverID, "approved_at": sqlNow, "submitted_at": sqlNow,
	})
	s.login(f.am.Email, amPassword)
	mustContain(t, "review list", s.get("/accounts-review"), "You raised it · Meera Das reviews it")
	page := s.get(fmt.Sprintf("/requests/%d/accounts-review", id))
	mustContain(t, "review page", page, "You raised this statutory request, so Meera Das reviews it.")
	mustNotContain(t, "review page", page, "data-approve-btn")
	resp := s.postForm(fmt.Sprintf("/requests/%d/accounts-approve", id), url.Values{"deductions": {"none"}, "assignee_id": {fmt.Sprint(f.acc.ID)}})
	requireStatus(t, resp, http.StatusForbidden)
	mustContain(t, "refusal", responseBody(t, resp), "You raised this statutory request, so Meera Das reviews it. Nothing was saved.")
}
