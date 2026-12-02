package app

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// Confirmation before retiring a project or a head, or deactivating a user or
// changing their roles or a role's grants (ruling R3-13), that unfinished work
// still depends on. Instead of saving, the handler shows a page that lists
// everything the change affects (R2-20): the requests filed under the project
// or head or with a split line on it; for a user, the requests waiting on
// them, the reservations they hold, the users who have them as default
// approver, and Accounts review left without a reviewer. Confirming re-posts the same form with
// confirm=on. The page lists a request only to someone who may view it
// (request:view, with their request scope reaching it); anyone else sees the
// count alone (ruling R1-8).

// DeactivationConfirm is the content of that confirmation page.
type DeactivationConfirm struct {
	Heading     string
	Lead        string
	Consequence string
	ConfirmText string
	Action      string // where the confirmed form posts
	Back        string // where Cancel goes
	// Requests is the first store.ConfirmListLimit affected requests until
	// confirmDeactivation keeps only the ones the signed-in user may view;
	// Hidden counts the rest of those. RequestsTotal counts every affected
	// request, from SQL, and More is how many were never listed.
	Requests      []store.OpenRequest
	Hidden        int
	RequestsTotal int
	More          int
	// ApproverFor names the first store.ConfirmListLimit of the
	// ApproverForTotal active users who have the person being deactivated as
	// their default approver; MoreApproverFor is how many were not listed.
	ApproverFor      []store.User
	ApproverForTotal int
	MoreApproverFor  int
	Fields           []formField
	// Submit is the confirm button's label; empty means "Deactivate anyway".
	Submit string
	// AskPassword is set when the original submit carried a new password. It is
	// asked for again rather than echoed into the page.
	AskPassword bool
}

// formField is one posted form value, re-sent as a hidden input on confirm.
type formField struct{ Name, Value string }

// confirmDeactivation shows the confirmation page for c. Every posted field
// except csrf, confirm and password is carried over, in name order; a password
// is asked for again rather than copied into the page. Only the requests the
// signed-in user may view are listed.
func (a *App) confirmDeactivation(w http.ResponseWriter, r *http.Request, c DeactivationConfirm) {
	c.More = max(0, c.RequestsTotal-len(c.Requests))
	c.MoreApproverFor = max(0, c.ApproverForTotal-len(c.ApproverFor))
	visible := a.viewableOpenRequests(r, c.Requests)
	c.Hidden = len(c.Requests) - len(visible)
	c.Requests = visible
	names := make([]string, 0, len(r.PostForm))
	for name := range r.PostForm {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		switch name {
		case "csrf", "confirm":
			continue
		case "password":
			c.AskPassword = r.PostForm.Get("password") != ""
			continue
		}
		for _, v := range r.PostForm[name] {
			c.Fields = append(c.Fields, formField{name, v})
		}
	}
	a.render(w, r, "confirm_deactivate", PageData{Title: c.Heading, Deactivation: &c})
}

// viewableOpenRequests keeps the requests the signed-in user may view: they
// need request:view, and their request data scope has to reach the request
// (userSeesRequest).
func (a *App) viewableOpenRequests(r *http.Request, open []store.OpenRequest) []store.OpenRequest {
	u := auth.CurrentUser(r)
	if !a.auth.Can(u, "request", "view") {
		return nil
	}
	var out []store.OpenRequest
	for _, o := range open {
		if a.userSeesRequest(u, store.Request{RequesterID: o.RequesterID, ManagerID: o.ManagerID}) {
			out = append(out, o)
		}
	}
	return out
}

// projectRetirementNeedsConfirm reports whether projectSave must stop and ask
// (having shown the confirmation page). It asks only when an active project is
// being retired, not yet confirmed, and either requests that can still be paid
// are paid against one of its heads or have a split line on it (a payment
// against a head needs the head's project to be active), or its heads have
// budgets in future months (R5-10). Requests not charged to a head in it are
// not affected and not listed (ADM-05).
func (a *App) projectRetirementNeedsConfirm(w http.ResponseWriter, r *http.Request, id int64) (bool, error) {
	if id == 0 || r.FormValue("active") == "on" || r.FormValue("confirm") == "on" {
		return false, nil
	}
	active, err := a.st.ProjectIsActive(r.Context(), id)
	if err != nil || !active {
		return false, err
	}
	open, err := a.st.OpenRequestsForProject(r.Context(), id)
	if err != nil {
		return false, err
	}
	future, err := a.st.FutureBudgetsForProject(r.Context(), id)
	if err != nil {
		return false, err
	}
	drafts, err := a.st.DraftBudgetsOn(r.Context(), "project", id)
	if err != nil || (open.Total == 0 && !future.Any() && len(drafts) == 0) {
		return false, err
	}
	c := DeactivationConfirm{
		Heading:       "Deactivate " + r.FormValue("name") + "?",
		Action:        "/projects",
		Back:          "/projects",
		Requests:      open.Rows,
		RequestsTotal: open.Total,
	}
	switch {
	case open.Total == 0 && !future.Any():
		c.Lead, c.Consequence, c.ConfirmText = draftBudgetsLead("project", drafts), draftBudgetsKeep("project", drafts), draftBudgetsConfirm(drafts)
	case open.Total == 0:
		c.Lead, c.Consequence, c.ConfirmText = futureBudgetsText("This project's heads have", future), futureBudgetsKeep(future)+draftBudgetsNote("project", drafts), futureBudgetsConfirm(future)
	default:
		consequence := "Each is paid against a head in this project, so none of them can be paid while the project is inactive. Reactivate the project to pay them."
		if open.Total == 1 {
			consequence = "It is paid against a head in this project, so it cannot be paid while the project is inactive. Reactivate the project to pay it."
		}
		c.Lead = fmt.Sprintf("%s still %s.", countRequests(open.Total, "is", "are"), filedUnder("project", open.Rows))
		c.Consequence = consequence + " Requests not charged to a head in this project can still be paid, so they are not listed." + futureBudgetsNote("Its heads also have", future) + draftBudgetsNote("project", drafts)
		c.ConfirmText = "I understand " + plural(open.Total, "this request", "these requests") + " cannot be paid until the project is active again"
	}
	a.confirmDeactivation(w, r, c)
	return true, nil
}

// headDeactivationNeedsConfirm reports whether headSave must stop and ask
// (having shown the confirmation page). It asks only when an active head is
// being switched off, not yet confirmed, and either requests that can still be
// paid are filed under it or it has budgets in future months (R5-10).
func (a *App) headDeactivationNeedsConfirm(w http.ResponseWriter, r *http.Request, id int64) (bool, error) {
	if id == 0 || r.FormValue("active") == "on" || r.FormValue("confirm") == "on" {
		return false, nil
	}
	active, err := a.st.HeadIsActive(r.Context(), id)
	if err != nil || !active {
		return false, err
	}
	open, err := a.st.OpenRequestsForHead(r.Context(), id)
	if err != nil {
		return false, err
	}
	future, err := a.st.FutureBudgetsForHead(r.Context(), id)
	if err != nil {
		return false, err
	}
	drafts, err := a.st.DraftBudgetsOn(r.Context(), "head", id)
	if err != nil || (open.Total == 0 && !future.Any() && len(drafts) == 0) {
		return false, err
	}
	c := DeactivationConfirm{
		Heading:       "Deactivate " + r.FormValue("name") + "?",
		Action:        "/heads",
		Back:          "/heads",
		Requests:      open.Rows,
		RequestsTotal: open.Total,
	}
	switch {
	case open.Total == 0 && !future.Any():
		c.Lead, c.Consequence, c.ConfirmText = draftBudgetsLead("head", drafts), draftBudgetsKeep("head", drafts), draftBudgetsConfirm(drafts)
	case open.Total == 0:
		c.Lead, c.Consequence, c.ConfirmText = futureBudgetsText("This head has", future), futureBudgetsKeep(future)+draftBudgetsNote("head", drafts), futureBudgetsConfirm(future)
	default:
		c.Lead = fmt.Sprintf("%s still %s.", countRequests(open.Total, "is", "are"), filedUnder("head", open.Rows))
		c.Consequence = plural(open.Total, "A payment needs an active head, so it cannot be paid while the head is inactive. Reactivate the head to pay it.",
			"A payment needs an active head, so none of these can be paid while it is inactive. Reactivate the head to pay them.") + futureBudgetsNote("It also has", future) + draftBudgetsNote("head", drafts)
		c.ConfirmText = "I understand " + plural(open.Total, "this request", "these requests") + " cannot be paid until the head is active again"
	}
	a.confirmDeactivation(w, r, c)
	return true, nil
}

// userChangeNeedsConfirm is the same check for a user save (ruling R3-13):
// deactivating the user, or changing their roles, so that they can no longer
// decide requests waiting on them (in approval or in Accounts review), stand
// as default approver, or pay requests they hold (assigned by an Accounts
// Manager, CR-03/05, or reserved themselves); or so that nobody but an admin
// can review while Accounts review is on. The change is tried in a
// transaction that is rolled back (UserChangeStrands), so a save the store
// would refuse returns that refusal instead of asking.
func (a *App) userChangeNeedsConfirm(w http.ResponseWriter, r *http.Request, in store.UserSaveInput) (bool, error) {
	if r.FormValue("confirm") == "on" {
		return false, nil
	}
	target, err := a.st.UserByID(r.Context(), in.ID)
	if err != nil || !target.Active {
		return false, err
	}
	stranded, err := a.st.UserChangeStrands(r.Context(), auth.CurrentUser(r), in)
	if err != nil || !stranded.Any() {
		return false, err
	}
	name := r.FormValue("name")
	if name == "" {
		name = target.Name
	}
	// The page names the user as the admin typed them.
	for i := range stranded.Users {
		stranded.Users[i].Name = name
	}
	c := strandedConfirm(stranded, !in.Active)
	c.Action, c.Back = "/users", "/users"
	c.Heading = "Save changes to " + name + "?"
	if !in.Active {
		c.Heading = "Deactivate " + name + "?"
	}
	a.confirmDeactivation(w, r, c)
	return true, nil
}

// roleChangeNeedsConfirm is the same check for a role save: grants or
// scopes that leave an active holder unable to decide or pay work they could
// before, or leave nobody but an admin able to review. A save the store would
// refuse returns that refusal instead of asking.
func (a *App) roleChangeNeedsConfirm(w http.ResponseWriter, r *http.Request, roleID int64, grants []store.Grant, scopes []store.ScopeGrant) (bool, error) {
	if r.FormValue("confirm") == "on" {
		return false, nil
	}
	stranded, err := a.st.RoleChangeStrands(r.Context(), auth.CurrentUser(r), roleID, r.FormValue("name"), r.FormValue("description"), grants, scopes)
	if err != nil || !stranded.Any() {
		return false, err
	}
	c := strandedConfirm(stranded, false)
	c.Action, c.Back = "/roles", fmt.Sprintf("/roles?role=%d", roleID)
	c.Heading = "Change the " + strings.TrimSpace(r.FormValue("name")) + " role?"
	a.confirmDeactivation(w, r, c)
	return true, nil
}

// strandedConfirm is the confirmation page's text and lists for what a
// change strands; deactivating says the change is a deactivation.
func strandedConfirm(st store.Stranded, deactivating bool) DeactivationConfirm {
	c := DeactivationConfirm{Submit: "Save anyway"}
	why := "After this change they cannot act on them, so"
	if deactivating {
		c.Submit = ""
		why = "Once deactivated they cannot sign in, so"
	}
	var lead []string
	waiting, held, frozenHeld, raised, approverFor, inReview := 0, 0, 0, 0, 0, false
	for _, u := range st.Users {
		if u.Waiting.Total > 0 {
			// A returned request waits on its requester now and on this
			// approver only once it is sent back (V-adm-35).
			deciding := u.Waiting.Total - u.WaitingReturned
			switch {
			case u.WaitingReturned == 0:
				lead = append(lead, fmt.Sprintf("%s waiting on %s to decide.", countRequests(u.Waiting.Total, "is", "are"), u.Name))
			case deciding == 0:
				lead = append(lead, fmt.Sprintf("%s returned for correction and will come back to %s to decide once %s.",
					countRequests(u.WaitingReturned, "was", "were"), u.Name, plural(u.WaitingReturned, "it is resubmitted", "they are resubmitted")))
			default:
				lead = append(lead, fmt.Sprintf("%s waiting on %s to decide, and %d returned for correction will come back to %s once resubmitted.",
					countRequests(deciding, "is", "are"), u.Name, u.WaitingReturned, u.Name))
			}
			c.Requests = append(c.Requests, u.Waiting.Rows...)
			waiting += u.Waiting.Total
			for _, o := range u.Waiting.Rows {
				inReview = inReview || o.Status == "accounts_review"
			}
		}
		if len(u.Held) > 0 {
			rows, selfReserved := heldForConfirm(u.Held)
			lead = append(lead, heldLead(len(rows), selfReserved, u.Name))
			lead = appendFrozenLead(lead, rows, u.Name)
			c.Requests = append(c.Requests, rows...)
			held += len(rows)
			for _, o := range rows {
				if o.Status == "cancellation_requested" {
					frozenHeld++
				}
			}
		}
		if u.Raised.Total > 0 {
			lead = append(lead, fmt.Sprintf("%d unfinished %s raised by %s %s waiting on them: returned for correction, or on hold for their answer.",
				u.Raised.Total, plural(u.Raised.Total, "request", "requests"), u.Name, plural(u.Raised.Total, "is", "are")))
			lead = appendFrozenLead(lead, u.Raised.Rows, u.Name)
			c.Requests = append(c.Requests, u.Raised.Rows...)
			raised += u.Raised.Total
		}
		if u.ApproverForTotal > 0 {
			lead = append(lead, fmt.Sprintf("%s is the default approver for %d %s.", u.Name, u.ApproverForTotal, plural(u.ApproverForTotal, "user", "users")))
			c.ApproverFor = append(c.ApproverFor, u.ApproverFor...)
			approverFor += u.ApproverForTotal
		}
	}
	// Several people's lists are drawn as one, so each is capped again.
	c.RequestsTotal, c.ApproverForTotal = waiting+held+raised, approverFor
	c.Requests = c.Requests[:min(len(c.Requests), store.ConfirmListLimit)]
	c.ApproverFor = c.ApproverFor[:min(len(c.ApproverFor), store.ConfirmListLimit)]
	n := waiting + held
	these, stays, openThem := plural(n, "this request", "these requests"), plural(n, "stays", "stay"), plural(n, "Open it", "Open each one")
	switch {
	case waiting > 0 && held > 0:
		c.Consequence = why + " these requests stay stuck until someone reassigns them. Open each one and use Reassign approval, or Reassign for the ones held to pay."
		c.ConfirmText = "I will reassign these requests"
	case waiting > 0:
		c.Consequence = why + " " + these + " " + stays + " stuck until someone reassigns " + plural(n, "it", "them") + ". " + openThem + " and use Reassign approval."
		c.ConfirmText = "I will reassign " + these + " to another approver"
	case held > 0 && frozenHeld == held:
		// A reservation frozen by a cancellation request cannot be reassigned
		// until the approver decides (r2a-L09).
		c.Consequence = why + " nobody will pay " + plural(n, "it", "these") + " if the cancellation is declined. " +
			plural(n, "It", "They") + " can be reassigned only once the approver declines the cancellation; " + plural(n, "it", "each") +
			" then shows under Waiting on someone who can't act."
		c.ConfirmText = "I will have " + these + " reassigned if the cancellation is declined"
	case held > 0:
		c.Consequence = why + " nobody will pay " + plural(n, "it", "these") + " until someone reassigns " + plural(n, "it", "them") + ". " + openThem + " and use Reassign."
		if frozenHeld > 0 {
			c.Consequence += " One waiting on a cancellation decision can be reassigned only once the approver declines the cancellation."
		}
		c.ConfirmText = "I will have " + these + " reassigned to another accountant"
	}
	if raised > 0 {
		cannot := " Once deactivated they cannot sign in to answer "
		if !deactivating {
			cannot = " After this change they cannot correct or answer "
		}
		c.Consequence = strings.TrimSpace(c.Consequence + cannot + plural(raised, "the request they raised", "the requests they raised") +
			". The approver or an administrator can reject a returned request with a reason, such as \"The requester has left.\" Accounts or the approver can release or cancel one on hold.")
		c.ConfirmText = joinConfirm(c.ConfirmText, "have "+plural(raised, "their request", "their requests")+" rejected, released or cancelled")
	}
	if inReview {
		c.Consequence += " A request in Accounts review can still be approved for payment. If it is sent back, the Accounts Manager chooses a new approver."
	}
	if approverFor > 0 {
		c.Consequence = strings.TrimSpace(c.Consequence + " Give each of them a new default approver. Until then they must choose another approver for every request, and cannot raise one at all while employees may not choose their approver.")
		c.ConfirmText = joinConfirm(c.ConfirmText, "give these users a new default approver")
	}
	if st.LastReviewer {
		lead = append(lead, "After this change nobody but an admin can review requests in Accounts review.")
		c.Consequence = strings.TrimSpace(c.Consequence + " Accounts review is on, so every approved request will wait there for a reviewer. Give someone else the Accounts Manager role, or turn Accounts review off.")
		c.ConfirmText = joinConfirm(c.ConfirmText, "give someone else the Accounts Manager role")
	}
	c.Lead = strings.Join(lead, " ")
	return c
}

// appendFrozenLead adds, after a lead line for rows, a sentence about those
// of them frozen by a cancellation request (a-L04, a-L05): they wait on the
// approver's decision now, and come back to name if it is declined.
func appendFrozenLead(lead []string, rows []store.OpenRequest, name string) []string {
	n := 0
	for _, o := range rows {
		if o.Status == "cancellation_requested" {
			n++
		}
	}
	if n == 0 {
		return lead
	}
	return append(lead, fmt.Sprintf("%d of them %s on a cancellation decision and %s back to %s if the cancellation is declined.",
		n, plural(n, "waits", "wait"), plural(n, "comes", "come"), name))
}

// joinConfirm adds ", and <more>" to the confirmation tick's text, or starts
// it as "I will <more>".
func joinConfirm(text, more string) string {
	if text == "" {
		return "I will " + more
	}
	return text + ", and " + more
}

// filedUnder is how a head or project confirmation says the requests depend
// on it: "filed under this head", or, when any of them has a split line on it,
// "filed under this head or charged to it on a split line".
func filedUnder(kind string, open []store.OpenRequest) string {
	for _, o := range open {
		if len(o.SplitLines) > 0 {
			return "filed under this " + kind + " or charged to it on a split line"
		}
	}
	return "filed under this " + kind
}

// futureBudgetsKeep and futureBudgetsConfirm are what a retirement
// confirmation says about the budgets a retired head or project keeps in
// future months (ADM-02, R5-10), in the singular for one month's budget.
func futureBudgetsKeep(f store.FutureBudgets) string {
	return plural(futureBudgetMonths(f), "It stays in that month's total until you release it: set it to ₹0 on the Budgets screen.",
		"They stay in those months' totals until you release them: set each to ₹0 on the Budgets screen.")
}

func futureBudgetsConfirm(f store.FutureBudgets) string {
	return plural(futureBudgetMonths(f), "I understand this budget stays until I release it", "I understand these budgets stay until I release them")
}

// futureBudgetMonths counts the future months holding a budget, locked or not.
func futureBudgetMonths(f store.FutureBudgets) int { return len(f.Months) + f.Locked }

// futureBudgetsText names the unlocked future months that are budgeted, with
// each month's amount and the total, starting with subject: "This head has
// budgets in 2 future months" ("a budget in 1 future month"), ₹13,00,000.00 in all: 2026-12 ₹12,90,000.00;
// 2027-01 ₹10,000.00." Locked future months are counted apart, because
// their budgets cannot be released until the month is unlocked.
func futureBudgetsText(subject string, f store.FutureBudgets) string {
	var text []string
	if n := len(f.Months); n > 0 {
		months := make([]string, n)
		for i, m := range f.Months {
			months[i] = m.Month + " " + money.FormatPaise(m.Amount)
		}
		text = append(text, fmt.Sprintf("%s %s in %d future %s, %s in all: %s.",
			subject, plural(n, "a budget", "budgets"), n, plural(n, "month", "months"), money.FormatPaise(f.Total), strings.Join(months, "; ")))
	}
	if f.Locked > 0 {
		locked := fmt.Sprintf("%d locked future %s", f.Locked, plural(f.Locked, "month", "months"))
		if len(text) == 0 {
			text = append(text, fmt.Sprintf("%s %s in %s; a locked month can't be changed until it is unlocked.", subject, plural(f.Locked, "a budget", "budgets"), locked))
		} else {
			text = append(text, fmt.Sprintf("%s also %s a budget; a locked month can't be changed until it is unlocked.",
				locked, plural(f.Locked, "holds", "hold")))
		}
	}
	return strings.Join(text, " ")
}

// futureBudgetsNote is futureBudgetsText and futureBudgetsKeep, added after
// a confirmation's request consequence with a leading space, or "" when
// there are no future budgets. subject starts it: "It also has".
func futureBudgetsNote(subject string, f store.FutureBudgets) string {
	if !f.Any() {
		return ""
	}
	return " " + futureBudgetsText(subject, f) + " " + futureBudgetsKeep(f)
}

// draftBudgetsLead names the Draft months that budget the project or head
// being retired (c-L05): "This head has a budget in the draft January 2027
// (₹50,000.00)."
func draftBudgetsLead(kind string, drafts []store.DraftBudget) string {
	subject := "This head has"
	if kind == "project" {
		subject = "This project's heads have"
	}
	return fmt.Sprintf("%s %s in the %s %s.", subject, plural(len(drafts), "a budget", "budgets"),
		plural(len(drafts), "draft", "drafts"), store.DraftBudgetsText(drafts, money.FormatPaise))
}

// draftBudgetsKeep says what retiring does to those drafts: Publish refuses a
// Draft with a budget on a retired head.
func draftBudgetsKeep(kind string, drafts []store.DraftBudget) string {
	return plural(len(drafts), "That draft", "Those drafts") + " cannot be published until the budget is removed or the " + kind + " is reactivated."
}

// draftBudgetsConfirm is the tick-box text when only drafts are affected.
func draftBudgetsConfirm(drafts []store.DraftBudget) string {
	return plural(len(drafts), "I understand that draft cannot be published until its budget is removed", "I understand those drafts cannot be published until their budgets are removed")
}

// draftBudgetsNote is the drafts' lead and consequence added to another
// reason, or "" with no drafts.
func draftBudgetsNote(kind string, drafts []store.DraftBudget) string {
	if len(drafts) == 0 {
		return ""
	}
	return " " + draftBudgetsLead(kind, drafts) + " " + draftBudgetsKeep(kind, drafts)
}

// countRequests says "1 unfinished request <one>" or "N unfinished requests
// <many>", for example "2 unfinished requests are".
func countRequests(n int, one, many string) string {
	if n == 1 {
		return "1 unfinished request " + one
	}
	return fmt.Sprintf("%d unfinished requests %s", n, many)
}
