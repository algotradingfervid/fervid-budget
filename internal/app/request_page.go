package app

// What the request page and Accounts review read beyond the request row: a
// split statutory request's project lines (ruling R4-11) and who sent a
// request back or raised a concern about it (DAT-03).

import (
	"context"
	"net/http"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// SplitLine is one project line of a split statutory request as the request
// page and Accounts review show it, with its head's budget hint ("" for a
// reader who may not open the variance grid).
type SplitLine struct {
	store.Split
	BudgetLeft string
}

// fillRequestPage adds to data what the request page shows beyond the row
// and its history: the split lines, who sent it back or raised its concern,
// for the approve sheet's hint, whether Accounts review is on (USR-04), and,
// for a reservation the reader holds, the stale-reservation rule.
func (a *App) fillRequestPage(r *http.Request, req store.Request, data *PageData) error {
	var err error
	if data.SplitLines, err = a.splitLines(r, req); err != nil {
		return err
	}
	if data.DecidedBy, err = a.decidedBy(r.Context(), req); err != nil {
		return err
	}
	if req.Status == "pending" {
		data.AccountsReview.Enabled = a.reviewEnabled(r)
	}
	if req.ChargesRetired && retiredChargeMatters(req.Status) {
		charges, err := a.st.RetiredCharges(r.Context(), req.ID)
		if err != nil {
			return err
		}
		data.Bud.RetiredCharges = store.RetiredChargesText(charges)
	}
	if req.Status == "pending" && req.HeadID != nil && len(data.SplitLines) == 0 {
		if data.Bud.HeadCommitment, data.Bud.HeadFrozen, err = a.headCommitment(r, *req.HeadID); err != nil {
			return err
		}
	}
	// The holder's Record payment goes to the stale-reservation screen once
	// the reservation is stale, as the queue's Resume does (USR-01).
	if heldByCaller(req, auth.CurrentUser(r).ID) {
		if data.Reminders, err = a.st.ReminderThresholds(r.Context()); err != nil {
			return err
		}
	}
	return nil
}

// splitLines lists req's project lines, or nil for a request that is not a
// statutory payment. The row carries only line 1's project and head, so
// these are what the request is charged to.
func (a *App) splitLines(r *http.Request, req store.Request) ([]SplitLine, error) {
	if req.Type != "statutory" {
		return nil, nil
	}
	splits, err := a.st.RequestSplits(r.Context(), req.ID)
	if err != nil {
		return nil, err
	}
	out := make([]SplitLine, 0, len(splits))
	for _, sp := range splits {
		hint, err := a.headBudgetHint(r, sp.HeadID)
		if err != nil {
			return nil, err
		}
		out = append(out, SplitLine{Split: sp, BudgetLeft: hint})
	}
	return out, nil
}

// headBudgetHint is what is left of the head's budget this month: "₹2,10,000.00
// left in November". The figures are the variance grid's, so only a reader
// who may open the grid gets them.
func (a *App) headBudgetHint(r *http.Request, headID int64) (string, error) {
	if !a.auth.Can(auth.CurrentUser(r), "grid", "view") {
		return "", nil
	}
	budget, actual, err := a.st.HeadMonthFigures(r.Context(), headID, currentMonth())
	if err != nil {
		return "", err
	}
	month := time.Now().Format("January")
	unpaid, err := a.st.HeadApprovedUnpaid(r.Context(), headID, monthStart(time.Now()))
	if err != nil {
		return "", err
	}
	// Approved work not yet paid is information for the approver (decision
	// 20): it is not taken off what is left. Only the parts there are show.
	waiting := ""
	if unpaid.ThisMonth > 0 {
		waiting += " · " + money.FormatPaise(unpaid.ThisMonth) + " approved this month, not yet paid"
	}
	if unpaid.Earlier > 0 {
		waiting += " · " + money.FormatPaise(unpaid.Earlier) + " approved in earlier months, still unpaid"
	}
	if unpaid.Frozen > 0 {
		waiting += " (" + money.FormatPaise(unpaid.Frozen) + " with a cancellation requested)"
	}
	switch left := budget - actual; {
	case budget == 0:
		return "No budget set for " + month + waiting, nil
	case left < 0:
		return money.FormatPaise(-left) + " over the budget in " + month + waiting, nil
	default:
		return money.FormatPaise(left) + " left in " + month + waiting, nil
	}
}

// monthStart is the start of now's month in the server's local time: the
// line between "approved this month" and "approved in earlier months".
func monthStart(now time.Time) time.Time {
	now = now.Local()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
}

// headCommitment is the approve sheet's line about the request's head this
// month: its budget, what is paid, and what is approved but not yet paid,
// this month's approvals apart from earlier months' (decision 20, V-bud-11).
// frozen is the part of the unpaid figure whose cancellation is undecided,
// which the sheet marks with a pill (a-L01). Information only; nothing is
// refused on it. Like headBudgetHint it is shown only to a reader who may
// open the grid.
func (a *App) headCommitment(r *http.Request, headID int64) (line string, frozen int64, err error) {
	if !a.auth.Can(auth.CurrentUser(r), "grid", "view") {
		return "", 0, nil
	}
	budget, actual, err := a.st.HeadMonthFigures(r.Context(), headID, currentMonth())
	if err != nil {
		return "", 0, err
	}
	unpaid, err := a.st.HeadApprovedUnpaid(r.Context(), headID, monthStart(time.Now()))
	if err != nil {
		return "", 0, err
	}
	month := time.Now().Format("January")
	budgetText := "No budget set for " + month
	if budget > 0 {
		budgetText = money.FormatPaise(budget) + " budget in " + month
	}
	return budgetText + " · " + money.FormatPaise(actual) + " paid · " + money.FormatPaise(unpaid.ThisMonth) + " approved this month, not yet paid · " +
		money.FormatPaise(unpaid.Earlier) + " approved in earlier months, still unpaid", unpaid.Frozen, nil
}

// retiredChargeMatters reports whether a request in status still has to be
// approved or paid, so a retired head or project it charges is worth a
// warning (V-bud-02). A closed request only keeps the history.
func retiredChargeMatters(status string) bool {
	switch status {
	case "pending", "approved", "accounts_review", "processing", "partial_review", "cancellation_requested":
		return true
	}
	return false
}

// decidedBy names, from the audit trail, who sent req back while it is
// returned, or who raised the open concern about its partial payment. The
// request's approver may have changed since (ReassignRequest keeps both), so
// its ManagerName would name the wrong person. It is "" when the trail has
// no such row, and the banner then reads without a name.
func (a *App) decidedBy(ctx context.Context, req store.Request) (string, error) {
	action := ""
	switch {
	case req.Status == "returned":
		action = "return"
	case req.Status == "rejected":
		// The approver, or an administrator rescuing a returned request.
		action = "reject"
	case req.ConcernOpen:
		action = "concern"
	default:
		return "", nil
	}
	return a.st.LastRequestActorName(ctx, req.ID, action)
}
