package store

import (
	"strings"
	"testing"
)

// R3-6 follow-up: the request half of the payment rule (request scopes
// "assigned" and "own") leaves the ledger's month query on an index: with
// payment scope "all" it reads idx_payments_paid_on, with "own" the viewer's
// own payments (idx_payments_entered_by), and it never walks the payments or
// the requests.
func TestR3ScreensLedgerMonthPlanUnderNarrowRequestScopes(t *testing.T) {
	s := newTestStore(t)
	index := map[string]string{ScopeAll: "idx_payments_paid_on", ScopeOwn: "idx_payments_entered_by"}
	for _, payScope := range []string{ScopeAll, ScopeOwn} {
		for _, reqScope := range []string{ScopeAssigned, ScopeOwn} {
			clause, args := paymentWhere(PaymentListOptions{Month: "2026-06", Scope: payScope, RequestScope: reqScope, ViewerID: 7})
			queries := map[string][]any{
				paymentSelect + clause + paymentListOrder: append(append([]any(nil), args...), 300, 0),
				paymentCountSelect + clause:               args,
			}
			for q, qargs := range queries {
				plan := ledgerperfPlan(t, s, q, qargs...)
				if strings.Contains(plan, "idx_payments_voided") || !strings.Contains(plan, index[payScope]) || strings.Contains(plan, "SCAN py") {
					t.Errorf("payment %s, request %s: does not read %s:\n%s", payScope, reqScope, index[payScope], plan)
				}
				if strings.Contains(plan, "SCAN pr") || strings.Contains(plan, "SCAN rr") || strings.Contains(plan, "SCAN payment_requests") {
					t.Errorf("payment %s, request %s: walks the requests:\n%s", payScope, reqScope, plan)
				}
				// The request half reads each payment's request by its key.
				if !strings.Contains(plan, "SEARCH rr USING INTEGER PRIMARY KEY") {
					t.Errorf("payment %s, request %s: does not read the request by its key:\n%s", payScope, reqScope, plan)
				}
			}
		}
	}
}
