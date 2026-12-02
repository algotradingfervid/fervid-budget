package app

// The project and head master lists, and saving one project or head. The
// POST routes only require a signed-in user: whether the caller needs create
// or edit depends on the posted id, so each save handler checks it itself.

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// canSave reports whether the signed-in user may save a record of resource:
// id 0 is a new record and needs "create", any other id needs "edit".
func (a *App) canSave(r *http.Request, resource string, id int64) bool {
	action := "edit"
	if id == 0 {
		action = "create"
	}
	return a.auth.Can(auth.CurrentUser(r), resource, action)
}

// canSaveMaster is canSave for a project or head: the form is on the
// resource's own screen, so saving also needs the view that draws it
// (V-bud-13).
func (a *App) canSaveMaster(r *http.Request, resource string, id int64) bool {
	return a.auth.Can(auth.CurrentUser(r), resource, "view") && a.canSave(r, resource, id)
}

// draftMastersShown reports whether the signed-in user sees draft-only
// projects and heads (a Draft's new masters) on the masters screens: budget
// editors do, marked with their Draft; nobody else sees them before the Draft
// is published.
func (a *App) draftMastersShown(r *http.Request) bool {
	return a.auth.Can(auth.CurrentUser(r), "budget", "edit")
}

// visibleProjects drops draft-only projects unless shown is set.
func visibleProjects(projects []store.Project, shown bool) []store.Project {
	if shown {
		return projects
	}
	out := projects[:0:0]
	for _, p := range projects {
		if p.DraftMonth == "" {
			out = append(out, p)
		}
	}
	return out
}

// visibleHeads drops draft-only heads unless shown is set.
func visibleHeads(heads []store.Head, shown bool) []store.Head {
	if shown {
		return heads
	}
	out := heads[:0:0]
	for _, h := range heads {
		if h.DraftMonth == "" {
			out = append(out, h)
		}
	}
	return out
}

// projects lists every project, active and retired.
func (a *App) projects(w http.ResponseWriter, r *http.Request) {
	projects, err := a.st.ListProjects(r.Context(), false)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	projects = visibleProjects(projects, a.draftMastersShown(r))
	a.render(w, r, "projects", PageData{Title: "Projects", Projects: projects})
}

// projectSave creates (no id) or updates a project. Retiring a project that
// open requests still use first shows a confirmation screen; a refused save
// shows the screen again with what was typed.
func (a *App) projectSave(w http.ResponseWriter, r *http.Request) {
	id := parseID(r.FormValue("id"))
	if !a.canSaveMaster(r, "project", id) {
		a.respondStoreError(w, r, store.ErrForbidden)
		return
	}
	// A form drawn before the project changed is refused by the save below
	// without first asking to confirm a retirement (V-bud-24).
	current, curErr := a.st.MasterFormIsCurrent(r.Context(), "project", id, r.FormValue("revision"))
	if curErr != nil {
		a.respondStoreError(w, r, curErr)
		return
	}
	if current {
		if asked, err := a.projectRetirementNeedsConfirm(w, r, id); err != nil {
			a.respondStoreError(w, r, err)
			return
		} else if asked {
			return
		}
	}
	form := postedMasterForm(r, id)
	err := form.orderErr
	if err == nil {
		_, err = a.st.UpsertProjectAtRevision(r.Context(), id, form.Revision, form.Name, form.Active, form.SortOrder, auth.CurrentUser(r))
	}
	if err != nil {
		if !correctable(err) {
			a.respondStoreError(w, r, err)
			return
		}
		projects, loadErr := a.st.ListProjects(r.Context(), false)
		if loadErr != nil {
			a.respondStoreError(w, r, loadErr)
			return
		}
		projects = visibleProjects(projects, a.draftMastersShown(r))
		for i := range projects {
			if projects[i].ID == id {
				projects[i].Name, projects[i].Active, projects[i].SortOrder, projects[i].Revision = form.Name, form.Active, form.SortOrder, form.Revision
			}
		}
		pageError := form.refusal(err, "A project with this name already exists. Choose a different name.")
		a.renderStatus(w, r, http.StatusBadRequest, "projects", PageData{Title: "Projects", Projects: projects, MasterForm: &form, Error: pageError})
		return
	}
	http.Redirect(w, r, "/projects", http.StatusSeeOther)
}

// masterForm is a project or head save the store refused, shown back on its
// screen with the values typed. ID 0 is the Add form; any other id is that
// row, whose values the handler puts back into the list. NameError and
// OrderError are set only when that field was refused; other reasons are a
// form-level alert. Order is the order exactly as typed. Revision is the
// row's revision as posted: a refused row keeps it, so a row older than the
// record stays refused until the page is reloaded (ruling R4-3).
type masterForm struct {
	ID         int64
	Revision   string
	ProjectID  int64
	Name       string
	DueDay     string
	SortOrder  int
	Order      string
	Active     bool
	NameError  string
	OrderError string
	// orderErr is errSortOrder when Order could not be read; the save is
	// refused without reaching the store.
	orderErr error
}

// postedMasterForm reads a project or head save's fields.
func postedMasterForm(r *http.Request, id int64) masterForm {
	order := r.FormValue("sort_order")
	sortOrder, err := parseSortOrder(order)
	return masterForm{ID: id, Revision: r.FormValue("revision"), ProjectID: parseID(r.FormValue("project_id")), Name: r.FormValue("name"),
		DueDay: r.FormValue("due_day"), SortOrder: sortOrder, Order: order, Active: r.FormValue("active") == "on", orderErr: err}
}

// sortOrderMessage refuses a list order that is not a whole number of 0 or
// more.
const sortOrderMessage = "Enter the order as a whole number, 0 or more."

var errSortOrder = fmt.Errorf("%w: %s", store.ErrValidation, sortOrderMessage)

// parseSortOrder reads a posted list order (projects, heads, recoverable
// categories). Blank is 0; anything else must be a whole number of 0 or
// more, or it is errSortOrder.
func parseSortOrder(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, errSortOrder
	}
	return n, nil
}

// correctable reports whether a save was refused for something the person can
// correct on the form (a duplicate or invalid value) rather than an error page.
// For a project or head, refusal then chooses where the reason goes: under the
// name field or in the page alert.
func correctable(err error) bool {
	return errors.Is(err, store.ErrDuplicate) || errors.Is(err, store.ErrValidation)
}

// refusal places a refused save's reason. A name already taken (duplicate
// is the sentence for it) or too long goes under the Name field, an unreadable
// order under the Order field; any other reason is returned for the page's
// form-level alert.
func (f *masterForm) refusal(err error, duplicate string) string {
	var tooLong store.NameTooLongError
	switch {
	case errors.Is(err, store.ErrDuplicate):
		f.NameError = duplicate
	case errors.As(err, &tooLong):
		f.NameError = friendly(err)
	case errors.Is(err, errSortOrder):
		f.OrderError = sortOrderMessage
	default:
		return friendly(err)
	}
	return ""
}

// heads lists every head with the projects it can be filed under.
func (a *App) heads(w http.ResponseWriter, r *http.Request) {
	data, err := a.headsPageData(r)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "heads", data)
}

// headsPageData is the heads screen's data. It carries two project lists:
// Projects (active only) is what a new head may be filed under, and
// AllProjects (retired ones included) is what an existing head's project
// select offers. Without the retired projects, a head filed under one would
// have no matching option, the browser would pick the first project, and
// saving that row would silently move the head.
func (a *App) headsPageData(r *http.Request) (PageData, error) {
	ctx := r.Context()
	heads, err := a.st.ListHeads(ctx, false)
	if err != nil {
		return PageData{}, err
	}
	heads = visibleHeads(heads, a.draftMastersShown(r))
	projects, err := a.st.ListProjects(ctx, true)
	if err != nil {
		return PageData{}, err
	}
	allProjects, err := a.st.ListProjects(ctx, false)
	if err != nil {
		return PageData{}, err
	}
	// A head may be moved only to a normal project, so the row pickers never
	// offer a Draft's own new one; a draft-only head's row has no picker.
	data := PageData{Title: "Heads", Heads: heads, Projects: projects, AllProjects: visibleProjects(allProjects, false)}
	// A head ticked Active under a retired project is retired all the same;
	// the screen says so (V-bud-19).
	data.Bud.RetiredProjects = map[int64]bool{}
	for _, p := range allProjects {
		if !p.Active {
			data.Bud.RetiredProjects[p.ID] = true
		}
	}
	return data, nil
}

// headSave creates (no id) or updates a head. Deactivating a head that open
// requests still use first shows a confirmation screen.
func (a *App) headSave(w http.ResponseWriter, r *http.Request) {
	id := parseID(r.FormValue("id"))
	if !a.canSaveMaster(r, "head", id) {
		a.respondStoreError(w, r, store.ErrForbidden)
		return
	}
	// A form drawn before the head changed is refused by the save below
	// without first asking to confirm a retirement (V-bud-24).
	current, curErr := a.st.MasterFormIsCurrent(r.Context(), "head", id, r.FormValue("revision"))
	if curErr != nil {
		a.respondStoreError(w, r, curErr)
		return
	}
	if current {
		if asked, err := a.headDeactivationNeedsConfirm(w, r, id); err != nil {
			a.respondStoreError(w, r, err)
			return
		} else if asked {
			return
		}
	}
	form := postedMasterForm(r, id)
	err := form.orderErr
	if err == nil {
		_, err = a.st.UpsertHeadAtRevision(r.Context(), id, form.Revision, form.ProjectID, form.Name, form.DueDay, form.Active, form.SortOrder, auth.CurrentUser(r))
	}
	if err != nil {
		if !correctable(err) {
			a.respondStoreError(w, r, err)
			return
		}
		data, loadErr := a.headsPageData(r)
		if loadErr != nil {
			a.respondStoreError(w, r, loadErr)
			return
		}
		for i := range data.Heads {
			if h := &data.Heads[i]; h.ID == id {
				h.ProjectID, h.Name, h.DueDay, h.Active, h.SortOrder, h.Revision = form.ProjectID, form.Name, form.DueDay, form.Active, form.SortOrder, form.Revision
			}
		}
		data.Error = form.refusal(err, "A head with this name already exists in this project. Choose a different name.")
		data.MasterForm = &form
		a.renderStatus(w, r, http.StatusBadRequest, "heads", data)
		return
	}
	http.Redirect(w, r, "/heads", http.StatusSeeOther)
}
