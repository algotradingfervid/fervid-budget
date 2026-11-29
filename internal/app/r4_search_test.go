package app

import (
	"fmt"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// r4SearchBulk plants n requests titled title, numbered PR-2026-<first> on, in
// status, raised by requesterID for managerID, in one statement.
func r4SearchBulk(t *testing.T, s *appTestServer, n, first int, status, title string, requesterID, managerID, headID int64) {
	t.Helper()
	_, err := s.st.DB().Exec(`WITH RECURSIVE seq(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM seq WHERE i<?-1)
INSERT INTO payment_requests(number,status,treatment,type,project_id,head_id,amount,purpose,short_title,expense_date,vendor_payee,requester_id,manager_id,submitted_at)
SELECT printf('PR-2026-%06d', ?+i), ?, 'budget', 'reimbursement', ?, ?, 1000, 'Site visit', ?, '2026-07-01', 'Payee', ?, ?, CURRENT_TIMESTAMP FROM seq`,
		n, first, status, projectOf(t, s, headID), headID, title, requesterID, managerID)
	if err != nil {
		t.Fatal(err)
	}
}

// R4-9 (QUA-07): the /requests header keeps the total on the last page, and
// a stale offset shows the last page instead of an empty one.
func TestR4SearchRequestsLastPageKeepsItsTotal(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("QUA07")
	requester := s.seedRequester("qua07@example.test", "Kiran Rao", "KiranPass12345")
	r4SearchBulk(t, s, 215, 7000, "pending", "Site visit", requester.ID, admin.ID, headID)
	s.loginAdmin()

	first := s.get("/requests?scope=all&bucket=all")
	mustContain(t, "first page", first, "200 of 215 shown", "Showing 1–200 of 215")
	for _, offset := range []int{200, 900} {
		body := s.get(fmt.Sprintf("/requests?scope=all&bucket=all&offset=%d", offset))
		mustContain(t, fmt.Sprintf("offset %d", offset), body, "15 of 215 shown", "Showing 201–215 of 215",
			`offset=0">← Previous`)
		if strings.Contains(body, "0 shown") || strings.Contains(body, "No requests match") {
			t.Errorf("offset %d shows an empty page", offset)
		}
	}
}

// R4-8 (PERF-01): a search's counts stop past store.SearchCountCap and the
// screen says "1,000+"; an unsearched list keeps its exact counts.
func TestR4SearchCappedCountsReadOneThousandPlus(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("PERF01")
	requester := s.seedRequester("perf01@example.test", "Kiran Rao", "KiranPass12345")
	r4SearchBulk(t, s, store.SearchCountCap+10, 8000, "completed", "Cement invoice", requester.ID, admin.ID, headID)
	r4SearchBulk(t, s, 3, 9500, "pending", "Cement invoice", requester.ID, admin.ID, headID)
	s.loginAdmin()

	body := s.get("/requests?scope=all&bucket=all&q=invoice")
	mustContain(t, "capped search", body, `All <span class="n">1,000&#43;</span>`, `Open <span class="n">3</span>`,
		"200 of 1,000&#43; shown", "Showing 1–200 of 1,000&#43;", "Next →")
	// Positive control: without a search the counts are exact.
	body = s.get("/requests?scope=all&bucket=all")
	mustContain(t, "unsearched", body, fmt.Sprintf(`All <span class="n">%d</span>`, store.SearchCountCap+13),
		fmt.Sprintf("200 of %d shown", store.SearchCountCap+13))
	if strings.Contains(body, "1,000&#43;") {
		t.Errorf("an unsearched list shows a capped count")
	}
}

func TestR4SearchCountText(t *testing.T) {
	for _, c := range []struct {
		query string
		n     int
		want  string
	}{
		{"invoice", store.SearchCountCap + 1, "1,000+"},
		{"invoice", store.SearchCountCap, "1000"},
		{"", store.SearchCountCap + 1, "1001"},
		{"  ", 5000, "5000"},
	} {
		if got := searchCount(c.query, c.n); got != c.want {
			t.Errorf("searchCount(%q, %d) = %q, want %q", c.query, c.n, got, c.want)
		}
	}
}

// R4-9 (INT-01): the Approvals export holds the rows of the tab it was
// offered on: routed to the reader, in that tab's statuses, with the search.
func TestR4SearchApprovalsExportFollowsItsTab(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("INT01")
	requester := s.seedRequester("int01@example.test", "Rita Iyer", "RitaPass123456")
	other := s.seedRequester("int01b@example.test", "Omar Khan", "OmarPass123456")
	s.seedPendingRequest(9101, requester.ID, admin.ID, headID, 1000)
	s.seedPendingRequest(9102, admin.ID, other.ID, headID, 2000)
	rejected := s.seedPendingRequest(9103, requester.ID, admin.ID, headID, 3000)
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET status='rejected', decision_reason='no' WHERE id=?`, rejected); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()

	page := s.get("/approvals?bucket=decided&q=PR-2026")
	mustContain(t, "decided tab", page, `href="/requests/export.csv?approvals=decided&amp;q=PR-2026"`)

	for _, c := range []struct {
		path      string
		want, not []string
	}{
		{"/requests/export.csv?approvals=to-approve", []string{requestNumber(9101)}, []string{requestNumber(9102), requestNumber(9103)}},
		{"/requests/export.csv?approvals=decided", []string{requestNumber(9103)}, []string{requestNumber(9101), requestNumber(9102)}},
		{"/requests/export.csv?approvals=decided&q=nothing-like-this", nil, []string{requestNumber(9101), requestNumber(9102), requestNumber(9103)}},
		// An unknown tab is the first, as on /approvals.
		{"/requests/export.csv?approvals=no-such-tab", []string{requestNumber(9101)}, []string{requestNumber(9102), requestNumber(9103)}},
		{"/requests/export.csv?approvals=", []string{requestNumber(9101)}, []string{requestNumber(9102), requestNumber(9103)}},
		// Positive control: the /requests export still holds the whole list.
		{"/requests/export.csv?scope=all&bucket=all", []string{requestNumber(9101), requestNumber(9102), requestNumber(9103)}, nil},
	} {
		csv := s.get(c.path)
		if !strings.HasPrefix(csv, "\ufeffNumber,") {
			t.Fatalf("%s is not the request CSV:\n%s", c.path, csv)
		}
		for _, n := range c.want {
			if !strings.Contains(csv, n) {
				t.Errorf("%s lacks %s:\n%s", c.path, n, csv)
			}
		}
		for _, n := range c.not {
			if strings.Contains(csv, n) {
				t.Errorf("%s holds %s, which its tab does not list:\n%s", c.path, n, csv)
			}
		}
	}
}
