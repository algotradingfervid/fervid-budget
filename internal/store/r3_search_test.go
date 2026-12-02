package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// R3 SEARCH (PERF-03, R3-14; QUA-04; QUA-05). The request search reads an
// FTS5 trigram index (request_search) when the viewer's scope is wider than
// their own, and must find exactly the rows the LIKE search finds.

// searchLegacyIDs is the request search as a plain LIKE over the viewer's
// scope, with no index: the six fields, plus (leak fix e-L03) the project and
// head names of the row and of every split line, and the payee as
// requestPayeeSQL names it (e-L02: an employee payment's payee is its
// requester). The needle is the
// trimmed search text, wildcards escaped and not lower-cased (QUA-05: LIKE
// already ignores ASCII case, and lower-casing in Go made "Émile" miss
// "Émile").
//
// A search of several words finds the rows where every word matches some
// field (F6): the intersection of each word's LIKE result. Words are split
// on whitespace, and a lone "/" is not a word.
func searchLegacyIDs(t *testing.T, s *Store, scope string, viewerID int64, query string) []int64 {
	t.Helper()
	var words []string
	for _, w := range strings.Fields(query) {
		if w != "/" {
			words = append(words, w)
		}
	}
	if len(words) < 2 {
		return searchLegacyWordIDs(t, s, scope, viewerID, query)
	}
	out := searchLegacyWordIDs(t, s, scope, viewerID, words[0])
	for _, w := range words[1:] {
		next := searchLegacyWordIDs(t, s, scope, viewerID, w)
		out = slices.DeleteFunc(out, func(id int64) bool { return !slices.Contains(next, id) })
	}
	return out
}

// searchLegacyWordIDs is searchLegacyIDs for one word (or the whole text).
func searchLegacyWordIDs(t *testing.T, s *Store, scope string, viewerID int64, query string) []int64 {
	t.Helper()
	q := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(query))
	if q == "" {
		t.Fatalf("searchLegacyIDs needs a search")
	}
	scopeSQL, args := requestScopeSQL("r", scope, viewerID)
	needle := "%" + q + "%"
	args = append(args, needle, needle, needle, needle, needle, needle, needle, needle, needle)
	rows, err := s.DB().QueryContext(t.Context(), `SELECT r.id FROM payment_requests r
 JOIN users ru ON ru.id=r.requester_id LEFT JOIN vendors v ON v.id=r.vendor_id
 LEFT JOIN projects p ON p.id=r.project_id LEFT JOIN heads h ON h.id=r.head_id
 WHERE `+scopeSQL+` AND (r.number LIKE ? ESCAPE '\' OR r.purpose LIKE ? ESCAPE '\'
 OR r.short_title LIKE ? ESCAPE '\' OR r.invoice_no LIKE ? ESCAPE '\'
 OR COALESCE(v.name,CASE WHEN r.type IN ('reimbursement','employee_advance') THEN NULL ELSE r.vendor_payee END) LIKE ? ESCAPE '\'
 OR ru.name LIKE ? ESCAPE '\' OR p.name LIKE ? ESCAPE '\' OR h.name LIKE ? ESCAPE '\'
 OR EXISTS(SELECT 1 FROM request_splits rs JOIN projects sp ON sp.id=rs.project_id JOIN heads sh ON sh.id=rs.head_id
	WHERE rs.request_id=r.id AND (sp.name LIKE ? ESCAPE '\' OR sh.name LIKE ? ESCAPE '\'))) ORDER BY r.id`, append(args, needle)...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// searchListedIDs is what the request list finds for the search, sorted by id.
func searchListedIDs(t *testing.T, s *Store, opts RequestListOptions) []int64 {
	t.Helper()
	opts.Limit = RequestsUnlimited
	reqs, err := s.ListRequests(t.Context(), opts)
	if err != nil {
		t.Fatalf("ListRequests %+v: %v", opts, err)
	}
	out := make([]int64, 0, len(reqs))
	for _, r := range reqs {
		out = append(out, r.ID)
	}
	slices.Sort(out)
	return out
}

// searchIndexDrift counts request_search rows that disagree with the columns
// they index, plus requests with no row and rows with no request; 0 means
// the triggers kept the index exact.
func searchIndexDrift(t *testing.T, s *Store) int {
	t.Helper()
	var drift, orphans int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM payment_requests r
 LEFT JOIN users ru ON ru.id=r.requester_id LEFT JOIN vendors v ON v.id=r.vendor_id
 LEFT JOIN request_search f ON f.rowid=r.id
 WHERE f.rowid IS NULL OR f.number IS NOT r.number OR f.short_title IS NOT r.short_title
 OR f.purpose IS NOT r.purpose OR f.invoice_no IS NOT r.invoice_no
 OR f.payee IS NOT COALESCE(v.name,r.vendor_payee) OR f.requester IS NOT ru.name`).Scan(&drift); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM request_search WHERE rowid NOT IN (SELECT id FROM payment_requests)`).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO request_search(request_search) VALUES('integrity-check')`); err != nil {
		t.Fatalf("request_search integrity-check: %v", err)
	}
	return drift + orphans
}

// searchMixedData plants requests whose searchable text mixes ASCII case,
// Indian scripts, accented Latin, LIKE wildcards and short words, with some
// payees named by a vendor and some typed. It returns the requester, the
// approver and the vendor id.
func searchMixedData(t *testing.T, s *Store) (User, User, int64) {
	t.Helper()
	requester := seedUser(t, s, "ramesh@example.com", "ரமேஷ் குமார்", "data_entry")
	other := seedUser(t, s, "rajesh@example.com", "राजेश शर्मा", "data_entry")
	manager := seedUser(t, s, "manager@example.com", "Émile Manager", "admin")
	headID := seedHead(t, s, "Operations", "Rent")
	vendorID := seedVendorNamed(t, s, "Sundaram Électricals")
	rows := []struct {
		requester                      int64
		title, purpose, invoice, payee string
		vendor                         bool
	}{
		{requester.ID, "Office rent", "Rent for October", "INV/2026/0042", "Acme Landlord", false},
		{requester.ID, "ಬೆಂಗಳೂರು office", "Kannada title, ASCII purpose", "", "Émile Traders", false},
		{other.ID, "100% advance", "Pay 100% upfront", "INV_7", "émile lowercase", false},
		{other.ID, "Cables", "under_score in purpose", "inv-0042", "", true},
		{other.ID, "Diesel", "डीज़ल जनरेटर के लिए", "", "Kumar & Sons", false},
		{requester.ID, "ab", "x", "a", "PR-in-payee", false},
		{other.ID, "RENT deposit", `He said "quoted" text`, "", "", true},
	}
	for i, r := range rows {
		row := requestRow{
			"number": fmt.Sprintf("PR-2026-%06d", i+1), "status": []string{"pending", "approved", "completed", "rejected"}[i%4],
			"treatment": "budget", "type": "vendor_invoice", "project_id": projectOfHead(t, s, headID), "head_id": headID,
			"amount": int64(1000 * (i + 1)), "short_title": r.title, "purpose": r.purpose, "invoice_no": r.invoice,
			"vendor_payee": r.payee, "requester_id": r.requester, "manager_id": manager.ID,
		}
		if r.vendor {
			row["vendor_id"] = vendorID
		}
		insertRequestRow(t, s, row)
	}
	return requester, manager, vendorID
}

// searchQueries are the searches compared: partial words, the "PR-" prefix,
// case, Indian scripts, accented Latin, wildcards, quotes, and searches too
// short for a trigram.
var searchQueries = []string{
	"PR-", "pr-", "PR-2026-0000", "000004", "rent", "RENT", "ent", " Rent ", "Office rent", "rent office",
	"Émile", "émile", "mile", "MILE", "Électricals", "électricals", "sundaram",
	"குமார்", "ரமேஷ்", "मेश", "शर्मा", "ಬೆಂಗ", "डीज़ल", "ज़",
	"100%", "%", "_", "r_s", "INV/2026", "0042", "inv", `"quoted"`, `"`, "ab", "a", "zzz", "&",
	// NUL, which FTS5 refuses in a MATCH: the search is LIKE alone.
	"a\x00bc", "\x00\x00\x00", "rent\x00",
}

func TestSearchIndexFindsExactlyWhatLikeFinds(t *testing.T) {
	s := newTestStore(t)
	requester, manager, _ := searchMixedData(t, s)
	scopes := []struct {
		scope  string
		viewer int64
	}{{ScopeAll, manager.ID}, {ScopeAssigned, manager.ID}, {ScopeOwn, requester.ID}}
	matched := 0
	for _, sc := range scopes {
		for _, q := range searchQueries {
			want := searchLegacyIDs(t, s, sc.scope, sc.viewer, q)
			matched += len(want)
			opts := RequestListOptions{Scope: sc.scope, ViewerID: sc.viewer, Query: q, Bucket: "all"}
			if got := searchListedIDs(t, s, opts); !slices.Equal(got, want) {
				t.Errorf("scope %s, search %q: list found %v, LIKE finds %v", sc.scope, q, got, want)
			}
			if n, err := s.CountRequests(t.Context(), opts); err != nil || n != len(want) {
				t.Errorf("scope %s, search %q: CountRequests = %d, %v; LIKE finds %d", sc.scope, q, n, err, len(want))
			}
			counts, err := s.RequestTabCounts(t.Context(), opts)
			if err != nil || counts["all"] != len(want) {
				t.Errorf("scope %s, search %q: all tab = %d, %v; LIKE finds %d", sc.scope, q, counts["all"], err, len(want))
			}
		}
	}
	if matched == 0 {
		t.Fatal("no search matched anything: the comparison proves nothing")
	}
	// The searches typed as displayed find their rows (QUA-05).
	for _, q := range []string{"Émile Traders", "ரமேஷ் குமார்", "Sundaram Électricals", "PR-2026-000003"} {
		if ids := searchListedIDs(t, s, RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: q}); len(ids) == 0 {
			t.Errorf("search %q typed as displayed finds nothing", q)
		}
	}
}

func TestSearchIndexServesAllScopeOnly(t *testing.T) {
	s := newTestStore(t)
	requester, manager, _ := searchMixedData(t, s)
	plan := func(opts RequestListOptions) string {
		q, args := requestListQuery(RequestPageOptions{RequestListOptions: opts})
		rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			b.WriteString(detail + "\n")
		}
		return b.String()
	}
	if p := plan(RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: "rent"}); !strings.Contains(p, "request_search") {
		t.Errorf("scope all: the search does not read the index:\n%s", p)
	}
	// Assigned and own lists are read through their own narrower indexes.
	for _, sc := range []struct {
		scope  string
		viewer int64
	}{{ScopeAssigned, manager.ID}, {ScopeOwn, requester.ID}} {
		if p := plan(RequestListOptions{Scope: sc.scope, ViewerID: sc.viewer, Query: "rent"}); strings.Contains(p, "request_search") {
			t.Errorf("scope %s reads the index, though its own index is narrower:\n%s", sc.scope, p)
		}
	}
	// A search shorter than a trigram cannot use the index; it still searches.
	if p := plan(RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: "ab"}); strings.Contains(p, "request_search") {
		t.Errorf("a two-character search reads the index, which finds nothing that short:\n%s", p)
	}
}

func TestSearchIndexFollowsEveryWrite(t *testing.T) {
	s := newTestStore(t)
	_, manager, vendorID := searchMixedData(t, s)
	if n := searchIndexDrift(t, s); n != 0 {
		t.Fatalf("after inserts the index disagrees with %d rows", n)
	}
	found := func(q string) []int64 {
		return searchListedIDs(t, s, RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: q})
	}
	steps := []struct {
		name, sql, gone, now string
	}{
		{"title edit", `UPDATE payment_requests SET short_title='Generator hire' WHERE number='PR-2026-000005'`, "Diesel", "Generator hire"},
		{"purpose edit", `UPDATE payment_requests SET purpose='Quarterly lease' WHERE number='PR-2026-000001'`, "October", "Quarterly lease"},
		{"invoice edit", `UPDATE payment_requests SET invoice_no='BILL-981' WHERE number='PR-2026-000001'`, "INV/2026", "BILL-981"},
		{"typed payee edit", `UPDATE payment_requests SET vendor_payee='Zeta Movers' WHERE number='PR-2026-000005'`, "Kumar & Sons", "Zeta Movers"},
		{"vendor rename", fmt.Sprintf(`UPDATE vendors SET name='Velan Wires' WHERE id=%d`, vendorID), "Sundaram", "Velan Wires"},
		{"vendor unlinked", `UPDATE payment_requests SET vendor_id=NULL, vendor_payee='Walk-in shop' WHERE number='PR-2026-000004'`, "", "Walk-in shop"},
		{"requester rename", `UPDATE users SET name='Rajesh Verma' WHERE email='rajesh@example.com'`, "शर्मा", "Rajesh Verma"},
		{"number change", `UPDATE payment_requests SET number='PR-2027-000099' WHERE number='PR-2026-000006'`, "PR-2026-000006", "PR-2027-000099"},
		{"delete", `DELETE FROM payment_requests WHERE number='PR-2026-000007'`, "quoted", ""},
		{"status only", `UPDATE payment_requests SET status='approved' WHERE number='PR-2026-000002'`, "", "ಬೆಂಗ"},
	}
	for _, st := range steps {
		if _, err := s.DB().Exec(st.sql); err != nil {
			t.Fatalf("%s: %v", st.name, err)
		}
		if n := searchIndexDrift(t, s); n != 0 {
			t.Errorf("after %s the index disagrees with %d rows", st.name, n)
		}
		if st.gone != "" {
			if ids := found(st.gone); len(ids) != 0 {
				t.Errorf("after %s, %q still finds %v", st.name, st.gone, ids)
			}
		}
		if st.now != "" {
			if ids := found(st.now); len(ids) == 0 {
				t.Errorf("after %s, %q finds nothing", st.name, st.now)
			}
		}
	}
}

func TestSearchMigrationBackfillsIndex(t *testing.T) {
	s := newTestStore(t)
	_, manager, _ := searchMixedData(t, s)
	// Back to before v38: no index, no triggers.
	for _, stmt := range []string{
		`DROP TRIGGER request_search_insert`, `DROP TRIGGER request_search_update`, `DROP TRIGGER request_search_delete`,
		`DROP TRIGGER request_search_vendor_name`, `DROP TRIGGER request_search_requester_name`,
		`DROP TABLE request_search`, `PRAGMA user_version = 35`,
	} {
		if _, err := s.DB().Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := migrate(s.DB()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if n := searchIndexDrift(t, s); n != 0 {
		t.Fatalf("after the back-fill the index disagrees with %d rows", n)
	}
	var indexed int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM request_search`).Scan(&indexed); err != nil || indexed != 7 {
		t.Fatalf("indexed rows = %d, %v; want 7", indexed, err)
	}
	if ids := searchListedIDs(t, s, RequestListOptions{Scope: ScopeAll, ViewerID: manager.ID, Query: "Émile Traders"}); len(ids) != 1 {
		t.Fatalf("after the back-fill, Émile Traders finds %v", ids)
	}
	// Re-running the migration is safe and leaves one row per request.
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upRequestSearch(tx); err != nil {
		_ = tx.Rollback()
		t.Fatalf("re-run: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if n := searchIndexDrift(t, s); n != 0 {
		t.Fatalf("after a re-run the index disagrees with %d rows", n)
	}
}

// QUA-05: a name typed as it is displayed finds the row on every search.
func TestSearchNameTypedAsDisplayed(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	requester, manager, headID := seedRequestActors(t, s)
	admin := seedUser(t, s, "emile@example.com", "Émile Admin", "admin")
	id := seedApprovedRequest(t, s, 1, requester.ID, manager.ID, headID, 500000, 500000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET vendor_payee='Émile Traders' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	for _, sc := range []struct {
		scope  string
		viewer int64
	}{{ScopeAll, manager.ID}, {ScopeOwn, requester.ID}} {
		for _, q := range []string{"Émile", "Émile Traders", "mile", "Émile traders"} {
			if ids := searchListedIDs(t, s, RequestListOptions{Scope: sc.scope, ViewerID: sc.viewer, Query: q}); len(ids) != 1 {
				t.Errorf("requests, scope %s: %q finds %v", sc.scope, q, ids)
			}
		}
	}
	queue, err := s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeAll, ViewerID: manager.ID, Status: "approved", Query: "Émile", NoCounts: true})
	if err != nil || queue.Total != 1 {
		t.Errorf("accounts queue: Émile finds %d, %v", queue.Total, err)
	}
	if _, err := s.CreatePayment(ctx, admin, PaymentInput{HeadID: headID, PaidOn: time.Now().Format("2006-01-02"), Amount: 100, VendorPayee: "Émile Traders", PaymentMode: "cash", ReferenceNo: "R1"}); err != nil {
		t.Fatal(err)
	}
	pays, err := s.ListPayments(ctx, PaymentListOptions{Scope: ScopeAll, ViewerID: admin.ID, Query: "Émile"})
	if err != nil || len(pays) != 1 {
		t.Errorf("payments: Émile finds %d, %v", len(pays), err)
	}
	audit, err := s.AuditPage(ctx, AuditQuery{Actor: "Émile", Limit: 50})
	if err != nil || audit.Total == 0 {
		t.Errorf("audit actor: Émile finds %d, %v", audit.Total, err)
	}
	if audit, err := s.AuditPage(ctx, AuditQuery{Actor: "émile admin", Limit: 50}); err != nil || audit.Total != 0 {
		// Only ASCII letters fold, on both sides alike: "é" is not "É".
		t.Errorf("audit actor: émile admin finds %d, %v; folding differs from the other searches", audit.Total, err)
	}
	seedVendorNamed(t, s, "Émile Électricals")
	vendors, err := s.ListVendors(ctx, VendorListOptions{Query: "Émile Élec"}, nil)
	if err != nil || len(vendors) != 1 {
		t.Errorf("vendor list: Émile Élec finds %d, %v", len(vendors), err)
	}
	if picked, err := s.SearchVendors(ctx, "Émile", 10); err != nil || len(picked) != 1 {
		t.Errorf("vendor picker: Émile finds %d, %v", len(picked), err)
	}
	if picked, err := s.SearchVendorNames(ctx, "Émile", 10); err != nil || len(picked) != 1 {
		t.Errorf("vendor name picker: Émile finds %d, %v", len(picked), err)
	}
}

// QUA-04: the queue's amount search matches the figure the row shows.
func TestSearchQueueAmountIsTheShownFigure(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	requester, manager, headID := seedRequestActors(t, s)
	approved := seedApprovedRequest(t, s, 1, requester.ID, manager.ID, headID, 1_000_000, 700_000) // ₹10,000 asked, ₹7,000 approved
	part := seedApprovedRequest(t, s, 2, requester.ID, manager.ID, headID, 900_000, 800_000)       // ₹8,000 approved, ₹3,000 paid
	if _, err := s.DB().Exec(`INSERT INTO payments(head_id,paid_on,amount,vendor_payee,payment_mode,reference_no,entered_by,request_id) VALUES(?,?,?,?,?,?,?,?)`,
		headID, time.Now().Format("2006-01-02"), 300_000, "Acme Landlord", "neft", "UTR-1", manager.ID, part); err != nil {
		t.Fatal(err)
	}
	paid := seedApprovedRequest(t, s, 3, requester.ID, manager.ID, headID, 600_000, 400_000) // completed at ₹4,000
	if _, err := s.DB().Exec(`UPDATE payment_requests SET status='completed' WHERE id=?`, paid); err != nil {
		t.Fatal(err)
	}
	find := func(tab, q string) []int64 {
		set, err := s.LinkablePaymentRequests(ctx, LinkableOptions{Scope: ScopeAll, ViewerID: manager.ID, Status: tab, Query: q, NoCounts: true})
		if err != nil {
			t.Fatalf("tab %s, search %q: %v", tab, q, err)
		}
		var ids []int64
		for _, r := range append(set.Available, set.Unavailable...) {
			ids = append(ids, r.ID)
		}
		slices.Sort(ids)
		return ids
	}
	cases := []struct {
		tab, q string
		want   []int64
	}{
		{"approved", "7,000", []int64{approved}},
		{"approved", "7000", []int64{approved}},
		{"approved", "₹7,000.00", []int64{approved}},
		{"approved", "70000", []int64{approved}}, // a part of the paise figure, as before
		{"approved", "10,000", nil},              // asked, not shown
		{"approved", "5,000", []int64{part}},     // remaining approved: 8,000 − 3,000
		{"approved", "8,000", nil},
		{"paid", "4,000", []int64{paid}},
		{"paid", "6,000", nil},
	}
	for _, c := range cases {
		if got := find(c.tab, c.q); !slices.Equal(got, c.want) {
			t.Errorf("tab %s, search %q finds %v; want %v", c.tab, c.q, got, c.want)
		}
	}
}

// The v38 triggers keep request_search exact. A later migration that rebuilds
// payment_requests, vendors or users drops them with the table; this fails
// until it re-creates them.
func TestSearchTriggersExistOnOpen(t *testing.T) {
	s := newTestStore(t)
	for _, want := range []struct{ name, table string }{
		{"request_search_insert", "payment_requests"}, {"request_search_update", "payment_requests"},
		{"request_search_delete", "payment_requests"}, {"request_search_vendor_name", "vendors"},
		{"request_search_requester_name", "users"},
	} {
		var table string
		if err := s.DB().QueryRow(`SELECT tbl_name FROM sqlite_master WHERE type='trigger' AND name=?`, want.name).Scan(&table); err != nil || table != want.table {
			t.Errorf("trigger %s on %q, %v; want it on %s", want.name, table, err, want.table)
		}
	}
}

// QUA-05 for the similar-request warning: a payee typed as displayed matches
// the stored one, ignoring ASCII case only, like every search.
func TestSearchSimilarRequestsPayeeTypedAsDisplayed(t *testing.T) {
	s := newTestStore(t)
	requester, manager, headID := seedRequestActors(t, s)
	id := seedApprovedRequest(t, s, 1, requester.ID, manager.ID, headID, 500000, 500000)
	if _, err := s.DB().Exec(`UPDATE payment_requests SET vendor_payee='Émile Traders' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	for payee, want := range map[string]int{"Émile Traders": 1, " Émile TRADERS ": 1, "Emile Traders": 0, "Zygmunt": 0} {
		got, err := s.SimilarRequests(t.Context(), SimilarRequestOptions{Payee: payee, Amount: 500000, Scope: ScopeAll, ViewerID: manager.ID})
		if err != nil || len(got) != want {
			t.Errorf("payee %q: %d similar, %v; want %d", payee, len(got), err, want)
		}
	}
	// The ASCII control: an all-ASCII payee still ignores case.
	if _, err := s.DB().Exec(`UPDATE payment_requests SET vendor_payee='Acme Landlord' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SimilarRequests(t.Context(), SimilarRequestOptions{Payee: "acme LANDLORD", Amount: 500000, Scope: ScopeAll, ViewerID: manager.ID}); err != nil || len(got) != 1 {
		t.Errorf("acme LANDLORD: %d similar, %v; want 1", len(got), err)
	}
}
