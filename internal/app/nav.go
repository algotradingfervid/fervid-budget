package app

// The app shell: the sidebar navigation, the mobile tab bar and the badge
// counts. It is driven by permissions only and never branches on a role name
// (a test checks this file for role names). Every nav item declares the
// resource and action it needs; items with no resource are shown to every
// signed-in user, and items marked Soon are announcements, not links.

import (
	"context"
	"net/http"
	"strings"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// NavItem is one sidebar entry. Badge names the count shown beside it.
type NavItem struct {
	Key, Label, Href, Icon string
	Resource, Action       string
	Badge                  string
	Soon                   bool
}

// NavGroup is a titled group of sidebar entries.
type NavGroup struct {
	Title string
	Items []NavItem
}

// TabItem is one entry of the mobile tab bar.
type TabItem struct {
	Key, Label, Href, Icon string
}

// TabBar is the mobile tab bar: up to two tabs each side of a centre action.
type TabBar struct {
	Left  []TabItem
	Fab   TabItem
	Right []TabItem
}

// Shell is everything the page chrome needs for one render.
type Shell struct {
	Groups                                        []NavGroup
	Tabs                                          TabBar
	Active                                        string
	Badges                                        map[string]int
	Unread                                        int
	Chrome                                        string // "app" | "none"
	Title, Sub, BackHref, ActionLabel, ActionHref string
	// RoleNames is the caption under the signed-in person's name: the names of
	// the roles they hold, filled in by renderStatus.
	RoleNames string
}

// navSpec is the full sidebar navigation, in display order. Each item is
// gated on the same permission as its route.
var navSpec = []NavGroup{
	{Title: "", Items: []NavItem{
		{Key: "dashboard", Label: "Home", Href: "/", Icon: "⌂"},
		// The user's own notification centre. On desktop this is its only entry
		// (the top-bar bell is phone-only). No permission: the page only shows
		// the user's own rows. The badge is the unread count.
		{Key: "notifications", Label: "Notifications", Href: "/notifications", Icon: "✉", Badge: "notifications"},
	}},
	// A Soon item is a screen that does not exist yet: it renders as an
	// announcement, not a link. TestEveryLinkedNavItemResolves checks that
	// every linked item has a route.
	{Title: "Requests", Items: []NavItem{
		{Key: "requests-list", Label: "My requests", Href: "/requests", Icon: "▤", Resource: "request", Action: "view"},
		{Key: "approvals", Label: "Approvals", Href: "/approvals", Icon: "✓", Resource: "approval", Action: "approve", Badge: "approvals"},
		{Key: "accounts-review", Label: "Accounts review", Href: "/accounts-review", Icon: "⚖", Resource: "accounts_review", Action: "approve", Badge: "accounts_review"},
		{Key: "accounts-queue", Label: "Accounts queue", Href: "/accounts-queue", Icon: "₹", Resource: "payment", Action: "process", Badge: "accounts_queue"},
		{Key: "recoverables", Label: "Recoverables", Href: "/recoverables", Icon: "↩", Resource: "recoverable_report", Action: "view"},
	}},
	{Title: "Payments", Items: []NavItem{
		{Key: "payments", Label: "Payments ledger", Href: "/payments", Icon: "▦", Resource: "payment", Action: "view"},
	}},
	{Title: "Budget", Items: []NavItem{
		{Key: "variance-grid", Label: "Variance grid", Href: "/grid", Icon: "▥", Resource: "grid", Action: "view"},
		{Key: "budgets", Label: "Budgets", Href: "/budgets", Icon: "◴", Resource: "budget", Action: "view"},
		{Key: "monthly-plans", Label: "Monthly plans", Href: "/months", Icon: "◷", Resource: "month", Action: "view", Badge: "open_months"},
	}},
	{Title: "Reports", Items: []NavItem{
		{Key: "reports", Label: "Reports", Href: "/reports/monthly", Icon: "⤓", Resource: "report", Action: "view"},
	}},
	{Title: "Masters", Items: []NavItem{
		{Key: "vendors", Label: "Vendors", Href: "/vendors", Icon: "◫", Resource: "vendor", Action: "view"},
		{Key: "projects", Label: "Projects", Href: "/projects", Icon: "▣", Resource: "project", Action: "view"},
		{Key: "heads", Label: "Heads", Href: "/heads", Icon: "≡", Resource: "head", Action: "view"},
	}},
	{Title: "Admin", Items: []NavItem{
		{Key: "users", Label: "Users", Href: "/users", Icon: "◍", Resource: "user", Action: "view"},
		{Key: "roles", Label: "Roles & permissions", Href: "/roles", Icon: "⚿", Resource: "role", Action: "view"},
		{Key: "configuration", Label: "Configuration", Href: "/configuration", Icon: "⚙", Resource: "config", Action: "view"},
		// The notification rules editor, not the user's own centre above.
		{Key: "notif-admin", Label: "Notification rules", Href: "/admin/notifications", Icon: "✉", Resource: "notification", Action: "view"},
		{Key: "audit", Label: "Audit log", Href: "/audit", Icon: "◎", Resource: "audit", Action: "view"},
		{Key: "backups", Label: "Backups", Href: "/backups", Icon: "⇪", Resource: "backup", Action: "view"},
	}},
	// The help videos, for everyone: no permission, like Home.
	{Title: "Help", Items: []NavItem{
		{Key: "tutorials", Label: "Help videos", Href: "/help/tutorials", Icon: "▶"},
	}},
	{Title: "Coming soon", Items: []NavItem{
		{Key: "invoices", Label: "Invoices", Icon: "▧", Soon: true},
		{Key: "receipts", Label: "Payments received", Icon: "↧", Soon: true},
		{Key: "inventory", Label: "Inventory", Icon: "▨", Soon: true},
		{Key: "po", Label: "Purchase orders", Icon: "▩", Soon: true},
	}},
}

// buildShell filters navSpec down to what the holder of perms may reach.
// Groups left with no items disappear entirely. The requests list is named
// as its heading names it: "My requests" only for a reader whose request
// scope is own, "All requests" otherwise.
func buildShell(perms store.PermissionSet) []NavGroup {
	groups := make([]NavGroup, 0, len(navSpec))
	for _, group := range navSpec {
		items := make([]NavItem, 0, len(group.Items))
		for _, item := range group.Items {
			if item.Resource != "" && !mayUse(perms, item.Resource, item.Action) {
				continue
			}
			if item.Key == "requests-list" && perms.Scope("request") != store.ScopeOwn {
				item.Label = "All requests"
			}
			items = append(items, item)
		}
		if len(items) == 0 {
			continue
		}
		groups = append(groups, NavGroup{Title: group.Title, Items: items})
	}
	return groups
}

// buildPageShell assembles everything the chrome needs for one render: the nav
// the user may reach, their tab bar, the active item and the badge counts they
// are entitled to see. A signed-out request gets no chrome at all. The caller
// resolves the permission set, because the page body gates on the same one.
func (a *App) buildPageShell(r *http.Request, user store.User, perms store.PermissionSet, title string) Shell {
	if user.ID == 0 {
		return Shell{Chrome: chromeNone}
	}
	shell := Shell{
		Groups: buildShell(perms),
		Tabs:   resolveTabs(perms),
		Active: activeNavKey(r.URL.Path),
		Chrome: chromeApp,
		Title:  title,
	}
	badges, err := a.st.BadgeCounts(r.Context(), user.ID, perms)
	if err != nil {
		a.log.WarnContext(r.Context(), "badge counts unavailable",
			"request_id", requestID(r),
			"error", err,
		)
	}
	if err != nil || badges == nil {
		badges = map[string]int{}
	}
	shell.Badges = badges
	// The unread count needs no permission (the rows are the user's own). If
	// it cannot be read the badge is simply left off.
	if unread, err := a.st.UnreadNotificationCount(r.Context(), user.ID); err != nil {
		a.log.WarnContext(r.Context(), "unread notification count unavailable",
			"request_id", requestID(r),
			"error", err,
		)
	} else {
		shell.Unread = unread
		shell.Badges["notifications"] = unread
	}
	a.workQueueBadges(r, user, perms, shell.Badges)
	return shell
}

// workQueueBadges adds the Approvals, Accounts review and Accounts queue
// counts. They are counted fresh on every render, never from
// store.BadgeCounts' cache, because another person's approval or assignment
// must show on the very next page. Approvals reuses its queue's own query
// (requests routed to this approver); Accounts review is
// store.AccountsReviewBadge, the review list's own filter; the Accounts queue
// is store.AccountsQueueBadge, one indexed count equal to the Approved tab
// plus the Assigned-to-me tab. All use the caller's request scope, each is
// computed only for a holder of its nav item's permission, and a failure only
// hides that badge.
func (a *App) workQueueBadges(r *http.Request, user store.User, perms store.PermissionSet, badges map[string]int) {
	if mayUse(perms, "approval", "approve") {
		// The sum of the three numbers the /approvals banner shows (R2-14).
		counts, err := a.approvalWaitingCounts(r.Context(), user.ID, perms.Scope("request"))
		if err != nil {
			a.log.WarnContext(r.Context(), "approvals badge unavailable",
				"request_id", requestID(r), "error", err)
		} else {
			n := 0
			for _, c := range counts {
				n += c
			}
			badges["approvals"] = n
		}
	}
	if can(perms, "accounts_review", "approve") {
		n, err := a.st.AccountsReviewBadge(r.Context(), user.ID, perms.Scope("request"))
		if err != nil {
			a.log.WarnContext(r.Context(), "accounts review badge unavailable",
				"request_id", requestID(r), "error", err)
		} else {
			badges["accounts_review"] = n
		}
	}
	if can(perms, "payment", "process") {
		n, err := a.st.AccountsQueueBadge(r.Context(), user.ID, perms.Scope("request"), store.MayPayVerbal(perms, a.reviewEnabled(r)))
		if err != nil {
			a.log.WarnContext(r.Context(), "accounts queue badge unavailable",
				"request_id", requestID(r), "error", err)
		} else {
			badges["accounts_queue"] = n
		}
	}
}

// approvalTabOptions is the filter of one /approvals tab: requests routed to
// the viewer within their request scope, in the tab's statuses. Only the "To
// approve" tab also lists verbal approvals still to be recorded. Decided is
// the viewer's history instead: every request they decided as approver,
// whatever its status now, less those waiting on them in another tab, so none
// is listed twice. The approvals page, its CSV export and the nav badge all
// build their filters here.
func approvalTabOptions(tab approvalTab, scope string, viewerID int64, query string) store.RequestListOptions {
	if tab.Key == "decided" {
		var waiting []string
		for _, t := range approvalTabs {
			waiting = append(waiting, t.Statuses...)
		}
		return store.RequestListOptions{Scope: scope, ViewerID: viewerID, DecidedByViewer: true,
			WaitingStatuses: waiting, Query: query}
	}
	return store.RequestListOptions{Scope: scope, ViewerID: viewerID, RoutedToViewer: true,
		Statuses: tab.Statuses, OrApprovalToRecord: tab.Key == "to-approve", Query: query}
}

// approvalWaitingCounts counts each tab the /approvals banner reports as
// waiting (every tab but Decided), unsearched, keyed by tab. The Approvals
// badge is their sum, so it equals the banner even when a request sits in two
// tabs. The partial-review tab is counted for every approver, as the page
// shows it to every approver.
func (a *App) approvalWaitingCounts(ctx context.Context, viewerID int64, scope string) (map[string]int, error) {
	counts := map[string]int{}
	for _, tab := range approvalTabs {
		if tab.Key == "decided" {
			continue
		}
		n, err := a.st.CountRequests(ctx, approvalTabOptions(tab, scope, viewerID, ""))
		if err != nil {
			return nil, err
		}
		counts[tab.Key] = n
	}
	return counts, nil
}

// chromeApp and chromeNone are the two Shell.Chrome values: the full app
// chrome, or none (signed-out pages, htmx fragments, the error page).
const (
	chromeApp  = "app"
	chromeNone = "none"
)

// activeNavKey marks the nav item that owns the current path. The longest
// matching href wins, so /payments/42/edit still highlights the ledger.
func activeNavKey(path string) string {
	// The review panel (/requests/{id}/accounts-review) sits under the
	// request's URL but is part of the Accounts review page.
	// So do the review form's own posts, which re-draw it on a refusal.
	if strings.HasPrefix(path, "/requests/") && (strings.HasSuffix(path, "/accounts-review") ||
		strings.HasSuffix(path, "/accounts-approve") || strings.HasSuffix(path, "/accounts-send-back")) {
		path = "/accounts-review"
	}
	// Recording a payment is Accounts queue work, not the ledger.
	if path == "/payments/new" {
		path = "/accounts-queue"
	}
	active := ""
	matched := 0
	for _, group := range navSpec {
		for _, item := range group.Items {
			if item.Href == "" {
				continue
			}
			if item.Href == "/" {
				if path == "/" && matched == 0 {
					active, matched = item.Key, 1
				}
				continue
			}
			if path != item.Href && !strings.HasPrefix(path, item.Href+"/") {
				continue
			}
			if len(item.Href) > matched {
				active, matched = item.Key, len(item.Href)
			}
		}
	}
	return active
}

// centreActions is the priority order of the mobile tab bar's centre action.
// The first action the holder is permitted to take wins; Home is the floor, so
// the bar always has a centre.
var centreActions = []struct {
	Resource, Action string
	Tab              TabItem
}{
	{Resource: "approval", Action: "approve", Tab: TabItem{Key: "approvals", Label: "Approve", Href: "/approvals", Icon: "✓"}},
	{Resource: "payment", Action: "create", Tab: TabItem{Key: "pay", Label: "Pay", Href: "/payments/new", Icon: "₹"}},
	{Resource: "request", Action: "create", Tab: TabItem{Key: "new", Label: "New", Href: "/requests/new", Icon: "＋"}},
}

// homeTab and moreTab are the fixed tabs: Home first, the More sheet last.
// More has no href: it is a button that opens the More sheet (shell_tabbar).
var homeTab = TabItem{Key: "dashboard", Label: "Home", Href: "/", Icon: "⌂"}
var moreTab = TabItem{Key: "more", Label: "More", Icon: "⋯"}

// resolveTabs builds the mobile tab bar from permissions alone. Left and right
// hold at most two items each and More is always the last one.
func resolveTabs(perms store.PermissionSet) TabBar {
	tabs := TabBar{Left: []TabItem{homeTab}, Fab: homeTab}
	// The tab bar is a phone's only navigation, so every tab is gated on the
	// same permission as its route: a tab that leads to a refusal is worse
	// than no tab.
	grid := TabItem{Key: "variance-grid", Label: "Budget", Href: "/grid", Icon: "▥"}
	if requests := (TabItem{Key: "requests-list", Label: "Requests", Href: "/requests", Icon: "▤"}); can(perms, "request", "view") {
		tabs.Left = append(tabs.Left, requests)
	} else if can(perms, "grid", "view") {
		tabs.Left = append(tabs.Left, grid)
	}
	for _, candidate := range centreActions {
		if mayUse(perms, candidate.Resource, candidate.Action) {
			tabs.Fab = candidate.Tab
			break
		}
	}
	switch {
	case can(perms, "payment", "view"):
		tabs.Right = append(tabs.Right, TabItem{Key: "payments", Label: "Payments", Href: "/payments", Icon: "▦"})
	case can(perms, "grid", "view"):
		tabs.Right = append(tabs.Right, grid)
	}
	tabs.Right = append(tabs.Right, moreTab)
	return tabs
}

// errorBackHref is where an error page's "Go back" leads. It is a link the
// server draws, because the CSP blocks a javascript: link and it must work
// with JavaScript off: the same-site page the user came from, when the
// sign-in return rule (authorizedLoginNext) would send user there and it is
// not the failing page itself; otherwise the list of the section the failing
// page belongs to, when the user may open it. It is "" when neither exists,
// and the page offers only Home.
func (a *App) errorBackHref(r *http.Request, user store.User, perms store.PermissionSet) string {
	if back := a.authorizedLoginNext(r, user, auth.RefererPage(r)); back != "/" && back != r.URL.RequestURI() {
		return back
	}
	key := activeNavKey(r.URL.Path)
	for _, group := range buildShell(perms) {
		for _, item := range group.Items {
			if item.Key == key && item.Href != "/" && item.Href != r.URL.Path {
				return item.Href
			}
		}
	}
	return ""
}

// can reports whether perms grants action on resource; a nil set grants
// nothing.
func can(perms store.PermissionSet, resource, action string) bool {
	return perms != nil && perms.Can(resource, action)
}

// mayUse reports whether perms reach the screen of resource:action. The
// approval screens also need request:view: an approver who cannot open
// requests would get a queue whose every link is refused (V-adm-22), and
// such a person is no approver to the store either (approverSQL).
func mayUse(perms store.PermissionSet, resource, action string) bool {
	if !can(perms, resource, action) {
		return false
	}
	return resource != "approval" || can(perms, "request", "view")
}
