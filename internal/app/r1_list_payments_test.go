package app

import (
	"fmt"
	"strings"
	"testing"

	"fervidbudget/internal/money"
)

// QUA-02 (R1-5): the payments ledger pages through every payment, and its
// count and active total cover the whole filter, not the rows on screen.
func TestR1ListPaymentsLedgerPagesAndTotalsTheWholeFilter(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("QUA02")
	const active = 305
	var want int64
	for i := range active {
		amount := int64(10000 + i)
		want += amount
		if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`,
			headID, fmt.Sprintf("2026-06-%02d", 1+i%28), amount, fmt.Sprintf("Payee %03d", i), admin.ID); err != nil {
			t.Fatal(err)
		}
	}
	// Two voided payments: listed under "all", never in the active total.
	for i := range 2 {
		if _, err := s.st.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,voided_by,void_reason,voided_at) VALUES(?,?,?,?,?,?,?,CURRENT_TIMESTAMP)`,
			headID, "2026-06-15", int64(999900+i), "Voided payee", admin.ID, admin.ID, "duplicate"); err != nil {
			t.Fatal(err)
		}
	}
	s.loginAdmin()

	first := s.get("/payments?month=2026-06")
	mustContain(t, "ledger page 1", first, "2026-06 · 305 entries · active total "+money.FormatPaise(want),
		"Showing 1–300 of 305", `href="/payments?month=2026-06&amp;status=active&amp;show=&amp;q=&amp;offset=300"`)
	if got := strings.Count(first, `class="t-lead" data-label="Date"`); got != 300 {
		t.Errorf("page 1 lists %d payments, want 300", got)
	}

	second := s.get("/payments?month=2026-06&status=active&offset=300")
	mustContain(t, "ledger page 2", second, "Showing 301–305 of 305", "← Newer", "active total "+money.FormatPaise(want))
	if got := strings.Count(second, `class="t-lead" data-label="Date"`); got != 5 {
		t.Errorf("page 2 lists %d payments, want 5", got)
	}
	if strings.Contains(second, "Older →") {
		t.Error("the last page offers an older page")
	}

	// Every payment appears exactly once across the two pages.
	for i := range active {
		payee := fmt.Sprintf("Payee %03d", i)
		if n := strings.Count(first, payee) + strings.Count(second, payee); n != 1 {
			t.Errorf("%s appears %d times across the pages", payee, n)
		}
	}

	all := s.get("/payments?month=2026-06&status=all")
	mustContain(t, "ledger, all", all, "307 entries · active total "+money.FormatPaise(want))
	voided := s.get("/payments?month=2026-06&status=voided")
	mustContain(t, "ledger, voided", voided, "2 entries · active total "+money.FormatPaise(0))
	if strings.Contains(voided, "Showing ") {
		t.Error("a two-row ledger shows a pager")
	}
}
