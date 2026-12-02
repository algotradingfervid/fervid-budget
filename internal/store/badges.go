// badges.go computes, and briefly caches, the count badges in the navigation.

package store

import (
	"context"
	"maps"
	"strings"
	"sync"
	"time"
)

// badgeCacheTTL is the memo window. htmx re-renders the shell on every
// navigation, so a burst of requests from one user must not turn into a burst
// of queries. A user's own write clears only their memo
// (InvalidateBadgeCountsFor); what other people change reaches them within
// this window. It is a variable so tests can collapse the window.
var badgeCacheTTL = 15 * time.Second

// badgeSpec is one nav badge: the count, the permission that entitles the
// caller to see it, and the scalar sub-select that produces it.
//
// badgeSpecs covers the simple count badges. The work-queue badges
// (approvals, accounts_review, accounts_queue) are never cached, because
// another person's approval or assignment must show on the very next page:
// they are counted on every render in internal/app/nav.go.
type badgeSpec struct {
	Key      string
	Resource string
	Action   string
	// Expr is a scalar sub-select with no parameters.
	Expr string
	// ReaderExpr, when set, is Expr for a reader who may not edit budgets,
	// whose list shows no Drafts.
	ReaderExpr string
	reader     bool // ReaderExpr was chosen
}

var badgeSpecs = []badgeSpec{
	{
		Key: "open_months", Resource: "month", Action: "view",
		Expr: openMonthsCountSQL, ReaderExpr: readerOpenMonthsCountSQL,
	},
}

// badgeMemo holds each user's last badge counts. revisions counts each user's
// invalidations, so a read that started before one never stores its older
// snapshot after it.
type badgeMemo struct {
	mu        sync.Mutex
	entries   map[int64]badgeCacheEntry
	revisions map[int64]uint64
}

// badgeCacheEntry is one memoised result: when it was computed and for which
// set of badges (badgeFingerprint). Entries are immutable: a stored map is
// never written to again and callers always receive a copy.
type badgeCacheEntry struct {
	at          time.Time
	fingerprint string
	counts      map[string]int
}

// lookup returns the user's memo when it is fresh and was built for
// fingerprint; otherwise it returns the revision a new memo is stored under.
func (m *badgeMemo) lookup(user int64, fingerprint string) (map[string]int, uint64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.entries[user]; ok && e.fingerprint == fingerprint && time.Since(e.at) < badgeCacheTTL {
		return e.counts, 0, true
	}
	return nil, m.revisions[user], false
}

// store keeps entry unless the user's badges were invalidated after revision.
func (m *badgeMemo) store(user int64, revision uint64, entry badgeCacheEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.revisions[user] != revision {
		return
	}
	if m.entries == nil {
		m.entries = map[int64]badgeCacheEntry{}
	}
	m.entries[user] = entry
}

// InvalidateBadgeCountsFor makes userID's next shell reflect a write they just
// made. Other users keep their memo until it expires.
func (s *Store) InvalidateBadgeCountsFor(userID int64) {
	m := &s.badges
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.revisions == nil {
		m.revisions = map[int64]uint64{}
	}
	m.revisions[userID]++
	delete(m.entries, userID)
}

// BadgeCounts returns the nav badge counts the caller is entitled to see.
//
// Every permitted count is gathered in a single statement built from scalar
// sub-selects — one round trip regardless of how many badges are in play — and
// a sub-select is only included when perms allows it, so an unauthorised count
// is never even computed, let alone rendered. Results are memoised per user for
// badgeCacheTTL.
func (s *Store) BadgeCounts(ctx context.Context, userID int64, perms PermissionSet) (map[string]int, error) {
	specs := make([]badgeSpec, 0, len(badgeSpecs))
	for _, spec := range badgeSpecs {
		if perms == nil || !perms.Can(spec.Resource, spec.Action) {
			continue
		}
		if spec.ReaderExpr != "" && !perms.Can("budget", "edit") {
			spec.Expr = spec.ReaderExpr
			spec.reader = true
		}
		specs = append(specs, spec)
	}
	if len(specs) == 0 {
		return map[string]int{}, nil
	}

	fingerprint := badgeFingerprint(specs)
	cached, revision, ok := s.badges.lookup(userID, fingerprint)
	if ok {
		return maps.Clone(cached), nil
	}

	parts := make([]string, len(specs))
	for i, spec := range specs {
		parts[i] = "(" + spec.Expr + ")"
	}
	query := "SELECT " + strings.Join(parts, ", ")

	values := make([]int, len(specs))
	targets := make([]any, len(specs))
	for i := range values {
		targets[i] = &values[i]
	}
	if err := s.db.QueryRowContext(ctx, query).Scan(targets...); err != nil {
		return nil, err
	}

	counts := make(map[string]int, len(specs))
	for i, spec := range specs {
		counts[spec.Key] = values[i]
	}
	s.badges.store(userID, revision, badgeCacheEntry{at: time.Now(), fingerprint: fingerprint, counts: counts})
	return maps.Clone(counts), nil
}

// badgeFingerprint keeps permission changes from reading a memo built for a
// different set of grants.
func badgeFingerprint(specs []badgeSpec) string {
	keys := make([]string, 0, len(specs))
	for _, spec := range specs {
		key := spec.Key
		if spec.reader {
			key += "/reader"
		}
		keys = append(keys, key)
	}
	return strings.Join(keys, ",")
}

// accountsReviewWaitingSQL is what waits for the Accounts Manager: requests in
// Accounts review, and pending urgent requests whose approver gave a verbal
// approval (spec §7.4). AccountsReviewList lists it and AccountsReviewBadge
// counts it. The status test comes first and on its own, so
// idx_requests_status narrows it to the two open statuses; as an OR of the two
// terms SQLite read every urgent request ever raised off
// idx_requests_list_order (PERF-03, ruling R5-8). A request on hold is
// paused: it waits under the Accounts queue's On hold tab, not here, so the
// list, its counts and the badge leave it out alike (b-L06).
//
// The verbal half is verbalPayableSQL (store/verbal_pay.go): a request barred
// by a dispute, or any urgent request while urgency is switched off, is an
// ordinary pending request for its approver (a-L02, d-L06).
//
// A request in review with money paid on a verbal approval its giver
// disputed (disputedNeedsReversalSQL) does not wait for the Accounts
// Manager: neither approving nor sending it back is allowed, and it waits
// for an administrator to reverse its payments (r2b-L02).
// AccountsReviewList lists those apart (DisputedRequests).
const accountsReviewWaitingSQL = `(r.status IN ('accounts_review','pending') AND r.on_hold=0 AND (r.status='accounts_review' OR (` + verbalPayableSQL + ` AND r.paid_on_verbal=0 AND COALESCE(r.verbal_on,'')<>'')) AND NOT ` + disputedNeedsReversalSQL + `)`

// accountsReviewWaitingFor is what waits for the Accounts Manager under the
// Accounts review setting (V-req-11). With review on, that is
// accountsReviewWaitingSQL. With it off, a verbal approval is Accounts' to
// pay from their own verbal tab (store.MayPayVerbal), so the Accounts Manager
// keeps only a request still in review from before the switch; the verbal
// work is counted once, for one group.
func accountsReviewWaitingFor(review bool) string {
	if review {
		return accountsReviewWaitingSQL
	}
	return `r.status='accounts_review' AND r.on_hold=0 AND NOT ` + disputedNeedsReversalSQL
}

// waitsForReversalSQL is Request.WaitsForReversal in SQL for the request
// aliased r: money is paid on a verbal approval its giver disputed, in any
// status a payment can be reversed from, with Accounts review on or off, and
// only reversing those payments moves it on (r2b-L02, N1).
const waitsForReversalSQL = `(r.status IN ('approved','accounts_review','processing','partial_review','completed','completed_partial') AND ` + disputedNeedsReversalSQL + `)`

// AccountsReviewBadge counts the Accounts review list for viewerID: the rows
// of AccountsReviewList (its Total) for the viewer's request scope. Like the
// other work-queue badges it is counted on every page and never cached, so it
// always equals the list (USR-11).
func (s *Store) AccountsReviewBadge(ctx context.Context, viewerID int64, scope string) (int, error) {
	review, err := s.AccountsReviewEnabled(ctx)
	if err != nil {
		return 0, err
	}
	scopeSQL, scopeArgs := requestScopeSQL("r", scope, viewerID)
	var n int
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_requests r WHERE `+accountsReviewWaitingFor(review)+` AND `+scopeSQL, scopeArgs...).Scan(&n)
	return n, err
}

// AccountsQueueBadge counts the Accounts queue's work for viewerID: its
// Approved tab (approved, unclaimed, not on hold: what may be taken) plus its
// "Assigned to me" tab (what they hold and must pay), with the filters
// LinkablePaymentRequests uses for those two tabs, within the viewer's request
// scope. For a reader who may pay on a verbal approval (verbal,
// store.MayPayVerbal) it adds the "Urgent · verbal approval" tab only while
// Accounts review is off: with it on, verbal work is the Accounts review
// group's and AccountsReviewBadge counts it, so it is counted once, for one
// group (V-req-11, r2e-L01). The setting is read here, so no caller can count
// it twice. It is one count that idx_requests_status narrows to the
// statuses, cheap enough to run on every page, so it is never cached.
func (s *Store) AccountsQueueBadge(ctx context.Context, viewerID int64, scope string, verbal bool) (int, error) {
	if verbal {
		review, err := s.AccountsReviewEnabled(ctx)
		if err != nil {
			return 0, err
		}
		verbal = !review
	}
	scopeSQL, scopeArgs := requestScopeSQL("r", scope, viewerID)
	work := accountsQueueWorkSQL
	if verbal {
		work = `(` + accountsQueueWorkSQL + ` OR ` + verbalPayableSQL + `)`
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_requests r WHERE `+work+` AND `+scopeSQL,
		append([]any{viewerID}, scopeArgs...)...).Scan(&n)
	return n, err
}

// accountsQueueWorkSQL is the Accounts queue badge's filter: the Approved tab
// (approved, unclaimed, not on hold) plus the viewer's "Assigned to me" tab.
// Its one parameter is the viewer's user id.
const accountsQueueWorkSQL = `((r.status='approved' AND r.processing_by IS NULL AND r.on_hold=0) OR (` + mineToPaySQL + `))`
