package app

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"fervidbudget/internal/store"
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
	// A deactivated requester is marked here too, as on the request cards.
	rakesh := s.seedRequester("rakesh@example.test", "Rakesh Iyer", "RakeshPass1234")
	gone := s.seedPendingRequest(222, rakesh.ID, admin.ID, headID, 52000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET vendor_id=? WHERE id=?`, vendorID, gone); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, rakesh.ID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := s.get(fmt.Sprintf("/vendors/%d/requests", vendorID))
	if !strings.Contains(body, "<th>Requester</th>") || !strings.Contains(body, `data-label="Requester">Sneha Pillai</td>`) {
		t.Errorf("vendor requests tab has no Requester column with the name:\n%s", firstLines(body))
	}
	if !strings.Contains(body, `data-label="Requester">Rakesh Iyer <span class="who-tag">inactive</span></td>`) {
		t.Errorf("vendor requests tab does not mark a deactivated requester inactive:\n%s", body)
	}
}

// Screen readers hear "Raised by" before the name: the initials circle is
// hidden from them, and a bare name in a list row says nothing about its role.
func TestRequesterNameIsLabelledForScreenReaders(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("CR02 sr")
	tauseef := s.seedRequester("tauseef@example.test", "Tauseef Alam", "TauseefPass123")
	theirs := s.seedPendingRequest(231, tauseef.ID, admin.ID, headID, 125000)
	mine := s.seedPendingRequest(232, admin.ID, tauseef.ID, headID, 62000)
	s.loginAdmin()
	all := s.get("/requests?bucket=all")
	mustContain(t, "another's card", cardFor(t, all, theirs), `<span class="sr-only">Raised by </span><b>Tauseef Alam</b>`)
	mustContain(t, "own card", cardFor(t, all, mine), `<span class="sr-only">Raised by </span><b>You</b>`)
}

// The duplicate warning on the request form uses its own card markup, and
// must still say who raised the request it warns about.
func TestDuplicateWarningNamesTheRequester(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("CR02 dup")
	mgrID := seedSecondApprover(t, s)
	vendorID := s.seedVendor(store.VendorInput{Name: "Sundaram Electricals Pvt Ltd", VendorType: "company", Status: "active"})
	tauseef := s.seedRequester("tauseef@example.test", "Tauseef Alam", "TauseefPass123")
	if _, err := s.st.CreateRequest(s.ctx, tauseef, store.RequestInput{Treatment: "budget",
		Type: "vendor_invoice", ShortTitle: "June switchgear", ProjectID: 1, HeadID: headID,
		Amount: 10000000, Purpose: "panels", ManagerID: mgrID, VendorID: vendorID,
		InvoiceNo: "SE/26-27/1102", InvoiceDate: "2026-06-28"}); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	body := responseBody(t, s.postFormHX("/requests/duplicate-check", url.Values{
		"type": {"vendor_invoice"}, "vendor_id": {strconvFormat(vendorID)},
		"amount": {"1,00,000.00"}, "invoice_no": {"SE/26-27/1184"}}))
	mustContain(t, "duplicate warning", body, "June switchgear", `class="who"`,
		`<span class="who-i" aria-hidden="true">TA</span><span class="sr-only">Raised by </span><b>Tauseef Alam</b>`)
}

// The approval-to-record card on /approvals is drawn by verbal_record_card,
// not request_card, and names the requester the same way.
func TestVerbalRecordCardNamesTheRequester(t *testing.T) {
	s := newAppTestServer(t)
	verbalRecordFixture(t, s, 241, "2026-11-18")
	s.login("kavita@example.test", "ApproverPass123")
	mustContain(t, "approvals page", s.get("/approvals"), "Record your approval.", `class="who"`,
		`<span class="who-i" aria-hidden="true">AM</span><span class="sr-only">Raised by </span><b>Arun Mehta</b>`)
}

// The search hints say a requester's name finds their requests; it must.
func TestApprovalsAndAccountsQueueSearchByRequesterName(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("CR02 search")
	tauseef := s.seedRequester("tauseef@example.test", "Tauseef Alam", "TauseefPass123")
	sneha := s.seedRequester("sneha@example.test", "Sneha Pillai", "SnehaPass12345")
	pendingT := s.seedPendingRequest(251, tauseef.ID, admin.ID, headID, 10000)
	pendingS := s.seedPendingRequest(252, sneha.ID, admin.ID, headID, 20000)
	approvedT := s.seedApprovedRequest(253, tauseef.ID, admin.ID, headID, 30000)
	approvedS := s.seedApprovedRequest(254, sneha.ID, admin.ID, headID, 40000)
	s.loginAdmin()
	for _, tc := range []struct {
		path      string
		want, not int64
	}{
		{"/approvals?q=tauseef", pendingT, pendingS},
		{"/approvals?q=Sneha+Pillai", pendingS, pendingT},
		{"/accounts-queue?q=tauseef", approvedT, approvedS},
		{"/accounts-queue?q=Sneha+Pillai", approvedS, approvedT},
	} {
		body := s.get(tc.path)
		mustContain(t, tc.path, body, fmt.Sprintf(`href="/requests/%d"`, tc.want))
		mustNotContain(t, tc.path, body, fmt.Sprintf(`href="/requests/%d"`, tc.not))
	}
}
