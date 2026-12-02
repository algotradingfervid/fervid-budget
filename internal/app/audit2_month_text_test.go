package app

import (
	"slices"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// AUDIT2: a month's plan rows (save, publish, delete draft) read money in
// rupees, never as raw paise.
func TestAudit2MonthRowsShowRupees(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry store.AuditEntry
		want  []string
	}{
		{"publish", store.AuditEntry{EntityType: "budget_month", Action: "publish",
			BeforeJSON: `{"month":"2026-11","status":"draft"}`,
			AfterJSON:  `{"month":"2026-11","status":"published","budget":773000000}`},
			[]string{"Budget: ₹77,30,000.00"}},
		{"delete draft", store.AuditEntry{EntityType: "budget_month", Action: "delete",
			BeforeJSON: `{"month":"2026-11","status":"draft","budget":773000000,"budgets":3}`},
			[]string{"Budget: ₹77,30,000.00", "Budgets: 3"}},
		{"save plan", store.AuditEntry{EntityType: "budget_month", Action: "update",
			BeforeJSON: `{"month":"2026-11","status":"open","projects":[{"id":1,"name":"Head Office","heads":[{"id":2,"name":"Rent","lines":[{"description":"Rent","amount":5000000}]}]}]}`,
			AfterJSON:  `{"month":"2026-11","status":"open","projects":[{"id":1,"name":"Head Office","heads":[{"id":2,"name":"Rent","lines":[{"description":"Rent","amount":6000000}]}]}]}`},
			[]string{"₹50,000.00 → ₹60,000.00"}},
	} {
		got := auditChanges(tc.entry, auditTextNames)
		joined := strings.Join(got, "\n")
		for _, w := range tc.want {
			if !slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, w) }) {
				t.Errorf("%s: lines %q lack %q", tc.name, joined, w)
			}
		}
		if strings.Contains(joined, "773000000") || strings.Contains(joined, "6000000") {
			t.Errorf("%s: lines %q show raw paise", tc.name, joined)
		}
	}
}
