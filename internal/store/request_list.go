// request_list.go answers "which requests" questions: the filtered, paged and
// counted request lists behind the list screens, queues, dashboard panels and
// CSV export, plus the similar-request and duplicate-invoice lookups shown on
// the request form. Every list applies the viewer's request scope in SQL.
package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// openStatuses are the states from which a request can still end in a
// payment: the Open tab, the vendor list's open count and the deactivate-head
// warning all use this one set.
var openStatuses = []string{"pending", "returned", "approved", "accounts_review", "cancellation_requested", "processing", "partial_review"}

// requestBuckets are the status groups behind the list screen's tabs. The
// "needs-me" tab depends on the viewer and is built in requestWhere instead.
var requestBuckets = map[string][]string{
	"open":   openStatuses,
	"closed": {"rejected", "withdrawn", "cancelled", "completed", "completed_partial"},
}

// requestWhere turns the list options into a WHERE clause. The scope comes from
// requestScopeSQL, the one SQL spelling of who may see a request; it fails
// closed, so an empty or unrecognised scope reads no rows. The work-queue
// filters (RoutedToViewer, HeldByViewer, DecidedByViewer) are layered on top of the scope and
// never replace it: a queue must not list a request whose detail page the same
// person is refused.
//
// read says how a search uses request_search (see below); it changes
// nothing else.
func requestWhere(opts RequestListOptions, read searchRead) (string, []any) {
	var where []string
	var args []any
	scopeSQL, scopeArgs := requestScopeSQL("r", opts.Scope, opts.ViewerID)
	// toRecord is the approver's "To approve" filter. OrApprovalToRecord
	// without RoutedToViewer keeps its wider meaning (any approver's verbal
	// pay-outs still to record) and its plain OR below.
	toRecord := len(opts.Statuses) > 0 && opts.OrApprovalToRecord && opts.RoutedToViewer
	if toRecord || opts.DecidedByViewer || (len(opts.Statuses) == 0 && opts.Bucket == "needs-me") {
		// The "To approve" filter and the Needs me tab name the viewer in
		// each of their branches, so each branch reads its own narrow index
		// (PERF-02). The unary + here (and on the approver below) keeps
		// SQLite from walking every request routed to or raised by the viewer
		// through the scope's index instead.
		scopeSQL = `+(` + scopeSQL + `)`
	}
	where = append(where, scopeSQL)
	args = append(args, scopeArgs...)
	if opts.RoutedToViewer {
		if toRecord {
			where = append(where, `+r.manager_id=?`)
		} else {
			where = append(where, `r.manager_id=?`)
		}
		args = append(args, opts.ViewerID)
	}
	if opts.HeldByViewer {
		where = append(where, `r.processing_by=?`)
		args = append(args, opts.ViewerID)
	}
	if opts.DecidedByViewer {
		// The viewer's decisions drive the read, off idx_audit_decider; the
		// scope above (made unary) and what still waits on them only check.
		approvalToRecord, recordArgs := approvalToRecordSQL(opts.ViewerID)
		where = append(where, decidedBySQL, `NOT `+approvalToRecord)
		args = append(args, opts.ViewerID)
		args = append(args, recordArgs...)
		if len(opts.WaitingStatuses) > 0 {
			where = append(where, `NOT (+r.manager_id=? AND r.status IN (`+strings.TrimSuffix(strings.Repeat("?,", len(opts.WaitingStatuses)), ",")+`))`)
			args = append(args, opts.ViewerID)
			for _, st := range opts.WaitingStatuses {
				args = append(args, st)
			}
		}
	}
	if opts.ConcernOpen {
		where = append(where, `r.concern_open=1`)
	}
	placeholders := func(n int) string {
		return strings.TrimSuffix(strings.Repeat("?,", n), ",")
	}
	switch {
	case toRecord:
		// The viewer's requests in Statuses, off idx_requests_manager, or
		// their verbal pay-outs still to record (approvalToRecordSQL).
		approvalToRecord, recordArgs := approvalToRecordSQL(opts.ViewerID)
		where = append(where, `((r.manager_id=? AND r.status IN (`+placeholders(len(opts.Statuses))+`)) OR `+approvalToRecord+`)`)
		args = append(args, opts.ViewerID)
		for _, st := range opts.Statuses {
			args = append(args, st)
		}
		args = append(args, recordArgs...)
	case len(opts.Statuses) > 0 && opts.OrApprovalToRecord:
		where = append(where, `(r.status IN (`+placeholders(len(opts.Statuses))+`) OR (`+approvalToRecordSQLFor("r")+`))`)
		for _, st := range opts.Statuses {
			args = append(args, st)
		}
	case len(opts.Statuses) > 0:
		where = append(where, statusFilterSQL(opts.Statuses))
		for _, st := range opts.Statuses {
			args = append(args, st)
		}
	case opts.Bucket == "stranded":
		// Work waiting on someone who can no longer act on it (d-L05): the
		// administrator's Home area counts this same list.
		where = append(where, strandedSQL)
	case opts.Bucket == "needs-me":
		needsMe, needsMeArgs := needsMeSQL(opts.ViewerID)
		where = append(where, needsMe)
		args = append(args, needsMeArgs...)
	case opts.Bucket != "" && opts.Bucket != "all":
		statuses := requestBuckets[opts.Bucket]
		if len(statuses) == 0 {
			statuses = []string{opts.Bucket}
		}
		where = append(where, statusFilterSQL(statuses))
		for _, st := range statuses {
			args = append(args, st)
		}
	case opts.Status != "" && opts.Status != "all":
		where = append(where, statusFilterSQL([]string{opts.Status}))
		args = append(args, opts.Status)
	}
	if opts.Type != "" {
		where = append(where, `r.type=?`)
		args = append(args, opts.Type)
	}
	if opts.Treatment != "" {
		where = append(where, `r.treatment=?`)
		args = append(args, opts.Treatment)
	}
	if opts.VendorID > 0 {
		where = append(where, `r.vendor_id=?`)
		args = append(args, opts.VendorID)
	}
	if opts.ProjectID > 0 {
		// A split statutory request carries its first line's project, so its
		// other lines' projects are found through request_splits (V-req-15).
		// A UNION of the two indexed reads, not an OR, keeps both indexes.
		where = append(where, `r.id IN (SELECT id FROM payment_requests WHERE project_id=? UNION SELECT request_id FROM request_splits WHERE project_id=?)`)
		args = append(args, opts.ProjectID, opts.ProjectID)
	}
	if escapeLike(opts.Query) != "" {
		// How request_search is used is read's (searchRead). A work queue
		// (RoutedToViewer, HeldByViewer, DecidedByViewer) is always LIKE alone, like an
		// assigned list: an approver's requests are a few thousand at most,
		// where "invoice" matches half the company's, and reading every match
		// off request_search for each tab cost /approvals 1.8 s (R4-8).
		if opts.RoutedToViewer || opts.HeldByViewer || opts.DecidedByViewer {
			read = searchLikeOnly
		}
		// Every word must match some field (searchWords, F6), so the text a
		// row prints, "Growth / Travel", finds it. The whole search's invoice
		// key is accepted for every word, so "SE 2026 0412" still finds
		// SE/2026/0412 as one key. One word is exactly the search as before.
		wholeKey := InvoiceKey(opts.Query)
		for _, word := range searchWords(opts.Query) {
			w, a := requestSearchWord(word, wholeKey, opts.Scope == ScopeAll && read != searchLikeOnly, read)
			where = append(where, w...)
			args = append(args, a...)
		}
	}
	clause := ""
	if len(where) > 0 {
		clause = ` WHERE ` + strings.Join(where, ` AND `)
	}
	return clause, args
}

// requestSearchWord is the search predicate of one word of a request search
// (searchWords): where clauses to AND, and their arguments. fts says the
// list may read request_search (a whole-company scope off a work queue);
// read is how. wholeKey is the whole search's InvoiceKey, also accepted.
func requestSearchWord(word, wholeKey string, fts bool, read searchRead) ([]string, []any) {
	var where []string
	var args []any
	q := escapeLike(word)
	// A viewer whose scope is the whole company searches through
	// request_search (migration v38, R3-14) first: its trigram index finds
	// every row holding the text as a substring, whatever the case, so the
	// LIKE below only re-checks those rows and the result is exactly what
	// LIKE alone finds. An assigned or own list is already small through
	// its own index, a trigram needs three characters, and FTS5 refuses a
	// NUL, so those searches are LIKE alone.
	//
	// An invoice number is also found by its InvoiceKey, the form the
	// duplicate check compares, so "SE-2026-0412" and "SE20260412" find
	// "SE/2026/0412". The key is matched whole, never as a substring, and
	// read off idx_requests_invoice_key (vendor_id, invoice_key, …): once
	// per vendor, and once for the requests with none. A search with no
	// key (only punctuation) matches no invoice by key.
	var keys []any
	if key := InvoiceKey(word); key != "" {
		keys = append(keys, key)
	}
	if wholeKey != "" && (len(keys) == 0 || keys[0] != wholeKey) {
		keys = append(keys, wholeKey)
	}
	keyEq := `=?`
	if len(keys) > 1 {
		keyEq = ` IN (?,?)`
	}
	if text := strings.TrimSpace(word); fts && utf8.RuneCountInString(text) >= 3 && !strings.ContainsRune(text, 0) {
		ids := `SELECT rowid FROM request_search WHERE request_search MATCH ?`
		args = append(args, `"`+strings.ReplaceAll(text, `"`, `""`)+`"`)
		if len(keys) > 0 {
			ids += ` UNION SELECT id FROM payment_requests WHERE vendor_id IN (SELECT id FROM vendors) AND invoice_key` + keyEq + `
 UNION SELECT id FROM payment_requests WHERE vendor_id IS NULL AND invoice_key` + keyEq
			args = append(append(args, keys...), keys...)
		}
		// request_search holds no project or head names, so the requests
		// charging a project or head of that name join the candidates here,
		// each read off its own index (leak fix e-L03).
		ids += ` UNION ` + requestChargeMatchIDs
		nameNeedle := "%" + q + "%"
		args = append(args, nameNeedle, nameNeedle, nameNeedle, nameNeedle)
		match := `r.id IN (` + ids + `)`
		if read == searchChecks {
			match = `+` + match
		}
		where = append(where, match)
	}
	// LIKE alone ignores ASCII case, as lowering the column did. No SQL
	// string function is called on the columns: lower and substr allocate
	// for every row, and the SQLite allocator's lock is shared by the
	// whole process (R2-25).
	//
	// The requester's and vendor's names are matched once, in their own
	// small tables, so a request is checked without first being joined to
	// them (R4-8): a search that reads many requests no longer looks up
	// two more rows for each. A request with a vendor is searched by the
	// vendor's name, as COALESCE(v.name, r.vendor_payee) did, since the
	// vendor row always exists (foreign keys) and its name is never NULL.
	keyMatch := ""
	if len(keys) > 0 {
		keyMatch = `
 OR r.invoice_key` + keyEq
	}
	//
	// The payee is matched as requestPayeeSQL names it: a reimbursement or
	// employee advance pays its requester, already matched by their
	// current name, so its stored payee text is not (leak fix e-L02). The
	// project and head names a row prints, and those of every split line,
	// are matched too (e-L03).
	where = append(where, `(r.number LIKE ? ESCAPE '\' OR r.purpose LIKE ? ESCAPE '\'
 OR r.short_title LIKE ? ESCAPE '\' OR r.invoice_no LIKE ? ESCAPE '\'
 OR r.requester_id IN (SELECT id FROM users WHERE name LIKE ? ESCAPE '\')
 OR r.vendor_id IN (SELECT id FROM vendors WHERE name LIKE ? ESCAPE '\')
 OR (r.vendor_id IS NULL AND r.type NOT IN `+employeePayeeTypesSQL+` AND r.vendor_payee LIKE ? ESCAPE '\')
 OR r.project_id IN (SELECT id FROM projects WHERE name LIKE ? ESCAPE '\')
 OR r.head_id IN (SELECT id FROM heads WHERE name LIKE ? ESCAPE '\')
 OR r.id IN (SELECT request_id FROM request_splits WHERE project_id IN (SELECT id FROM projects WHERE name LIKE ? ESCAPE '\')
	UNION SELECT request_id FROM request_splits WHERE head_id IN (SELECT id FROM heads WHERE name LIKE ? ESCAPE '\'))`+keyMatch+`)`)
	needle := "%" + q + "%"
	args = append(args, needle, needle, needle, needle, needle, needle, needle, needle, needle, needle, needle)
	args = append(args, keys...)
	return where, args
}

// requestChargeMatchIDs is the ids of the requests charging a project or head
// whose name holds the search text: on the row (the first line of a split) or
// on any split line. Each branch reads its own index (idx_requests_project_status,
// idx_requests_head_status, idx_request_splits_project, idx_request_splits_head).
// It takes the LIKE pattern four times.
const requestChargeMatchIDs = `SELECT id FROM payment_requests WHERE project_id IN (SELECT id FROM projects WHERE name LIKE ? ESCAPE '\')
 UNION SELECT id FROM payment_requests WHERE head_id IN (SELECT id FROM heads WHERE name LIKE ? ESCAPE '\')
 UNION SELECT request_id FROM request_splits WHERE project_id IN (SELECT id FROM projects WHERE name LIKE ? ESCAPE '\')
 UNION SELECT request_id FROM request_splits WHERE head_id IN (SELECT id FROM heads WHERE name LIKE ? ESCAPE '\')`

// searchRead is how a search uses request_search, the trigram index.
type searchRead int

const (
	// searchDrives reads the matches straight off request_search: a count,
	// or a page of few matches, sorted.
	searchDrives searchRead = iota
	// searchChecks reads rows in list order and keeps those among the
	// matches (the unary + stops the planner driving from the index), so a
	// search matching most requests, such as "PR-", stops after one page
	// rather than sorting every match.
	searchChecks
	// searchLikeOnly reads rows off a narrow index (a tab's status or owner
	// index) and checks each with LIKE alone: those indexes hold far fewer
	// rows than a common word matches, and gathering every match from
	// request_search costs more than the LIKE (R4-8, PERF-01).
	searchLikeOnly
)

// needsMeSQL is the "Needs me" tab's predicate: requests where the viewer owes
// the next action, which are exactly the rows whose waiting line tells them
// "Waiting on you" (waitingOn in internal/app, ruling R5-8).
func needsMeSQL(viewerID int64) (string, []any) {
	// Their own returned requests, and their own requests on hold until they
	// answer Accounts; requests they must decide as approver (including
	// partial reviews); reservations they hold, taken or assigned, and not on
	// hold; partial reviews they hold as the accountant while a concern waits
	// for their answer; and verbal pay-outs waiting for them to record their
	// approval.
	approvalToRecord, recordArgs := approvalToRecordSQL(viewerID)
	return `((r.requester_id=? AND r.status='returned')
 OR (r.requester_id=? AND ` + heldSQL + ` AND NOT ` + holdAnsweredSQL + `)
 OR (r.manager_id=? AND r.status IN ('pending','cancellation_requested','partial_review'))
 OR (r.processing_by=? AND r.status='processing' AND r.on_hold=0)
 OR (r.processing_by=? AND r.status='partial_review' AND r.concern_open=1)
 OR ` + approvalToRecord + `)`,
		append([]any{viewerID, viewerID, viewerID, viewerID, viewerID}, recordArgs...)
}

// approvalToRecordSQL is the requests routed to approver whose money went out
// on a verbal approval they have not yet recorded (Request.ApprovalToRecord).
// They sit in any status, including completed, so the approver's status index
// cannot narrow them; the subquery reads them off the partial index
// idx_requests_approval_to_record, which holds only these rows, rather than
// every request ever routed to the approver (PERF-02, ruling R5-8).
func approvalToRecordSQL(approver int64) (string, []any) {
	return `r.id IN (SELECT a.id FROM payment_requests a WHERE a.manager_id=? AND ` + approvalToRecordSQLFor("a") + `)`,
		[]any{approver}
}

// statusFilterSQL is the predicate keeping requests in one of statuses, with
// a placeholder per status. Which index serves it matters on a large table:
// an open status is a small, bounded set, best found through
// idx_requests_status and then sorted; closed statuses are where every request
// ends up, so they are most of the table, and sorting all of them for one page
// is the slow part. For a filter made only of closed statuses the unary + tells
// SQLite not to use the status index, so the list reads its page in order off
// idx_requests_list_order and stops after one page. A narrower scope (own,
// assigned, a vendor) still uses its own, more selective, index.
func statusFilterSQL(statuses []string) string {
	column := `+r.status`
	for _, st := range statuses {
		if !slices.Contains(requestBuckets["closed"], st) {
			column = `r.status`
			break
		}
	}
	return column + ` IN (` + strings.TrimSuffix(strings.Repeat("?,", len(statuses)), ",") + `)`
}

// RequestsUnlimited asks for every row the filter matches, with no cap at all.
// The CSV export uses it: an export that silently dropped rows would be worse
// than none.
const RequestsUnlimited = -1

// defaultRequestLimit is the cap applied when a caller names no number. It is a
// guard against a panel accidentally reading the whole table, not a display
// decision — a screen that lists requests uses ListRequestsPage, which reports
// the total and whether anything was left out.
const defaultRequestLimit = 200

// RequestPage is one page of requests plus the total the filter matches, so a
// screen can say "showing 200 of 214" and offer the next page instead of
// silently dropping rows.
type RequestPage struct {
	Requests []Request
	// Total rows matching the same filter, ignoring Limit and Offset. This is
	// exactly CountRequests, so a tab built from Total can never disagree with
	// the rows beneath it.
	Total int
	// Offset and Limit as they were applied. Limit is 0 when no cap was applied.
	Offset int
	Limit  int
	// Truncated reports that rows matching the filter are not in Requests —
	// either later pages, or rows the cap dropped.
	Truncated bool
	// Capped reports that Total is a search count cut off past
	// SearchCountCap: the search matches more rows than that, and the screen
	// says "1,000+".
	Capped bool
}

// SearchCountCap is how far a search's counts go (R4-8). Counting every match
// of a common word reads every matching request, so a search count stops one
// past the cap and the screen shows "1,000+" for it.
const SearchCountCap = 1000

// RequestPageOptions is RequestListOptions plus the offset a paged screen needs.
// Offset lives here rather than on RequestListOptions because every existing
// caller of that struct means "the first N", and its zero value must go on
// meaning exactly that.
type RequestPageOptions struct {
	RequestListOptions
	Offset int
	// NewestFirst lists the most recently raised requests first instead of
	// the default order (urgent first, then oldest). The approver's Decided tab
	// uses it: a history is read from the latest decision back.
	NewestFirst bool
	// fewMatches says the filter was counted and matches at most
	// SearchCountCap rows, so a search reads its matches off request_search
	// and sorts them rather than walking the list order to find them.
	fewMatches bool
}

// ListRequestsPage returns a window onto the matching requests together with the
// total the same filter matches, so the screen can say what it is not showing.
func (s *Store) ListRequestsPage(ctx context.Context, opts RequestPageOptions) (RequestPage, error) {
	total, err := s.CountRequests(ctx, opts.RequestListOptions)
	if err != nil {
		return RequestPage{}, err
	}
	return s.requestPage(ctx, opts, total, false)
}

// requestPage reads the window opts asks for, given the total the filter
// matches; capped says total is a search count cut off past SearchCountCap.
// An offset past the end (a stale or hand-edited URL) shows the last page.
func (s *Store) requestPage(ctx context.Context, opts RequestPageOptions, total int, capped bool) (RequestPage, error) {
	opts.Offset = max(opts.Offset, 0)
	limit := 0
	if opts.Limit != RequestsUnlimited {
		limit = effectiveRequestLimit(opts.Limit)
	}
	// A capped count knows no last page, and an offset past the end would
	// walk every request to find nothing. So an offset past the cap is
	// checked by counting the matches only as far as the offset: fewer than
	// that is the exact total, and the page lands on the real last one. Past
	// searchPageReach not even that is done; the page lands on the last one
	// the count reached ("Showing 801–1,000 of 1,000+").
	if capped && limit > 0 && opts.Offset > SearchCountCap {
		if opts.Offset >= searchPageReach {
			opts.Offset = (SearchCountCap - 1) / limit * limit
		} else {
			n, err := s.countUpTo(ctx, opts.RequestListOptions, searchCountRead(opts.RequestListOptions), opts.Offset+1)
			if err != nil {
				return RequestPage{}, err
			}
			if n <= opts.Offset {
				total, capped = n, false
			}
		}
	}
	if limit > 0 && !capped {
		opts.Offset = PageOffset(opts.Offset, total, limit)
	}
	opts.fewMatches = !capped && total <= SearchCountCap
	var rows []Request
	var err error
	// Nothing matched, so there is nothing to read: a search that matches
	// nothing would otherwise read every request to find that out again.
	if total > 0 || capped {
		if rows, err = s.listRequestRows(ctx, opts); err != nil {
			return RequestPage{}, err
		}
	}
	page := RequestPage{Requests: rows, Total: total, Offset: opts.Offset, Limit: limit, Capped: capped}
	page.Truncated = opts.Offset+len(rows) < total ||
		(capped && len(rows) == limit && opts.Offset+limit < searchPageReach)
	return page, nil
}

// searchPageReach is how far a capped search pages: the offsets a stale
// check counts up to (requestPage). The export has every row.
const searchPageReach = 10 * SearchCountCap

// ListRequests returns the matching rows and nothing about what it left out. A
// caller that renders a list, or exports one, wants ListRequestsPage instead;
// this stays for the panels that deliberately show only a head (the dashboard's
// four rows) and for the queues that pass an explicit Limit.
func (s *Store) ListRequests(ctx context.Context, opts RequestListOptions) ([]Request, error) {
	return s.listRequestRows(ctx, RequestPageOptions{RequestListOptions: opts})
}

// effectiveRequestLimit is the row cap for a requested limit: the limit itself,
// or defaultRequestLimit when none was given.
func effectiveRequestLimit(limit int) int {
	if limit <= 0 {
		return defaultRequestLimit
	}
	return limit
}

// requestListQuery builds the list query for opts: the filter, the order,
// and the window starting Offset rows in, capped at the effective limit (or
// uncapped for RequestsUnlimited).
func requestListQuery(opts RequestPageOptions) (string, []any) {
	read := searchChecks
	if opts.fewMatches {
		read = searchDrives
	}
	clause, args := requestWhere(opts.RequestListOptions, read)
	// Urgent first, then oldest first, so the request kept waiting longest is
	// at the top. Timestamps are only to the second, so id breaks ties in
	// arrival order. idx_requests_list_order (migration v23) holds exactly this
	// order, so a page reads its rows off the index instead of sorting the
	// whole table.
	order := ` ORDER BY r.urgent DESC, r.created_at, r.id`
	if opts.NewestFirst {
		order = ` ORDER BY r.created_at DESC, r.id DESC`
	}
	q := requestSelect + clause + order
	switch {
	case opts.Limit == RequestsUnlimited && opts.Offset > 0:
		// SQLite has no bare OFFSET: -1 is its "no limit" sentinel.
		q += ` LIMIT -1 OFFSET ?`
		args = append(args, opts.Offset)
	case opts.Limit == RequestsUnlimited:
	case opts.Offset > 0:
		q += ` LIMIT ? OFFSET ?`
		args = append(args, effectiveRequestLimit(opts.Limit), opts.Offset)
	default:
		q += ` LIMIT ?`
		args = append(args, effectiveRequestLimit(opts.Limit))
	}
	return q, args
}

// listRequestRows runs the list query for opts.
func (s *Store) listRequestRows(ctx context.Context, opts RequestPageOptions) ([]Request, error) {
	q, args := requestListQuery(opts)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountRequests counts the requests the filter matches, ignoring Limit. It
// joins nothing: the search matches names in their own tables (requestWhere),
// and without a search the count is read from the payment_requests indexes
// alone.
func (s *Store) CountRequests(ctx context.Context, opts RequestListOptions) (int, error) {
	q, args := requestCountQuery(opts)
	var n int
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// requestCountQuery builds CountRequests' query for opts.
func requestCountQuery(opts RequestListOptions) (string, []any) {
	from, args := requestCountFrom(opts, searchDrives)
	return `SELECT COUNT(*)` + from, args
}

// requestCountFrom is the FROM and WHERE of a count of opts' requests.
// read is requestWhere's.
func requestCountFrom(opts RequestListOptions, read searchRead) (string, []any) {
	clause, args := requestWhere(opts, read)
	return ` FROM payment_requests r` + clause, args
}

// searchCount counts opts' requests up to one past SearchCountCap, reading
// no further. read is requestWhere's.
func (s *Store) searchCount(ctx context.Context, opts RequestListOptions, read searchRead) (int, error) {
	return s.countUpTo(ctx, opts, read, SearchCountCap+1)
}

// searchCountRead is how a count of opts' search reads its rows: off the
// status or owner index with LIKE alone when the filter keeps an open status
// or the Needs me tab, which hold few requests; otherwise off request_search.
func searchCountRead(opts RequestListOptions) searchRead {
	statuses := opts.Statuses
	if len(statuses) == 0 {
		if opts.Bucket == "needs-me" {
			return searchLikeOnly
		}
		statuses = requestBuckets[opts.Bucket]
	}
	for _, st := range statuses {
		if !slices.Contains(requestBuckets["closed"], st) {
			return searchLikeOnly
		}
	}
	return searchDrives
}

// countUpTo counts opts' requests up to most, reading no further.
func (s *Store) countUpTo(ctx context.Context, opts RequestListOptions, read searchRead, most int) (int, error) {
	from, args := requestCountFrom(opts, read)
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1`+from+` LIMIT ?)`, append(args, most)...).Scan(&n)
	return n, err
}

// RequestTabCounts counts the requests behind each tab of the /requests list
// ("open", "needs-me", "closed" and "all") under opts' other filters. Each
// tab's predicate is the one requestWhere applies to that tab's list, so a
// count always equals its list.
//
// Without a search, each tab's count is read off an index, which on 150,000
// requests is about three times quicker than evaluating every tab's
// predicate on every row. A search's counts stop past SearchCountCap
// (searchTabCounts), and only a few run at once (heavyRead).
func (s *Store) RequestTabCounts(ctx context.Context, opts RequestListOptions) (map[string]int, error) {
	if escapeLike(opts.Query) == "" {
		return s.requestTabCounts(ctx, opts)
	}
	release, err := s.heavyRead(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.searchTabCounts(ctx, opts)
}

// requestTabCounts is RequestTabCounts without a search: each tab counted in
// full off its index.
func (s *Store) requestTabCounts(ctx context.Context, opts RequestListOptions) (map[string]int, error) {
	counts := map[string]int{}
	for _, tab := range []string{"open", "needs-me", "closed", "all"} {
		counted := opts
		counted.Bucket, counted.Status, counted.Statuses = tab, "", nil
		n, err := s.CountRequests(ctx, counted)
		if err != nil {
			return nil, err
		}
		counts[tab] = n
	}
	return counts, nil
}

// searchTabCounts is RequestTabCounts with a search (R4-8, PERF-01). Counting
// every match of a common word reads every matching request, so the All tab
// is counted only up to one past SearchCountCap. When the search matches no
// more than that, the tabs are counted exactly in one pass over those few
// matches (R2-25). Otherwise each tab is counted up to the cap on its own:
// Open and Needs me off their own indexes with LIKE alone, since they hold far
// fewer rows than the search matches, and Closed, which holds most requests,
// off request_search, where it soon reaches the cap.
func (s *Store) searchTabCounts(ctx context.Context, opts RequestListOptions) (map[string]int, error) {
	opts.Bucket, opts.Status, opts.Statuses = "all", "", nil
	all, err := s.searchCount(ctx, opts, searchDrives)
	if err != nil {
		return nil, err
	}
	if all == 0 {
		return map[string]int{"all": 0, "open": 0, "closed": 0, "needs-me": 0}, nil
	}
	if all <= SearchCountCap {
		q, args := requestTabCountQuery(opts)
		var open, closed, needsMe int
		if err := s.db.QueryRowContext(ctx, q, args...).Scan(&all, &open, &closed, &needsMe); err != nil {
			return nil, err
		}
		return map[string]int{"all": all, "open": open, "closed": closed, "needs-me": needsMe}, nil
	}
	counts := map[string]int{"all": all}
	for _, tab := range []struct {
		key  string
		read searchRead
	}{{"open", searchLikeOnly}, {"needs-me", searchLikeOnly}, {"closed", searchDrives}} {
		counted := opts
		counted.Bucket = tab.key
		if counts[tab.key], err = s.searchCount(ctx, counted, tab.read); err != nil {
			return nil, err
		}
	}
	return counts, nil
}

// requestTabCountQuery builds the one-pass count of every tab: opts' filters
// with no tab or status, and a sum per tab.
func requestTabCountQuery(opts RequestListOptions) (string, []any) {
	opts.Bucket, opts.Status, opts.Statuses = "all", "", nil
	count, whereArgs := requestCountQuery(opts)
	in := func(statuses []string) (string, []any) {
		args := make([]any, len(statuses))
		for i, st := range statuses {
			args[i] = st
		}
		return `r.status IN (` + strings.TrimSuffix(strings.Repeat("?,", len(statuses)), ",") + `)`, args
	}
	openSQL, args := in(requestBuckets["open"])
	closedSQL, closedArgs := in(requestBuckets["closed"])
	needsMe, needsMeArgs := needsMeSQL(opts.ViewerID)
	args = append(append(append(args, closedArgs...), needsMeArgs...), whereArgs...)
	sums := `SELECT COUNT(*), COALESCE(SUM(` + openSQL + `),0), COALESCE(SUM(` + closedSQL + `),0), COALESCE(SUM(` + needsMe + `),0)`
	return strings.Replace(count, `SELECT COUNT(*)`, sums, 1), args
}

// ListRequestsWithTabCounts is ListRequestsPage for a screen with the
// /requests tabs: the page plus RequestTabCounts. The page's total is its own
// tab's count, so the filter is counted once rather than once more for the
// page; only a status filter, which narrows the page but not the tabs, is
// counted on its own. With a search, every count stops past SearchCountCap
// and the page says so (RequestPage.Capped).
func (s *Store) ListRequestsWithTabCounts(ctx context.Context, opts RequestPageOptions) (RequestPage, map[string]int, error) {
	searched := escapeLike(opts.Query) != ""
	tabCounts, count := s.requestTabCounts, s.CountRequests
	if searched {
		release, err := s.heavyRead(ctx)
		if err != nil {
			return RequestPage{}, nil, err
		}
		defer release()
		tabCounts = s.searchTabCounts
		count = func(ctx context.Context, opts RequestListOptions) (int, error) {
			return s.searchCount(ctx, opts, searchCountRead(opts))
		}
	}
	counts, err := tabCounts(ctx, opts.RequestListOptions)
	if err != nil {
		return RequestPage{}, nil, err
	}
	total, ok := counts[opts.Bucket]
	if !ok || len(opts.Statuses) > 0 || (opts.Status != "" && opts.Status != "all") {
		if total, err = count(ctx, opts.RequestListOptions); err != nil {
			return RequestPage{}, nil, err
		}
	}
	page, err := s.requestPage(ctx, opts, total, searched && total > SearchCountCap)
	return page, counts, err
}

// EachRequest calls fn with every request the filter matches, in list order
// and with no cap, reading them one at a time: an export streams them to the
// response instead of holding the whole list in memory (R2-26). The order is
// the screen's: opts.NewestFirst as the screen sets it; opts.Offset is
// ignored. It stops at fn's first error and returns it.
func (s *Store) EachRequest(ctx context.Context, opts RequestPageOptions, fn func(Request) error) error {
	opts.Limit, opts.Offset = RequestsUnlimited, 0
	q, args := requestListQuery(opts)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return err
		}
		if err := fn(r); err != nil {
			return err
		}
	}
	return rows.Err()
}

// SimilarRequests reports recent requests that look like the one being raised:
// the same payee, and either a near-identical amount or the very same invoice
// reference, inside the configured window, among those the viewer may open
// (opt.Scope, failing closed when empty). It is a warning, not a gate — callers
// must never refuse a submit on the strength of a non-empty result.
func (s *Store) SimilarRequests(ctx context.Context, opt SimilarRequestOptions) ([]Request, error) {
	q, args := similarRequestsQuery(opt)
	if q == "" {
		return nil, nil
	}
	return s.queryRequests(ctx, q, args)
}

// similarRequestsQuery builds SimilarRequests' query, or "" when opt has
// nothing to match on. Each choice is its own predicate, never an OR across
// columns, so SQLite can use an index (PERF-09): a picked vendor reads
// idx_requests_vendor; a typed payee reads idx_requests_created for the window.
func similarRequestsQuery(opt SimilarRequestOptions) (string, []any) {
	if opt.Days <= 0 {
		opt.Days = 30
	}
	if opt.Limit <= 0 {
		opt.Limit = 5
	}
	// The viewer's scope is applied here, before LIMIT, so requests they
	// cannot open never take the places of ones they can.
	scope, args := requestScopeSQL("r", opt.Scope, opt.ViewerID)
	where := []string{scope, `r.id<>?`, `r.status NOT IN ('withdrawn','rejected','cancelled')`, `r.created_at >= datetime('now', ?)`}
	args = append(args, opt.ExcludeID, fmt.Sprintf("-%d days", opt.Days))
	// SQLite's lower() folds both sides by one rule, ASCII only, as every
	// search does (QUA-05).
	payee := strings.TrimSpace(opt.Payee)
	switch {
	case opt.VendorID > 0:
		where = append(where, `r.vendor_id=?`)
		args = append(args, opt.VendorID)
	case payee != "":
		where = append(where, `lower(COALESCE(v.name, r.vendor_payee))=lower(?)`)
		args = append(args, payee)
	default:
		return "", nil
	}
	// ±1% of the amount, so "₹1,00,000 again" is caught but "₹2,500" is not.
	tolerance := max(opt.Amount/100, 100)
	key := InvoiceKey(opt.InvoiceNo)
	switch {
	case opt.Amount > 0 && key != "":
		where = append(where, `(abs(r.amount - ?) <= ? OR r.invoice_key=?)`)
		args = append(args, opt.Amount, tolerance, key)
	case opt.Amount > 0:
		where = append(where, `abs(r.amount - ?) <= ?`)
		args = append(args, opt.Amount, tolerance)
	case key != "":
		where = append(where, `r.invoice_key=?`)
		args = append(args, key)
	default:
		return "", nil
	}
	return requestSelect + ` WHERE ` + strings.Join(where, ` AND `) + ` ORDER BY r.created_at DESC LIMIT ?`, append(args, opt.Limit)
}

// duplicateInvoicesLimit caps the possible-duplicate panel. A real duplicate
// has one or two matches; the cap only stops a pathological invoice number
// from loading thousands of rows.
const duplicateInvoicesLimit = 20

// DuplicateInvoices lists the live vendor invoices that match in on the stored
// invoice key (duplicateInvoiceSQL, the rule the save check uses), other than
// excludeID, limited to the requests the viewer may see under opts and to
// duplicateInvoicesLimit rows. The write guard (requireDuplicateReasonTx)
// still counts matches outside their scope, without revealing them.
func (s *Store) DuplicateInvoices(ctx context.Context, in RequestInput, excludeID int64, opts RequestListOptions) ([]Request, error) {
	q, args := duplicateInvoicesQuery(in, excludeID, opts)
	if q == "" {
		return nil, nil
	}
	return s.queryRequests(ctx, q, args)
}

// duplicateInvoicesQuery builds DuplicateInvoices' query, or "" when in has
// nothing to match on.
func duplicateInvoicesQuery(in RequestInput, excludeID int64, opts RequestListOptions) (string, []any) {
	dup, dupArgs, ok := duplicateInvoiceSQL(in, excludeID)
	if !ok {
		return "", nil
	}
	clause, args := requestWhere(RequestListOptions{Scope: opts.Scope, ViewerID: opts.ViewerID}, searchDrives)
	return requestSelect + clause + ` AND ` + dup + ` ORDER BY r.created_at DESC, r.id DESC LIMIT ?`,
		append(append(args, dupArgs...), duplicateInvoicesLimit)
}

// queryRequests runs a requestSelect query and scans its rows.
func (s *Store) queryRequests(ctx context.Context, q string, args []any) ([]Request, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
