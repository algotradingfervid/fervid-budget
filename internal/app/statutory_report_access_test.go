package app

import (
	"net/http"
	"testing"

	"fervidbudget/internal/store"
)

// statReportViewer seeds a person holding the given grants and payment data
// scope ("" for none) and returns a client signed in as them. They see every
// request, so these tests are about the payment half of the payment rule
// (R3-6); TestR3ScreensStatutoryRegisterFollowsTheRequestScope covers the
// request half.
func statReportViewer(t *testing.T, s *appTestServer, email, role, paymentScope string, grants ...store.Grant) *appTestServer {
	t.Helper()
	scopes := []store.ScopeGrant{{Resource: "request", Scope: store.ScopeAll}}
	if paymentScope != "" {
		scopes = append(scopes, store.ScopeGrant{Resource: "payment", Scope: paymentScope})
	}
	s.seedProbeUser(email, role, "ViewerPass123", role, grants, scopes)
	c := newAppTestClient(t, s)
	c.login(email, "ViewerPass123")
	return c
}

var (
	reportView   = store.Grant{Resource: "report", Action: "view"}
	reportExport = store.Grant{Resource: "report", Action: "export"}
	paymentView  = store.Grant{Resource: "payment", Action: "view"}
)

// R5: report:view alone keeps the statutory totals, tiles and comparison
// numbers, but not the individual payments behind them.
func TestStatutoryReportRowsNeedPaymentView(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	const (
		tdsRequest = "PR-2026-000903"
		epfRequest = "PR-2026-000904"
		note       = "Individual payments need payment access."
	)
	register := "/reports/statutory?from=2026-04&to=2026-11"
	drill := "/reports/statutory?view=comparison&from=2026-04&to=2026-11&open=2026-10-tds"
	fragment := "/reports/statutory/deductions?period=2026-10&kind=tds&from=2026-04&to=2026-11"

	t.Run("report view only: totals and a note", func(t *testing.T) {
		c := statReportViewer(t, s, "reportonly@example.test", "Report only", "", reportView)
		page := c.get(register)
		// The register total (₹1,48,600 + ₹38,400) and the tiles stay.
		mustContain(t, "register", page, note, "₹1,87,000.00", "Overdue", "Interest and penalties")
		mustNotContain(t, "register", page, tdsRequest, epfRequest, "ITNS281", `href="/requests/`)

		cmp := c.get(drill)
		mustContain(t, "comparison", cmp, "₹1,52,400.00", "₹1,48,600.00", "more deducted than paid", note)
		mustNotContain(t, "comparison", cmp, tdsRequest, "Sundaram Electricals", "194C", "By project:")

		resp := c.htmxGet(fragment)
		requireStatus(t, resp, http.StatusOK)
		body := responseBody(t, resp)
		mustContain(t, "drill-down fragment", body, note, "₹1,52,400.00")
		mustNotContain(t, "drill-down fragment", body, "Sundaram Electricals", tdsRequest)
	})

	t.Run("positive control: payment view over everything sees the rows", func(t *testing.T) {
		c := statReportViewer(t, s, "reportpay@example.test", "Report and payments", store.ScopeAll, reportView, paymentView)
		page := c.get(register)
		mustContain(t, "register", page, tdsRequest, epfRequest, "ITNS281", "₹1,87,000.00")
		mustNotContain(t, "register", page, note)

		cmp := c.get(drill)
		mustContain(t, "comparison", cmp, tdsRequest, "Sundaram Electricals", "194C · 2%", "By project:")
		mustNotContain(t, "comparison", cmp, note)
	})

	t.Run("own payment scope sees only payments they entered", func(t *testing.T) {
		// The seeded payments were all entered by the admin.
		c := statReportViewer(t, s, "reportown@example.test", "Report and own payments", store.ScopeOwn, reportView, paymentView)
		page := c.get(register)
		mustContain(t, "register", page, "₹1,87,000.00", "outside your payment access")
		mustNotContain(t, "register", page, tdsRequest, epfRequest, "ITNS281")

		cmp := c.get(drill)
		mustContain(t, "comparison", cmp, "₹1,52,400.00", "outside your payment access")
		mustNotContain(t, "comparison", cmp, "Sundaram Electricals")
	})
}

// R5, positive control at the HTTP layer: an own-scope reader sees the row of
// the statutory payment they entered, with its reference, and the
// comparison names that request as the payer.
func TestStatutoryReportOwnScopeSeesOwnRow(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)
	c := statReportViewer(t, s, "ownrow@example.test", "Report and own payments", store.ScopeOwn, reportView, paymentView)
	// The October TDS payment (PR-2026-000903) becomes theirs.
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE payments SET entered_by=(SELECT id FROM users WHERE email='ownrow@example.test')
		WHERE request_id=(SELECT id FROM payment_requests WHERE number='PR-2026-000903')`); err != nil {
		t.Fatal(err)
	}

	page := c.get("/reports/statutory?from=2026-04&to=2026-11")
	mustContain(t, "register", page, "PR-2026-000903", "ITNS281", "paid 5 Nov", "1 of 2 shown", "outside your payment access")
	mustNotContain(t, "register", page, "PR-2026-000904")

	cmp := c.get("/reports/statutory?view=comparison&from=2026-04&to=2026-11")
	mustContain(t, "comparison", cmp, `<span class="metric-foot">PR-2026-000903</span>`)
}

// R5: the register CSV is nothing but individual rows, so without
// payment:view it is refused; the comparison CSV holds only monthly totals
// and stays with report:export.
func TestStatutoryRegisterCSVNeedsPaymentView(t *testing.T) {
	s := newAppTestServer(t)
	seedStatutoryReportData(t, s)

	c := statReportViewer(t, s, "exportonly@example.test", "Report export", "", reportView, reportExport)
	requireStatus(t, c.request(http.MethodGet, "/reports/statutory.csv?from=2026-04&to=2026-11", nil, ""), http.StatusForbidden)
	mustContain(t, "comparison CSV", c.get("/reports/statutory/comparison.csv?from=2026-04&to=2026-11"), "2026-10,TDS,152400.00,148600.00,3800.00")
	mustNotContain(t, "register page", c.get("/reports/statutory?from=2026-04&to=2026-11"), "Export register CSV")

	// Positive control, and the scope: payment view over everything exports
	// every row, an own scope only the rows it entered (none here).
	all := statReportViewer(t, s, "exportall@example.test", "Report export all", store.ScopeAll, reportView, reportExport, paymentView)
	mustContain(t, "register page", all.get("/reports/statutory?from=2026-04&to=2026-11"), "Export register CSV")
	mustContain(t, "register CSV", all.get("/reports/statutory.csv?from=2026-04&to=2026-11"), "TDS,2026-10,", "EPF,2026-08,")
	own := statReportViewer(t, s, "exportown@example.test", "Report export own", store.ScopeOwn, reportView, reportExport, paymentView)
	mustNotContain(t, "own register CSV", own.get("/reports/statutory.csv?from=2026-04&to=2026-11"), "TDS,2026-10,", "EPF,2026-08,")
}
