package app

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// r4PerfqSeedBigTDSMonth plants September 2026 TDS on 260 direct payments,
// one vendor each, so its drill-down has more groups and lines than the cap.
func r4PerfqSeedBigTDSMonth(t *testing.T, s *appTestServer) {
	t.Helper()
	admin, headID := s.seedHead("Big TDS")
	tx, err := s.st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range 260 {
		res, err := tx.Exec(`INSERT INTO payments(head_id,paid_on,amount,deductions_total,vendor_payee,entered_by) VALUES(?,?,?,?,?,?)`,
			headID, fmt.Sprintf("2026-09-%02d", i%28+1), int64(100000+i)*50, int64(100000+i), fmt.Sprintf("Vendor %03d", i), admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if _, err := tx.Exec(`INSERT INTO payment_deductions(payment_id,kind,section,rate,amount) VALUES(?,?,?,?,?)`, id, "tds", "194C", "2", int64(100000+i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// R4 PERF-03 (R4-9): a month with more deduction groups than the cap shows
// the largest 200 with a stated total and a CSV of every line, on the htmx
// fragment and on the full page drawn without JavaScript. The group and
// project totals still count every line.
func TestR4PerfqStatutoryDrillDownIsCappedWithCSV(t *testing.T) {
	s := newAppTestServer(t)
	r4PerfqSeedBigTDSMonth(t, s)
	s.loginAdmin()

	// Every line: 260 × ₹1,000 plus 0+1+…+259 paise = ₹2,60,336.70.
	const total = "₹2,60,336.70"
	for name, path := range map[string]string{
		"fragment":  "/reports/statutory/deductions?period=2026-09&kind=tds&from=2026-04&to=2026-11",
		"full page": "/reports/statutory?view=comparison&from=2026-04&to=2026-11&open=2026-09-tds",
	} {
		body := s.get(path)
		if n := strings.Count(body, `<td class="t-lead" data-label="Vendor">`); n != 200 {
			t.Errorf("%s draws %d groups, want 200", name, n)
		}
		mustContain(t, name, body, "Showing the 200 largest of 260 groups.",
			`href="/reports/statutory/deductions.csv?kind=tds&amp;period=2026-09">Download every line (CSV)`,
			"Vendor 259", "By project: Operations Big TDS "+total)
		mustNotContain(t, name, body, "Vendor 059")
	}

	resp := s.request(http.MethodGet, "/reports/statutory/deductions.csv?period=2026-09&kind=tds", nil, "")
	requireStatus(t, resp, http.StatusOK)
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "tds-deductions-2026-09.csv") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	lines := strings.Split(strings.TrimSpace(responseBody(t, resp)), "\n")
	if len(lines) != 261 || lines[0] != "\uFEFFPaid on,Vendor,Section,Rate (%),Project,Request,Payment,Deducted" {
		t.Fatalf("CSV has %d lines, header %q; want 261 and the header", len(lines), lines[0])
	}
	if !strings.Contains(strings.Join(lines, "\n"), ",Vendor 059,194C,2,Operations Big TDS,,") {
		t.Fatal("the CSV leaves out a line the screen caps")
	}
	var audits int
	if err := s.st.DB().QueryRowContext(s.ctx, `SELECT COUNT(*) FROM audit_log WHERE action='export' AND summary='Exported TDS deduction lines for 2026-09'`).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("deduction CSV audit rows = %d, %v; want 1", audits, err)
	}
}

// The deduction CSV lists individual payments, so it needs report:export
// and payment:view, and refuses a bad month or kind.
func TestR4PerfqStatutoryDeductionCSVNeedsExportAndPaymentView(t *testing.T) {
	s := newAppTestServer(t)
	r4PerfqSeedBigTDSMonth(t, s)
	const csv = "/reports/statutory/deductions.csv?period=2026-09&kind=tds"
	viewer := statReportViewer(t, s, "r4view@example.test", "R4 viewer", "all", reportView, paymentView)
	requireStatus(t, viewer.request(http.MethodGet, csv, nil, ""), http.StatusForbidden)
	mustNotContain(t, "viewer drill-down", viewer.get("/reports/statutory/deductions?period=2026-09&kind=tds"), "Download every line")

	noPayments := statReportViewer(t, s, "r4export@example.test", "R4 exporter", "", reportView, reportExport)
	requireStatus(t, noPayments.request(http.MethodGet, csv, nil, ""), http.StatusForbidden)

	exporter := statReportViewer(t, s, "r4both@example.test", "R4 both", "all", reportView, reportExport, paymentView)
	requireStatus(t, exporter.request(http.MethodGet, csv, nil, ""), http.StatusOK)
	for _, bad := range []string{"period=2026-13&kind=tds", "period=2026-09&kind=gst"} {
		requireStatus(t, exporter.request(http.MethodGet, "/reports/statutory/deductions.csv?"+bad, nil, ""), http.StatusBadRequest)
	}
}

// Positive control: a small month shows every group with no cap note.
func TestR4PerfqStatutorySmallDrillDownIsNotCapped(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	s.loginAdmin()
	body := s.get("/reports/statutory/deductions?period=2026-10&kind=tds&from=2026-04&to=2026-11")
	mustContain(t, "small drill-down", body, "Sundaram Electricals", "By project: Operations Statutory ₹1,52,400.00")
	mustNotContain(t, "small drill-down", body, "Showing the", "Download every line", "not listed")
}
