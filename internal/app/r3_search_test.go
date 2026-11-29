package app

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// R3 QUA-06: the server's reading of a deduction amount, the table the live
// net in fervid-app.js is held to by tests/e2e/r3-search-deduction-parse.spec.ts.
// A refused amount counts for nothing in the summary (the net with JavaScript
// off) and refuses the approval.
func TestSearchDeductionParseMatchesServer(t *testing.T) {
	const gross = 10_000_000 // ₹1,00,000.00
	refused := []string{"0x10", "Infinity", "1.005", "2,0,0,0", "1 000", "−5", "0", "abc", "\ufeff5", "5\ufeff", "₹\ufeff5", "₹₹5", "1000000000.01", "1e10"}
	accepted := map[string]int64{"2,000": 200_000, "₹2,000.50": 200_050, "1e3": 100_000, "12,345": 1_234_500, "-5": -500, "\u00855": 500, "5\u0085": 500, "\u00a02,000\u00a0": 200_000, "-\u00855": -500, "1000000000": 100_000_000_000}
	for _, typed := range refused {
		lines := []ReviewDeductionLine{{Kind: "tds", Section: "194C", Amount: typed}}
		if _, net := deductionSummary(gross, lines); net != gross {
			t.Errorf("%q: summary net = %d; want the gross %d", typed, net, gross)
		}
		if _, err := lineDeductions(lines); !errors.Is(err, store.ErrValidation) {
			t.Errorf("%q: lineDeductions error = %v; want a refusal", typed, err)
		}
	}
	for typed, paise := range accepted {
		lines := []ReviewDeductionLine{{Kind: "tds", Section: "194C", Amount: typed}}
		if _, net := deductionSummary(gross, lines); net != gross-paise {
			t.Errorf("%q: summary net = %d; want %d", typed, net, gross-paise)
		}
		if ds, err := lineDeductions(lines); err != nil || len(ds) != 1 || ds[0].Amount != paise {
			t.Errorf("%q: lineDeductions = %+v, %v; want %d paise", typed, ds, err, paise)
		}
	}
}

// R3 QUA-05: a payee typed as the pages display it finds the row on the
// request list, the Accounts queue and the ledger.
func TestSearchPagesFindNameTypedAsDisplayed(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("U")
	req := s.seedRequester("req@example.test", "Riya Requester", "RequesterPass123")
	id := s.seedApprovedRequest(1, req.ID, admin.ID, headID, 500000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET vendor_payee='Émile Traders', short_title='Émile rent' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.CreatePayment(s.ctx, admin, store.PaymentInput{HeadID: headID, PaidOn: time.Now().Format("2006-01-02"), Amount: 100, VendorPayee: "Émile Traders", PaymentMode: "cash", ReferenceNo: "R1"}); err != nil {
		t.Fatal(err)
	}
	var number string
	if err := s.st.DB().QueryRow(`SELECT number FROM payment_requests WHERE id=?`, id).Scan(&number); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	// The request lists show the number; the ledger shows the payee. The
	// searches never contain the marker, so the search box echoing them back
	// cannot pass the test.
	pages := []struct{ path, marker string }{
		{"/requests?bucket=all&q=", number},
		{"/accounts-queue?tab=approved&q=", number},
		{"/payments?month=" + time.Now().Format("2006-01") + "&q=", "Émile Traders"},
	}
	for _, p := range pages {
		for _, q := range []string{"%C3%89mile", "%C3%89mile%20T", "mile"} { // "Émile", "Émile T", "mile"
			if body := s.get(p.path + q); !strings.Contains(body, p.marker) {
				t.Errorf("%s%s does not find the row", p.path, q)
			}
		}
		// The other side: an unrelated name finds nothing.
		if body := s.get(p.path + "Zygmunt"); strings.Contains(body, p.marker) {
			t.Errorf("%sZygmunt finds the Émile row", p.path)
		}
	}
}

// A search holding a NUL, which FTS5 refuses, is searched by LIKE alone and
// the list answers 200, not 500.
func TestSearchNulInSearchIsNotAnError(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("N")
	s.seedApprovedRequest(1, admin.ID, admin.ID, headID, 500000)
	s.loginAdmin()
	for _, q := range []string{"a%00bc", "%00%00%00", "rent%00", "Office"} {
		res := s.request(http.MethodGet, "/requests?bucket=all&q="+q, nil, "")
		body := responseBody(t, res)
		if res.StatusCode != http.StatusOK {
			t.Errorf("q=%s answers %d: %.200s", q, res.StatusCode, body)
		}
	}
}

// R3 QUA-04: the Accounts queue's amount search matches the amount the row
// shows (what is left of the approved amount), not the amount asked.
func TestSearchQueuePageAmountIsTheShownFigure(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Q")
	req := s.seedRequester("req@example.test", "Riya Requester", "RequesterPass123")
	id := s.seedApprovedRequest(1, req.ID, admin.ID, headID, 1_000_000) // ₹10,000 asked
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET approved_amount=700000 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	var number string
	if err := s.st.DB().QueryRow(`SELECT number FROM payment_requests WHERE id=?`, id).Scan(&number); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	if all := s.get("/accounts-queue?tab=approved"); !strings.Contains(all, "₹7,000.00") {
		t.Fatal("the row does not show ₹7,000.00")
	}
	for q, want := range map[string]bool{"7,000": true, "7000": true, "%E2%82%B97,000.00": true, "10,000": false} {
		if got := strings.Contains(s.get("/accounts-queue?tab=approved&q="+q), number); got != want {
			t.Errorf("search %q finds %s: %v; want %v", q, number, got, want)
		}
	}
}
