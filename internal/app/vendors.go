package app

import (
	"errors"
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

// vendorsList shows the vendor list with its filters, stats and the totals of
// paid-this-year and open requests over the listed vendors.
func (a *App) vendorsList(w http.ResponseWriter, r *http.Request) {
	perms := a.auth.Permissions(auth.CurrentUser(r))
	query := r.URL.Query()
	opt := store.VendorListOptions{
		Query:        query.Get("q"),
		VendorType:   query.Get("type"),
		Category:     query.Get("category"),
		Status:       queryDefault(r, "status", "active"),
		MissingGSTIN: query.Get("gap") == "gstin",
	}
	vendors, err := a.st.ListVendors(r.Context(), opt, perms)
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
	var paid int64
	open := 0
	for _, v := range vendors {
		paid += v.PaidThisYear
		open += v.OpenRequests
	}
	a.render(w, r, "vendors_list", PageData{
		Title:            "Vendors",
		Vendors:          vendors,
		VendorStats:      stats,
		VendorCategories: categories,
		VendorPaidTotal:  paid,
		VendorOpenTotal:  open,
		Query:            opt.Query,
		Status:           opt.Status,
		VendorType:       opt.VendorType,
		VendorCategory:   opt.Category,
		VendorGap:        query.Get("gap"),
	})
}

// vendorNew shows the blank vendor form. A reader with vendor_bank:view gets
// an empty bank section; one without it sees the "locked" banner instead, as
// on an existing vendor.
func (a *App) vendorNew(w http.ResponseWriter, r *http.Request) {
	perms := a.auth.Permissions(auth.CurrentUser(r))
	v := store.Vendor{VendorType: "company", Status: "active"}
	if perms.Can("vendor_bank", "view") {
		v.Bank = &store.VendorBank{}
	}
	a.renderVendorForm(w, r, http.StatusOK, v, true, nil, "")
}

// vendorSearch returns the vendor options for the request form's search box as
// an HTML fragment, which htmx puts straight into the list (no page shell).
func (a *App) vendorSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	vendors, err := a.st.SearchVendors(r.Context(), q, 0)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "vendor_combo_options", PageData{Title: "Vendors", Vendors: vendors, Query: q})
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
	if err := a.st.UpdateVendor(r.Context(), auth.CurrentUser(r), id, in, perms); err != nil {
		// A vendor that no longer exists gets the not-found page, not the form.
		if status, ok := userError(err); ok && status != http.StatusNotFound {
			fields, msg := vendorRefusal(err)
			a.renderVendorForm(w, r, status, vendorFromInput(id, in), true, fields, msg)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	http.Redirect(w, r, "/vendors/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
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
	a.renderStatus(w, r, status, "vendor_detail", PageData{
		VendorModeOptions: modes, VendorUnknownMode: unknownMode, VendorFieldErrors: fields,
		Title:          title,
		Vendor:         v,
		VendorEditable: editable,
		Error:          errMsg,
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
		Notes: in.Notes, Bank: in.Bank,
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
		// The same matching rule as the list's "Paid this year" (R1-11).
		data.Payments, err = a.st.VendorPayments(r.Context(), v, perms.Scope("payment"), u.ID, 51, offset)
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
	}
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "vendor_related", data)
}
