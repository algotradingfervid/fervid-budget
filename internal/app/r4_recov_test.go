package app

import (
	"fmt"
	"net/http"
	"testing"
)

// INT-06: the recoverables export's audit row names every filter the store
// applied (range, category, counterparty, ageing, search), not the raw
// parameters. Dates or junk are ignored by the store, so the row says no range
// applied; a lone month stands for both ends; a reversed range is recorded in
// order.
func TestR4RecovExportAuditNamesTheAppliedRange(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	cats, err := s.st.ListRecoverableCategories(s.ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var emd int64
	for _, c := range cats {
		if c.Name == "EMD" {
			emd = c.ID
		}
	}
	if emd == 0 {
		t.Fatal("the seeded EMD category is missing")
	}
	cases := []struct{ query, want string }{
		// Every other filter is named as the store applied it.
		{fmt.Sprintf("ageing=overdue&category=%d", emd), "Exported recoverable payments · category EMD · ageing Overdue"},
		{fmt.Sprintf("from=2026-03&to=2026-08&category=%d&counterparty=%%20Ridge%%20Metro%%20&ageing=due30&q=%%20tender%%20", emd),
			`Exported recoverable payments · 2026-03 to 2026-08 · category EMD · counterparty Ridge Metro · ageing Due in 30 days · search "tender"`},
		// Filters the store ignores are not named.
		{"ageing=bogus&category=0&counterparty=%20%20&q=%20", "Exported recoverable payments · all live recoverables"},
		{"from=2026-01-01&to=2025-01-01", "Exported recoverable payments · all live recoverables"},
		{"from=bogus&to=bogus", "Exported recoverable payments · all live recoverables"},
		{"from=2026-08&to=2026-03", "Exported recoverable payments · 2026-03 to 2026-08"},
		{"from=2026-05&to=bogus", "Exported recoverable payments · 2026-05 to 2026-05"},
		// Positive control: a valid range is recorded as given.
		{"from=2026-03&to=2026-08", "Exported recoverable payments · 2026-03 to 2026-08"},
	}
	for _, c := range cases {
		resp := s.request(http.MethodGet, "/recoverables/list.csv?"+c.query, nil, "")
		requireStatus(t, resp, http.StatusOK)
		_ = responseBody(t, resp)
		var got string
		if err := s.st.DB().QueryRowContext(s.ctx, `SELECT summary FROM audit_log WHERE action='export' AND entity_type='recoverable_report' ORDER BY id DESC LIMIT 1`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("export ?%s audited as %q, want %q", c.query, got, c.want)
		}
	}
}
