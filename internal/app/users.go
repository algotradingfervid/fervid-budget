package app

// The users admin screen: listing users with their roles and default
// approver, and creating or editing one user.

import (
	"errors"
	"net/http"
	"strings"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// newUserForm is the "Add user" drawer when a create is refused: shown open
// with the error and what was typed. The password is never sent back to the
// page, so it is the one field the admin types again.
type newUserForm struct {
	Open    bool
	Error   string
	Email   string
	Name    string
	Active  bool
	RoleIDs map[int64]bool
}

// userCeilingRefusal is the sentence for a user create or edit the role
// ceiling refuses.
const userCeilingRefusal = "You can only manage users whose roles are all within your own permissions. The Admin role is given and changed by an administrator."

// users shows a page of the users screen. ?edit={id} serves that user's edit
// sheet open with its approver list filled in, for a reader who may edit
// users; every Edit button goes there, with or without JavaScript. Only that
// one sheet is drawn: one per row made the page grow by about 3 KB a user
// (PERF-08). An id that is not a user opens nothing.
func (a *App) users(w http.ResponseWriter, r *http.Request) {
	editID := int64(0)
	if a.auth.Can(auth.CurrentUser(r), "user", "edit") {
		editID = parseID(r.URL.Query().Get("edit"))
	}
	data, err := a.usersPageData(r, editID)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.EditUser.ID = editID
	// The revision is taken from the user and roles the sheet draws, never
	// read again, so it always describes what the sheet shows.
	for _, u := range data.EditSheet {
		var roleIDs []int64
		for id := range data.UserRoleIDs[u.ID] {
			roleIDs = append(roleIDs, id)
		}
		data.EditUser.Revision = store.UserRevision(u, roleIDs)
	}
	a.render(w, r, "users", data)
}

// editUserForm is one user's edit sheet when a save is refused: shown open
// with the error and what was posted. As on the Add user sheet, a typed
// password is never sent back to the page. Revision is the user's revision
// the sheet carries: the stored one when it opens, and the posted one when a
// save is refused, so a sheet older than the user stays refused until it is
// reloaded (ruling R4-3).
type editUserForm struct {
	ID                int64
	Revision          string
	Error             string
	Email             string
	Name              string
	Active            bool
	RoleIDs           map[int64]bool
	DefaultApproverID int64
	PasswordTyped     bool
}

// refuseNewUser answers a refused create with the users screen and the Add
// user drawer still open, so the admin can correct the form instead of losing
// it on an error page.
func (a *App) refuseNewUser(w http.ResponseWriter, r *http.Request, status int, message string, roleIDs []int64) {
	data, err := a.usersPageData(r, 0)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.NewUser = newUserForm{Open: true, Error: message, Email: r.FormValue("email"), Name: r.FormValue("name"),
		Active: r.FormValue("active") == "on", RoleIDs: idSet(roleIDs)}
	a.renderStatus(w, r, status, "users", data)
}

// refuseUserEdit answers a refused edit with the users screen and that user's
// edit sheet open again with the reason and what was posted.
func (a *App) refuseUserEdit(w http.ResponseWriter, r *http.Request, status int, message string, id int64, roleIDs []int64) {
	data, err := a.usersPageData(r, id)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.EditUser = editUserForm{ID: id, Revision: r.FormValue("revision"), Error: message, Email: r.FormValue("email"), Name: r.FormValue("name"), Active: r.FormValue("active") == "on",
		RoleIDs: idSet(roleIDs), DefaultApproverID: parseID(r.FormValue("default_approver_id")), PasswordTyped: r.FormValue("password") != ""}
	a.renderStatus(w, r, status, "users", data)
}

// userRefusal is the status and sentence for a user create or edit the store
// refused for a reason the admin can act on, and false for any other failure
// (a user that does not exist, a database error).
func userRefusal(err error) (int, string, bool) {
	return adminRefusal(err, "A user with this email address already exists. Use a different email or edit the existing user.", userCeilingRefusal)
}

// idSet is ids as a set, for ticking the posted checkboxes again.
func idSet(ids []int64) map[int64]bool {
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// userPageSize is how many users one page of the users screen lists.
const userPageSize = 100

// usersPageData is the users screen's data: one page of the users whose name
// or email holds q, from offset (both read from the query string or from the
// posted sheet, so a refused save shows the same list), and how many match in
// all; every role and the roles each user holds; the people who can be chosen
// as an approver; the names of the shown default approvers; and user editID's
// edit sheet, if there is such a user.
func (a *App) usersPageData(r *http.Request, editID int64) (PageData, error) {
	query := strings.TrimSpace(r.FormValue("q"))
	offset := max(int(parseID(r.FormValue("offset"))), 0)
	users, total, offset, err := a.st.ListUsersPage(r.Context(), store.UserListOptions{Query: query, Limit: userPageSize, Offset: offset})
	if err != nil {
		return PageData{}, err
	}
	roles, err := a.st.AllRoles(r.Context())
	if err != nil {
		return PageData{}, err
	}
	approvers, err := a.st.ListApprovers(r.Context(), 0)
	if err != nil {
		return PageData{}, err
	}
	assigned, err := a.st.UserRoleSets(r.Context())
	if err != nil {
		return PageData{}, err
	}
	var sheet []store.User
	if editID > 0 {
		switch u, err := a.st.UserByID(r.Context(), editID); {
		case err == nil:
			sheet = append(sheet, u)
		case !errors.Is(err, store.ErrNotFound):
			return PageData{}, err
		}
	}
	// A default approver shown on the page, or posted by a refused save, is
	// named from the approver list, or looked up when they can no longer
	// approve, which is rare.
	names := make(map[int64]string, len(approvers))
	for _, u := range approvers {
		names[u.ID] = u.Name
	}
	ids := []int64{parseID(r.PostFormValue("default_approver_id"))}
	for _, u := range append(append([]store.User(nil), users...), sheet...) {
		ids = append(ids, u.DefaultApproverID)
	}
	for _, id := range ids {
		if id == 0 || names[id] != "" {
			continue
		}
		switch approver, err := a.st.UserByID(r.Context(), id); {
		case err == nil:
			names[id] = approver.Name
		case !errors.Is(err, store.ErrNotFound):
			return PageData{}, err
		}
	}
	emailAdmin, err := a.st.IsBuiltInAdmin(r.Context(), auth.CurrentUser(r).ID)
	if err != nil {
		return PageData{}, err
	}
	return PageData{
		Title:         "Users",
		EmailAdmin:    emailAdmin,
		Users:         users,
		Query:         query,
		Page:          store.RequestPage{Offset: offset, Limit: userPageSize, Total: total, Truncated: offset+len(users) < total},
		EditSheet:     sheet,
		AllRoles:      roles,
		UserRoleIDs:   assigned,
		Approvers:     approvers,
		ApproverNames: names,
	}, nil
}

// userSave creates a user (no id) or updates one: name, email, active flag,
// password (optional on update), roles and, for an existing user, the default
// approver. Creating needs user:create and editing needs user:edit; the route
// only checks that the caller has one of the two. A refused create or edit
// keeps its sheet open with the reason. The save is audited.
func (a *App) userSave(w http.ResponseWriter, r *http.Request) {
	id := parseID(r.FormValue("id"))
	if !a.canSave(r, "user", id) {
		a.respondError(w, r, http.StatusForbidden, "You do not have permission to perform this action.", nil)
		return
	}
	roleIDs := make([]int64, 0, len(r.Form["role_ids"]))
	for _, raw := range r.Form["role_ids"] {
		if v := parseID(raw); v != 0 {
			roleIDs = append(roleIDs, v)
		}
	}
	// A refusal the admin can act on shows the Users screen again with the
	// sheet they submitted open, the reason and what they typed. That screen
	// lists every user, so a caller who may not view it gets the reason on the
	// error page instead.
	refuse := func(status int, message string) {
		if !a.auth.Can(auth.CurrentUser(r), "user", "view") {
			a.respondError(w, r, status, message, nil)
		} else if id == 0 {
			a.refuseNewUser(w, r, status, message, roleIDs)
		} else {
			a.refuseUserEdit(w, r, status, message, id, roleIDs)
		}
	}
	refuseStoreError := func(err error) {
		if status, message, ok := userRefusal(err); ok {
			refuse(status, message)
			return
		}
		a.respondStoreError(w, r, err)
	}
	// The password rules (12 to 72 characters, a letter and a digit) are
	// shared with the password-reset form; a refusal is a sentence for the form.
	hash := ""
	if pw := r.FormValue("password"); pw != "" {
		if err := auth.ValidatePassword(pw); err != nil {
			refuse(http.StatusBadRequest, err.Error())
			return
		}
		var err error
		hash, err = auth.HashPassword(pw)
		if err != nil {
			a.respondError(w, r, http.StatusInternalServerError, "The password could not be secured.", err)
			return
		}
	}
	active := r.FormValue("active") == "on"
	var err error
	if id == 0 {
		if hash == "" {
			refuse(http.StatusBadRequest, "A password is required.")
			return
		}
		if len(roleIDs) == 0 {
			refuse(http.StatusBadRequest, "Choose at least one role for the new user.")
			return
		}
		_, err = a.st.CreateManagedUser(r.Context(), auth.CurrentUser(r), r.FormValue("email"), r.FormValue("name"), hash, active, roleIDs)
	} else {
		in := store.UserSaveInput{
			ID:                id,
			Name:              r.FormValue("name"),
			Role:              r.FormValue("role"),
			Active:            active,
			PasswordHash:      hash,
			RoleIDs:           roleIDs,
			DefaultApproverID: parseID(r.FormValue("default_approver_id")),
			Revision:          r.FormValue("revision"),
			Email:             r.FormValue("email"),
		}
		// A deactivation or role change that would strand work first shows a
		// confirmation screen. It tries the save first, so a change that would
		// be refused (the role ceiling, the last administrator) is refused
		// here and never asked about.
		asked, cerr := a.userChangeNeedsConfirm(w, r, in)
		if asked {
			return
		}
		err = cerr
		// Profile, roles and default approver are saved in one transaction, so
		// a refusal leaves nothing half-saved.
		if err == nil {
			err = a.st.SaveUser(r.Context(), auth.CurrentUser(r), in)
		}
	}
	if err != nil {
		refuseStoreError(err)
		return
	}
	// A deactivation or role change that stops an approver ends the verbal
	// approvals they gave on requests still pending (F7): those told they
	// may pay hear it.
	if id != 0 {
		a.followUpVerbalLapses(r, auth.CurrentUser(r).ID)
		// Asks the user can no longer act on (lost a grant or scope, or
		// deactivated) stop counting in their bell (r2d-L01).
		a.retireUserNotices(r, []int64{id})
	}
	// A new password or a corrected email ends every session of that user.
	// When the administrator changed their own, this browser is signed in
	// again so they stay signed in.
	if id != 0 && id == auth.CurrentUser(r).ID && (hash != "" || r.FormValue("email") != "") && !a.reissueSession(w, r, id) {
		return
	}
	http.Redirect(w, r, "/users", http.StatusSeeOther)
}

// approverAvailable reports whether the user with this id is in approvers,
// the list of people who may currently approve. The user and request forms
// call it from their templates to warn when a saved default approver can no
// longer approve.
func approverAvailable(id int64, approvers []store.User) bool {
	for _, user := range approvers {
		if user.ID == id {
			return true
		}
	}
	return false
}
