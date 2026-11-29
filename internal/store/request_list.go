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
// filters (RoutedToViewer, HeldByViewer) are layered on top of the scope and
// never replace it: a queue must not list a request whose detail page the same
// person is refused.
//
// listing says the clause is for a list read in its order rather than for a
// count; it changes only how a search uses request_search (see below).
func requestWhere(opts RequestListOptions, listing bool) (string, []any) {
	var where []string
	var args []any
	scopeSQL, scopeArgs := requestScopeSQL("r", opts.Scope, opts.ViewerID)
	where = append(where, scopeSQL)
	args = append(args, scopeArgs...)
	if opts.RoutedToViewer {
		where = append(where, `r.manager_id=?`)
		args = append(args, opts.ViewerID)
	}
	if opts.HeldByViewer {
		where = append(where, `r.processing_by=?`)
		args = append(args, opts.ViewerID)
	}
	if opts.ConcernOpen {
		where = append(where, `r.concern_open=1`)
	}
	placeholders := func(n int) string {
		return strings.TrimSuffix(strings.Repeat("?,", n), ",")
	}
	switch {
	case len(opts.Statuses) > 0 && opts.OrApprovalToRecord:
		where = append(where, `(r.status IN (`+placeholders(len(opts.Statuses))+`) OR (r.paid_on_verbal=1 AND r.approval_recorded_at IS NULL AND r.status<>'cancelled'))`)
		for _, st := range opts.Statuses {
			args = append(args, st)
		}
	case len(opts.Statuses) > 0:
		where = append(where, statusFilterSQL(opts.Statuses))
		for _, st := range opts.Statuses {
			args = append(args, st)
		}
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
		where = append(where, `r.project_id=?`)
		args = append(args, opts.ProjectID)
	}
	if q := escapeLike(opts.Query); q != "" {
		// A viewer whose scope is the whole company searches through
		// request_search (migration v38, R3-14) first: its trigram index finds
		// every row holding the text as a substring, whatever the case, so the
		// LIKE below only re-checks those rows and the result is exactly what
		// LIKE alone finds. An assigned or own list is already small through
		// its own index, a trigram needs three characters, and FTS5 refuses a
		// NUL, so those searches are LIKE alone.
		//
		// A count reads the matches straight off the index. A list instead
		// reads its rows in list order and keeps those among the matches (the
		// unary + stops the planner driving from the index), so a search
		// matching most requests, such as "PR-", stops after one page rather
		// than sorting every match.
		if text := strings.TrimSpace(opts.Query); opts.Scope == ScopeAll && utf8.RuneCountInString(text) >= 3 && !strings.ContainsRune(text, 0) {
			match := `r.id IN (SELECT rowid FROM request_search WHERE request_search MATCH ?)`
			if listing {
				match = `+` + match
			}
			where = append(where, match)
			args = append(args, `"`+strings.ReplaceAll(text, `"`, `""`)+`"`)
		}
		// LIKE alone ignores ASCII case, as lowering the column did. No SQL
		// string function is called on the columns: lower and substr allocate
		// for every row, and the SQLite allocator's lock is shared by the
		// whole process (R2-25).
		where = append(where, `(r.number LIKE ? ESCAPE '\' OR r.purpose LIKE ? ESCAPE '\'
 OR r.short_title LIKE ? ESCAPE '\' OR r.invoice_no LIKE ? ESCAPE '\'
 OR COALESCE(v.name,r.vendor_payee) LIKE ? ESCAPE '\' OR ru.name LIKE ? ESCAPE '\')`)
		needle := "%" + q + "%"
		args = append(args, needle, needle, needle, needle, needle, needle)
	}
	clause := ""
	if len(where) > 0 {
		clause = ` WHERE ` + strings.Join(where, ` AND `)
	}
	return clause, args
}

// needsMeSQL is the "Needs me" tab's predicate: requests where the viewer owes
// the next action. That is their own returned requests; requests they must
// decide as approver (including partial reviews); and partial reviews they
// hold as the accountant while a concern is waiting for their answer.
func needsMeSQL(viewerID int64) (string, []any) {
	// Their own returned requests, and their own requests on hold until they
	// answer Accounts; requests they must decide as approver (including
	// partial reviews); partial reviews they hold as the accountant while a
	// concern waits for their answer; and verbal pay-outs waiting for them to
	// record their approval.
	return `((r.requester_id=? AND r.status='returned')
 OR (r.requester_id=? AND ` + heldSQL + ` AND NOT ` + holdAnsweredSQL + `)
 OR (r.manager_id=? AND r.status IN ('pending','cancellation_requested','partial_review'))
 OR (r.processing_by=? AND r.status='partial_review' AND r.concern_open=1)
 OR (r.manager_id=? AND r.paid_on_verbal=1 AND r.approval_recorded_at IS NULL AND r.status<>'cancelled'))`,
		[]any{viewerID, viewerID, viewerID, viewerID, viewerID}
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
}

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
}

// ListRequestsPage returns a window onto the matching requests together with the
// total the same filter matches, so the screen can say what it is not showing.
func (s *Store) ListRequestsPage(ctx context.Context, opts RequestPageOptions) (RequestPage, error) {
	total, err := s.CountRequests(ctx, opts.RequestListOptions)
	if err != nil {
		return RequestPage{}, err
	}
	return s.requestPage(ctx, opts, total)
}

// requestPage reads the window opts asks for, given the total the filter
// matches.
func (s *Store) requestPage(ctx context.Context, opts RequestPageOptions, total int) (RequestPage, error) {
	if opts.Offset < 0 {
		opts.Offset = 0
	}
	rows, err := s.listRequestRows(ctx, opts)
	if err != nil {
		return RequestPage{}, err
	}
	page := RequestPage{Requests: rows, Total: total, Offset: opts.Offset}
	if opts.Limit != RequestsUnlimited {
		page.Limit = effectiveRequestLimit(opts.Limit)
	}
	page.Truncated = opts.Offset+len(rows) < total
	return page, nil
}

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
	clause, args := requestWhere(opts.RequestListOptions, true)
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

// CountRequests counts the requests the filter matches, ignoring Limit. Only
// the search reads the requester's and vendor's names, so the joins are made
// only when there is a search: without one, the count is read from the
// payment_requests indexes alone.
func (s *Store) CountRequests(ctx context.Context, opts RequestListOptions) (int, error) {
	q, args := requestCountQuery(opts)
	var n int
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// requestCountQuery builds CountRequests' query for opts.
func requestCountQuery(opts RequestListOptions) (string, []any) {
	clause, args := requestWhere(opts, false)
	q := `SELECT COUNT(*) FROM payment_requests r`
	if escapeLike(opts.Query) != "" {
		q += `
 JOIN users ru ON ru.id=r.requester_id
 LEFT JOIN vendors v ON v.id=r.vendor_id`
	}
	return q + clause, args
}

// RequestTabCounts counts the requests behind each tab of the /requests list
// ("open", "needs-me", "closed" and "all") under opts' other filters. Each
// tab's predicate is the one requestWhere applies to that tab's list, so a
// count always equals its list.
//
// A search reads every row in scope, so with one the tabs are counted in one
// pass rather than reading the rows once per tab (R2-25). Without one, each
// tab's count is read off an index, which on 150,000 requests is about three
// times quicker than evaluating every tab's predicate on every row.
func (s *Store) RequestTabCounts(ctx context.Context, opts RequestListOptions) (map[string]int, error) {
	if escapeLike(opts.Query) == "" {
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
	q, args := requestTabCountQuery(opts)
	var all, open, closed, needsMe int
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&all, &open, &closed, &needsMe); err != nil {
		return nil, err
	}
	return map[string]int{"all": all, "open": open, "closed": closed, "needs-me": needsMe}, nil
}

// requestTabCountQuery builds RequestTabCounts' query: opts' filters with no
// tab or status, and a sum per tab.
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
// counted on its own.
func (s *Store) ListRequestsWithTabCounts(ctx context.Context, opts RequestPageOptions) (RequestPage, map[string]int, error) {
	counts, err := s.RequestTabCounts(ctx, opts.RequestListOptions)
	if err != nil {
		return RequestPage{}, nil, err
	}
	total, ok := counts[opts.Bucket]
	if !ok || len(opts.Statuses) > 0 || (opts.Status != "" && opts.Status != "all") {
		if total, err = s.CountRequests(ctx, opts.RequestListOptions); err != nil {
			return RequestPage{}, nil, err
		}
	}
	page, err := s.requestPage(ctx, opts, total)
	return page, counts, err
}

// EachRequest calls fn with every request the filter matches, in list order
// and with no cap, reading them one at a time: an export streams them to the
// response instead of holding the whole list in memory (R2-26). It stops at
// fn's first error and returns it.
func (s *Store) EachRequest(ctx context.Context, opts RequestListOptions, fn func(Request) error) error {
	opts.Limit = RequestsUnlimited
	q, args := requestListQuery(RequestPageOptions{RequestListOptions: opts})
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
	clause, args := requestWhere(RequestListOptions{Scope: opts.Scope, ViewerID: opts.ViewerID}, false)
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
