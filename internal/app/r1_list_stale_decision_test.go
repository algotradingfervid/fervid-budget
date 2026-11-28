package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// USR-06: a decision posted after the request moved on (decided in another
// tab, withdrawn by the requester) shows the request as it stands now, with a
// message naming what happened, instead of a bare error page.
func TestR1ListStaleDecisionShowsTheRequestAsItStandsNow(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("USR06")
	kiran := s.seedRequester("usr06@example.test", "Kiran Rao", "KiranPass12345")
	s.loginAdmin()
	screen := func(id int64) string {
		return requestRevisionFromPage(t, s.get(fmt.Sprintf("/requests/%d", id)))
	}
	// Decided in another tab: the approver rejected it, then presses Approve
	// on the page they opened earlier.
	decided := s.seedPendingRequest(7001, kiran.ID, admin.ID, headID, 10000)
	seen := screen(decided)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reject", decided), url.Values{"reason": {"Duplicate"}, "revision": {seen}}), http.StatusSeeOther)
	resp := s.postForm(fmt.Sprintf("/requests/%d/approve", decided), url.Values{"approved_amount": {"100.00"}, "revision": {seen}})
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "approve after reject", body, requestNumber(7001),
		"This request was already rejected by you, so nothing was saved (a rejected request cannot be approved). This is the request as it stands now.")
	if !strings.Contains(body, `<div class="alert error" role="alert"`) || !strings.Contains(body, "Duplicate") {
		t.Error("the message is not in the page's alert, or the page does not show the request's decision")
	}
	if got, err := s.st.Request(s.ctx, decided); err != nil || got.Status != "rejected" || got.ApprovedBy != nil {
		t.Fatalf("the stale approve changed the request: status %q, approved_by %v, %v", got.Status, got.ApprovedBy, err)
	}

	// Withdrawn by the requester while the approver had it open.
	withdrawn := s.seedPendingRequest(7002, kiran.ID, admin.ID, headID, 10000)
	seen = screen(withdrawn)
	if err := s.st.WithdrawRequest(s.ctx, kiran, withdrawn); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ verb, field string }{{"reject", "reason"}, {"return", "comment"}} {
		resp := s.postForm(fmt.Sprintf("/requests/%d/%s", withdrawn, c.verb), url.Values{c.field: {"Late"}, "revision": {seen}})
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, c.verb+" after withdraw", html.UnescapeString(responseBody(t, resp)), requestNumber(7002),
			"This request was withdrawn by Kiran Rao, so nothing was saved", "This is the request as it stands now.")
	}

	// Positive control: a decision on the request as it stands goes through.
	fresh := s.seedPendingRequest(7003, kiran.ID, admin.ID, headID, 10000)
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/reject", fresh), url.Values{"reason": {"No budget"}, "revision": {screen(fresh)}}), http.StatusSeeOther)
}
