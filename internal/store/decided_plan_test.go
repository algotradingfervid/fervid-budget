package store

import (
	"fmt"
	"strings"
	"testing"
)

// decidedOpts is the approvals Decided tab's filter, as the app builds it.
func decidedOpts(scope string, query string) RequestListOptions {
	return RequestListOptions{Scope: scope, ViewerID: 7, DecidedByViewer: true,
		WaitingStatuses: []string{"pending", "cancellation_requested", "partial_review"}, Query: query}
}

// The Decided tab's count, page and export seek the viewer's own decisions in
// idx_audit_decider (migration v56) and read each request by its id, rather
// than reading every request in scope or the whole audit log.
func TestDecidedPlanSeeksTheDeciderIndex(t *testing.T) {
	s := newTestStore(t)
	for _, scope := range []string{ScopeAll, ScopeAssigned, ScopeOwn} {
		for _, query := range []string{"", "invoice"} {
			opts := decidedOpts(scope, query)
			count, countArgs := requestCountQuery(opts)
			page, pageArgs := requestListQuery(RequestPageOptions{RequestListOptions: opts, NewestFirst: true})
			exportOpts := opts
			exportOpts.Limit = RequestsUnlimited
			export, exportArgs := requestListQuery(RequestPageOptions{RequestListOptions: exportOpts, NewestFirst: true})
			for name, q := range map[string]struct {
				sql  string
				args []any
			}{"count": {count, countArgs}, "page": {page, pageArgs}, "export": {export, exportArgs}} {
				plan := strings.Join(vendQueryPlan(t, s, q.sql, q.args...), "\n")
				label := fmt.Sprintf("%s, scope %s, q %q", name, scope, query)
				if !strings.Contains(plan, "idx_audit_decider (<expr>=?)") {
					t.Errorf("%s does not seek idx_audit_decider:\n%s", label, plan)
				}
				if strings.Contains(plan, "SCAN r") || strings.Contains(plan, "SCAN payment_requests") || strings.Contains(plan, "SCAN a") || strings.Contains(plan, "SCAN audit_log") {
					t.Errorf("%s scans a whole table:\n%s", label, plan)
				}
			}
		}
	}
}

// CLAUDE.md: a new index changes the plan of every query on its table.
// idx_audit_decider is partial, and changes none of the other audit_log
// queries' plans, nor those reading the past approvers: each is the same with
// the index dropped.
func TestDecidedIndexChangesNoOtherAuditPlan(t *testing.T) {
	s := newTestStore(t)
	shapes := a5AuditShapes()
	add := func(name, query string, args ...any) {
		shapes[name] = struct {
			query string
			args  []any
		}{query, args}
	}
	add("pastApproversSQL", fmt.Sprintf(pastApproversSQL, "?,?"), 1, 2)
	add("raisedOrApprovedBySQL", `SELECT r.id FROM payment_requests r WHERE r.status='approved' AND NOT `+raisedOrApprovedBySQL, raisedOrApprovedByArgs(7)...)
	add("decidedBy", `SELECT COALESCE(actor_name,'') FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action IN ('return','concern') ORDER BY created_at DESC, id DESC LIMIT 1`, 42)
	add("approve or reject rows", `SELECT id FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND action IN ('approve','reject')`, 42)
	with := map[string]string{}
	for name, sh := range shapes {
		with[name] = a5Plan(t, s, sh.query, sh.args...)
	}
	if _, err := s.DB().Exec(`DROP INDEX idx_audit_decider`); err != nil {
		t.Fatal(err)
	}
	for name, sh := range shapes {
		if without := a5Plan(t, s, sh.query, sh.args...); without != with[name] {
			t.Errorf("%s: the decider index changed its plan\nwith it:\n%s\nwithout it:\n%s", name, with[name], without)
		}
	}
}
