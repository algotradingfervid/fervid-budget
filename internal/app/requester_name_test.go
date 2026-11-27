package app

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// CR-02: every list of requests names who raised each one, in the same name
// block (initials circle + name) whatever the status, and "You" for the
// viewer's own requests.

// cardFor returns the request card (or dashboard row) linking to request id.
func cardFor(t *testing.T, body string, id int64) string {
	t.Helper()
	re := regexp.MustCompile(fmt.Sprintf(`(?s)<a [^>]*href="/requests/%d"[^>]*>.*?</a>`, id))
	m := re.FindString(body)
	if m == "" {
		t.Fatalf("no card links to request %d", id)
	}
	return m
}

func TestRequestCardsNameTheRequester(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("CR02")
	tauseef := s.seedRequester("tauseef@example.test", "Tauseef Alam", "TauseefPass123")
	theirs := s.seedPendingRequest(201, tauseef.ID, admin.ID, headID, 125000)
	mine := s.seedPendingRequest(202, admin.ID, tauseef.ID, headID, 62000)
	// The same block on a closed status, not only on pending.
	closed := s.seedPendingRequest(203, tauseef.ID, admin.ID, headID, 34000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='rejected', decision_reason='no' WHERE id=?`, closed); err != nil {
		t.Fatal(err)
	}

	s.loginAdmin()
	all := s.get("/requests?bucket=all")
	for _, id := range []int64{theirs, closed} {
		card := cardFor(t, all, id)
		for _, want := range []string{`class="who"`, `<span class="who-i" aria-hidden="true">TA</span>`, `Tauseef Alam`} {
			if !strings.Contains(card, want) {
				t.Errorf("All requests card %d lacks %q:\n%s", id, want, card)
			}
		}
	}
	own := cardFor(t, all, mine)
	if !strings.Contains(own, `class="who is-you"`) || !strings.Contains(own, `>You<`) {
		t.Errorf("the viewer's own request should say You:\n%s", own)
	}
	// (The footer may still name Tauseef: he is the approver it waits on.)
	if strings.Contains(own, `aria-hidden="true">TA<`) {
		t.Errorf("own card shows someone else's initials:\n%s", own)
	}

	// Approvals and the dashboard use the same block.
	if card := cardFor(t, s.get("/approvals"), theirs); !strings.Contains(card, "Tauseef Alam") || !strings.Contains(card, `class="who"`) {
		t.Errorf("Approvals card lacks the requester:\n%s", card)
	}
	if row := cardFor(t, s.get("/"), theirs); !strings.Contains(row, "Tauseef Alam") || !strings.Contains(row, `class="who"`) {
		t.Errorf("dashboard row lacks the requester:\n%s", row)
	}

	// The search box says it searches by requester.
	if !strings.Contains(all, `placeholder="Number, payee, requester, invoice, purpose…"`) {
		t.Error("the requests search hint does not mention the requester")
	}
}

func TestADeactivatedRequesterIsMarkedInactive(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("CR02 inactive")
	rakesh := s.seedRequester("rakesh@example.test", "Rakesh Iyer", "RakeshPass1234")
	id := s.seedPendingRequest(211, rakesh.ID, admin.ID, headID, 200000)
	if _, err := s.st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, rakesh.ID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	card := cardFor(t, s.get("/requests?bucket=all"), id)
	if !strings.Contains(card, `class="who is-inactive"`) || !strings.Contains(card, "Rakesh Iyer") || !strings.Contains(card, ">inactive<") {
		t.Errorf("a deactivated requester is not marked inactive:\n%s", card)
	}
}

func TestVendorRequestsTabHasARequesterColumn(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("CR02 vendor")
	sneha := s.seedRequester("sneha@example.test", "Sneha Pillai", "SnehaPass12345")
	id := s.seedPendingRequest(221, sneha.ID, admin.ID, headID, 48000)
	res, err := s.st.DB().Exec(`INSERT INTO vendors(name,status) VALUES('Blue Dart','active')`)
	if err != nil {
		t.Fatal(err)
	}
	vendorID, _ := res.LastInsertId()
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET vendor_id=? WHERE id=?`, vendorID, id); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := s.get(fmt.Sprintf("/vendors/%d/requests", vendorID))
	if !strings.Contains(body, "<th>Requester</th>") || !strings.Contains(body, `data-label="Requester">Sneha Pillai</td>`) {
		t.Errorf("vendor requests tab has no Requester column with the name:\n%s", firstLines(body))
	}
}
