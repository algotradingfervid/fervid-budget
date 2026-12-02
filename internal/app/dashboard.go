package app

// The Home dashboard. Under the count strip it shows one work area per queue
// the user may act on, each listing the first few rows they can open straight
// away and linking to the full queue. Every area is gated on the same
// permission as the queue it links to, and an area with no rows is left out
// (the strip still shows its zero).

import (
	"fmt"
	"net/http"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// WorkArea is one block on the dashboard: a heading, the rows a person can act
// on now, and a link to the full queue behind them.
type WorkArea struct {
	Key      string
	Icon     string
	Title    string
	Count    int
	Requests []store.Request
	FootText string
	FootHref string
	// Links is used by the Administration area instead of Requests: it lists
	// destinations rather than rows, rendered by the same template.
	Links []NavLink
}

// NavLink is one destination in the Administration area.
type NavLink struct{ Label, Sub, Href string }

// dashboardRows is how many rows an area lists before pointing to its queue;
// four fit above the fold on a phone.
const dashboardRows = 4

// dashboardArea describes one request-list work area and the permission that
// shows it. opts.Scope narrows the caller's request data scope as the linked
// list's ?scope= does (effectiveScope); empty means the caller's own scope.
type dashboardArea struct {
	resource, action                     string
	key, icon, title, footText, footHref string
	opts                                 store.RequestListOptions
}

// dashboardAreas are the request-list work areas in on-screen order. Each
// uses the same filter as the queue it links to, so the count and rows match
// that queue. The approver and accountant queues are filters inside the
// caller's request scope (routed to them, or held by them), never a scope of
// their own.
var dashboardAreas = []dashboardArea{
	// Needs your action is the Needs me tab: the same bucket in the reader's
	// own request scope (left empty here), so the number equals the tab's.
	{"request", "create", "needs-action", "!", "Needs your action", "Open my requests →", "/requests?bucket=needs-me",
		store.RequestListOptions{Bucket: "needs-me"}},
	{"request", "create", "in-progress", "▤", "In progress", "See all my requests →", "/requests?bucket=open&scope=own",
		store.RequestListOptions{Scope: "own", Bucket: "open"}},
	{"approval", "approve", "approvals", "✓", "Awaiting your approval", "Open the approvals queue →", "/approvals",
		store.RequestListOptions{RoutedToViewer: true, Statuses: []string{"pending"}, OrApprovalToRecord: true}},
	{"approval", "approve", "decisions", "⏸", "Decisions only you can make", "Review all →", "/approvals?bucket=cancellations",
		store.RequestListOptions{RoutedToViewer: true, Statuses: []string{"cancellation_requested"}}},
	{"approval", "accept_partial", "partials", "₹", "Partial payments to review", "Open the partial reviews →", "/approvals?bucket=partial-review",
		store.RequestListOptions{RoutedToViewer: true, Statuses: []string{"partial_review"}}},
	// Work waiting on someone who can no longer act on it (d-L05): an
	// approver who may not approve any more, or a deactivated accountant
	// holding it to pay. It is the administrator's to reassign, so it shows
	// to user:edit, the grant that may reassign any approval; the list it
	// links to is the same filter.
	{"user", "edit", "stranded", "⚠", "Waiting on someone who can't act", "Open the list →", "/requests?bucket=stranded",
		store.RequestListOptions{Bucket: "stranded"}},
}

// dashboard renders Home: the count strip, the work areas the user may see,
// then the accounts queue area and the Administration links.
func (a *App) dashboard(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	perms := a.auth.Permissions(u)
	scope := perms.Scope("request")
	counts := map[string]int{}
	var areas []WorkArea

	for _, d := range dashboardAreas {
		if !mayUse(perms, d.resource, d.action) {
			continue
		}
		opts := d.opts
		// The list each area links to applies its ?scope= this way, and an
		// empty or unrecognised scope reads nothing there, so it reads nothing
		// here either (QUA-10).
		opts.Scope = a.effectiveScope(u, d.opts.Scope)
		opts.ViewerID = u.ID
		// The count is the whole queue's size; only its first rows are listed.
		n, err := a.st.CountRequests(r.Context(), opts)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		counts[d.key] = n
		if n == 0 {
			continue
		}
		opts.Limit = dashboardRows
		list, err := a.st.ListRequests(r.Context(), opts)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		areas = append(areas, WorkArea{Key: d.key, Icon: d.icon, Title: d.title, Count: n,
			Requests: list, FootText: d.footText, FootHref: d.footHref})
	}

	if perms.Can("payment", "process") {
		// A concern the approver raised on a partial payment goes back to the
		// accountant who recorded it and still holds the reservation. The
		// count and rows come from the query of the list the link opens, the
		// partial review tab narrowed to exactly these (QUA-08).
		concerns, err := a.st.LinkablePaymentRequests(r.Context(), store.LinkableOptions{
			Scope: scope, ViewerID: u.ID, Status: "partial_review", ConcernsMine: true, NoCounts: true, Limit: dashboardRows,
		})
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		counts["concerns"] = concerns.Total
		if concerns.Total > 0 {
			areas = append(areas, WorkArea{Key: "concerns", Icon: "?", Title: "Concerns to answer", Count: concerns.Total,
				Requests: append(concerns.Available, concerns.Unavailable...),
				FootText: "Open the concerns waiting on you →", FootHref: "/accounts-queue?tab=partial_review&concerns=mine"})
		}
	}

	if perms.Can("payment", "process") {
		// A held request the requester has answered waits on Accounts to read
		// the reply before it can be paid (USR-03). The count and rows are the
		// hold tab's query narrowed to the answered holds, whose number the
		// tab's own tile shows as "N replied".
		replies, err := a.st.LinkablePaymentRequests(r.Context(), store.LinkableOptions{
			Scope: scope, ViewerID: u.ID, Status: "hold", HoldReplied: true, NoCounts: true, Limit: dashboardRows,
		})
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		counts["replies"] = replies.Total
		if replies.Total > 0 {
			areas = append(areas, WorkArea{Key: "replies", Icon: "↩", Title: "Replies to read", Count: replies.Total,
				Requests: append(replies.Available, replies.Unavailable...),
				FootText: "Open the holds →", FootHref: "/accounts-queue?tab=hold"})
		}
	}

	if perms.Can("accounts_review", "approve") {
		// What waits for the Accounts Manager (CR-03/05): the review list's
		// own first rows and count, which the nav badge equals.
		page, err := a.st.AccountsReviewList(r.Context(), store.AccountsReviewOptions{ViewerID: u.ID, Scope: scope, Limit: dashboardRows})
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		counts["accounts-review"] = page.Total
		if page.Total > 0 {
			areas = append(areas, WorkArea{Key: "accounts-review", Icon: "⚖", Title: "Waiting for Accounts review",
				Count: page.Total, Requests: page.Requests, FootText: "Open Accounts review →", FootHref: "/accounts-review"})
		}
	}

	if perms.Can("payment", "reverse") {
		// Money paid on a verbal approval its giver disputed waits for a
		// reversal (N1): the Accounts review page's own list of them
		// (store.DisputedReversals), so the count and rows agree with it.
		disputed, n, err := a.st.DisputedReversals(r.Context(), u.ID, scope, dashboardRows)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		counts["reversals"] = n
		if n > 0 {
			area := WorkArea{Key: "reversals", Icon: "↺", Title: "Waiting on an administrator to reverse a payment", Count: n, Requests: disputed}
			if perms.Can("accounts_review", "approve") {
				area.FootText, area.FootHref = "Open the list in Accounts review →", "/accounts-review#review-disputed"
			}
			areas = append(areas, area)
		}
	}

	if perms.Can("payment", "process") {
		// The accounts queue's own query, so the count and rows match the queue
		// exactly: approved, unclaimed, not on hold, within the caller's scope.
		set, err := a.st.LinkablePaymentRequests(r.Context(), store.LinkableOptions{
			Scope: scope, ViewerID: u.ID, Status: "approved", Limit: dashboardRows,
		})
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		counts["accounts"] = set.Counts.Approved
		// What the accountant holds and must pay, whether the Accounts Manager
		// assigned it (CR-03/05) or they took it: the queue's own "Assigned to
		// me" tab, so the rows come in the tab's order. The counts are already
		// in hand, so they are not taken a second time.
		counts["assigned"] = set.Counts.ReservedByMe
		if set.Counts.ReservedByMe > 0 {
			mine, err := a.st.LinkablePaymentRequests(r.Context(), store.LinkableOptions{
				Scope: scope, ViewerID: u.ID, Status: "mine", Limit: dashboardRows, NoCounts: true,
			})
			if err != nil {
				a.respondStoreError(w, r, err)
				return
			}
			areas = append(areas, WorkArea{Key: "assigned", Icon: "➜", Title: "Assigned to you",
				Count: set.Counts.ReservedByMe, Requests: mine.Unavailable,
				FootText: "Open your assigned work →", FootHref: "/accounts-queue?tab=mine"})
		}
		// With Accounts review off, urgent requests to pay on a verbal
		// approval are Accounts' work too: the verbal tab's own count and
		// rows, as the nav badge counts them (V-req-11).
		// With review on they wait in "Waiting for Accounts review" above,
		// so they are shown once, as the badges count them (r2e-L01).
		if !a.reviewEnabled(r) && a.mayPayVerbal(r) && set.Counts.Verbal > 0 {
			counts["verbal"] = set.Counts.Verbal
			verbal, err := a.st.LinkablePaymentRequests(r.Context(), store.LinkableOptions{
				Scope: scope, ViewerID: u.ID, Status: "verbal", Limit: dashboardRows, NoCounts: true,
			})
			if err != nil {
				a.respondStoreError(w, r, err)
				return
			}
			areas = append(areas, WorkArea{Key: "verbal", Icon: "☎", Title: "Urgent · verbal approval",
				Count: set.Counts.Verbal, Requests: append(verbal.Available, verbal.Unavailable...),
				FootText: "Open the Urgent · verbal approval tab →", FootHref: "/accounts-queue?tab=verbal"})
		}
		if set.Counts.Approved > 0 {
			areas = append(areas, WorkArea{Key: "accounts", Icon: "₹", Title: "Approved and unclaimed",
				Count: set.Counts.Approved, Requests: set.Available,
				FootText: "Open the Accounts queue →", FootHref: "/accounts-queue?tab=approved"})
		}
	}
	unstaffed, err := a.unstaffedReviewCount(r, perms) // CR-03/05 warning
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	counts["review-unstaffed"] = unstaffed
	closer := perms.Can("month", "lock") && perms.Can("grid", "view")
	if editor := perms.Can("budget", "edit"); closer || editor {
		area, err := a.budgetEventsArea(r, closer, editor)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		if area != nil {
			areas = append(areas, *area)
		}
	}
	if links := a.adminLinks(u); len(links) > 0 {
		areas = append(areas, WorkArea{Key: "admin", Icon: "⚙", Title: "Administration", Links: links})
	}

	notice := ""
	if r.URL.Query().Get("login_fallback") == "1" {
		notice = loginFallbackNotice
	}
	a.render(w, r, "dashboard", PageData{Title: "Home", Areas: areas, Counts: counts, Notice: notice})
}

// adminLinks lists the Administration area's destinations the user may open,
// each gated on its own screen's permission. It is empty (and the area is not
// shown) when they may open none.
func (a *App) adminLinks(u store.User) []NavLink {
	var links []NavLink
	for _, candidate := range []struct {
		Resource, Action string
		Link             NavLink
	}{
		{"config", "view", NavLink{"Configuration", "Numbering, attachments, urgency, approvals", "/configuration"}},
		{"role", "view", NavLink{"Roles & permissions", "Who can do what", "/roles"}},
		{"user", "view", NavLink{"Users", "People and their default approvers", "/users"}},
		{"vendor", "view", NavLink{"Vendors", "The vendor master", "/vendors"}},
		// Every signed-in user may watch the videos (the sidebar's Help group);
		// they are listed here too for whoever sets the company up.
		{"config", "view", NavLink{"Help videos", "Using and setting up DOSA, step by step", "/help/tutorials"}},
	} {
		if a.auth.Can(u, candidate.Resource, candidate.Action) {
			links = append(links, candidate.Link)
		}
	}
	return links
}

// budgetEventsArea is the Home tile of budget events (decision 21,
// V-bud-26). For whoever closes months (closer): past months left unlocked,
// this month without a plan, heads over budget this month, and recent locks,
// unlocks and publishes. For whoever edits budgets (editor): Draft months
// from this month to two ahead, first, this month leading, since a forgotten
// draft leaves a month with no live budget; nobody else sees drafts. Each
// line links to where it is dealt with. nil when there is nothing to say. It
// sends no notification.
func (a *App) budgetEventsArea(r *http.Request, closer, editor bool) (*WorkArea, error) {
	e, err := a.st.BudgetEvents(r.Context())
	if err != nil || !e.Any() {
		return nil, err
	}
	var links []NavLink
	if editor {
		// This month first, then drafts left behind in past months, then the
		// next two months.
		upcoming := e.DraftMonths
		if len(upcoming) > 0 && upcoming[0] == e.Month {
			links = append(links, NavLink{Label: monthLong(e.Month) + " is a draft", Sub: "Publish it so it counts", Href: "/budgets?month=" + e.Month})
			upcoming = upcoming[1:]
		}
		for _, m := range e.PastDraftMonths {
			links = append(links, NavLink{Label: monthLong(m) + " is still a draft", Sub: "Its spending has no budget", Href: "/budgets?month=" + m})
		}
		for _, m := range upcoming {
			links = append(links, NavLink{Label: monthLong(m) + " is a draft", Sub: "Publish it so it counts", Href: "/budgets?month=" + m})
		}
	}
	if !closer {
		if len(links) == 0 {
			return nil, nil
		}
		return &WorkArea{Key: "budget-events", Icon: "▥", Title: "Budget events", Count: len(links), Links: links}, nil
	}
	for _, m := range e.UnlockedMonths {
		links = append(links, NavLink{Label: monthLong(m) + " is still unlocked", Sub: "Review it and lock it when its payments are complete", Href: "/grid?month=" + m})
	}
	if e.NoPlan && e.NoPlanLocked {
		// Create budget is refused in a locked month, so it isn't offered.
		links = append(links, NavLink{Label: monthLong(e.Month) + " is locked with no budget", Sub: "Unlock it with a reason before creating its budget", Href: "/grid?month=" + e.Month})
	} else if e.NoPlan {
		links = append(links, NavLink{Label: monthLong(e.Month) + " has no budget", Sub: "Create this month's budget", Href: "/budgets/new?month=" + e.Month})
	}
	if e.OverBudget > 0 {
		links = append(links, NavLink{Label: fmt.Sprintf("%d %s over budget in %s", e.OverBudget, plural(e.OverBudget, "head is", "heads are"), monthLong(e.Month)),
			Sub: "Open the grid filtered to over budget", Href: "/grid?month=" + e.Month + "&status=over"})
	}
	for _, l := range e.Locks {
		links = append(links, NavLink{Label: l.Summary, Sub: l.ActorName + " · " + dateText(l.CreatedAt), Href: "/months"})
	}
	return &WorkArea{Key: "budget-events", Icon: "▥", Title: "Budget events", Count: len(links), Links: links}, nil
}
