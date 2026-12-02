package app

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// Vendor screens: the vendor list, the add/edit form, the search box used by
// the request form, and a vendor's related requests, payments and history.
//
// Every read passes the reader's permissions to the store, which leaves out
// the bank details (Vendor.Bank is nil) unless they hold vendor_bank:view. The
// templates also check permissions, but the data is already absent.

// vendorListPageSize is how many vendors one page of the list shows.
const vendorListPageSize = 100

// vendorsList shows one page of the vendor list with its filters, stats and
// the totals of paid-this-year and open requests over every vendor the filter
// matches, not only the page (QUA-04).
func (a *App) vendorsList(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	perms := a.auth.Permissions(u)
	query := r.URL.Query()
	opt := store.VendorListOptions{
		Query:        query.Get("q"),
		VendorType:   query.Get("type"),
		Category:     query.Get("category"),
		Status:       queryDefault(r, "status", "active"),
		MissingGSTIN: query.Get("gap") == "gstin",
		Limit:        vendorListPageSize,
		Offset:       max(int(parseID(query.Get("offset"))), 0),
		ViewerID:     u.ID,
	}
	vendors, totals, err := a.st.VendorListPage(r.Context(), opt, perms)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	stats, err := a.st.VendorStats(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	categories, err := a.st.VendorCategories(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "vendors_list", PageData{
		Title:            "Vendors",
		Vendors:          vendors,
		VendorStats:      stats,
		VendorCategories: categories,
		VendorTotals:     totals,
		Page: store.RequestPage{Offset: totals.Offset, Limit: opt.Limit, Total: totals.Count,
			Truncated: totals.Offset+len(vendors) < totals.Count},
		Query:          opt.Query,
		Status:         opt.Status,
		VendorType:     opt.VendorType,
		VendorCategory: opt.Category,
		VendorGap:      query.Get("gap"),
	})
}

// vendorNew shows the blank vendor form. A reader with vendor_bank:view gets
// an empty bank section; one without it sees the "locked" banner instead, as
// on an existing vendor.
func (a *App) vendorNew(w http.ResponseWriter, r *http.Request) {
	perms := a.auth.Permissions(auth.CurrentUser(r))
	v := store.Vendor{VendorType: "company", Status: "active"}
	// "+ Add a new vendor" on the request form carries what was typed (d-L08).
	v.Name = store.CleanLine(r.URL.Query().Get("name"))
	if perms.Can("vendor_bank", "view") {
		v.Bank = &store.VendorBank{}
	}
	a.renderVendorForm(w, r, http.StatusOK, v, true, nil, "")
}

// vendorSearch returns the vendor options for the request form's search box as
// an HTML fragment, which htmx puts straight into the list (no page shell).
// Anyone who may raise a request may search (R2-4): a vendor:view holder gets
// the full picker row, and a holder of request:create alone gets active
// vendors' ids and names, matched on the names only.
func (a *App) vendorSearch(w http.ResponseWriter, r *http.Request) {
	perms := a.auth.Permissions(auth.CurrentUser(r))
	q := r.URL.Query().Get("q")
	var vendors []store.Vendor
	var err error
	switch {
	case perms.Can("vendor", "view"):
		vendors, err = a.st.SearchVendors(r.Context(), q, 0)
	case perms.Can("request", "create"):
		if strings.TrimSpace(q) != "" {
			vendors, err = a.st.SearchVendorNames(r.Context(), q, 10)
		}
	default:
		a.respondError(w, r, http.StatusForbidden, "You do not have permission to perform this action.", nil)
		return
	}
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	// The add row returns to the request form the search ran on (d-L08).
	a.render(w, r, "vendor_combo_options", PageData{Title: "Vendors", Vendors: vendors, Query: q,
		VendorReturn: vendorReturnPath(r.Header.Get("HX-Current-URL"))})
}

// vendorChoiceLimit is how many vendors the request form's no-JavaScript
// vendor select lists; its GET search box finds the rest.
const vendorChoiceLimit = 200

// setVendorChoices fills the request form's plain vendor <select>, used when
// the search box cannot run (no JavaScript): the active vendors matching the
// form's GET search box (vendor_q), names only, and the vendor the form
// already names, so a refused form keeps it (see mayListChosenVendor). Types
// without a vendor get none.
func (a *App) setVendorChoices(r *http.Request, data *PageData, formType string) error {
	data.Vendors = nil
	if formType != "vendor_invoice" && formType != "vendor_advance" {
		return nil
	}
	data.VendorQuery = r.URL.Query().Get("vendor_q")
	choices, err := a.st.SearchVendorNames(r.Context(), data.VendorQuery, vendorChoiceLimit)
	if err != nil {
		return err
	}
	if id := data.Request2.VendorID; id != nil && !slices.ContainsFunc(choices, func(v store.Vendor) bool { return v.ID == *id }) {
		chosen, err := a.st.Vendor(r.Context(), *id, nil)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil {
			ok, err := a.mayListChosenVendor(r, data.Request2.ID, chosen)
			if err != nil {
				return err
			}
			if ok {
				choices = append([]store.Vendor{chosen}, choices...)
			}
		}
	}
	data.Vendors = choices
	return nil
}

// mayListChosenVendor reports whether the no-JS select may name chosen, the
// vendor a refused form posted. An active vendor is one any requester can
// search for anyway. An inactive one is named only to a vendor:view holder, or
// on the edit screen of the request that already names it, where it is shown
// (marked inactive) rather than silently dropped; the store refuses it on save.
// A requester who posts some other vendor's id learns nothing from the page.
func (a *App) mayListChosenVendor(r *http.Request, requestID int64, chosen store.Vendor) (bool, error) {
	if chosen.Status == "active" || a.auth.Can(auth.CurrentUser(r), "vendor", "view") {
		return true, nil
	}
	if requestID == 0 {
		return false, nil
	}
	stored, err := a.st.Request(r.Context(), requestID)
	if err != nil {
		return false, err
	}
	return stored.VendorID != nil && *stored.VendorID == chosen.ID, nil
}

// vendorDetail shows one vendor's form, editable for readers with vendor:edit.
func (a *App) vendorDetail(w http.ResponseWriter, r *http.Request) {
	perms := a.auth.Permissions(auth.CurrentUser(r))
	v, err := a.st.Vendor(r.Context(), pathID(r), perms)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.renderVendorForm(w, r, http.StatusOK, v, perms.Can("vendor", "edit"), nil, "")
}

// vendorCreate saves a new vendor and opens it. A refusal the user can fix
// shows the form again with the message and what was typed.
func (a *App) vendorCreate(w http.ResponseWriter, r *http.Request) {
	perms := a.auth.Permissions(auth.CurrentUser(r))
	in, termsOK := vendorInputFromForm(r, perms)
	if !termsOK {
		a.renderVendorTermsError(w, r, 0, in)
		return
	}
	id, err := a.st.CreateVendor(r.Context(), auth.CurrentUser(r), in)
	if err != nil {
		if status, ok := userError(err); ok {
			fields, msg := vendorRefusal(err)
			a.renderVendorForm(w, r, status, vendorFromInput(0, in), true, fields, msg)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	// Opened from a request form: go back to it with the new vendor chosen.
	if ret := vendorReturnPath(r.FormValue("return")); ret != "" {
		http.Redirect(w, r, vendorReturnTo(ret, id), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/vendors/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// vendorUpdate saves changes to a vendor, like vendorCreate. The store applies
// the bank-details permission again on its own.
func (a *App) vendorUpdate(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	perms := a.auth.Permissions(auth.CurrentUser(r))
	in, termsOK := vendorInputFromForm(r, perms)
	if !termsOK {
		a.renderVendorTermsError(w, r, id, in)
		return
	}
	// A save the store would refuse is shown with its field errors before any
	// deactivation question, which would only end in that refusal.
	if err := store.CheckVendorInput(in); err != nil {
		fields, msg := vendorRefusal(err)
		a.renderVendorForm(w, r, http.StatusBadRequest, vendorFromInput(id, in), true, fields, msg)
		return
	}
	// So is a name another vendor has, such as a stored twin (R3-15).
	if err := a.st.CheckVendorName(r.Context(), id, in.Name); err != nil {
		if _, ok := userError(err); !ok {
			a.respondStoreError(w, r, err)
			return
		}
		fields, msg := vendorRefusal(err)
		a.renderVendorForm(w, r, http.StatusBadRequest, vendorFromInput(id, in), true, fields, msg)
		return
	}
	if asked, err := a.vendorDeactivationNeedsConfirm(w, r, id, in); asked || err != nil {
		if err != nil {
			a.respondStoreError(w, r, err)
		}
		return
	}
	destinationChanged, err := a.st.UpdateVendorReport(r.Context(), auth.CurrentUser(r), id, in, perms)
	if err != nil {
		// A vendor that no longer exists gets the not-found page, not the form.
		if status, ok := userError(err); ok && status != http.StatusNotFound {
			fields, msg := vendorRefusal(err)
			a.renderVendorForm(w, r, status, vendorFromInput(id, in), true, fields, msg)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	if destinationChanged {
		a.fireVendorBankChanged(r, id)
	}
	http.Redirect(w, r, "/vendors/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// vendorDeactivationNeedsConfirm reports whether vendorUpdate must stop and
// ask (having shown the confirmation page). It asks whenever an active vendor
// is being made inactive and the save is not yet confirmed, and counts the
// vendor's open requests: they can still be approved and paid (R2-19).
func (a *App) vendorDeactivationNeedsConfirm(w http.ResponseWriter, r *http.Request, id int64, in store.VendorInput) (bool, error) {
	if !strings.EqualFold(strings.TrimSpace(in.Status), "inactive") || r.FormValue("confirm") == "on" {
		return false, nil
	}
	stored, err := a.st.Vendor(r.Context(), id, nil)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil // UpdateVendor answers with the not-found page
	}
	if err != nil || stored.Status != "active" {
		return false, err
	}
	list, err := a.st.OpenRequestsForVendor(r.Context(), id)
	if err != nil {
		return false, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = stored.Name
	}
	lead, consequence := "No open request names this vendor.", "New requests cannot choose an inactive vendor."
	switch n := list.Total; {
	case n == 1:
		lead = "1 open request names this vendor."
	case n > 1:
		lead = fmt.Sprintf("%d open requests name this vendor.", n)
	}
	if list.Total > 0 {
		consequence = "They can still be approved and paid, and their screens will say the vendor is inactive. " + consequence
	}
	path := "/vendors/" + strconv.FormatInt(id, 10)
	a.confirmDeactivation(w, r, DeactivationConfirm{
		Heading:       "Deactivate " + name + "?",
		Lead:          lead,
		Consequence:   consequence,
		ConfirmText:   "Deactivate this vendor",
		Action:        path,
		Back:          path,
		Requests:      list.Rows,
		RequestsTotal: list.Total,
	})
	return true, nil
}

// renderVendorTermsError shows the form again when the payment terms are not a
// whole number at all. Nothing is saved; the store's checks still run, so the
// terms error is shown together with every other refusal.
func (a *App) renderVendorTermsError(w http.ResponseWriter, r *http.Request, id int64, in store.VendorInput) {
	fields := store.VendorFieldErrors{}
	msg := ""
	if err := store.CheckVendorInput(in); err != nil {
		var others store.VendorFieldErrors
		others, msg = vendorRefusal(err)
		maps.Copy(fields, others)
	}
	fields["payment_terms_days"] = store.PaymentTermsMessage
	a.renderVendorForm(w, r, http.StatusBadRequest, vendorFromInput(id, in), true, fields, msg)
}

// vendorRefusal splits a refused save into its per-field messages or, for a
// refusal that names no field, the page's error message.
func vendorRefusal(err error) (store.VendorFieldErrors, string) {
	var fields store.VendorFieldErrors
	if errors.As(err, &fields) {
		return fields, ""
	}
	var taken store.VendorNameTakenError
	if errors.As(err, &taken) {
		return nil, taken.Message()
	}
	return nil, friendly(err)
}

// renderVendorForm draws the vendor form with status. fields are shown next to
// each field and in a summary; errMsg is the page's error.
//
// The payment-mode choices are the settings list, keeping only modes the
// store accepts (ADM-05). The vendor's own stored mode is never dropped: a
// known one is added as an ordinary option, an unknown one is shown selected
// and marked, so a save cannot silently erase it; the store refuses it on
// that field until the editor picks a known mode (R1-4).
func (a *App) renderVendorForm(w http.ResponseWriter, r *http.Request, status int, v store.Vendor, editable bool, fields store.VendorFieldErrors, errMsg string) {
	title := "Add vendor"
	if v.ID != 0 {
		title = v.Name
	}
	settings, err := a.st.AppSettings(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	mode := ""
	if v.Bank != nil {
		mode = v.Bank.DefaultPaymentMode
	}
	modes := slices.DeleteFunc(vendorPaymentModes(settings, ""), func(m string) bool { return !store.IsPaymentMode(m) })
	unknownMode := ""
	// A stored mode that is a configured one in another spelling ("neft" for
	// "NEFT") takes that option's place, keeping the stored spelling so the
	// option is selected and an unrelated save does not rewrite it.
	if i := slices.IndexFunc(modes, func(m string) bool {
		return store.CanonicalPaymentMode(m) == store.CanonicalPaymentMode(mode)
	}); mode != "" && i >= 0 {
		modes[i] = mode
	} else if mode != "" {
		if store.IsPaymentMode(mode) {
			modes = append(modes, mode)
		} else {
			unknownMode = mode
		}
	}
	// A stored TDS section the form no longer offers is shown selected and
	// marked, and the store refuses it on that field (R5-11, QUA-05).
	unknownTDS := ""
	if v.TDSSection != "" && !store.IsVendorTDSSection(v.TDSSection) {
		unknownTDS = v.TDSSection
	}
	// Each field's message is shown on its own, under the field and in the
	// summary, so as a sentence.
	shown := make(map[string]string, len(fields))
	for field, msg := range fields {
		shown[field] = sentence(msg)
	}
	a.renderStatus(w, r, status, "vendor_detail", PageData{
		VendorModeOptions: modes, VendorUnknownMode: unknownMode, VendorFieldErrors: shown,
		VendorTDSOptions: store.VendorTDSSections(), VendorUnknownTDS: unknownTDS,
		Title:          title,
		Vendor:         v,
		VendorEditable: editable,
		Error:          errMsg,
		VendorReturn:   vendorFormReturn(r, v),
	})
}

// vendorInputFromForm reads the posted vendor. The bank details are read only
// when the reader holds vendor_bank:edit; this is the only check for a create,
// since CreateVendor takes no permissions. UpdateVendor checks again itself.
// termsOK is false when payment terms were given but are not a whole number;
// empty terms are 0.
func vendorInputFromForm(r *http.Request, perms store.PermissionSet) (in store.VendorInput, termsOK bool) {
	in = store.VendorInput{
		Name:          r.FormValue("name"),
		DisplayName:   r.FormValue("display_name"),
		VendorType:    r.FormValue("vendor_type"),
		Status:        r.FormValue("status"),
		Categories:    r.FormValue("categories"),
		GSTIN:         r.FormValue("gstin"),
		PAN:           r.FormValue("pan"),
		MSMEUdyam:     r.FormValue("msme_udyam"),
		TDSSection:    r.FormValue("tds_section"),
		TDSRate:       r.FormValue("tds_rate"),
		ContactPerson: r.FormValue("contact_person"),
		Phone:         r.FormValue("phone"),
		Email:         r.FormValue("email"),
		Address:       r.FormValue("address"),
		City:          r.FormValue("city"),
		State:         r.FormValue("state"),
		StateCode:     r.FormValue("state_code"),
		Notes:         r.FormValue("notes"),
		Revision:      r.FormValue("revision"),
	}
	// Bank fields are read only from someone who can see and edit them; the form
	// shows no bank fields to anyone else, so theirs would arrive blank.
	termsOK = true
	if perms != nil && perms.Can("vendor_bank", "view") && perms.Can("vendor_bank", "edit") {
		terms := 0
		if raw := strings.TrimSpace(r.FormValue("payment_terms_days")); raw != "" {
			var err error
			terms, err = strconv.Atoi(raw)
			termsOK = err == nil
		}
		in.Bank = &store.VendorBank{
			AccountName:        r.FormValue("bank_account_name"),
			AccountNumber:      r.FormValue("bank_account_number"),
			IFSC:               r.FormValue("bank_ifsc"),
			BankName:           r.FormValue("bank_name"),
			Branch:             r.FormValue("bank_branch"),
			UPIID:              r.FormValue("upi_id"),
			DefaultPaymentMode: r.FormValue("default_payment_mode"),
			PaymentTermsDays:   terms,
		}
	}
	return in, termsOK
}

// vendorFromInput turns a rejected submission back into a Vendor so the form
// shows what was typed. Bank is set only if the submitter was allowed to send
// it, so a failed save never shows bank details to someone who may not see them.
func vendorFromInput(id int64, in store.VendorInput) store.Vendor {
	return store.Vendor{
		ID: id, Name: in.Name, DisplayName: in.DisplayName,
		VendorType: in.VendorType, Status: in.Status, Categories: in.Categories,
		GSTIN: in.GSTIN, PAN: in.PAN, MSMEUdyam: in.MSMEUdyam,
		TDSSection: in.TDSSection, TDSRate: in.TDSRate,
		ContactPerson: in.ContactPerson, Phone: in.Phone, Email: in.Email,
		Address: in.Address, City: in.City, State: in.State, StateCode: in.StateCode,
		Notes: in.Notes, Bank: in.Bank, Revision: in.Revision,
	}
}

// vendorRelated shows one tab of a vendor's related records: requests,
// payments or history, 50 per page. Each tab needs the matching view
// permission and applies the reader's normal data scope; access to the vendor
// does not grant access to its records.
func (a *App) vendorRelated(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	perms := a.auth.Permissions(u)
	v, err := a.st.Vendor(r.Context(), pathID(r), perms)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	tab := r.PathValue("tab")
	resource := map[string]string{"requests": "request", "payments": "payment", "history": "audit"}[tab]
	if resource == "" {
		http.NotFound(w, r)
		return
	}
	if !perms.Can(resource, "view") {
		a.respondError(w, r, http.StatusForbidden, "You do not have permission to view these records.", nil)
		return
	}
	offset := int(parseID(r.URL.Query().Get("offset")))
	if offset < 0 {
		offset = 0
	}
	data := PageData{Title: v.Name, Vendor: v, VendorTab: tab, Page: store.RequestPage{Offset: offset, Limit: 50}}
	switch tab {
	case "requests":
		page, e := a.st.ListRequestsPage(r.Context(), store.RequestPageOptions{RequestListOptions: store.RequestListOptions{VendorID: v.ID, Scope: a.effectiveScope(u, "all"), ViewerID: u.ID, Bucket: "all", Limit: 50}, Offset: offset})
		err = e
		data.Requests, data.Page = page.Requests, page
	case "payments":
		// The same matching and payment rules as the list's "Paid this
		// year" (R1-11, R4-10).
		data.Payments, err = a.st.VendorPayments(r.Context(), v, perms.Scope("payment"), perms.Scope("request"), u.ID, 51, offset)
		if err == nil && len(data.Payments) == 0 && offset > 0 {
			// Past the end: count the tab and read its last page (R5-7).
			var n int
			if n, err = a.st.VendorPaymentCount(r.Context(), v, perms.Scope("payment"), perms.Scope("request"), u.ID); err == nil {
				data.Page.Offset = store.PageOffset(offset, n, 50)
				data.Payments, err = a.st.VendorPayments(r.Context(), v, perms.Scope("payment"), perms.Scope("request"), u.ID, 51, data.Page.Offset)
			}
		}
		if len(data.Payments) > 50 {
			data.Page.Truncated = true
			data.Payments = data.Payments[:50]
		}
	case "history":
		page, e := a.st.AuditPage(r.Context(), store.AuditQuery{EntityType: "vendor", EntityID: v.ID, Limit: 50, Offset: offset})
		err = e
		data.Audit = page.Entries
		data.Page.Truncated = page.Truncated
		data.Page.Total = page.Total
		data.Page.Offset = page.Offset // an offset past the end shows the last page
	}
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "vendor_related", data)
}
