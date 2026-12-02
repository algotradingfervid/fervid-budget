package app

// The variance grid, monthly plans, the budgets screen, and locking or
// unlocking a month.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// grid shows the variance grid: budget against actual spend for every head in
// a month, filtered by status and search text, plus a "Recent payments" panel.
func (a *App) grid(w http.ResponseWriter, r *http.Request) {
	month := validMonthOrCurrent(r.URL.Query().Get("month"))
	status := r.URL.Query().Get("status")
	// A status the filter does not offer shows every row, as the select (which
	// then reads All) says, rather than an empty grid (V-bud-21).
	if !gridStatuses[status] {
		status = ""
	}
	q := r.URL.Query().Get("q")
	grid, err := a.st.Grid(r.Context(), month, status, q)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	// The full-month totals and the month-close panel always use the whole
	// month, whatever the filters.
	closeGrid, err := a.st.Grid(r.Context(), month, "", "")
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	// The payments panel shows amounts, payees and links to payments, so it is
	// loaded only for a reader with payment:view (grid:view alone is not
	// enough). Deciding here rather than in the template means the data is
	// never loaded for someone who may not see it.
	u := auth.CurrentUser(r)
	var payments []store.Payment
	if a.auth.Can(u, "payment", "view") {
		// Recoverables are deposits, not budget spend: the grid's totals leave
		// them out, so this panel does too.
		payments, err = a.st.ListPayments(r.Context(), store.PaymentListOptions{
			Month: month, Status: "active", Limit: 10,
			Scope: a.auth.Scope(u, "payment"), RequestScope: a.auth.Scope(u, "request"), ViewerID: u.ID,
			ExcludeRecoverable: true,
		})
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
	}
	data := PageData{Title: "Variance Grid", Grid: grid, CloseGrid: closeGrid, Month: month, Status: status, Query: q, Payments: payments,
		Error: a.lockErrorMessage(r, r.URL.Query().Get("lock_error"), month)}
	// A month with no budget says so, as Budgets does. To a reader who may
	// not edit budgets a Draft is such a month: the grid never mentions it
	// (c-L08).
	has, err := a.st.MonthHasBudget(r.Context(), month)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Bud.NoBudget = !has
	if grid.Draft && !a.auth.Can(u, "budget", "edit") {
		data.Grid.Draft, data.CloseGrid.Draft, data.Bud.NoBudget = false, false, true
	}
	if !grid.Locked && month >= currentMonth() && a.auth.Can(u, "month", "lock") {
		data.Bud.LockRunning = true
		if data.Bud.LockWaiting, data.Bud.LockFrozen, err = a.st.AwaitingPaymentCount(r.Context()); err != nil {
			a.respondStoreError(w, r, err)
			return
		}
	}
	// The filters swap the grid in over htmx and the same URL serves the full
	// page, so a cache must key on the header that tells them apart.
	w.Header().Add("Vary", "HX-Request")
	a.render(w, r, "grid", data)
}

// gridStatuses are the grid's status filter values ("" and "all" show every
// row).
var gridStatuses = map[string]bool{"": true, "all": true, "unbudgeted": true, "over": true, "under": true, "on-track": true, "no-activity": true, "not-paid": true}

// monthsPageData is the monthly plans screen: one page of plans, newest
// first, from ?offset=.
func (a *App) monthsPageData(r *http.Request) (PageData, error) {
	offset := max(int(parseID(r.URL.Query().Get("offset"))), 0)
	// A reader who may not edit budgets sees no Draft (or its figures).
	plans, total, offset, err := a.st.ListMonthPlansAs(r.Context(), offset, a.auth.Can(auth.CurrentUser(r), "budget", "edit"))
	if err != nil {
		return PageData{}, err
	}
	return PageData{Title: "Monthly Plans", MonthPlans: plans,
		Page: store.RequestPage{Offset: offset, Limit: store.MonthPlanPageSize, Total: total, Truncated: offset+len(plans) < total}}, nil
}

// months shows the monthly plans screen, with the "new month" form
// suggesting the month after the newest plan, copied from the month before.
func (a *App) months(w http.ResponseWriter, r *http.Request) {
	data, err := a.monthsPageData(r)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	latest, err := a.st.LatestPlannedMonth(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.TargetMonth = defaultTargetMonth(latest)
	data.SourceMonth = previousMonth(data.TargetMonth)
	if deleted := r.URL.Query().Get("deleted"); validMonthInput(deleted) {
		data.Notice = "The draft " + monthLong(deleted) + " budget was deleted."
	}
	a.render(w, r, "months", data)
}

// monthCreate opens a new month plan, either empty or copied from a source
// month. Copying budgets needs budget view and edit as well as month:create.
// A refusal shows the screen again with the error and what was typed.
func (a *App) monthCreate(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.FormValue("target_month"))
	source := ""
	if r.FormValue("source_mode") == "copy" {
		perms := a.auth.Permissions(auth.CurrentUser(r))
		if !perms.Can("budget", "view") || !perms.Can("budget", "edit") {
			a.respondStoreError(w, r, store.ErrForbidden)
			return
		}
		source = strings.TrimSpace(r.FormValue("source_month"))
		if source == "" {
			a.respondError(w, r, http.StatusBadRequest, "Choose a source month to copy.", nil)
			return
		}
	}
	if err := a.st.CreateMonthPlan(r.Context(), auth.CurrentUser(r), target, source); err != nil {
		data, listErr := a.monthsPageData(r)
		if listErr != nil {
			a.respondStoreError(w, r, listErr)
			return
		}
		data.TargetMonth, data.SourceMonth, data.Error = target, source, friendly(err)
		a.renderStatus(w, r, reRenderStatus(err), "months", data)
		return
	}
	http.Redirect(w, r, "/budgets?month="+target, http.StatusSeeOther)
}

// budgetsPageData is the budgets screen for one month: the grid, every
// active head, and which heads have line-item (detailed) budgets.
func (a *App) budgetsPageData(r *http.Request, month string) (PageData, error) {
	ctx := r.Context()
	revision, seen, err := a.formStamp(ctx, func() (string, error) { return a.st.BudgetsRevision(ctx, month) })
	if err != nil {
		return PageData{}, err
	}
	// The editors' grid: a Draft month's budgets show as they stand.
	grid, gridErr := a.st.BudgetsGrid(ctx, month)
	heads, headsErr := a.st.ListHeads(ctx, true)
	if gridErr != nil || headsErr != nil {
		return PageData{}, errors.Join(gridErr, headsErr)
	}
	lineHeads, err := a.st.DetailedBudgetHeads(ctx, month)
	if err != nil {
		return PageData{}, err
	}
	has, err := a.st.MonthHasBudget(ctx, month)
	if err != nil {
		return PageData{}, err
	}
	data := PageData{Title: "Budgets", Month: month, Grid: grid, Heads: heads, BudgetLineHeads: lineHeads, BudgetReleasable: a.st.IsReleaseMonth(month),
		FormRevision: revision, FormSeen: seen}
	// A month nobody has created has no sheet: only Create budget makes one.
	// A Draft is not anyone's budget but its editors': to a reader who may
	// not edit budgets it is a month with no budget, with no figures.
	data.Bud.NoBudget = !has
	if grid.Draft && !a.auth.Can(auth.CurrentUser(r), "budget", "edit") {
		data.Bud.NoBudget, data.Grid = true, store.GridData{Month: month}
	}
	if data.Bud.NoBudget {
		return data, nil
	}
	if grid.Draft {
		if data.Bud.DraftRemovals, err = a.st.DraftRemovals(ctx, month); err != nil {
			return PageData{}, err
		}
		if data.Bud.DraftGoingLive, err = a.st.DraftGoingLive(ctx, month); err != nil {
			return PageData{}, err
		}
	}
	// The sheet is the plan alone, so spend on any other head that month is
	// listed under it, read-only, from the variance grid's own figures.
	live, err := a.st.Grid(ctx, month, "", "")
	if err != nil {
		return PageData{}, err
	}
	inPlan := map[int64]bool{}
	for _, row := range grid.Rows {
		inPlan[row.HeadID] = true
	}
	for _, row := range live.Rows {
		if !inPlan[row.HeadID] && row.Actual != 0 {
			data.Bud.OutsidePlan = append(data.Bud.OutsidePlan, row)
		}
	}
	for _, row := range grid.Rows {
		if (row.Active && !lineHeads[row.HeadID]) || (!row.Active && data.BudgetReleasable && row.Budget > 0 && row.Actual == 0) {
			data.Bud.AnyEditable = true
			break
		}
	}
	return data, nil
}

// budgets shows the budgets screen for the month in ?month= (default: now).
func (a *App) budgets(w http.ResponseWriter, r *http.Request) {
	data, err := a.budgetsPageData(r, validMonthOrCurrent(r.URL.Query().Get("month")))
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	switch {
	case r.URL.Query().Get("published") == "1" && !data.Grid.Draft:
		data.Notice = "The " + monthLong(data.Month) + " budget is published. It can be edited, but not deleted."
	}
	a.render(w, r, "budgets", data)
}

// monthDraftAction returns the handler that publishes or deletes (by change)
// the Draft month in the path, from the Budgets screen or the planner. Both
// are confirmed in an in-page sheet with a tick box, and refused without it. Success goes to the
// month's Budgets screen with done set, or for a deleted draft to Monthly
// plans, where the month is gone; a refusal draws the Budgets screen again
// with the sentence.
func (a *App) monthDraftAction(change func(ctx context.Context, u store.User, month string) error, done string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		month := r.PathValue("month")
		if !validMonthInput(month) {
			a.respondError(w, r, http.StatusBadRequest, "A valid month is required.", nil)
			return
		}
		var err error
		if r.FormValue("confirm") != "1" {
			err = errDraftConfirm
		} else {
			err = change(r.Context(), auth.CurrentUser(r), month)
		}
		switch {
		case err == nil && done == "deleted":
			http.Redirect(w, r, "/months?deleted="+month, http.StatusSeeOther)
			return
		case err == nil:
			http.Redirect(w, r, "/budgets?month="+month+"&"+done+"=1", http.StatusSeeOther)
			return
		}
		data, dataErr := a.budgetsPageData(r, month)
		if dataErr != nil {
			a.respondStoreError(w, r, dataErr)
			return
		}
		status := http.StatusBadRequest
		if errors.Is(err, errDraftConfirm) {
			data.Error = err.Error()
		} else if status = reRenderStatus(err); status >= 500 {
			a.respondStoreError(w, r, err)
			return
		} else {
			data.Error = friendly(err)
		}
		a.renderStatus(w, r, status, "budgets", data)
	}
}

// errHeadOutsidePlan refuses a Budgets save naming a head that is not in the
// month's plan.
var errHeadOutsidePlan = errors.New("A budget was sent for a head that is not in this month's plan. Add it with Add projects or heads first.")

// errDraftConfirm refuses a Publish or Delete draft posted with the confirm
// box left unticked.
var errDraftConfirm = errors.New("Tick the box to confirm, then press the button again. Nothing was changed.")

// budgetSave saves the budgets screen. Each "budget_<headID>" field is read
// on its own: every amount that parses is saved, and the ones that do not are
// marked on the screen with what was typed, so one typo does not throw away
// the rest of the month. A screen drawn before the month's budgets last
// changed saves nothing: it is drawn again with what was typed and a sentence
// naming the change (ruling R4-3).
func (a *App) budgetSave(w http.ResponseWriter, r *http.Request) {
	month := strings.TrimSpace(r.FormValue("month"))
	if !validMonthInput(month) {
		a.respondError(w, r, http.StatusBadRequest, "A valid month is required.", nil)
		return
	}
	// Saving never makes a month: a month nobody has created is refused here,
	// whatever was posted, and again by the store. A locked month is left to
	// the store, which refuses it as locked (409).
	has, err := a.st.MonthHasBudget(r.Context(), month)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	locked, err := a.st.MonthIsLocked(r.Context(), month)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if !has && !locked {
		data, err := a.budgetsPageData(r, month)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		data.Error = friendly(store.NoMonthBudgetError(month))
		a.renderStatus(w, r, http.StatusBadRequest, "budgets", data)
		return
	}
	// What is stored now, so the summary counts only the amounts that really
	// change (V-bud-16): the form posts every box, changed or not.
	before, err := a.st.BudgetsGrid(r.Context(), month)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	// The sheet lists the month's plan alone, so stored also says which heads
	// are in it.
	stored := make(map[int64]int64, len(before.Rows))
	for _, row := range before.Rows {
		stored[row.HeadID] = row.Budget
	}
	// A head outside the plan is added with the planner, not by posting its
	// box: the sheet never draws one. A locked month is left to the store,
	// which refuses it as locked (409).
	if !locked {
		for k := range r.Form {
			headID, idErr := strconv.ParseInt(strings.TrimPrefix(k, "budget_"), 10, 64)
			if _, inPlan := stored[headID]; strings.HasPrefix(k, "budget_") && idErr == nil && !inPlan {
				data, err := a.budgetsPageData(r, month)
				if err != nil {
					a.respondStoreError(w, r, err)
					return
				}
				data.Error = errHeadOutsidePlan.Error()
				a.renderStatus(w, r, http.StatusBadRequest, "budgets", data)
				return
			}
		}
	}
	inputs := make(map[int64]string)
	fieldErrors := make(map[int64]string)
	changed := make(map[int64]bool)
	var updates []store.BudgetInput
	for k, v := range r.Form {
		if !strings.HasPrefix(k, "budget_") {
			continue
		}
		headID, idErr := strconv.ParseInt(strings.TrimPrefix(k, "budget_"), 10, 64)
		if idErr != nil || headID <= 0 {
			continue
		}
		raw := ""
		if len(v) > 0 {
			raw = v[0]
		}
		inputs[headID] = raw
		amt, amountErr := parseBudgetPaise(raw)
		if amountErr != nil {
			fieldErrors[headID] = budgetAmountRefusal(amountErr)
			continue
		}
		if amt != stored[headID] {
			changed[headID] = true
		}
		updates = append(updates, store.BudgetInput{HeadID: headID, Amount: amt})
	}
	var saveErr error
	if len(updates) > 0 {
		saveErr = a.st.SetBudgetsAtRevision(r.Context(), auth.CurrentUser(r), month, r.FormValue("revision"), updates)
	}
	if saveErr == nil && len(fieldErrors) == 0 {
		http.Redirect(w, r, "/budgets?month="+month, http.StatusSeeOther)
		return
	}
	data, err := a.budgetsPageData(r, month)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Error = friendly(saveErr)
	if saveErr != nil || len(updates) == 0 {
		// Nothing was saved, so the typed amounts are still the ones drawn at
		// the posted revision: the page keeps it, and a page older than the
		// budgets stays refused until reloaded.
		data.FormRevision, data.FormSeen = r.FormValue("revision"), postedSeen(r)
	}
	var stale store.StaleRevisionError
	if errors.As(saveErr, &stale) {
		heads := make(map[int64]string, len(data.Grid.Rows))
		for _, row := range data.Grid.Rows {
			heads[row.HeadID] = row.Project + " / " + row.Head
		}
		if data.Error, err = a.staleRefusal(r, "These budgets changed since you opened them",
			"Your amounts are shown below; reload the page to see the other change.",
			budgetChangePhrase(month, heads), 0, "budget", "budget_month", "head", "project"); err != nil {
			a.respondStoreError(w, r, err)
			return
		}
	}
	if saveErr == nil {
		// The valid amounts were saved; say how many really changed, and how
		// many were not saved (V-bud-16).
		saved := "No other budget changed."
		if n := len(changed); n > 0 {
			saved = fmt.Sprintf("%d budget %s saved.", n, plural(n, "change was", "changes were"))
		}
		data.Error = fmt.Sprintf("%s %d invalid budget %s not saved; correct the marked %s below.",
			saved, len(fieldErrors), plural(len(fieldErrors), "amount was", "amounts were"), plural(len(fieldErrors), "field", "fields"))
	}
	data.BudgetInputs, data.BudgetErrors = inputs, fieldErrors
	data.BudgetSaved, data.BudgetSaveFailed = len(changed), saveErr != nil
	data.Bud.BudgetChanged = changed
	a.renderStatus(w, r, reRenderStatus(saveErr), "budgets", data)
}

// budgetInputValue is what a budget field shows: what the user typed, when
// the screen is shown again after a refused save, otherwise the saved amount.
func budgetInputValue(inputs map[int64]string, headID, amount int64) string {
	if raw, submitted := inputs[headID]; submitted {
		return raw
	}
	return money.FormatPaise(amount)
}

// parseBudgetPaise reads a budget amount. Unlike a payment, a budget may be
// zero, but only when 0 is typed: an emptied box is refused, so a budget is
// never wiped by accident (decision 17, V-bud-05). Anything else goes through
// money.ParsePaise, which also refuses a negative amount; its reason is shown
// as a sentence under the box (V-bud-16).
func parseBudgetPaise(raw string) (int64, error) {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "₹"))
	if s == "" {
		return 0, errBudgetEmpty
	}
	if s == "0" || s == "0.0" || s == "0.00" {
		return 0, nil
	}
	return money.ParsePaise(raw)
}

// errBudgetEmpty refuses an emptied Budgets box (decision 17, V-bud-05).
var errBudgetEmpty = errors.New("Enter an amount, or 0 to clear this budget.")

// budgetAmountRefusal words money.ParsePaise's refusal of a Budgets box as a
// sentence that gives the real reason (V-bud-16). A budget may be 0, so a
// minus sign is "can't be negative", not "must be positive".
func budgetAmountRefusal(err error) string {
	switch {
	case errors.Is(err, errBudgetEmpty):
		return err.Error()
	case errors.Is(err, money.ErrAmountNegative):
		return "A budget can't be negative. Type 0 for no budget."
	case errors.Is(err, money.ErrAmountPrecision):
		return "Use no more than two decimal places; the amount has not been rounded."
	case errors.Is(err, money.ErrAmountTooLarge):
		return "A budget can be at most " + money.FormatPaise(money.MaxAmount) + "."
	case errors.Is(err, money.ErrAmountGrouping):
		return "Check the commas. Write the amount like 25,00,000 or 2500000."
	default:
		return "Enter the budget in rupees using digits, for example 25,00,000 or 2500000.50."
	}
}

// reRenderStatus is the status for a screen shown again with an error: the
// store error's own status (so a locked month is 409 here as everywhere
// else), or 400 when the only problem was the form's own validation.
func reRenderStatus(err error) int {
	if err == nil {
		return http.StatusBadRequest
	}
	return storeErrorStatus(err)
}

// setMonthLock returns the handler that locks or unlocks (depending on
// change) the month in the path, with the reason from the form, and then
// shows that month's grid, the screen that displays the lock. A missing or
// over-long reason, an unlock of a month that is not locked or a lock of one
// that is goes back to the grid with a
// lock_error code the grid turns into a message (lockErrorMessage).
func (a *App) setMonthLock(change func(ctx context.Context, u store.User, month, reason string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		month := r.PathValue("month")
		// With JavaScript off the confirm dialog never ran, so the form's
		// noscript part asks for a tick instead (V-bud-18).
		if r.FormValue("noscript") == "1" && r.FormValue("confirm") != "1" {
			http.Redirect(w, r, "/grid?month="+url.QueryEscape(month)+"&lock_error=confirm", http.StatusSeeOther)
			return
		}
		err := change(r.Context(), auth.CurrentUser(r), month, r.FormValue("reason"))
		switch {
		case errors.Is(err, store.ErrLockReasonRequired):
			http.Redirect(w, r, "/grid?month="+month+"&lock_error=reason", http.StatusSeeOther)
		case errors.Is(err, store.ErrLockReasonTooLong):
			http.Redirect(w, r, "/grid?month="+month+"&lock_error=reason-long", http.StatusSeeOther)
		case errors.Is(err, store.ErrMonthNotLocked):
			http.Redirect(w, r, "/grid?month="+month+"&lock_error=not-locked", http.StatusSeeOther)
		case errors.Is(err, store.ErrMonthAlreadyLocked):
			http.Redirect(w, r, "/grid?month="+month+"&lock_error=already-locked", http.StatusSeeOther)
		case errors.Is(err, store.ErrLockDraftMonth):
			http.Redirect(w, r, "/grid?month="+month+"&lock_error=draft", http.StatusSeeOther)
		case err != nil:
			a.respondStoreError(w, r, err)
		default:
			http.Redirect(w, r, "/grid?month="+month, http.StatusSeeOther)
		}
	}
}

// lockErrorMessage is the grid's message for a lock_error code from
// setMonthLock; an unknown code shows nothing. A refused re-lock names the
// lock that stands, read now (ADM-12).
func (a *App) lockErrorMessage(r *http.Request, code, month string) string {
	switch code {
	case "reason":
		return "Give a reason to lock or unlock " + month + "."
	case "reason-long":
		return fmt.Sprintf("Keep the reason to lock or unlock %s within %d characters.", month, store.MaxReasonRunes)
	case "confirm":
		return "Tick the box to confirm, then press the button again. Nothing was changed."
	case "draft":
		return "Publish this month's budget before locking it."
	case "not-locked":
		return month + " is not locked, so there is nothing to unlock."
	case "already-locked":
		if lock, err := a.st.MonthLock(r.Context(), month); err == nil {
			return month + " is already locked by " + lock.ActorName + " on " + dateText(lock.LockedAt) + "."
		}
		return month + " is already locked."
	}
	return ""
}

// defaultTargetMonth is the month the "new month" form suggests: the month
// after latest, the newest month with a plan, a budget or a payment
// (store.LatestPlannedMonth; a lock alone does not count), or the current
// month if that is later.
func defaultTargetMonth(latest string) string {
	now := currentMonth()
	if latest == "" || latest < now {
		return now
	}
	return shiftMonth(latest, 1)
}
