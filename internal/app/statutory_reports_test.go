package app

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// seedStatutoryReportData plants, straight into the tables, a month of TDS
// deductions on vendor payments, the TDS statutory payment for that month, an
// overdue split EPF request, and a TCS deduction for the same month that has
// not been paid. Authority and reference carry spreadsheet formulas, so the
// CSV tests can check they are neutralised.
func seedStatutoryReportData(t *testing.T, s *appTestServer) {
	t.Helper()
	admin, headID := s.seedHead("Statutory")
	projectID := projectOf(t, s, headID)
	vendorID := s.seedVendor(store.VendorInput{Name: "Sundaram Electricals", VendorType: "company", Status: "active"})
	exec := func(q string, args ...any) int64 {
		t.Helper()
		res, err := s.st.DB().ExecContext(s.ctx, q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	pay := func(requestID int64, head any, paidOn string, amount, deductions int64, ref string) int64 {
		return exec(`INSERT INTO payments(head_id,paid_on,amount,deductions_total,reference_no,entered_by,request_id,vendor_id)
			VALUES(?,?,?,?,?,?,?,?)`, head, paidOn, amount, deductions, ref, admin.ID, requestID, nil)
	}
	vendorReq := func(seq int, amount int64) int64 {
		return s.insertRequest(t, map[string]any{
			"number": requestNumber(seq), "status": "completed", "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectID, "head_id": headID, "vendor_id": vendorID, "amount": amount, "purpose": "Works",
			"requester_id": admin.ID, "manager_id": admin.ID, "approved_amount": amount, "approved_by": admin.ID, "approved_at": sqlNow,
		})
	}
	statutory := func(seq int, status, category, period, due string, amount, penalty int64, authority, challan string) int64 {
		return s.insertRequest(t, map[string]any{
			"number": requestNumber(seq), "status": status, "treatment": "budget", "type": "statutory",
			"amount": amount, "purpose": "Statutory dues", "vendor_payee": authority, "needed_by": due,
			"requester_id": admin.ID, "manager_id": admin.ID, "approved_amount": amount, "approved_by": admin.ID, "approved_at": sqlNow,
			"statutory_category": category, "statutory_period": period, "penalty_amount": penalty, "challan_ref": challan,
		})
	}

	// October 2026: ₹1,52,400 of TDS deducted on two payments.
	r1 := vendorReq(901, 500000000)
	p1 := pay(r1, headID, "2026-10-10", 500000000, 11240000, "UTR-1")
	exec(`INSERT INTO payment_deductions(payment_id,kind,section,rate,amount) VALUES(?,?,?,?,?)`, p1, "tds", "194C", "2", 11240000)
	r2 := vendorReq(902, 400000000)
	p2 := pay(r2, headID, "2026-10-20", 400000000, 4000000, "UTR-2")
	exec(`INSERT INTO payment_deductions(payment_id,kind,section,rate,amount) VALUES(?,?,?,?,?)`, p2, "tds", "194C", "2", 4000000)
	exec(`INSERT INTO payment_deductions(payment_id,kind,section,rate,amount) VALUES(?,?,?,?,?)`, p2, "tcs", "206C", "1", 420000)

	// October's TDS, ₹1,48,600, paid on 5 November with a formula-looking
	// reference and authority.
	tds := statutory(903, "completed", "tds", "2026-10", "2026-11-07", 14860000, 0, "=HYPERLINK(\"http://evil\")", "")
	pay(tds, nil, "2026-11-05", 14860000, 0, "+ITNS281")

	// An overdue EPF request split onto the project.
	epf := statutory(904, "approved", "epf", "2026-08", "2026-09-15", 3840000, 0, "EPFO", "")
	exec(`INSERT INTO request_splits(request_id,project_id,head_id,amount) VALUES(?,?,?,?)`, epf, projectID, headID, 3840000)
}

func TestStatutoryReportRegisterRenders(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	s.loginAdmin()

	resp := s.request(http.MethodGet, "/reports/statutory?from=2026-04&to=2026-11", nil, "")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "statutory register", body,
		`class="tab is-active" href="/reports/statutory`, "Statutory",
		`<a class="is-active" href="/reports/statutory?view=register`, "TDS/TCS comparison",
		"Export register CSV", "Overdue", "Paid late this year", "Interest and penalties",
		"Category · period", "Due · paid", "PR-2026-000903", "<b>TDS</b> · Oct 2026", "paid 5 Nov",
		`<span class="pill good">Paid on time</span>`, `<span class="pill bad">Overdue</span>`,
		"Outside budget", "Operations Statutory", "2 shown", "Apr 2026 to Nov 2026 · statutory view")
	mustNotContain(t, "statutory register", body, "For reporting only")

	// The Statutory tab is on the other report tabs too.
	mustContain(t, "monthly report", s.get("/reports/monthly"), `href="/reports/statutory"`)

	// The status filter narrows the rows.
	filtered := s.get("/reports/statutory?from=2026-04&to=2026-11&status=overdue")
	mustContain(t, "overdue filter", filtered, "PR-2026-000904", "1 shown")
	mustNotContain(t, "overdue filter", filtered, "PR-2026-000903")
}

func TestStatutoryReportComparisonRenders(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	s.loginAdmin()

	body := s.get("/reports/statutory?view=comparison&from=2026-04&to=2026-11")
	mustContain(t, "comparison", body,
		`<a class="is-active" href="/reports/statutory?view=comparison`, "Export comparison CSV",
		"For reporting only", "Deducted on payments", "Paid to govt", "(excl. penalty)", "Interest /", "Difference",
		"TDS deducted · Oct 2026", "TDS paid to govt · Oct 2026", "Difference</span> · Oct 2026", "metric hero",
		"on 2 vendor payments", "more deducted than paid", "Oct 2026 · TDS", "Oct 2026 · TCS",
		`<span class="gap">₹3,800.00<small>more deducted</small></span>`, "By vendor and project ▾")
	mustNotContain(t, "comparison", body, "TDS deducted in October 2026")

	// Opening a row without JavaScript draws the drill-down in place.
	open := s.get("/reports/statutory?view=comparison&from=2026-04&to=2026-11&open=2026-10-tds")
	mustContain(t, "open drill-down", open, `<tr class="is-open"`, "Hide ▴", `<tr class="drill"`,
		"TDS deducted in October 2026, by vendor and project", "Sundaram Electricals", "194C · 2%", "Operations Statutory",
		"By project: Operations Statutory ₹1,52,400.00")
}

func TestStatutoryDeductionsFragment(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	s.loginAdmin()

	resp := s.htmxGet("/reports/statutory/deductions?period=2026-10&kind=tds&from=2026-04&to=2026-11")
	requireStatus(t, resp, http.StatusOK)
	body := responseBody(t, resp)
	mustContain(t, "drill-down fragment", body, `<tr class="is-open"`, "Hide ▴", `<tr class="drill"`,
		"TDS deducted in October 2026, by vendor and project", "Sundaram Electricals")
	mustNotContain(t, "drill-down fragment", body, "<html", "page-banner")

	for _, bad := range []string{"period=2026-13&kind=tds", "period=2026-10&kind=gst", "period=&kind=tds"} {
		requireStatus(t, s.htmxGet("/reports/statutory/deductions?"+bad), http.StatusBadRequest)
	}
}

func TestStatutoryCSVExports(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	s.loginAdmin()

	resp := s.request(http.MethodGet, "/reports/statutory.csv?from=2026-04&to=2026-11", nil, "")
	requireStatus(t, resp, http.StatusOK)
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "statutory-register-2026-04-to-2026-11.csv") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	register := responseBody(t, resp)
	lines := strings.Split(strings.TrimSpace(register), "\n")
	if lines[0] != "\uFEFFCategory,Period,Projects,Authority,Due,Paid,Reference,Amount,Interest & penalty,Status" {
		t.Fatalf("register CSV header = %q", lines[0])
	}
	mustContain(t, "register CSV", register,
		`TDS,2026-10,Outside budget,"'=HYPERLINK(""http://evil"")",2026-11-07,2026-11-05,'+ITNS281,148600.00,0.00,Paid on time`,
		"EPF,2026-08,Operations Statutory,EPFO,2026-09-15,,,38400.00,0.00,Overdue")

	comparison := s.get("/reports/statutory/comparison.csv?from=2026-04&to=2026-11")
	lines = strings.Split(strings.TrimSpace(comparison), "\n")
	if lines[0] != "\uFEFFPeriod,Kind,Deducted,Paid to government,Difference" {
		t.Fatalf("comparison CSV header = %q", lines[0])
	}
	mustContain(t, "comparison CSV", comparison, "2026-10,TDS,152400.00,148600.00,3800.00", "2026-10,TCS,4200.00,0.00,4200.00")

	var exports int
	if err := s.st.DB().QueryRowContext(s.ctx, `SELECT COUNT(*) FROM audit_log WHERE action='export' AND summary LIKE '%statutory%'`).Scan(&exports); err != nil || exports != 2 {
		t.Fatalf("statutory export audit rows = %d, %v; want 2", exports, err)
	}
}

func TestStatutoryReportRoutesNeedReportPermissions(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	s.seedProbeUser("noreport@example.test", "No Report", "NoReportPass123", "No reports", []store.Grant{{Resource: "request", Action: "view"}}, nil)
	s.seedProbeUser("viewonly@example.test", "View Only", "ViewOnlyPass123", "Report viewer", []store.Grant{{Resource: "report", Action: "view"}}, nil)
	routes := []string{"/reports/statutory", "/reports/statutory?view=comparison", "/reports/statutory/deductions?period=2026-10&kind=tds",
		"/reports/statutory.csv", "/reports/statutory/comparison.csv"}

	s.login("noreport@example.test", "NoReportPass123")
	for _, path := range routes {
		requireStatus(t, s.request(http.MethodGet, path, nil, ""), http.StatusForbidden)
	}

	viewer := newAppTestClient(t, s)
	viewer.login("viewonly@example.test", "ViewOnlyPass123")
	for _, path := range routes[:3] {
		requireStatus(t, viewer.request(http.MethodGet, path, nil, ""), http.StatusOK)
	}
	for _, path := range routes[3:] {
		requireStatus(t, viewer.request(http.MethodGet, path, nil, ""), http.StatusForbidden)
	}
	mustNotContain(t, "viewer page", viewer.get("/reports/statutory"), "Export register CSV")
}

func TestStatutoryReportDefaultsToFinancialYearToDate(t *testing.T) {
	now := time.Now()
	from, to := statReportDefaultRange(now)
	if to != now.Format("2006-01") || !strings.HasSuffix(from, "-04") || from > to {
		t.Fatalf("default range = %s to %s", from, to)
	}
	if f, _ := statReportDefaultRange(time.Date(2027, 2, 10, 0, 0, 0, 0, time.Local)); f != "2026-04" {
		t.Fatalf("February 2027 starts the year at %s, want 2026-04", f)
	}
}
