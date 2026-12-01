package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// v22's new columns, as the CR-03/05 plan names them: {table, declared type,
// NOT NULL, default}.
var v22Columns = []struct {
	table, col, ctype string
	notNull           bool
	dflt              string // "" means no default
}{
	{"payment_requests", "accounts_reviewed_by", "INTEGER", false, ""},
	{"payment_requests", "accounts_reviewed_at", "TEXT", false, ""},
	{"payment_requests", "assigned_by", "INTEGER", false, ""},
	{"payment_requests", "assign_note", "TEXT", true, "''"},
	{"payment_requests", "statutory_category", "TEXT", true, "''"},
	{"payment_requests", "statutory_period", "TEXT", true, "''"},
	{"payment_requests", "challan_ref", "TEXT", true, "''"},
	{"payment_requests", "penalty_amount", "INTEGER", true, "0"},
	{"payment_requests", "pre_cancel_status", "TEXT", true, "''"},
	{"payments", "deductions_total", "INTEGER", true, "0"},
}

// v22Tables are the tables v22 creates.
var v22Tables = []string{"request_deductions", "payment_deductions", "request_splits", "payment_splits", "statutory_categories"}

// columnShape reads one column's declared type, NOT NULL and default.
func columnShape(t *testing.T, s *Store, table, col string) (ctype string, notNull bool, dflt string, found bool) {
	t.Helper()
	rows, err := s.DB().Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, nn, pk int
		var name, typ string
		var d *string
		if err := rows.Scan(&cid, &name, &typ, &nn, &d, &pk); err != nil {
			t.Fatal(err)
		}
		if name != col {
			continue
		}
		if d != nil {
			dflt = *d
		}
		return typ, nn == 1, dflt, true
	}
	return "", false, "", false
}

func TestMigrationV22AddsColumnsTablesAndSeed(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	for _, c := range v22Columns {
		ctype, notNull, dflt, found := columnShape(t, s, c.table, c.col)
		if !found {
			t.Fatalf("column %s.%s missing", c.table, c.col)
		}
		if ctype != c.ctype || notNull != c.notNull || dflt != c.dflt {
			t.Fatalf("column %s.%s = %s notnull=%v default=%q, want %s notnull=%v default=%q",
				c.table, c.col, ctype, notNull, dflt, c.ctype, c.notNull, c.dflt)
		}
	}
	for _, table := range v22Tables {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("table %s missing (%v)", table, err)
		}
	}
	var idx int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND tbl_name='payment_requests'
		AND sql LIKE '%type%statutory_category%statutory_period%'`).Scan(&idx); err != nil || idx != 1 {
		t.Fatalf("index on payment_requests(type, statutory_category, statutory_period) missing (%d, %v)", idx, err)
	}

	want := []struct{ code, periodKind, scope, authority string }{
		{"tds", "month", "outside", "Income Tax Department (TDS)"},
		{"tcs", "month", "outside", "Income Tax Department (TCS)"},
		{"gst", "month", "outside", "GST — Government of India"},
		{"epf", "month", "split", "EPFO"},
		{"esi", "month", "split", "ESIC"},
		{"pt", "month", "split", "Professional Tax — State Government"},
		{"income_tax", "quarter_or_fy", "outside", "Income Tax Department"},
	}
	cats, err := s.ListStatutoryCategories(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cats) != len(want) {
		t.Fatalf("statutory categories = %d, want %d: %+v", len(cats), len(want), cats)
	}
	for i, w := range want {
		c := cats[i]
		if c.Code != w.code || c.PeriodKind != w.periodKind || c.BudgetScope != w.scope || c.DefaultAuthority != w.authority || !c.Active || c.Name == "" {
			t.Fatalf("category %d = %+v, want %+v (active, named)", i, c, w)
		}
		if c.CountsInBudget() != (w.scope == "split") {
			t.Fatalf("category %s CountsInBudget = %v", c.Code, c.CountsInBudget())
		}
		byCode, err := s.StatutoryCategoryByCode(ctx, w.code)
		if err != nil || byCode != c {
			t.Fatalf("StatutoryCategoryByCode(%s) = %+v, %v; want %+v", w.code, byCode, err, c)
		}
	}
	if _, err := s.StatutoryCategoryByCode(ctx, "nope"); err != ErrNotFound {
		t.Fatalf("StatutoryCategoryByCode(nope) err = %v, want ErrNotFound", err)
	}
	if _, err := s.DB().Exec(`UPDATE statutory_categories SET active=0 WHERE code='pt'`); err != nil {
		t.Fatal(err)
	}
	active, err := s.ListStatutoryCategories(ctx, true)
	if err != nil || len(active) != len(want)-1 {
		t.Fatalf("active categories = %d, %v; want %d", len(active), err, len(want)-1)
	}

	if v, err := s.AppSetting(ctx, SettingAccountsReview); err != nil || v != "0" {
		t.Fatalf("setting %s = %q, %v; want \"0\"", SettingAccountsReview, v, err)
	}
	if on, err := s.AccountsReviewEnabled(ctx); err != nil || on {
		t.Fatalf("AccountsReviewEnabled = %v, %v; want false", on, err)
	}
	if _, err := s.DB().Exec(`UPDATE app_settings SET value='1' WHERE key=?`, SettingAccountsReview); err != nil {
		t.Fatal(err)
	}
	if on, err := s.AccountsReviewEnabled(ctx); err != nil || !on {
		t.Fatalf("AccountsReviewEnabled after '1' = %v, %v; want true", on, err)
	}

	// The three notification rules, after v21's.
	rules := []struct {
		event string
		flags [3]bool // requester, manager, accounts
		order int
	}{
		{"accounts_review_needed", [3]bool{false, false, true}, 26},
		{"request_assigned", [3]bool{false, false, true}, 27},
		{"request_sent_back", [3]bool{true, true, false}, 28},
	}
	for _, w := range rules {
		var subject, body, label string
		var email, req, mgr, acct, order int
		if err := s.DB().QueryRow(`SELECT label,email_enabled,include_requester,include_manager,include_accounts,subject_template,body_template,sort_order
			FROM notification_settings WHERE event=?`, w.event).Scan(&label, &email, &req, &mgr, &acct, &subject, &body, &order); err != nil {
			t.Fatalf("rule %s missing: %v", w.event, err)
		}
		if got := [3]bool{req == 1, mgr == 1, acct == 1}; got != w.flags {
			t.Fatalf("rule %s flags = %v, want %v", w.event, got, w.flags)
		}
		if order != w.order || email != 0 || label == "" || subject == "" || body == "" {
			t.Fatalf("rule %s order=%d email=%d label=%q subject=%q", w.event, order, email, label, subject)
		}
		for _, m := range seededTokenPattern.FindAllStringSubmatch(subject+body, -1) {
			if key := strings.TrimSpace(m[1]); !notifyTokenVocabulary[key] {
				t.Fatalf("rule %s uses unknown token %q", w.event, key)
			}
		}
		switch notificationKind(w.event) {
		case "activity", "mention", "reminder":
		default:
			t.Fatalf("rule %s lands in no notification bucket", w.event)
		}
	}
}

// v22TableCounts counts the rows of every table v22 writes to.
func v22TableCounts(t *testing.T, s *Store) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, table := range append([]string{"roles", "role_permissions", "role_data_scope", "notification_settings", "app_settings"}, v22Tables...) {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		out[table] = n
	}
	return out
}

func TestMigrationV22IsIdempotent(t *testing.T) {
	s := newTestStore(t)
	before := v22TableCounts(t, s)
	for run := 0; run < 2; run++ {
		if _, err := s.DB().Exec(`PRAGMA user_version = 21`); err != nil {
			t.Fatal(err)
		}
		if err := migrate(s.DB()); err != nil {
			t.Fatalf("re-running v22 (run %d): %v", run, err)
		}
	}
	if after := v22TableCounts(t, s); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("re-running v22 changed row counts:\n before %v\n after  %v", before, after)
	}
	// An administrator's edit to the Accounts Manager role survives a re-run.
	am := roleIDByName(t, s, "Accounts Manager")
	if _, err := s.DB().Exec(`DELETE FROM role_permissions WHERE role_id=? AND resource='reservation' AND action='assign'`, am); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`PRAGMA user_version = 21`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}
	grants, _, err := s.RolePermissions(context.Background(), am)
	if err != nil {
		t.Fatal(err)
	}
	if hasGrant(grants, Grant{"reservation", "assign"}) {
		t.Fatal("re-running v22 reset the administrator's edit to the Accounts Manager role")
	}
}

// A database built by v1..v21 holding approved and processing requests and a
// ledger payment, upgraded to v22: every old column of every old row is as it
// was, the new columns hold their defaults, and the statuses do not move.
func TestMigrationV22LeavesV21RowsUntouched(t *testing.T) {
	saved := migrations
	if saved[20].Version != 21 || saved[21].Version != 22 {
		t.Fatalf("migration list changed shape: v%d, then v%d", saved[20].Version, saved[21].Version)
	}
	migrations = saved[:21]
	t.Cleanup(func() { migrations = saved })
	s := newTestStore(t)
	if has, err := columnExistsDB(s, "payment_requests", "assigned_by"); err != nil || has {
		t.Fatalf("v21 database already has assigned_by (%v)", err)
	}

	requester := seedUser(t, s, "req@example.com", "Rhea Requester", "data_entry")
	manager := seedUser(t, s, "mgr@example.com", "Manav Manager", "admin")
	acc := seedUser(t, s, "acc@example.com", "Priya Accounts", "data_entry")
	headID := seedHead(t, s, "Operations", "Rent")
	base := requestRow{
		"treatment": "budget", "type": "vendor_invoice",
		"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": int64(500000),
		"purpose": "Office rent", "vendor_payee": "Acme Landlord",
		"requester_id": requester.ID, "manager_id": manager.ID, "submitted_at": "2026-10-01 10:00:00",
		"approved_amount": int64(500000), "approved_by": manager.ID, "approved_at": "2026-10-02 10:00:00",
	}
	row := func(number, status string, extra requestRow) requestRow {
		out := requestRow{"number": number, "status": status}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	ids := []int64{
		insertRequestRow(t, s, row("PR-2026-000001", "approved", nil)),
		insertRequestRow(t, s, row("PR-2026-000002", "processing", requestRow{"processing_by": acc.ID, "processing_at": "2026-10-03 10:00:00"})),
	}
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,?)`,
		headID, "2026-10-05", 200000, "Acme Landlord", acc.ID, ids[1], "partial"); err != nil {
		t.Fatal(err)
	}
	before := map[int64]string{}
	for _, id := range ids {
		before[id] = advRowSnapshot(t, s, id)
	}
	payBefore := paymentRowSnapshot(t, s)

	migrations = saved[:22]
	if err := migrate(s.DB()); err != nil {
		t.Fatalf("v21 -> v22: %v", err)
	}
	var version int
	if err := s.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 22 {
		t.Fatalf("user_version = %d, %v; want 22", version, err)
	}
	for _, id := range ids {
		after := advRowSnapshot(t, s, id)
		if !strings.HasPrefix(after, before[id]) {
			t.Fatalf("request %d old columns changed:\n before %s\n after  %s", id, before[id], after)
		}
		for _, want := range []string{"accounts_reviewed_by=<nil>;", "accounts_reviewed_at=<nil>;", "assigned_by=<nil>;",
			"assign_note=;", "statutory_category=;", "statutory_period=;", "challan_ref=;", "penalty_amount=0;", "pre_cancel_status=;"} {
			if !strings.Contains(after, want) {
				t.Fatalf("request %d after v22 lacks default %q: %s", id, want, after)
			}
		}
	}
	if got := requestStatus(t, s, ids[0]); got != "approved" {
		t.Fatalf("approved request is now %q", got)
	}
	if got := requestStatus(t, s, ids[1]); got != "processing" {
		t.Fatalf("processing request is now %q", got)
	}
	payAfter := paymentRowSnapshot(t, s)
	if !strings.HasPrefix(payAfter, strings.TrimSuffix(payBefore, "\n")) || !strings.Contains(payAfter, "deductions_total=0;") {
		t.Fatalf("payment changed:\n before %s\n after  %s", payBefore, payAfter)
	}
	// The store reads the upgraded rows, once the later migrations have added
	// the columns it now selects too (v59's verbal giver, for one).
	migrations = saved
	if err := migrate(s.DB()); err != nil {
		t.Fatalf("v22 -> latest: %v", err)
	}
	r, err := s.Request(context.Background(), ids[1])
	if err != nil {
		t.Fatal(err)
	}
	if r.AssignedBy != nil || r.AccountsReviewedBy != nil || r.PaidAmount != 200000 {
		t.Fatalf("upgraded request reads %+v", r)
	}
}

// paymentRowSnapshot renders every payments row, column by column.
func paymentRowSnapshot(t *testing.T, s *Store) string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT * FROM payments ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var b strings.Builder
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for i, c := range cols {
			fmt.Fprintf(&b, "%s=%v;", c, vals[i])
		}
		b.WriteString("\n")
	}
	return b.String()
}

// roleIDByName returns a role's id by name.
func roleIDByName(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	var id int64
	if err := s.DB().QueryRow(`SELECT id FROM roles WHERE lower(name)=lower(?)`, name).Scan(&id); err != nil {
		t.Fatalf("role %q: %v", name, err)
	}
	return id
}

// grantKeys renders grants as sorted "resource:action" strings.
func grantKeys(grants []Grant) []string {
	out := make([]string, 0, len(grants))
	for _, g := range grants {
		out = append(out, g.Resource+":"+g.Action)
	}
	sort.Strings(out)
	return out
}

func TestAccountsManagerRoleHasAccountsGrantsPlusReview(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	var isSystem int
	am := roleIDByName(t, s, "Accounts Manager")
	if err := s.DB().QueryRow(`SELECT is_system FROM roles WHERE id=?`, am).Scan(&isSystem); err != nil || isSystem != 0 {
		t.Fatalf("Accounts Manager is_system = %d, %v; want an editable (non-system) role", isSystem, err)
	}
	accGrants, accScopes, err := s.RolePermissions(ctx, systemRoleID(t, s, "Accounts"))
	if err != nil {
		t.Fatal(err)
	}
	amGrants, amScopes, err := s.RolePermissions(ctx, am)
	if err != nil {
		t.Fatal(err)
	}
	extras := []Grant{
		{"accounts_review", "approve"}, {"accounts_review", "return"},
		{"reservation", "assign"}, {"reservation", "reassign"}, {"reservation", "release"},
		{"request", "create_statutory"}, {"statutory_category", "view"},
		{"request", "create"}, {"request", "edit"}, {"request", "withdraw"}, {"request", "reraise"},
		{"payment", "pay_verbal"},
		// Monthly plans and Budgets, read only (v53).
		{"month", "view"}, {"budget", "view"},
		// Reversing or correcting a request's payment (v54's role default).
		{"payment", "reverse"},
	}
	want := map[string]bool{}
	for _, g := range append(append([]Grant(nil), accGrants...), extras...) {
		want[g.Resource+":"+g.Action] = true
	}
	var wantKeys []string
	for k := range want {
		wantKeys = append(wantKeys, k)
	}
	sort.Strings(wantKeys)
	if got := grantKeys(amGrants); fmt.Sprint(got) != fmt.Sprint(wantKeys) {
		t.Fatalf("Accounts Manager grants =\n %v\nwant\n %v", got, wantKeys)
	}
	if fmt.Sprint(amScopes) != fmt.Sprint(accScopes) {
		t.Fatalf("Accounts Manager scopes = %v, want the Accounts role's %v", amScopes, accScopes)
	}
	// The plain Accounts role gains nothing.
	for _, g := range extras[:2] {
		if hasGrant(accGrants, g) {
			t.Fatalf("the Accounts role was given %s:%s", g.Resource, g.Action)
		}
	}
}

func TestAdministratorHoldsEveryNewAction(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	newActions := []Grant{
		{"accounts_review", "approve"}, {"accounts_review", "return"},
		{"reservation", "assign"}, {"request", "create_statutory"},
		{"statutory_category", "view"}, {"statutory_category", "edit"},
	}
	for _, g := range newActions {
		if !ValidGrant(g.Resource, g.Action) {
			t.Fatalf("%s:%s is not in the vocabulary", g.Resource, g.Action)
		}
	}
	admin := systemRoleID(t, s, "Admin")
	// An installed v21 database: the Admin role lacks the new actions.
	for _, g := range newActions {
		if _, err := s.DB().Exec(`DELETE FROM role_permissions WHERE role_id=? AND resource=? AND action=?`, admin, g.Resource, g.Action); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`PRAGMA user_version = 21`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatal(err)
	}
	grants, _, err := s.RolePermissions(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range newActions {
		if !hasGrant(grants, g) {
			t.Fatalf("Admin lacks %s:%s after v22", g.Resource, g.Action)
		}
	}
	if len(grants) != len(AllGrants()) {
		t.Fatalf("Admin holds %d grants, the vocabulary has %d", len(grants), len(AllGrants()))
	}
}
