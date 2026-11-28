package app

import (
	"encoding/csv"
	"net/http"
	"strings"
	"testing"
	"time"
)

// INT-07 (R1-6): every CSV export starts with a UTF-8 byte-order mark, so a
// spreadsheet opens ₹ and non-Latin names correctly. Every route that answers
// text/csv goes through sendCSV; each one is fetched here.
func TestR1ListEveryCSVExportStartsWithABOM(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("BOM CSV")
	s.loginAdmin()
	s.settleOneRequest(981, headID, 150000, "1,500.00", "settled", "2026-04-15")
	for _, path := range []string{
		"/export.csv?month=2026-04",
		"/reports/ytd.csv?from=2026-04&to=2026-04",
		"/reports/statutory.csv?from=2026-04&to=2026-04",
		"/reports/statutory/comparison.csv?from=2026-04&to=2026-04",
		"/recoverables/list.csv",
		"/requests/export.csv?bucket=all",
	} {
		resp := s.request(http.MethodGet, path, nil, "")
		requireStatus(t, resp, http.StatusOK)
		body := responseBody(t, resp)
		if !strings.HasPrefix(body, "\uFEFF") {
			t.Errorf("%s does not start with a UTF-8 BOM: %q", path, body[:min(len(body), 20)])
			continue
		}
		// Positive control: past the BOM it is still a CSV with a header.
		records, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\uFEFF"))).ReadAll()
		if err != nil || len(records) == 0 || strings.HasPrefix(records[0][0], "\uFEFF") {
			t.Errorf("%s is not a clean CSV after the BOM: %v", path, err)
		}
	}
}

// DAT-05 (R1-6): the requests CSV "Created" day is the local calendar day. A
// request created at 00:30 IST on 1 January is 31 December in UTC.
func TestR1ListRequestsCSVCreatedIsTheLocalDay(t *testing.T) {
	saved := time.Local
	time.Local = time.FixedZone("IST", 5*60*60+30*60)
	t.Cleanup(func() { time.Local = saved })
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Local CSV")
	newYear := s.seedPendingRequest(991, admin.ID, admin.ID, headID, 1000)
	midday := s.seedPendingRequest(992, admin.ID, admin.ID, headID, 2000)
	for id, at := range map[int64]string{newYear: "2025-12-31 19:00:00", midday: "2026-03-10 06:30:00"} {
		if _, err := s.st.DB().Exec(`UPDATE payment_requests SET created_at=? WHERE id=?`, at, id); err != nil {
			t.Fatal(err)
		}
	}
	s.loginAdmin()
	records, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(s.get("/requests/export.csv?bucket=all"), "\uFEFF"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	created := map[string]string{}
	col := -1
	for i, h := range records[0] {
		if h == "Created" {
			col = i
		}
	}
	for _, rec := range records[1:] {
		created[rec[0]] = rec[col]
	}
	if got := created[requestNumber(991)]; got != "2026-01-01" {
		t.Errorf("request created 00:30 IST on 1 January exports Created = %q, want 2026-01-01", got)
	}
	// Positive control: a midday request is the same day in both zones.
	if got := created[requestNumber(992)]; got != "2026-03-10" {
		t.Errorf("midday request exports Created = %q, want 2026-03-10", got)
	}
}
