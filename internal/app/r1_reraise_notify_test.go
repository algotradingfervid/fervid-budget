package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/notify"
)

// R1-7: a second "Raise it again" (a double-click, a second tab) lands on the
// request the first one made, and the approver is told about it once.
func TestReraiseTwiceNotifiesTheApproverOnce(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Reraise once")
	requester := s.seedRequester("twice@example.test", "Twice Requester", "TwicePass12345")
	rejected := s.seedPendingRequest(911, requester.ID, admin.ID, headID, 130000)
	s.loginAdmin()
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/reject", rejected),
		url.Values{"reason": {"Wrong head"}}), http.StatusSeeOther)

	s.login("twice@example.test", "TwicePass12345")
	first := s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{})
	requireStatus(t, first, http.StatusSeeOther)
	second := s.postForm(fmt.Sprintf("/requests/%d/reraise", rejected), url.Values{})
	requireStatus(t, second, http.StatusSeeOther)
	if a, b := first.Header.Get("Location"), second.Header.Get("Location"); a != b {
		t.Fatalf("second re-raise went to %q, want the first one's %q", b, a)
	}

	var n int
	for _, entry := range notificationTitles(t, s, admin.ID) {
		if strings.HasPrefix(entry, notify.EventRequestReraised+"|") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("approver got %d %q notifications, want 1", n, notify.EventRequestReraised)
	}
}
