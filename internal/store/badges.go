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
// badgeSpecs covers the simple count badges, and accounts_review, whose list
// is narrowed by the request scope alone (RequestScoped). The two work-queue
// badges (approvals, accounts_queue) are never cached, because another
// person's approval or assignment must show on the very next page: they are
// counted on every render in internal/app/nav.go.
type badgeSpec struct {
	Key      string
	Resource string
	Action   string
	// Expr is a scalar sub-select. It takes at most one parameter, the
	// caller's user id, and only when PerUser is set (it comes before any
	// scope parameters).
	Expr    string
	PerUser bool
	// RequestScoped counts only the requests the caller's request data scope
	// lets them see, so the badge matches the list it points at. Expr must
	// then select from payment_requests aliased r and end in a WHERE clause,
	// which BadgeCounts completes with AND and the scope predicate.
	RequestScoped bool
}

var badgeSpecs = []badgeSpec{
	{
		// idx_payments_entered_by answers this from the index alone.
		Key: "my_payments", Resource: "payment", Action: "view", PerUser: true,
		Expr: `SELECT COUNT(*) FROM payments WHERE voided_at IS NULL AND entered_by = ?`,
	},
	{
		// Index only: idx_payments_voided yields the unvoided payment ids and
		// idx_attachments_payment answers each NOT EXISTS; no table row is read.
		Key: "receipts_missing", Resource: "attachment", Action: "create",
		Expr: `SELECT COUNT(*) FROM payments p WHERE p.voided_at IS NULL
		         AND NOT EXISTS (SELECT 1 FROM payment_attachments a WHERE a.payment_id = p.id)`,
	},
	{
		// CR-03/05: what waits for the Accounts Manager (AccountsReviewQueue),
		// within the request scope the review list applies.
		Key: "accounts_review", Resource: "accounts_review", Action: "approve", RequestScoped: true,
		Expr: `SELECT COUNT(*) FROM payment_requests r WHERE (r.status='accounts_review'
		         OR (r.status='pending' AND r.urgent=1 AND r.paid_on_verbal=0 AND COALESCE(r.verbal_on,'')<>''))`,
	},
	{
		Key: "open_months", Resource: "month", Action: "view",
		Expr: `SELECT COUNT(*) FROM budget_months WHERE status = 'open'`,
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
		specs = append(specs, spec)
	}
	if len(specs) == 0 {
		return map[string]int{}, nil
	}

	requestScope := perms.Scope("request")
	fingerprint := badgeFingerprint(specs, requestScope)
	cached, revision, ok := s.badges.lookup(userID, fingerprint)
	if ok {
		return maps.Clone(cached), nil
	}

	parts := make([]string, len(specs))
	args := make([]any, 0, len(specs))
	for i, spec := range specs {
		expr := spec.Expr
		if spec.PerUser {
			args = append(args, userID)
		}
		if spec.RequestScoped {
			scope, scopeArgs := requestScopeSQL("r", requestScope, userID)
			expr += " AND " + scope
			args = append(args, scopeArgs...)
		}
		parts[i] = "(" + expr + ")"
	}
	query := "SELECT " + strings.Join(parts, ", ")

	values := make([]int, len(specs))
	targets := make([]any, len(specs))
	for i := range values {
		targets[i] = &values[i]
	}
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(targets...); err != nil {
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
// different set of grants, or for a different request scope: a scoped count
// computed under "all" must not be served after the scope narrows.
func badgeFingerprint(specs []badgeSpec, requestScope string) string {
	keys := make([]string, 0, len(specs)+1)
	for _, spec := range specs {
		keys = append(keys, spec.Key)
	}
	return strings.Join(keys, ",") + ";request=" + requestScope
}

// AccountsQueueBadge counts the Accounts queue's work for viewerID: its
// Approved tab (approved, unclaimed, not on hold: what may be taken) plus its
// "Assigned to me" tab (what they hold and must pay), with the filters
// LinkablePaymentRequests uses for those two tabs, within the viewer's request
// scope. It is one count that idx_requests_status narrows to the two
// statuses, cheap enough to run on every page, so it is never cached.
func (s *Store) AccountsQueueBadge(ctx context.Context, viewerID int64, scope string) (int, error) {
	scopeSQL, scopeArgs := requestScopeSQL("r", scope, viewerID)
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_requests r
		WHERE ((r.status='approved' AND r.processing_by IS NULL AND r.on_hold=0) OR (r.status='processing' AND r.processing_by=?))
		AND `+scopeSQL, append([]any{viewerID}, scopeArgs...)...).Scan(&n)
	return n, err
}
