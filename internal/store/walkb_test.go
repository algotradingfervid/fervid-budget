package store

import (
	"slices"
	"strings"
	"testing"
)

// Final walk fixes, builder B (F5, F6).

// walkBSearch is the ids and total of a request search by viewer in scope.
func walkBSearch(t *testing.T, s *Store, scope string, viewer int64, q string) ([]int64, int) {
	t.Helper()
	page, err := s.ListRequestsPage(t.Context(), RequestPageOptions{RequestListOptions: RequestListOptions{Scope: scope, ViewerID: viewer, Query: q, Bucket: "all"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, r := range page.Requests {
		got = append(got, r.ID)
	}
	slices.Sort(got)
	return got, page.Total
}

// F6: "Project / Head" as rows print it finds the rows on that project and
// head, a split by any of its lines, through request_search (whole company)
// and LIKE alone (own scope) alike; every word must match; the ledger agrees.
func TestWalkBSearchEveryWordMatchesSomeField(t *testing.T) {
	s := newTestStore(t)
	f := newSplitFixture(t, s) // Site A / Salaries, Headquarters / Staff costs
	plain := insertRequestRow(t, s, requestRow{
		"number": "PR-2026-000001", "status": "pending", "treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, f.headA), "head_id": f.headA, "amount": 1000, "purpose": "Bill",
		"vendor_payee": "Someone", "requester_id": f.req.ID, "manager_id": f.mgrID, "submitted_at": sqlNow,
		"invoice_no": "SE/2026/0412", "invoice_key": InvoiceKey("SE/2026/0412"),
	})
	split := seedStatutoryRequest(t, s, f, 2, "epf", 10000, f.line(t, s, f.headA, 6000), f.line(t, s, f.headB, 4000))
	payID, err := payStatutory(t, s, f, split, 10000, "settled")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		q    string
		want []int64
	}{
		{"Site A / Salaries", []int64{plain, split}},
		{"Headquarters / Staff costs", []int64{split}},
		{"Site A / Staff costs", []int64{split}}, // one line each, both on the split
		{"Salaries / Nowhere", nil},
		{"Salaries", []int64{plain, split}}, // one word, as before
		{"SE 20260412", []int64{plain}},     // the whole search's invoice key
	} {
		for _, scope := range []string{ScopeAll, ScopeOwn} {
			viewer := f.acc.ID
			if scope == ScopeOwn {
				viewer = f.req.ID
			}
			got, total := walkBSearch(t, s, scope, viewer, tc.q)
			if !slices.Equal(got, tc.want) || total != len(tc.want) {
				t.Errorf("request search %q (%s) = %v total %d, want %v", tc.q, scope, got, total, tc.want)
			}
		}
	}
	for _, tc := range []struct {
		q    string
		want []int64
	}{{"Headquarters / Staff costs", []int64{payID}}, {"Headquarters / Nowhere", nil}} {
		page, err := s.ListPaymentsPage(t.Context(), PaymentListOptions{Month: "2026-06", Status: "all", Query: tc.q, Scope: ScopeAll, RequestScope: ScopeAll, ViewerID: f.acc.ID})
		if err != nil {
			t.Fatal(err)
		}
		if got := lfpayeeIDs(page.Payments); !slices.Equal(got, tc.want) || page.Total != len(tc.want) {
			t.Errorf("ledger %q = %v total %d, want %v", tc.q, got, page.Total, tc.want)
		}
	}
}

// F6: the splitter.
func TestWalkBSearchWords(t *testing.T) {
	for q, want := range map[string][]string{
		"":                {},
		"  Travel ":       {"Travel"},
		"Growth / Travel": {"Growth", "Travel"},
		"Growth /":        {"Growth"},
		" / ":             {"/"},
		"a/b c":           {"a/b", "c"},
	} {
		if got := searchWords(q); !slices.Equal(got, want) && !(len(got) == 0 && len(want) == 0) {
			t.Errorf("searchWords(%q) = %q, want %q", q, got, want)
		}
	}
}

// F5: v73 rewrites the release notice only while it reads as v9 seeded it.
func TestWalkBReleaseWordingMigration(t *testing.T) {
	s := newTestStore(t)
	body := func() string {
		var b string
		if err := s.DB().QueryRow(`SELECT body_template FROM notification_settings WHERE event='reservation_released'`).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	run := func() {
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upReleaseWording(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if got := body(); got == v73OldReleaseBody || !strings.Contains(got, "{{after_release}}") {
		t.Fatalf("fresh body = %q, want the {{after_release}} wording", got)
	}
	if _, err := s.DB().Exec(`UPDATE notification_settings SET body_template=? WHERE event='reservation_released'`, v73OldReleaseBody); err != nil {
		t.Fatal(err)
	}
	run()
	if got := body(); !strings.Contains(got, "It is {{after_release}}.") {
		t.Errorf("old body after v73 = %q", got)
	}
	if _, err := s.DB().Exec(`UPDATE notification_settings SET body_template='Our own words' WHERE event='reservation_released'`); err != nil {
		t.Fatal(err)
	}
	run()
	if got := body(); got != "Our own words" {
		t.Errorf("edited body after v73 = %q, want it kept", got)
	}
	if AfterRelease("accounts_review") == AfterRelease("approved") {
		t.Error("AfterRelease says the same for both outcomes")
	}
}
