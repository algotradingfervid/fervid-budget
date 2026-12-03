package app

// Administration for Accounts review and statutory payments (CR-03/05): the
// "Accounts review before payment" switch and the statutory category master on
// the Configuration screen, the warning an admin sees when review work has
// nobody to do it, and the assigned requests listed before a user is
// deactivated.

import (
	"errors"
	"fmt"
	"net/http"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// accountsReviewSwitch turns Accounts review on (enabled=on) or off. The store
// refuses to turn it on while nobody but an admin can review, and the screen
// is shown again with that message.
func (a *App) accountsReviewSwitch(w http.ResponseWriter, r *http.Request) {
	on := boolSetting(r.FormValue("enabled")) == "1"
	if err := a.st.SetAccountsReviewEnabled(r.Context(), auth.CurrentUser(r), on); err != nil {
		a.configurationRefused(w, r, err)
		return
	}
	http.Redirect(w, r, "/configuration", http.StatusSeeOther)
}

// accountsReviewExceptionSwitch turns the separation-of-duties exception for
// Accounts review on (enabled=on) or off.
func (a *App) accountsReviewExceptionSwitch(w http.ResponseWriter, r *http.Request) {
	on := boolSetting(r.FormValue("enabled")) == "1"
	if err := a.st.SetSelfReviewException(r.Context(), auth.CurrentUser(r), on); err != nil {
		a.configurationRefused(w, r, err)
		return
	}
	http.Redirect(w, r, "/configuration#accounts-review", http.StatusSeeOther)
}

// statutoryCategorySave saves one category's name, default authority, active
// flag and sort order. Posted rule fields are ignored: they are fixed. A save
// from a row drawn before the category last changed is refused (R4-3).
func (a *App) statutoryCategorySave(w http.ResponseWriter, r *http.Request) {
	// The order travels in a hidden field, so a refusal is the page alert.
	sortOrder, err := parseSortOrder(r.FormValue("sort_order"))
	if err != nil {
		a.configurationRefused(w, r, err)
		return
	}
	_, err = a.st.UpsertStatutoryCategoryAtRevision(r.Context(), auth.CurrentUser(r), pathID(r), r.FormValue("revision"),
		r.FormValue("name"), r.FormValue("default_authority"), r.FormValue("active") == "on", sortOrder)
	var stale store.StaleRevisionError
	if errors.As(err, &stale) {
		// A row older than the category is drawn again with what was typed
		// and the revision it posted, so it stays refused until reloaded
		// (ruling R4-3).
		msg, descErr := a.staleRefusal(r, "This statutory category changed since you opened it",
			"What you entered is shown in its row; reload the page to see the other change.",
			func(store.AuditEntry) string { return "changed it" }, pathID(r), "statutory_category")
		if descErr != nil {
			a.respondStoreError(w, r, descErr)
			return
		}
		a.renderConfigurationWith(w, r, http.StatusBadRequest, msg, nil, nil, &store.StatutoryCategory{ID: pathID(r),
			Name: r.FormValue("name"), DefaultAuthority: r.FormValue("default_authority"), Active: r.FormValue("active") == "on",
			SortOrder: sortOrder, Revision: r.FormValue("revision")})
		return
	}
	if err != nil {
		a.configurationRefused(w, r, err)
		return
	}
	http.Redirect(w, r, "/configuration#statutory-categories", http.StatusSeeOther)
}

// configurationRefused shows the Configuration screen with a validation
// message, and answers any other error the usual way.
func (a *App) configurationRefused(w http.ResponseWriter, r *http.Request, err error) {
	if storeErrorStatus(err) == http.StatusBadRequest {
		a.renderConfiguration(w, r, http.StatusBadRequest, friendly(err))
		return
	}
	a.respondStoreError(w, r, err)
}

// statutoryCategoriesFor is the category master for the Configuration screen,
// or nothing when the reader may not view it.
func (a *App) statutoryCategoriesFor(r *http.Request) ([]store.StatutoryCategory, error) {
	if !a.auth.Permissions(auth.CurrentUser(r)).Can("statutory_category", "view") {
		return nil, nil
	}
	return a.st.ListStatutoryCategories(r.Context(), false)
}

// unstaffedReviewCount is how many requests wait in Accounts review with
// nobody but an admin able to review them, for the dashboard warning. It is
// only worked out for someone who can give roles, the one person who can fix
// it.
func (a *App) unstaffedReviewCount(r *http.Request, perms store.PermissionSet) (int, error) {
	if !perms.Can("role", "edit") {
		return 0, nil
	}
	return a.st.UnreviewedWithoutAccountsManager(r.Context())
}

// heldForConfirm is the requests a user holds to pay, whether an Accounts
// Manager assigned them or they reserved them themselves, in the shape the
// deactivation confirmation shows, and counts the self-reserved ones.
func heldForConfirm(reqs []store.Request) (held []store.OpenRequest, selfReserved int) {
	held = make([]store.OpenRequest, 0, len(reqs))
	for _, req := range reqs {
		amount := req.Amount
		if req.ApprovedAmount != nil {
			amount = *req.ApprovedAmount
		}
		if req.AssignedBy == nil {
			selfReserved++
		}
		held = append(held, store.OpenRequest{ID: req.ID, Number: req.Number, Title: openRequestTitle(req), Status: req.Status, OnHold: req.OnHold, Amount: amount,
			RequesterID: req.RequesterID, ManagerID: req.ManagerID})
	}
	return held, selfReserved
}

// heldLead is the confirmation's lead line for the n requests a user holds to
// pay, selfReserved of them reserved by the user, for example "2 unfinished
// requests are assigned to Lakshmi Iyer to pay."
func heldLead(n, selfReserved int, name string) string {
	how := "assigned to or reserved by"
	switch selfReserved {
	case 0:
		how = "assigned to"
	case n:
		how = "reserved by"
	}
	return fmt.Sprintf("%s %s %s to pay.", countRequests(n, "is", "are"), how, name)
}

// openRequestTitle is the short title, or the purpose when there is none, as
// the deactivation list's other rows read it.
func openRequestTitle(req store.Request) string {
	if req.ShortTitle != "" {
		return req.ShortTitle
	}
	return req.Purpose
}
