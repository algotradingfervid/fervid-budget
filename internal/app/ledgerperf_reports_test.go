package app

import (
	"fmt"
	"strings"
	"testing"
)

// PERF-04: a one-head report lists the head's payments for the whole period
// from one ranged query, a page at a time, with the count and total of every
// matching payment rather than of the rows on screen.
func TestLedgerperfHeadDrillDownPagesTheWholePeriod(t *testing.T) {
	s := newAppTestServer(t)
	actor, head := s.seedHead("Drill")
	_, other := s.seedHead("DrillOther")
	insert := func(headID int64, paidOn, payee string, amount int64) {
		t.Helper()
		if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,entered_by) VALUES(?,?,?,?,'cash',?)`,
			headID, paidOn, amount, payee, actor.ID); err != nil {
			t.Fatal(err)
		}
	}
	// 302 payments of ₹1 over three months: more than one page of 300.
	for i := range 302 {
		insert(head, fmt.Sprintf("2026-%02d-%02d", 1+i%3, 1+i%28), fmt.Sprintf("Payee %03d", i), 100)
	}
	insert(head, "2025-12-31", "Before range", 999900)
	insert(head, "2026-04-01", "After range", 999900)
	insert(other, "2026-02-01", "Other head", 999900)
	project := projectOf(t, s, head)
	s.loginAdmin()
	path := fmt.Sprintf("/reports/heads?from=2026-01&to=2026-03&project_id=%d&head_id=%d", project, head)
	body := s.get(path)
	section := cut(body, `<section class="report-payments">`, `</section>`)
	for _, want := range []string{"302 payments, total ₹302.00", "Showing 1–300 of 302 payments", "Older →"} {
		if !strings.Contains(section, want) {
			t.Errorf("first page missing %q", want)
		}
	}
	if n := strings.Count(section, "Open payment "); n != 300 {
		t.Errorf("first page lists %d payments, want 300", n)
	}
	for _, outside := range []string{"Before range", "After range", "Other head"} {
		if strings.Contains(body, outside) {
			t.Errorf("drill-down lists %q", outside)
		}
	}
	older := reportAnchor(t, section, "Older →")
	if !strings.Contains(older, "payments_offset=300") || !strings.Contains(older, "head_id=") || !strings.Contains(older, "from=2026-01") {
		t.Fatalf("older link = %s", older)
	}
	next := cut(s.get(older), `<section class="report-payments">`, `</section>`)
	if n := strings.Count(next, "Open payment "); n != 2 || !strings.Contains(next, "Showing 301–302 of 302 payments") || !strings.Contains(next, "← Newer") {
		t.Errorf("second page lists %d payments:\n%s", n, next)
	}
	// An offset past the end shows the last page rather than "Showing 0".
	past := cut(s.get(strings.Replace(older, "payments_offset=300", "payments_offset=5000", 1)), `<section class="report-payments">`, `</section>`)
	if n := strings.Count(past, "Open payment "); n != 2 || !strings.Contains(past, "Showing 301–302 of 302 payments") || !strings.Contains(past, "← Newer") {
		t.Errorf("offset past the end lists %d payments:\n%s", n, past)
	}
	// Positive control: a one-month drill-down lists just that month's share.
	jan := cut(s.get(fmt.Sprintf("/reports/heads?from=2026-01&to=2026-01&project_id=%d&head_id=%d", project, head)), `<section class="report-payments">`, `</section>`)
	if !strings.Contains(jan, "101 payments, total ₹101.00") || strings.Contains(jan, "Older →") {
		t.Errorf("January drill-down:\n%s", jan)
	}
}
