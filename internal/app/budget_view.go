package app

import "fervidbudget/internal/store"

// BudgetView is what the budget fixes of round 2 (V-bud-*) add to a page,
// kept in one place so the shared PageData grows by a single field.
type BudgetView struct {
	// RetiredCharges names the retired head or project a request charges
	// ("the head Pune / Subcontractor bills was retired"), or "" (V-bud-02).
	RetiredCharges string
	// HeadCommitment is the approve sheet's information line about the
	// request's head this month: budget, paid, and approved but not yet paid
	// (decision 20, V-bud-11). "" for a reader who may not open the grid.
	HeadCommitment string
	// HeadFrozen is the part of HeadCommitment's unpaid figures whose
	// cancellation is still undecided, marked with a pill (a-L01).
	HeadFrozen int64
	// BudgetChanged marks the Budgets boxes whose amount a save really
	// changed, so only they say "Saved" (V-bud-16).
	BudgetChanged map[int64]bool
	// AnyEditable is true when at least one Budgets box (or release tick) can
	// be changed; otherwise Save Budgets is disabled (V-bud-04).
	AnyEditable bool
	// LockRunning is true on the grid of a month that has not ended (this
	// month or a later one): locking it gets a second warning that counts
	// LockWaiting, the approved requests still waiting for payment
	// (decision 19, V-bud-10).
	LockRunning bool
	LockWaiting int
	// LockFrozen is how many of LockWaiting wait on a cancellation decision.
	LockFrozen int
	// LockedNow is the lock on the current month, shown to Accounts on their
	// queue while it stands (V-bud-10); its Month is "" when there is none.
	LockedNow store.MonthLock
	// RetiredProjects are the retired projects' ids, for the Heads screen's
	// "(project retired)" mark (V-bud-19).
	RetiredProjects map[int64]bool
	// MonthDraft is true on the planner when the month's budget is a Draft,
	// not yet published: the page shows the Draft banner.
	MonthDraft bool
	// NoBudget is true on Budgets for a month nobody has created (no plan and
	// no budgets): it shows an empty state with Create budget, not a sheet.
	NoBudget bool
	// DraftRemovals names the projects and heads Delete draft would remove,
	// for its sheet (store.DraftRemovals).
	DraftRemovals []string
	// DraftGoingLive lists the Draft's new projects and heads that Publish
	// makes live, ₹0 heads included, for its sheet (store.DraftGoingLive).
	DraftGoingLive []store.GoingLive
	// OutsidePlan is the month's spend on heads that are not in its plan,
	// listed read-only under the Budgets sheet (c-L09).
	OutsidePlan []store.GridRow
}
