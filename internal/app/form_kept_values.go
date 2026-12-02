package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"fervidbudget/internal/store"
)

// editApprover is how an edit form shows the request's approver when the
// stored one can no longer approve (d-L01). The form never picks somebody
// else silently: the stored approver stays selected and marked, and the store
// refuses the save by name (store.ApproverGoneError) until another is chosen.
// With approver choice off the requester cannot choose, so, as on the returned
// screen (V-req-18), the form sends it to their default approver and says so.
type editApprover struct {
	Gone       bool   // the form shows the stored approver, who can no longer approve
	GoneID     int64  // their id, posted if nothing else is chosen
	GoneName   string // their name
	ToDefault  bool   // choice is off: the save goes to the default approver instead
	SendTo     int64  // the approver the form posts
	NotifyName string // who "Save and notify" names; "your approver" while Gone
}

// markEditApprover fills data.EditApprover from the approver the form shows
// (data.Request2.ManagerID) and the stored request. It runs after any stale
// refusal has put stored values back, so it sees what the form will show.
func markEditApprover(data *PageData, stored store.Request, u store.User) {
	shown := data.Request2.ManagerID
	data.EditApprover = editApprover{SendTo: shown}
	if shown <= 0 || shown != stored.ManagerID || approverAvailable(shown, data.Approvers) {
		return
	}
	e := editApprover{Gone: true, GoneID: shown, GoneName: stored.ManagerName, SendTo: shown, NotifyName: "your approver"}
	if def := u.DefaultApproverID; data.Settings["allow_approver_choice"] == "0" && approverAvailable(def, data.Approvers) {
		e.ToDefault, e.SendTo = true, def
		for _, u := range data.Approvers {
			if u.ID == def {
				e.NotifyName = u.Name
			}
		}
	}
	data.EditApprover = e
}

// keepRetiredCategory adds the request's own recoverable category back to the
// form's choices when it has been retired since (d-L02), marked inactive and
// selected, so the form shows "EMD (retired)" rather than "Choose a category".
// The store refuses saving with it by name. A category the request type may
// not use is left out, as categoriesForType would.
func (a *App) keepRetiredCategory(r *http.Request, data *PageData, kind, code string) error {
	if code == "" || kind == "employee_advance" || data.Request2.Treatment != "recoverable" {
		return nil
	}
	for _, c := range data.Categories {
		if c.Code == code {
			return nil
		}
	}
	all, err := a.st.ListRecoverableCategories(r.Context(), false)
	if err != nil {
		return err
	}
	for _, c := range categoriesForType(kind, all) {
		if c.Code == code && !c.Active {
			data.Categories = append(data.Categories, c)
			data.Request2.RecoverableCategory = code
			data.RecCategory = c
			return nil
		}
	}
	return nil
}

// vendorReturnPattern is every request form "+ Add a new vendor" may return
// to: a new vendor invoice or advance, or a request's edit screen.
var vendorReturnPattern = regexp.MustCompile(`^/requests/(new\?type=(vendor_invoice|vendor_advance)|[1-9][0-9]{0,17}/edit)$`)

// vendorReturnPath returns raw when it is one of those forms, or "". raw may
// be a full URL (htmx's HX-Current-URL): only its path and the type are kept,
// rebuilt rather than echoed, so the return can never leave the app.
func vendorReturnPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return ""
	}
	path := u.EscapedPath()
	if t := u.Query().Get("type"); path == "/requests/new" && t != "" {
		path += "?type=" + url.QueryEscape(t)
	}
	if u.Host != "" && raw[0] == '/' {
		return "" // "//host/…" is another site
	}
	if !vendorReturnPattern.MatchString(path) {
		return ""
	}
	return path
}

// vendorReturnTo is where a vendor created from a request form goes back to:
// the form, with the new vendor chosen.
func vendorReturnTo(ret string, vendorID int64) string {
	sep := "?"
	if strings.Contains(ret, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%svendor_id=%d", ret, sep, vendorID)
}

// vendorReturnBack is the vendor form's "Back to the request" link: the form,
// asked to put back what was typed (no vendor chosen).
func vendorReturnBack(ret string) string {
	if ret == "" {
		return ""
	}
	sep := "?"
	if strings.Contains(ret, "?") {
		sep = "&"
	}
	return ret + sep + "restore=1"
}

// chooseReturnedVendor handles a request form opened by "+ Add a new vendor"
// coming back (d-L08): ?vendor_id= names the vendor just created, which the
// form shows chosen, and ?restore=1 (or the vendor) asks fervid-app.js to put
// back the rest of what was typed. Only an active vendor is chosen, the same
// as the search offers; anything else is left for the requester to pick.
// Nothing is saved until the form is submitted.
func (a *App) chooseReturnedVendor(r *http.Request, data *PageData) error {
	q := r.URL.Query()
	data.RestoreDraft = q.Get("restore") == "1"
	raw := q.Get("vendor_id")
	if raw == "" || (data.FormType != "vendor_invoice" && data.FormType != "vendor_advance") {
		return nil
	}
	data.RestoreDraft = true
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return nil // not a vendor id: nothing is chosen, and nothing is saved
	}
	v, err := a.st.Vendor(r.Context(), id, nil)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if v.Status != "active" {
		return nil
	}
	data.Request2.VendorID = &id
	data.Request2.Vendor = v.Name
	if v.DisplayName != "" {
		data.Request2.Vendor = v.DisplayName
	}
	return a.setVendorChoices(r, data, data.FormType)
}

// vendorFormReturn is the request form a new vendor's form returns to, or ""
// (an existing vendor's form never returns anywhere).
func vendorFormReturn(r *http.Request, v store.Vendor) string {
	if v.ID != 0 {
		return ""
	}
	return vendorReturnPath(r.FormValue("return"))
}

// vendorAddHref is the combobox's "+ Add a new vendor" link: the vendor form,
// carrying the typed name and the request form to return to (d-L08).
func vendorAddHref(typed, ret string) string {
	q := url.Values{}
	if name := store.CleanLine(typed); name != "" {
		q.Set("name", name)
	}
	if ret != "" {
		q.Set("return", ret)
	}
	if len(q) == 0 {
		return "/vendors/new"
	}
	return "/vendors/new?" + q.Encode()
}
