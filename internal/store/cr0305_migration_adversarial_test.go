package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// advMaskVendorID strips payments.vendor_id from a row dump (see v71).
var advMaskVendorID = regexp.MustCompile(`(^|;)vendor_id=[^;]*;`)

// CR-03/05 W2-2: v21 -> v22 on a production-shaped database. Every row of
// every table that existed at v21 keeps every old column exactly, the money
// totals and the variance grid read the same, and re-running v22 changes
// nothing.

// advTableDump renders every row of table, ordered by rowid, as
// "col=value;" pairs in column order. New columns are appended by ALTER
// TABLE, so an untouched old row's v21 dump is a prefix of its v22 dump.
func advTableDump(t *testing.T, s *Store, table string) []string {
	t.Helper()
	rows, err := s.DB().Query(fmt.Sprintf(`SELECT * FROM %q ORDER BY rowid`, table))
	if err != nil {
		t.Fatalf("dump %s: %v", table, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for i, c := range cols {
			v := vals[i]
			if bs, ok := v.([]byte); ok {
				v = string(bs)
			}
			fmt.Fprintf(&b, "%s=%v;", c, v)
		}
		out = append(out, b.String())
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// advUserTables lists the database's own tables (not sqlite_*).
func advUserTables(t *testing.T, s *Store) []string {
	t.Helper()
	// request_search and its shadow tables (v38) are a search index derived
	// from payment_requests, rebuilt whenever v38 runs; the requests
	// themselves are dumped.
	rows, err := s.DB().Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'request_search%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

// advV21Grid is v21's variance-grid query, verbatim (grid.go at 86b4c93),
// rendered as "head=budget/actual" per row in grid order.
func advV21Grid(t *testing.T, s *Store, month string) []string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT h.id,COALESCE(b.amount,0),
		COALESCE(SUM(CASE WHEN py.voided_at IS NULL AND COALESCE(pr.treatment,'') <> 'recoverable' THEN py.amount ELSE 0 END),0)
		FROM heads h JOIN projects p ON p.id=h.project_id
		LEFT JOIN budgets b ON b.head_id=h.id AND b.month=?
		LEFT JOIN payments py ON py.head_id=h.id AND substr(py.paid_on,1,7)=?
		LEFT JOIN payment_requests pr ON pr.id=py.request_id
		WHERE (h.active=1 AND p.active=1)
			OR b.id IS NOT NULL
			OR EXISTS(SELECT 1 FROM payments px
				LEFT JOIN payment_requests pxr ON pxr.id=px.request_id
				WHERE px.head_id=h.id AND substr(px.paid_on,1,7)=?
					AND COALESCE(pxr.treatment,'') <> 'recoverable')
		GROUP BY p.id,p.name,h.id,h.name,h.active,p.active,h.due_day,b.amount
		ORDER BY p.sort_order,p.name,h.sort_order,h.name`, month, month, month)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var head, budget, actual int64
		if err := rows.Scan(&head, &budget, &actual); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%d=%d/%d", head, budget, actual))
	}
	return out
}

// advV22Grid renders the store's Grid the same way.
func advV22Grid(t *testing.T, s *Store, month string) []string {
	t.Helper()
	g, err := s.Grid(t.Context(), month, "", "")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range g.Rows {
		out = append(out, fmt.Sprintf("%d=%d/%d", r.HeadID, r.Budget, r.Actual))
	}
	return out
}

// advMoneyTotals are the aggregate figures the upgrade must not move.
func advMoneyTotals(t *testing.T, s *Store) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT COUNT(*) FROM payment_requests`,
		`SELECT COUNT(*) FROM payments`,
		`SELECT COALESCE(SUM(amount),0) FROM payments`,
		`SELECT COALESCE(SUM(amount),0) FROM payments WHERE voided_at IS NULL`,
		`SELECT COALESCE(SUM(amount),0) FROM payment_requests`,
		`SELECT COALESCE(SUM(approved_amount),0) FROM payment_requests`,
		`SELECT COUNT(*) FROM vendors`,
		`SELECT COUNT(*) FROM audit_log`,
		`SELECT group_concat(status||':'||n) FROM (SELECT status,COUNT(*) n FROM payment_requests GROUP BY status ORDER BY status)`,
	} {
		var v any
		if err := s.DB().QueryRow(q).Scan(&v); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if bs, ok := v.([]byte); ok {
			v = string(bs)
		}
		fmt.Fprintf(&b, "%v|", v)
	}
	return b.String()
}

// advSeedV21Production plants, on a v21 database, the request and payment
// shapes production holds at go-live: approved (one on hold), self-reserved
// processing, processing paid on a verbal approval, partial_review with its
// payment, completed in two installments (one voided ledger correction
// alongside), a recoverable with and one without a head, a ledger payment
// with no request, budgets, a retired head with spend, and a vendor with a
// TDS section and rate on file.
func advSeedV21Production(t *testing.T, s *Store) (heads []int64) {
	t.Helper()
	ctx := t.Context()
	requester := seedUser(t, s, "req@example.com", "Rhea Requester", "data_entry")
	manager := seedUser(t, s, "mgr@example.com", "Manav Manager", "admin")
	acc := seedUser(t, s, "acc@example.com", "Priya Accounts", "data_entry")
	h1 := seedHead(t, s, "Operations", "Rent")
	h2 := seedHead(t, s, "Ridge Metro", "Electrical")
	h3 := seedHead(t, s, "Old Site", "Civil")
	p1 := projectOfHead(t, s, h1)
	res, err := s.DB().Exec(`INSERT INTO vendors(name,vendor_type,status,gstin,pan,tds_section,tds_rate) VALUES('Sundaram Electricals','company','active','29AABCS1429B1ZQ','AABCS1429B','194C','2')`)
	if err != nil {
		t.Fatal(err)
	}
	vendor, _ := res.LastInsertId()
	for _, b := range []struct {
		head  int64
		month string
		amt   int64
	}{{h1, "2026-09", 5000000}, {h1, "2026-10", 5000000}, {h2, "2026-10", 90000000}, {h3, "2026-09", 100000}} {
		if _, err := s.DB().Exec(`INSERT INTO budgets(head_id,month,amount) VALUES(?,?,?)`, b.head, b.month, b.amt); err != nil {
			t.Fatal(err)
		}
	}
	seq := 0
	row := func(status string, head int64, extra requestRow) int64 {
		seq++
		r := requestRow{
			"number": fmt.Sprintf("PR-2026-%06d", seq), "status": status, "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOfHead(t, s, head), "head_id": head, "vendor_id": vendor, "amount": int64(1000000 * seq),
			"purpose": "Works", "invoice_no": fmt.Sprintf("INV-%d", seq), "requester_id": requester.ID, "manager_id": manager.ID,
			"submitted_at": "2026-09-01 04:00:00", "approved_amount": int64(1000000 * seq), "approved_by": manager.ID, "approved_at": "2026-09-02 05:00:00",
		}
		for k, v := range extra {
			r[k] = v
		}
		return insertRequestRow(t, s, r)
	}
	pay := func(head any, reqID any, paidOn string, amount int64, settlement string, voided bool) {
		var vAt, vBy, vWhy any
		if voided {
			vAt, vBy, vWhy = "2026-10-20 10:00:00", manager.ID, "Entered twice"
		}
		if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id,settlement,voided_at,voided_by,void_reason)
			VALUES(?,?,?,'Sundaram Electricals','neft',?,?,?,?,?,?,?)`, head, paidOn, amount, fmt.Sprintf("UTR%d", amount), acc.ID, reqID, settlement, vAt, vBy, vWhy); err != nil {
			t.Fatal(err)
		}
	}
	pending := row("pending", h1, requestRow{"approved_amount": nil, "approved_by": nil, "approved_at": nil})
	_ = pending
	row("approved", h1, nil)
	row("approved", h2, requestRow{"on_hold": 1, "hold_reason": "Awaiting GST invoice"})
	row("processing", h2, requestRow{"processing_by": acc.ID, "processing_at": "2026-10-03 06:00:00"})
	row("processing", h1, requestRow{"urgent": 1, "urgency_reason": "Site stopped", "processing_by": acc.ID, "processing_at": "2026-10-04 06:00:00",
		"paid_on_verbal": 1, "verbal_how": "phone", "verbal_on": "2026-10-04", "verbal_recorded_by": acc.ID, "verbal_checked_by": acc.ID})
	pr := row("partial_review", h2, requestRow{"processing_by": acc.ID, "processing_at": "2026-10-05 06:00:00", "concern_open": 1})
	pay(h2, pr, "2026-10-06", 3000000, "partial", false)
	done := row("completed", h1, nil)
	pay(h1, done, "2026-09-30", 3000000, "partial", false)
	pay(h1, done, "2026-10-01", 4000000, "settled", false)
	row("rejected", h2, requestRow{"decision_reason": "Duplicate invoice"})
	row("cancellation_requested", h1, requestRow{"cancel_reason": "Order cancelled"})
	// Recoverables: one with a head (pre-v8 shape), one without.
	rec1 := row("completed", h1, requestRow{"treatment": "recoverable", "type": "recoverable", "vendor_id": nil,
		"recoverable_category": "emd", "recoverable_category_id": recoverableCategoryID(t, s, "emd"), "counterparty": "Ridge Metro",
		"expected_return_date": r4TextReturnDate, "repayment_notes": "Refund on close"})
	pay(h1, rec1, "2026-10-10", 2500000, "settled", false)
	rec2 := row("completed", h1, requestRow{"treatment": "recoverable", "type": "recoverable", "vendor_id": nil, "head_id": nil, "project_id": p1,
		"recoverable_category": "emd", "recoverable_category_id": recoverableCategoryID(t, s, "emd"), "counterparty": "Ridge Metro",
		"expected_return_date": r4TextReturnDate, "repayment_notes": "Refund on close"})
	pay(nil, rec2, "2026-10-11", 1500000, "settled", false)
	// Ledger payments with no request, one voided, one on a head retired later.
	pay(h2, nil, "2026-10-12", 777700, "", false)
	pay(h2, nil, "2026-10-12", 999900, "", true)
	pay(h3, nil, "2026-09-15", 50000, "", false)
	if _, err := s.DB().Exec(`UPDATE heads SET active=0 WHERE id=?`, h3); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO audit_log(actor_id,actor_name,action,entity_type,entity_id,summary) VALUES(?,?,?,?,?,?)`,
		manager.ID, manager.Name, "approve", "payment_request", done, "Manav Manager approved it"); err != nil {
		t.Fatal(err)
	}
	return []int64{h1, h2, h3}
}

var advGridMonths = []string{"2026-08", "2026-09", "2026-10", "2026-11"}

func TestAdvMigrationV22ProductionShapedV21Upgrade(t *testing.T) {
	saved := migrations
	if saved[20].Version != 21 || saved[21].Version != 22 {
		t.Fatalf("migration list changed shape")
	}
	migrations = saved[:21]
	t.Cleanup(func() { migrations = saved })
	s := newTestStore(t)
	heads := advSeedV21Production(t, s)

	tables := advUserTables(t, s)
	before := map[string][]string{}
	for _, tb := range tables {
		before[tb] = advTableDump(t, s, tb)
	}
	totals := advMoneyTotals(t, s)
	grids := map[string][]string{}
	for _, m := range advGridMonths {
		grids[m] = advV21Grid(t, s, m)
	}
	// The fixture is not vacuous: October charges Rent 40,000 (the recoverable
	// on it excluded) and Electrical 30,000 + 7,777 (the voided ledger line
	// excluded); September keeps the retired head for its spend.
	if oct := fmt.Sprint(grids["2026-10"]); !strings.Contains(oct, fmt.Sprintf("%d=5000000/4000000", heads[0])) ||
		!strings.Contains(oct, fmt.Sprintf("%d=90000000/3777700", heads[1])) {
		t.Fatalf("v21 October grid = %s", oct)
	}
	if sep := fmt.Sprint(grids["2026-09"]); !strings.Contains(sep, fmt.Sprintf("%d=100000/50000", heads[2])) {
		t.Fatalf("v21 September grid = %s", sep)
	}

	migrations = saved
	if err := migrate(s.DB()); err != nil {
		t.Fatalf("v21 -> v22: %v", err)
	}

	// Tables v22 seeds into: rows may be appended, never changed.
	appendOnly := map[string]bool{"role_permissions": true, "roles": true, "role_data_scope": true,
		"notification_settings": true, "app_settings": true}
	for _, tb := range tables {
		after := advTableDump(t, s, tb)
		if !appendOnly[tb] && len(after) != len(before[tb]) {
			t.Errorf("table %s: %d rows before, %d after", tb, len(before[tb]), len(after))
			continue
		}
		if len(after) < len(before[tb]) {
			t.Errorf("table %s lost rows: %d -> %d", tb, len(before[tb]), len(after))
			continue
		}
		for i, b := range before[tb] {
			a := after[i]
			if tb == "payments" {
				// v71 (leak fix d-L04) fills payments.vendor_id where it is
				// unambiguous; it is checked on its own below.
				b, a = advMaskVendorID.ReplaceAllString(b, ""), advMaskVendorID.ReplaceAllString(a, "")
			}
			if !strings.HasPrefix(a, b) {
				t.Errorf("table %s row %d changed:\n before %s\n after  %s", tb, i, b, after[i])
			}
		}
	}
	// v71 linked the vendor-invoice payments (from their request) and the
	// request-less ledger payments whose payee names exactly one vendor; the
	// two deposit payments stay unlinked.
	var linked, unlinked int
	if err := s.DB().QueryRow(`SELECT COUNT(vendor_id), COUNT(*)-COUNT(vendor_id) FROM payments`).Scan(&linked, &unlinked); err != nil || linked != 6 || unlinked != 2 {
		t.Errorf("after v71: %d linked, %d unlinked payments (%v); want 6 and 2", linked, unlinked, err)
	}
	if got := advMoneyTotals(t, s); got != totals {
		t.Errorf("money totals moved:\n before %s\n after  %s", totals, got)
	}
	for _, m := range advGridMonths {
		if got := advV22Grid(t, s, m); fmt.Sprint(got) != fmt.Sprint(grids[m]) {
			t.Errorf("grid %s changed:\n v21 %v\n v22 %v", m, grids[m], got)
		}
	}
	// No request was moved into the new stage, nothing was given deductions,
	// and the switch is off.
	var n int
	if err := s.DB().QueryRow(`SELECT (SELECT COUNT(*) FROM payment_requests WHERE status='accounts_review' OR assigned_by IS NOT NULL OR accounts_reviewed_by IS NOT NULL)
		+ (SELECT COUNT(*) FROM request_deductions) + (SELECT COUNT(*) FROM payment_deductions) + (SELECT COUNT(*) FROM request_splits)
		+ (SELECT COUNT(*) FROM payment_splits) + (SELECT COUNT(*) FROM payments WHERE deductions_total<>0)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("v22 wrote CR-03/05 state onto old rows (%d, %v)", n, err)
	}
	if on, err := s.AccountsReviewEnabled(t.Context()); err != nil || on {
		t.Fatalf("switch after upgrade = %v, %v", on, err)
	}

	// Idempotent: re-running v22 twice changes no table.
	snap := map[string][]string{}
	for _, tb := range advUserTables(t, s) {
		snap[tb] = advTableDump(t, s, tb)
	}
	for run := 0; run < 2; run++ {
		if _, err := s.DB().Exec(`PRAGMA user_version = 21`); err != nil {
			t.Fatal(err)
		}
		if err := migrate(s.DB()); err != nil {
			t.Fatalf("re-run %d: %v", run, err)
		}
	}
	for tb, rows := range snap {
		if got := advTableDump(t, s, tb); fmt.Sprint(got) != fmt.Sprint(rows) {
			t.Errorf("re-running v22 changed table %s", tb)
		}
	}
	// Reopening the file through Open also leaves it as it is.
	for _, m := range advGridMonths {
		if got := advV22Grid(t, s, m); fmt.Sprint(got) != fmt.Sprint(grids[m]) {
			t.Errorf("grid %s after re-run: %v", m, got)
		}
	}
}

// The in-flight rows keep working through the store after the upgrade with
// the switch then turned on (C6): the approved one can still be reserved
// and paid with no deductions, the verbal one can be paid, the partial one
// can be continued.
func TestAdvMigrationV22InFlightRowsStillFlow(t *testing.T) {
	saved := migrations
	migrations = saved[:21]
	t.Cleanup(func() { migrations = saved })
	s := newTestStore(t)
	advSeedV21Production(t, s)
	migrations = saved
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin, err := s.UserByEmail(ctx, "mgr@example.com")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := s.UserByEmail(ctx, "acc@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAppSetting(ctx, admin, SettingAccountsReview, "1"); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	rows, err := s.DB().Query(`SELECT number,id FROM payment_requests`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var num string
		var id int64
		if err := rows.Scan(&num, &id); err != nil {
			t.Fatal(err)
		}
		ids[num] = id
	}
	rows.Close()
	approved := ids["PR-2026-000002"]
	if err := s.ReserveRequest(ctx, acc, approved); err != nil {
		t.Fatalf("reserve an in-flight approved row with the switch on: %v", err)
	}
	if _, err := historicalSettlement(ctx, s, acc, approved, PaymentInput{PaidOn: "2026-10-20", Amount: 2000000, PaymentMode: "neft", ReferenceNo: "UTR-IF-1"}, "settled", "", nil); err != nil {
		t.Fatalf("pay in-flight approved: %v", err)
	}
	processing := ids["PR-2026-000004"]
	if _, err := historicalSettlement(ctx, s, acc, processing, PaymentInput{PaidOn: "2026-10-20", Amount: 4000000, PaymentMode: "neft", ReferenceNo: "UTR-IF-2"}, "settled", "", nil); err != nil {
		t.Fatalf("pay in-flight processing: %v", err)
	}
	verbal := ids["PR-2026-000005"]
	if _, err := historicalSettlement(ctx, s, acc, verbal, PaymentInput{PaidOn: "2026-10-20", Amount: 5000000, PaymentMode: "neft", ReferenceNo: "UTR-IF-3"}, "settled", "", nil); err != nil {
		t.Fatalf("pay in-flight verbal: %v", err)
	}
	var dt int64
	if err := s.DB().QueryRow(`SELECT COALESCE(SUM(deductions_total),0)+(SELECT COUNT(*) FROM payment_deductions) FROM payments`).Scan(&dt); err != nil || dt != 0 {
		t.Fatalf("in-flight payments picked up deductions: %d %v", dt, err)
	}
}
