package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// USR-06: cancelling outright, and deciding a requested cancellation, after
// the request already moved on show the request as it stands now.
func TestR1ListStaleCancellationsShowTheRequestAsItStandsNow(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("USR06 cancel")
	kiran := s.seedRequester("usr06c@example.test", "Kiran Rao", "KiranPass12345")
	s.loginAdmin()
	screen := func(id int64) string {
		return requestRevisionFromPage(t, s.get(fmt.Sprintf("/requests/%d/cancellation", id)))
	}

	// Cancel outright, after the requester's cancellation was accepted in
	// another tab.
	outright := s.seedApprovedRequest(7101, kiran.ID, admin.ID, headID, 10000)
	seen := screen(outright)
	if err := s.st.RequestCancellation(s.ctx, kiran, outright, "Order dropped"); err != nil {
		t.Fatal(err)
	}
	if err := s.st.DecideCancellation(s.ctx, admin, outright, true, ""); err != nil {
		t.Fatal(err)
	}
	resp := s.postForm(fmt.Sprintf("/requests/%d/cancel", outright), url.Values{"reason": {"No longer needed"}, "revision": {seen}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "cancel outright after cancellation", html.UnescapeString(responseBody(t, resp)), requestNumber(7101),
		"This request was already cancelled, so nothing was saved", "This is the request as it stands now.")

	// Declining a requested cancellation that was already accepted.
	asked := s.seedApprovedRequest(7102, kiran.ID, admin.ID, headID, 10000)
	if err := s.st.RequestCancellation(s.ctx, kiran, asked, "Order dropped"); err != nil {
		t.Fatal(err)
	}
	seen = screen(asked)
	if err := s.st.DecideCancellation(s.ctx, admin, asked, true, ""); err != nil {
		t.Fatal(err)
	}
	resp = s.postForm(fmt.Sprintf("/requests/%d/cancellation", asked), url.Values{"decision": {"decline"}, "note": {"Still needed"}, "revision": {seen}})
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "decline after accept", html.UnescapeString(responseBody(t, resp)), requestNumber(7102),
		"This request was already cancelled, so nothing was saved", "This is the request as it stands now.")
	if got, _ := s.st.Request(s.ctx, asked); got.Status != "cancelled" {
		t.Fatalf("the stale decline changed the status to %q", got.Status)
	}
}

// An approved amount that cannot be read is the approver's typing mistake,
// not the store's refusal: even on a request that moved on, the answer is
// the plain amount message, not "so nothing was saved (…)".
func TestR1ListUnreadableAmountOnAMovedOnRequestKeepsTheAmountMessage(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("USR06 amount")
	kiran := s.seedRequester("usr06a@example.test", "Kiran Rao", "KiranPass12345")
	s.loginAdmin()
	id := s.seedPendingRequest(7201, kiran.ID, admin.ID, headID, 10000)
	seen := requestRevisionFromPage(t, s.get(fmt.Sprintf("/requests/%d", id)))
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reject", id), url.Values{"reason": {"Duplicate"}, "revision": {seen}}), http.StatusSeeOther)
	resp := s.postForm(fmt.Sprintf("/requests/%d/approve", id), url.Values{"approved_amount": {"abc"}, "revision": {seen}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "unreadable amount", body, "Enter the amount you are approving: invalid amount.")
	if strings.Contains(body, "so nothing was saved") {
		t.Error("an unreadable amount is reported as the store's refusal")
	}
}

// The /requests pager says Previous / Next, as the approvals pager does: the
// list is in waiting order, not newest first.
func TestR1ListRequestsPagerSaysPreviousAndNext(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Pager words")
	for i := range 201 {
		s.seedPendingRequest(7300+i, admin.ID, admin.ID, headID, 1000)
	}
	s.loginAdmin()
	first := s.get("/requests?bucket=all")
	mustContain(t, "requests page 1", first, "Next →")
	second := s.get("/requests?bucket=all&offset=200")
	mustContain(t, "requests page 2", second, "← Previous")
	for _, page := range []string{first, second} {
		if strings.Contains(page, "Newer") || strings.Contains(page, "Older →") {
			t.Error("the /requests pager still says Newer / Older")
		}
	}
}
