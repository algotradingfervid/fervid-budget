package app

// The roles admin screen: the permission matrix for one role, and creating,
// copying, saving and deleting roles.

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// newRoleForm is the "New role" or "Copy role" drawer when a create or copy is
// refused: shown open with the error and what was typed, while the screen
// keeps the role that was selected.
type newRoleForm struct {
	Open        bool
	Error       string
	Name        string
	Description string
}

// postedRole is a refused role save's name and description, shown back in
// their fields; the screen's headings keep the stored name.
type postedRole struct {
	Name        string
	Description string
}

// rolesPage shows the roles screen with the role in ?role= selected (the
// first role when none is given).
func (a *App) rolesPage(w http.ResponseWriter, r *http.Request) {
	data, err := a.rolesPageData(r, parseID(r.URL.Query().Get("role")))
	if errors.Is(err, store.ErrNotFound) {
		a.respondError(w, r, http.StatusNotFound, roleGoneRefusal, nil)
		return
	}
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "roles", data)
}

// roleGoneRefusal is the sentence for a role id that names no role: one
// another admin deleted while this page was open, or a mistyped ?role=.
const roleGoneRefusal = "That role no longer exists."

// rolesPageData is the roles screen's data: every role, the selected role's
// permission matrix, and how many users hold each role. A selected role that
// does not exist is ErrNotFound, never a blank editable role (ADM-07).
func (a *App) rolesPageData(r *http.Request, selected int64) (PageData, error) {
	roles, err := a.st.AllRoles(r.Context())
	if err != nil {
		return PageData{}, err
	}
	if selected == 0 && len(roles) > 0 {
		selected = roles[0].ID
	}
	role, err := a.st.Role(r.Context(), selected)
	if err != nil {
		return PageData{}, err
	}
	grants, scopes, err := a.st.RolePermissions(r.Context(), selected)
	if err != nil {
		return PageData{}, err
	}
	role.Revision = store.RoleRevision(role, grants, scopes)
	sets, err := a.st.UserRoleSets(r.Context())
	if err != nil {
		return PageData{}, err
	}
	counts := map[int64]int{}
	for _, set := range sets {
		for roleID := range set {
			counts[roleID]++
		}
	}
	return PageData{
		Title:          "Roles",
		Roles:          roles,
		Role:           role,
		PermColumns:    permColumns,
		PermMatrix:     buildPermMatrix(grants, scopes),
		RoleUserCounts: counts,
	}, nil
}

// rolesSave saves a role's name, description and permission matrix.
//
// The ticked "perm" boxes (resource:action, from the Advanced view) are the
// grants. A ticked matrix "cell" adds every action behind it when none of its
// Advanced boxes was sent. Anything not ticked is revoked, because the store
// replaces the role's whole grant set.
//
// Without JavaScript, ticking or clearing a cell leaves its Advanced boxes as
// they were drawn, so the form also says how each cell was drawn ("cell_was",
// "<cell>=on" or "=off"). A cell whose state changed while its boxes did not
// follow wins: drawn on, now clear, with every box still ticked revokes them
// all; drawn off, now ticked, with some box clear grants them all. With
// JavaScript the boxes always follow the cell, so the boxes decide.
func (a *App) rolesSave(w http.ResponseWriter, r *http.Request) {
	roleID := parseID(r.FormValue("role_id"))
	held := map[store.Grant]bool{}
	var order []store.Grant
	grant := func(g store.Grant) {
		if !held[g] {
			held[g] = true
			order = append(order, g)
		}
	}
	for _, raw := range r.Form["perm"] {
		resource, action, ok := strings.Cut(raw, ":")
		if ok {
			grant(store.Grant{Resource: resource, Action: action})
		}
	}
	drawn := map[string]bool{}
	for _, raw := range r.Form["cell_was"] {
		if cell, state, ok := strings.Cut(raw, "="); ok {
			drawn[cell] = state == "on"
		}
	}
	ticked := map[string]bool{}
	cells := slices.Clone(r.Form["cell"])
	for _, cell := range cells {
		ticked[cell] = true
	}
	for cell := range drawn {
		if !ticked[cell] {
			cells = append(cells, cell)
		}
	}
	for _, cell := range cells {
		behind := cellGrants(cell)
		sent := 0
		for _, g := range behind {
			if held[g] {
				sent++
			}
		}
		wasOn, wasDrawn := drawn[cell]
		switch {
		case ticked[cell] && (sent == 0 || (wasDrawn && !wasOn)):
			for _, g := range behind {
				grant(g)
			}
		case !ticked[cell] && wasDrawn && wasOn && sent == len(behind):
			for _, g := range behind {
				delete(held, g)
			}
		}
	}
	var grants []store.Grant
	for _, g := range order {
		if held[g] {
			grants = append(grants, g)
		}
	}
	// The desktop and mobile matrices each have their own scope radio group
	// ("scope_x" and "m_scope_x"); radios sharing a name would be one group
	// across the whole form. The desktop value wins when set. An empty value
	// means "None" and stores no scope.
	var scopes []store.ScopeGrant
	for _, res := range scopedMatrixResources() {
		v := strings.TrimSpace(r.FormValue("scope_" + res))
		if v == "" {
			v = strings.TrimSpace(r.FormValue("m_scope_" + res))
		}
		if v != "" {
			scopes = append(scopes, store.ScopeGrant{Resource: res, Scope: v})
		}
	}
	// An unknown grant gets a plain sentence. The store checks the grants and
	// scopes again, and saves the name and the permissions in one transaction,
	// so any refusal leaves the role exactly as it was.
	for _, g := range grants {
		if !store.ValidGrant(g.Resource, g.Action) {
			a.respondError(w, r, http.StatusBadRequest, "That permission does not exist.", nil)
			return
		}
	}
	// Grants that would leave a holder unable to decide or pay work they hold
	// first show a confirmation screen (ruling R3-13). A refused save is
	// refused here, before anything is asked.
	asked, err := a.roleChangeNeedsConfirm(w, r, roleID, grants, scopes)
	if asked {
		return
	}
	if err == nil {
		err = a.st.SaveRoleAtRevision(r.Context(), auth.CurrentUser(r), roleID, r.FormValue("revision"), r.FormValue("name"), r.FormValue("description"), grants, scopes)
	}
	if err != nil {
		// A refusal the caller can act on (a name that is taken, blank or too
		// long, which an older role's name may already be, a grant or data
		// scope the store does not know, or the role ceiling) shows the screen
		// again with the reason and everything that was posted, to a caller who
		// may view it; anyone else gets the reason on the error page. The
		// headings keep the stored name; the posted one is only in its field.
		status, message, ok := roleRefusal(err)
		if !ok {
			a.respondStoreError(w, r, err)
			return
		}
		if !a.auth.Can(auth.CurrentUser(r), "role", "view") {
			a.respondError(w, r, status, message, nil)
			return
		}
		data, gone, loadErr := a.rolesRefusalData(r, roleID)
		if loadErr != nil {
			a.respondStoreError(w, r, loadErr)
			return
		}
		// A role deleted under the form is reported on the first role, with
		// nothing of the posted form drawn over it.
		if gone {
			data.Error = roleGoneRefusal
			a.renderStatus(w, r, http.StatusNotFound, "roles", data)
			return
		}
		data.RolePosted = &postedRole{Name: r.FormValue("name"), Description: r.FormValue("description")}
		// The form keeps the revision it was drawn at, so a form older than
		// the role stays refused until it is reloaded (ruling R4-3).
		data.Role.Revision = r.FormValue("revision")
		data.PermMatrix = buildPermMatrix(grants, scopes)
		data.Error = message
		a.renderStatus(w, r, status, "roles", data)
		return
	}
	// A grant or scope taken from approvers ends the verbal approvals they
	// gave on requests still pending (F7): those told they may pay hear it.
	a.followUpVerbalLapses(r, auth.CurrentUser(r).ID)
	// Asks its holders can no longer act on stop counting (r2d-L01).
	if members, err := a.st.RoleMemberIDs(r.Context(), roleID); err != nil {
		a.log.WarnContext(r.Context(), "stale notices not retired", "request_id", requestID(r), "role_id", roleID, "error", err)
	} else {
		a.retireUserNotices(r, members)
	}
	http.Redirect(w, r, "/roles?role="+strconv.FormatInt(roleID, 10), http.StatusSeeOther)
}

// roleCeilingRefusal is the sentence for a role copy or save the role ceiling
// refuses: someone who is not an administrator may only work with roles whose
// permissions are all within their own.
const roleCeilingRefusal = "You can only copy or change roles whose permissions are all within your own. System roles and the Admin role are changed by an administrator."

// roleRefusal is the status and sentence for a role create, copy, save or
// delete the store refused for a reason the caller can act on, a role that no
// longer exists included, and false for any other failure.
func roleRefusal(err error) (int, string, bool) {
	if errors.Is(err, store.ErrNotFound) {
		return http.StatusNotFound, roleGoneRefusal, true
	}
	return adminRefusal(err, "A role with this name already exists. Choose a different name.", roleCeilingRefusal)
}

// rolesRefusalData is the roles screen a refusal is shown on: on role
// selected, or on the first role, with gone true, when selected no longer
// exists.
func (a *App) rolesRefusalData(r *http.Request, selected int64) (data PageData, gone bool, err error) {
	data, err = a.rolesPageData(r, selected)
	if errors.Is(err, store.ErrNotFound) && selected != 0 {
		data, err = a.rolesPageData(r, 0)
		return data, true, err
	}
	return data, false, err
}

// adminRefusal is the status and sentence for a users or roles write the
// store refused for a reason the caller can act on: a duplicate (duplicate is
// its sentence), invalid input, or a refusal. The role ceiling refuses with
// the bare ErrForbidden, and ceiling is its sentence; any other refusal
// carries its own reason. Any other failure answers false.
func adminRefusal(err error, duplicate, ceiling string) (int, string, bool) {
	switch {
	case errors.Is(err, store.ErrDuplicate):
		return http.StatusBadRequest, duplicate, true
	case errors.Is(err, store.ErrValidation):
		return http.StatusBadRequest, sentence(friendly(err)), true
	case err == store.ErrForbidden:
		return http.StatusForbidden, ceiling, true
	case errors.Is(err, store.ErrForbidden):
		return http.StatusForbidden, sentence(friendly(err)), true
	}
	return 0, "", false
}

// roleCreate creates an empty role and selects it. A refusal the caller can
// act on shows the screen again with the New role drawer open.
func (a *App) roleCreate(w http.ResponseWriter, r *http.Request) {
	id, err := a.st.CreateRole(r.Context(), auth.CurrentUser(r), r.FormValue("name"), r.FormValue("description"))
	if err != nil {
		a.refuseRoleSheet(w, r, err, parseID(r.FormValue("selected_role_id")), func(data *PageData, form newRoleForm) {
			form.Description = r.FormValue("description")
			data.NewRole = form
		})
		return
	}
	http.Redirect(w, r, "/roles?role="+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// roleCopy creates a new role with the given name and the path role's
// permissions, and selects it. A refusal the caller can act on shows the
// screen again on the source role with the Copy drawer open.
func (a *App) roleCopy(w http.ResponseWriter, r *http.Request) {
	id, err := a.st.CopyRole(r.Context(), auth.CurrentUser(r), pathID(r), r.FormValue("name"))
	if err != nil {
		a.refuseRoleSheet(w, r, err, pathID(r), func(data *PageData, form newRoleForm) { data.CopyRole = form })
		return
	}
	http.Redirect(w, r, "/roles?role="+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// refuseRoleSheet answers a refused create or copy with the roles screen on
// the selected role, and open puts the sheet back with the reason and the
// typed name. A caller who may not view roles gets the reason on the error
// page, and any other failure the error page.
func (a *App) refuseRoleSheet(w http.ResponseWriter, r *http.Request, err error, selected int64, open func(*PageData, newRoleForm)) {
	status, message, ok := roleRefusal(err)
	if !ok {
		a.respondStoreError(w, r, err)
		return
	}
	if !a.auth.Can(auth.CurrentUser(r), "role", "view") {
		a.respondError(w, r, status, message, nil)
		return
	}
	data, _, loadErr := a.rolesRefusalData(r, selected)
	if loadErr != nil {
		a.respondStoreError(w, r, loadErr)
		return
	}
	// A copy whose source role is gone has no sheet to reopen.
	if errors.Is(err, store.ErrNotFound) {
		data.Error = message
	} else {
		open(&data, newRoleForm{Open: true, Error: message, Name: r.FormValue("name")})
	}
	a.renderStatus(w, r, status, "roles", data)
}

// roleDelete deletes a role. The store refuses a system role, a role that
// someone still holds and one beyond the caller's role ceiling; the refusal
// is a sentence on the roles screen, on that role (ADM-07). A role that no
// longer exists is 404, shown on the first role.
func (a *App) roleDelete(w http.ResponseWriter, r *http.Request) {
	err := a.st.DeleteRole(r.Context(), auth.CurrentUser(r), pathID(r))
	if err == nil {
		http.Redirect(w, r, "/roles", http.StatusSeeOther)
		return
	}
	status, message, ok := roleRefusal(err)
	if !ok {
		a.respondStoreError(w, r, err)
		return
	}
	if !a.auth.Can(auth.CurrentUser(r), "role", "view") {
		a.respondError(w, r, status, message, nil)
		return
	}
	data, _, loadErr := a.rolesRefusalData(r, pathID(r))
	if loadErr != nil {
		a.respondStoreError(w, r, loadErr)
		return
	}
	data.Error = message
	a.renderStatus(w, r, status, "roles", data)
}
