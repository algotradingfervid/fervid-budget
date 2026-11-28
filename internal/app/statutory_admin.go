package app

// Administration for Accounts review and statutory payments (CR-03/05): the
// "Accounts review before payment" switch and the statutory category master on
// the Configuration screen, the warning an admin sees when review work has
// nobody to do it, and the assigned requests listed before a user is
// deactivated.

import (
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

// statutoryCategorySave saves one category's name, default authority, active
// flag and sort order. Posted rule fields are ignored: they are fixed.
func (a *App) statutoryCategorySave(w http.ResponseWriter, r *http.Request) {
	// The order travels in a hidden field, so a refusal is the page alert.
	sortOrder, err := parseSortOrder(r.FormValue("sort_order"))
	if err != nil {
		a.configurationRefused(w, r, err)
		return
	}
	_, err = a.st.UpsertStatutoryCategory(r.Context(), auth.CurrentUser(r), pathID(r),
		r.FormValue("name"), r.FormValue("default_authority"), r.FormValue("active") == "on", sortOrder)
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

// assignedRequestsForConfirm lists the requests assigned to userID to pay, in
// the shape the deactivation confirmation shows.
func (a *App) assignedRequestsForConfirm(r *http.Request, userID int64) ([]store.OpenRequest, error) {
	held, err := a.st.AssignedRequestsHeldBy(r.Context(), userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.OpenRequest, 0, len(held))
	for _, req := range held {
		amount := req.Amount
		if req.ApprovedAmount != nil {
			amount = *req.ApprovedAmount
		}
		out = append(out, store.OpenRequest{ID: req.ID, Number: req.Number, Title: openRequestTitle(req), Status: req.Status, Amount: amount,
			RequesterID: req.RequesterID, ManagerID: req.ManagerID})
	}
	return out, nil
}

// assignedLead is the confirmation's lead line for assigned requests, for
// example "2 unfinished requests are assigned to Lakshmi Iyer to pay."
func assignedLead(n int, name string) string {
	return fmt.Sprintf("%s assigned to %s to pay.", countRequests(n, "is", "are"), name)
}

// openRequestTitle is the short title, or the purpose when there is none, as
// the deactivation list's other rows read it.
func openRequestTitle(req store.Request) string {
	if req.ShortTitle != "" {
		return req.ShortTitle
	}
	return req.Purpose
}
