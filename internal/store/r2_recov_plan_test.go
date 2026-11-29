package store

import (
	"strings"
	"testing"
)

// PERF-04: the register reads recoverable requests off an index, and sums only
// their payments, not every payment in the ledger.
func TestR2RecovRegisterReadsOnlyRecoverableRows(t *testing.T) {
	s := newTestStore(t)
	q := `SELECT COUNT(*), SUM(` + recoverableAmount + `) FROM payment_requests pr ` + recoverableJoins + ` WHERE ` + recoverableBaseWhere
	plan := queryPlan(t, s, q, nil)
	if !strings.Contains(plan, "idx_requests_recoverable") {
		t.Errorf("the register does not find recoverables through an index:\n%s", plan)
	}
	for _, line := range strings.Split(plan, "\n") {
		// Reading payments off idx_payments_voided visits every unvoided
		// payment in the ledger, recoverable or not.
		if strings.HasPrefix(line, "SCAN payment") || line == "SCAN pr" || strings.Contains(line, "idx_payments_voided") {
			t.Errorf("the register reads a whole table (%s):\n%s", line, plan)
		}
	}
}

// PERF-11: the Configuration screen's "In use" count, and the delete guard,
// count a category's requests off an index.
func TestR2RecovCategoryUsageCountUsesAnIndex(t *testing.T) {
	s := newTestStore(t)
	plan := queryPlan(t, s, `SELECT COUNT(*) FROM payment_requests pr WHERE pr.recoverable_category_id=?`, []any{1})
	if !strings.Contains(plan, "USING COVERING INDEX idx_requests_recoverable_category") {
		t.Errorf("the category count scans payment_requests:\n%s", plan)
	}
}
