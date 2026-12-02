package store

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// workqToApprove is the Approvals "To approve" filter for viewer, as
// approvalTabOptions builds it.
func workqToApprove(scope string, viewer int64) RequestListOptions {
	return RequestListOptions{Scope: scope, ViewerID: viewer, RoutedToViewer: true,
		Statuses: []string{"pending"}, OrApprovalToRecord: true}
}

// PERF-02, ruling R5-8: the "To approve" count and list read the approver's
// pending requests off idx_requests_manager and their verbal pay-outs still
// to record off idx_requests_approval_to_record, never every request routed to
// them (SEARCH idx_requests_manager on manager_id alone).
func TestWORKQToApproveReadsTwoNarrowIndexes(t *testing.T) {
	s := newTestStore(t)
	for _, scope := range []string{ScopeAll, ScopeAssigned} {
		opts := workqToApprove(scope, 7)
		count, countArgs := requestCountQuery(opts)
		list, listArgs := requestListQuery(RequestPageOptions{RequestListOptions: opts})
		for name, q := range map[string]struct {
			sql  string
			args []any
		}{"count": {count, countArgs}, "list": {list, listArgs}} {
			plan := queryPlan(t, s, q.sql, q.args)
			if !strings.Contains(plan, "idx_requests_manager (manager_id=? AND status=?)") ||
				!strings.Contains(plan, "idx_requests_approval_to_record (manager_id=?)") ||
				strings.Contains(plan, "idx_requests_manager (manager_id=?)\n") || strings.HasSuffix(plan, "idx_requests_manager (manager_id=?)") ||
				strings.Contains(plan, "SCAN r") {
				t.Errorf("scope %s %s: not two narrow index reads:\n%s", scope, name, plan)
			}
		}
	}
	// Positive control: the other approvals tabs keep their status search.
	cancel := RequestListOptions{Scope: ScopeAll, ViewerID: 7, RoutedToViewer: true, Statuses: []string{"cancellation_requested"}}
	q, args := requestCountQuery(cancel)
	if plan := queryPlan(t, s, q, args); !strings.Contains(plan, "COVERING INDEX idx_requests_manager (manager_id=? AND status=?)") {
		t.Errorf("the cancellations tab lost its covering status search:\n%s", plan)
	}
}

// workqShape is one query on payment_requests whose plan is compared with and
// without v52's index.
type workqShape struct {
	sql  string
	args []any
}

// workqPlanShapes is every query shape on payment_requests the request
// lists, queues, badges, reminders and approver checks run, built by the
// code that runs them where it is reachable from this package.
func workqPlanShapes() map[string]workqShape {
	shapes := map[string]workqShape{}
	add := func(name, sql string, args []any) { shapes[name] = workqShape{sql, args} }
	const viewer = 7
	var lists []struct {
		name string
		opts RequestListOptions
	}
	for _, scope := range []string{ScopeAll, ScopeAssigned, ScopeOwn} {
		base := RequestListOptions{Scope: scope, ViewerID: viewer}
		for _, bucket := range []string{"all", "open", "closed", "needs-me"} {
			o := base
			o.Bucket = bucket
			lists = append(lists, struct {
				name string
				opts RequestListOptions
			}{scope + " bucket " + bucket, o})
			for _, query := range []string{"rent", "PR-"} {
				o.Query = query
				lists = append(lists, struct {
					name string
					opts RequestListOptions
				}{scope + " bucket " + bucket + " search " + query, o})
			}
		}
		for _, status := range []string{"pending", "approved", "processing", "partial_review", "completed", "rejected"} {
			o := base
			o.Status = status
			lists = append(lists, struct {
				name string
				opts RequestListOptions
			}{scope + " status " + status, o})
		}
		for _, tab := range [][]string{{"pending"}, {"cancellation_requested"}, {"partial_review"}, {"rejected", "cancelled", "approved", "accounts_review"}} {
			o := base
			o.RoutedToViewer, o.Statuses = true, tab
			o.OrApprovalToRecord = tab[0] == "pending"
			lists = append(lists, struct {
				name string
				opts RequestListOptions
			}{scope + " approvals " + strings.Join(tab, ","), o})
		}
		held := base
		held.HeldByViewer, held.ConcernOpen, held.Statuses = true, true, []string{"partial_review"}
		lists = append(lists, struct {
			name string
			opts RequestListOptions
		}{scope + " concerns", held})
		vendor := base
		vendor.VendorID, vendor.Bucket = 3, "open"
		lists = append(lists, struct {
			name string
			opts RequestListOptions
		}{scope + " vendor open", vendor})
	}
	for _, l := range lists {
		q, args := requestCountQuery(l.opts)
		add(l.name+" count", q, args)
		for _, offset := range []int{0, 200} {
			q, args := requestListQuery(RequestPageOptions{RequestListOptions: l.opts, Offset: offset})
			add(fmt.Sprintf("%s page offset %d", l.name, offset), q, args)
		}
		newest, args := requestListQuery(RequestPageOptions{RequestListOptions: l.opts, NewestFirst: true})
		add(l.name+" newest first", newest, args)
		if l.opts.Query != "" {
			q, args := requestTabCountQuery(l.opts)
			add(l.name+" tab counts", q, args)
		}
	}
	for _, scope := range []string{ScopeAll, ScopeAssigned, ScopeOwn} {
		q, args := accountsQueueCountsSQL(scope, viewer, "2026-11-01 00:00:00")
		add(scope+" accounts queue counts", q, args)
		scopeSQL, scopeArgs := requestScopeSQL("r", scope, viewer)
		add(scope+" accounts review badge", `SELECT COUNT(*) FROM payment_requests r WHERE `+accountsReviewWaitingSQL+` AND `+scopeSQL, scopeArgs)
		add(scope+" accounts queue badge", `SELECT COUNT(*) FROM payment_requests r WHERE `+accountsQueueWorkSQL+` AND `+scopeSQL, append([]any{viewer}, scopeArgs...))
	}
	for _, kind := range []ReminderKind{ReminderPending, ReminderAccountsReview, ReminderStaleReservation, ReminderApprovalToRecord} {
		where, args, order := reminderDue(kind, time.Now(), ReminderThresholds{})
		add(fmt.Sprintf("reminder %d due", kind), `SELECT r.id FROM payment_requests r WHERE `+where+` ORDER BY `+order, args)
		add(fmt.Sprintf("reminder %d claim", kind), `SELECT r.reminder_last_sent FROM payment_requests r WHERE r.id=? AND `+where, append([]any{1}, args...))
	}
	awaiting := `manager_id=? AND (status IN (` + approverOpenStatuses + `)
		OR (paid_on_verbal=1 AND approval_recorded_at IS NULL AND status<>'cancelled'))`
	add("RequestsAwaitingApprover count", `SELECT COUNT(*) FROM payment_requests WHERE `+awaiting, []any{viewer})
	add("RequestsAwaitingApprover rows", `SELECT id FROM payment_requests WHERE `+awaiting+` ORDER BY id LIMIT ?`, []any{viewer, ConfirmListLimit})
	add("verbal pay guard", `UPDATE payment_requests SET status='pending' WHERE id=? AND status='processing' AND paid_on_verbal=1 AND approval_recorded_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM payments p WHERE p.request_id=payment_requests.id AND p.voided_at IS NULL)`, []any{1})
	add("record approval guard", `UPDATE payment_requests SET approval_recorded_at=CURRENT_TIMESTAMP WHERE id=? AND paid_on_verbal=1 AND approval_recorded_at IS NULL AND manager_id=?`, []any{1, viewer})
	add("verbal pay-out reserve", `UPDATE payment_requests SET status='processing' WHERE id=? AND status='pending' AND urgent=1 AND processing_by IS NULL`, []any{1})
	return shapes
}

// workqExpectedToChange says which shapes v52 is meant to change: the
// approver's "To approve" filter and Needs me (approvalToRecordSQL), and the
// approval-to-record reminder, which reads the small index instead of
// scanning the table.
func workqExpectedToChange(name string) bool {
	return strings.Contains(name, "approvals pending") || strings.Contains(name, "bucket needs-me") ||
		strings.HasPrefix(name, fmt.Sprintf("reminder %d due", ReminderApprovalToRecord))
}

// PERF-02: idx_requests_approval_to_record is partial, so only a query that
// states its condition can use it. Every query shape on payment_requests
// (workqPlanShapes) has the same plan with and without the index, except the
// shapes it is meant to change (workqExpectedToChange), which do change.
func TestWORKQApprovalToRecordIndexLeavesOtherPlans(t *testing.T) {
	s := newTestStore(t)
	shapes := workqPlanShapes()
	with := map[string]string{}
	for name, q := range shapes {
		with[name] = queryPlan(t, s, q.sql, q.args)
	}
	if _, err := s.DB().Exec(`DROP INDEX idx_requests_approval_to_record`); err != nil {
		t.Fatal(err)
	}
	changed := 0
	for name, q := range shapes {
		without := queryPlan(t, s, q.sql, q.args)
		switch {
		case workqExpectedToChange(name) && without == with[name]:
			t.Errorf("%s: expected v52 to change this plan, but it did not:\n%s", name, without)
		case workqExpectedToChange(name):
			changed++
		case strings.HasSuffix(name, " tab counts") && without != with[name]:
			// A search's one-pass tab counts sum Needs me too: its
			// approvalToRecordSQL subquery is the only line allowed to move.
			const onIndex, offIndex = "SEARCH a USING INDEX idx_requests_approval_to_record (manager_id=?)", "SEARCH a USING INDEX idx_requests_manager (manager_id=?)"
			if strings.Replace(with[name], onIndex, offIndex, 1) != without {
				t.Errorf("%s: v52 changed more than the Needs me subquery.\nwith:\n%s\nwithout:\n%s", name, with[name], without)
			}
			changed++
		case without != with[name]:
			t.Errorf("%s: v52 changed the plan.\nwith:\n%s\nwithout:\n%s", name, with[name], without)
		}
	}
	if len(shapes) < 70 || changed == 0 {
		t.Fatalf("compared %d shapes, %d expected changes: the list is too short to prove anything", len(shapes), changed)
	}
	t.Logf("compared %d shapes; %d changed as expected", len(shapes), changed)
	if plan := with[fmt.Sprintf("reminder %d due", ReminderApprovalToRecord)]; !strings.Contains(plan, "SCAN r USING INDEX idx_requests_approval_to_record") {
		t.Errorf("the approval-to-record reminder does not read the partial index:\n%s", plan)
	}
}

// PERF-03, ruling R5-8: the Accounts review badge and list read the two
// statuses off idx_requests_status, not every urgent request off
// idx_requests_list_order.
func TestWORKQAccountsReviewWaitingReadsTheStatusIndex(t *testing.T) {
	s := newTestStore(t)
	for _, scope := range []string{ScopeAll, ScopeAssigned, ScopeOwn} {
		scopeSQL, scopeArgs := requestScopeSQL("r", scope, 7)
		plan := queryPlan(t, s, `SELECT COUNT(*) FROM payment_requests r WHERE `+accountsReviewWaitingSQL+` AND `+scopeSQL, scopeArgs)
		if strings.Contains(plan, "idx_requests_list_order") || strings.Contains(plan, "SCAN r") {
			t.Errorf("scope %s: the badge reads urgent history:\n%s", scope, plan)
		}
		if scope == ScopeAll && !strings.Contains(plan, "idx_requests_status (status=?)") {
			t.Errorf("scope all: not the status index:\n%s", plan)
		}
	}
}

// PERF-02/03 keep the answers: the rewritten filters count exactly the rows
// the old ones did.
func TestWORKQRewrittenQueueFiltersKeepTheirRows(t *testing.T) {
	s := newTestStore(t)
	viewer := seedUser(t, s, "workq-mgr@example.test", "WORKQ Manager", "data_entry")
	other := seedUser(t, s, "workq-other@example.test", "WORKQ Other", "data_entry")
	headID := seedHead(t, s, "Operations", "WORKQ")
	seq := 0
	plant := func(status string, manager int64, extra requestRow) {
		t.Helper()
		seq++
		row := requestRow{
			"number": fmt.Sprintf("PR-2026-%06d", 5300+seq), "status": status, "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": 1000, "purpose": "Rent",
			"vendor_payee": "Landlord", "requester_id": other.ID, "manager_id": manager, "submitted_at": sqlNow,
		}
		for k, v := range extra {
			row[k] = v
		}
		insertRequestRow(t, s, row)
	}
	verbal := requestRow{"paid_on_verbal": 1, "urgent": 1}
	plant("pending", viewer.ID, nil)                                                               // to approve
	plant("completed", viewer.ID, verbal)                                                          // to record
	plant("processing", viewer.ID, verbal)                                                         // to record
	plant("cancelled", viewer.ID, verbal)                                                          // not: cancelled
	plant("completed", viewer.ID, requestRow{"paid_on_verbal": 1, "approval_recorded_at": sqlNow}) // not: recorded
	plant("completed", other.ID, verbal)                                                           // not: someone else's
	plant("pending", other.ID, nil)                                                                // not: someone else's
	plant("approved", viewer.ID, nil)                                                              // not: decided
	n, err := s.CountRequests(t.Context(), workqToApprove(ScopeAll, viewer.ID))
	if err != nil || n != 3 {
		t.Fatalf("To approve = %d, %v; want 3", n, err)
	}
	// Without RoutedToViewer, OrApprovalToRecord keeps its wider meaning:
	// every pending request plus any approver's verbal pay-outs to record.
	wide := workqToApprove(ScopeAll, viewer.ID)
	wide.RoutedToViewer = false
	if n, err := s.CountRequests(t.Context(), wide); err != nil || n != 5 {
		t.Fatalf("unrouted pending-or-to-record = %d, %v; want 5", n, err)
	}
	// Review: accounts_review, and pending urgent with a verbal approval not
	// yet paid on.
	plant("accounts_review", other.ID, nil)
	// The verbal approval counts only from an approver who may approve
	// (F7), so this one is routed to a real one.
	approver := seedUser(t, s, "workq-approver@example.test", "WORKQ Approver", "admin")
	plant("pending", approver.ID, requestRow{"urgent": 1, "verbal_on": "2026-11-20"})
	plant("pending", other.ID, requestRow{"urgent": 1})                             // no verbal approval
	plant("approved", other.ID, requestRow{"urgent": 1, "verbal_on": "2026-11-20"}) // not pending
	// With review on, as the verbal approval is then the Accounts Manager's
	// (V-req-11).
	setSetting(t, s, SettingAccountsReview, "1")
	review, err := s.AccountsReviewBadge(t.Context(), viewer.ID, ScopeAll)
	if err != nil || review != 2 {
		t.Fatalf("Accounts review badge = %d, %v; want 2", review, err)
	}
}

// v52 creates the partial index, and running it again changes nothing.
func TestWORKQMigrationCreatesTheApprovalToRecordIndex(t *testing.T) {
	s := newTestStore(t)
	var def string
	if err := s.DB().QueryRow(`SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_requests_approval_to_record'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(def, "WHERE paid_on_verbal=1 AND approval_recorded_at IS NULL") {
		t.Fatalf("index is not partial: %s", def)
	}
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := upApprovalToRecordIndex(tx); err != nil {
		t.Fatalf("re-run: %v", err)
	}
}

// R5-8: Needs me (the tab, its count and Home's "Needs your action") reads
// each of its branches off a narrow index in every scope, never the viewer's
// whole history through the scope's own index.
func TestWORKQNeedsMeReadsNarrowIndexes(t *testing.T) {
	s := newTestStore(t)
	for _, scope := range []string{ScopeAll, ScopeAssigned, ScopeOwn} {
		opts := RequestListOptions{Scope: scope, ViewerID: 7, Bucket: "needs-me"}
		count, countArgs := requestCountQuery(opts)
		list, listArgs := requestListQuery(RequestPageOptions{RequestListOptions: opts})
		for name, q := range map[string]struct {
			sql  string
			args []any
		}{"count": {count, countArgs}, "list": {list, listArgs}} {
			plan := queryPlan(t, s, q.sql, q.args)
			if !strings.Contains(plan, "MULTI-INDEX OR") || strings.Contains(plan, "SCAN r") ||
				strings.Contains(plan, "idx_requests_manager (manager_id=?)") || strings.Contains(plan, "idx_requests_requester_created") {
				t.Errorf("scope %s %s: a branch walks the viewer's history:\n%s", scope, name, plan)
			}
		}
	}
}
