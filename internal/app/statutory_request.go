package app

// The statutory payment request form (CR-03/05, mock-up screens F1, F2 and I):
// a tax or contribution owed to the government, raised by the Accounts
// Manager or an admin (request:create_statutory) and approved by management.
//
// It has its own page templates (statutory_request.html) because it shares
// little with the other types: no short title (it is built from the category
// and period), no vendor, no single project. The category decides the rest,
// and changing it reloads the middle of the form from the server
// (GET /requests/new/statutory-fields), so the rules live only in Go. A
// category that counts in the budget gets the split editor; one outside the
// budget states that it is not charged to a project. The store checks every
// rule again on save (store/statutory_request.go).

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// statutorySplitRow is one project line of the split editor as the form shows
// it: the amount stays as typed, and Heads are the heads offered for the
// line's project.
type statutorySplitRow struct {
	ProjectID, HeadID int64
	Amount            string
	Heads             []store.Head
}

// periodOption is one choice of a financial-year or quarter period.
type periodOption struct{ Value, Label string }

// statutoryForm is the statutory form's own data, on PageData.Statutory.
type statutoryForm struct {
	Categories    []store.StatutoryCategory
	Category      store.StatutoryCategory // the chosen one; zero when none
	Period        string
	PeriodOptions []periodOption
	Penalty       string
	Challan       string
	Splits        []statutorySplitRow
	Amount        int64
	LinesTotal    int64
	// MismatchTitle and MismatchBody are the refused-split banner (F2).
	MismatchTitle, MismatchBody string
	// Duplicate is the duplicate warning; the override reason field shows with it.
	Duplicate string
	// ReviewOn says whether an approved request goes to Accounts review next.
	ReviewOn bool
}

// Short is the chosen category's short name ("TDS").
func (f *statutoryForm) Short() string { return store.StatutoryShortName(f.Category.Code) }

// Gap is what the split lines still lack (negative when they exceed it).
func (f *statutoryForm) Gap() int64 { return f.Amount - f.LinesTotal }

// CanAddSplit reports whether another project line fits (store.MaxSplitLines).
func (f *statutoryForm) CanAddSplit() bool { return len(f.Splits) < store.MaxSplitLines }

// SplitLimit says how many project lines a statutory request may have.
func (f *statutoryForm) SplitLimit() string { return store.MsgTooManySplitLines }

// Excess is how far the split lines exceed the amount.
func (f *statutoryForm) Excess() int64 { return -f.Gap() }

// PenaltyHint explains the interest-or-penalty field for the chosen category.
func (f *statutoryForm) PenaltyHint() string {
	switch {
	case f.Category.CountsInBudget():
		return "For EPF, ESI and professional tax this counts on the project heads too."
	case f.Category.Code == "tds" || f.Category.Code == "tcs":
		return "Part of the amount above. Shown on its own in the register and left out of the " + f.Short() + " comparison."
	default:
		return "Part of the amount above. Shown on its own in the register."
	}
}

// OutsideText explains why a category outside the budget has no project.
func (f *statutoryForm) OutsideText() string {
	if f.Category.Code == "tds" || f.Category.Code == "tcs" {
		return f.Short() + " is not charged to a project. Each vendor payment already counted it at the full amount."
	}
	return f.Short() + " is not charged to a project."
}

// statutoryPill is the list card's pill for a statutory request:
// "Statutory · TDS · Oct 2026" (note N10).
func statutoryPill(r store.Request) string {
	return "Statutory · " + store.StatutoryShortName(r.StatutoryCategory) + " · " + store.StatutoryPeriodLabel(r.StatutoryPeriod, true)
}

// canRaiseStatutory reports whether the signed-in user may raise a statutory
// payment (C7).
func (a *App) canRaiseStatutory(r *http.Request) bool {
	return a.auth.Can(auth.CurrentUser(r), "request", "create_statutory")
}

// refuseStatutory answers 403 for somebody who may not raise statutory payments.
func (a *App) refuseStatutory(w http.ResponseWriter, r *http.Request) {
	a.respondError(w, r, http.StatusForbidden, "Only an Accounts Manager or an administrator can raise a statutory payment.", nil)
}

// statutoryNew serves /requests/new?type=statutory.
func (a *App) statutoryNew(w http.ResponseWriter, r *http.Request) {
	if !a.canRaiseStatutory(r) {
		a.refuseStatutory(w, r)
		return
	}
	in := store.RequestInput{Type: "statutory", Treatment: "budget"}
	data, err := a.statutoryPageData(r, "Statutory payment", in, nil, "", "")
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if data.SubmissionKey, err = submissionKeyFor(r); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "statutory_request_form", data)
}

// statutoryFields returns the category-dependent middle of the form as an htmx
// fragment. It keeps what was typed, fills the authority from the new category
// unless the person changed it, and adds or removes a project line
// (split_op=add or split_op=remove:N, from the line buttons htmx sends).
func (a *App) statutoryFields(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || tooManySplitRows(r.Form) {
		a.respondError(w, r, http.StatusBadRequest, store.MsgTooManySplitLines, nil)
		return
	}
	in := store.RequestInput{Type: "statutory", Treatment: "budget",
		VendorPayee: r.FormValue("vendor_payee"), NeededBy: r.FormValue("needed_by")}
	in.Amount, _ = money.ParsePaise(r.FormValue("amount"))
	readStatutoryFields(r, &in)
	rows, ok := applySplitOp(editorSplitRows(r.Form), r.FormValue("split_op"))
	if !ok {
		a.respondError(w, r, http.StatusBadRequest, msgSplitLineGone, nil)
		return
	}
	data, err := a.statutoryPageData(r, "", in, rows, r.FormValue("penalty_amount"), r.FormValue("amount"))
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	followAuthority(&data, in.VendorPayee)
	a.renderPartial(w, r, "statutory_fields", data)
}

const msgSplitLineGone = "That project line is no longer on the form. Reload the page and try again."

// applySplitOp changes the split editor's lines for the button pressed
// (split_op): "add" adds an empty line, "remove:N" takes line N out, and ""
// or "refresh" (the form's Update button without JavaScript) changes
// nothing. Lines still empty are kept, so "＋ Add project" always adds one
// and a redraw never drops a line the person is about to fill in. ok is false
// for any other value.
func applySplitOp(rows []statutorySplitRow, op string) ([]statutorySplitRow, bool) {
	switch {
	case op == "" || op == "refresh":
		return rows, true
	case op == "add":
		if len(rows) < store.MaxSplitLines {
			rows = append(rows, statutorySplitRow{})
		}
		return rows, true
	case strings.HasPrefix(op, "remove:"):
		i, err := strconv.Atoi(strings.TrimPrefix(op, "remove:"))
		if err != nil || i < 0 || i >= len(rows) {
			return nil, false
		}
		return slices.Delete(rows, i, i+1), true
	}
	return nil, false
}

// followAuthority fills "Paid to" from the chosen category until the person
// types an authority of their own.
func followAuthority(data *PageData, typed string) {
	if p := strings.TrimSpace(typed); p == "" || slices.ContainsFunc(data.Statutory.Categories,
		func(c store.StatutoryCategory) bool { return c.DefaultAuthority == p }) {
		data.Request2.VendorPayee = data.Statutory.Category.DefaultAuthority
	}
}

// statutoryRedraw answers the statutory form's own buttons when JavaScript
// is off (R2-18): the whole form was posted with split_op, so it is drawn
// again, for the category chosen and with the line added or removed, keeping
// everything typed. Nothing is saved. stored is nil on the new form.
func (a *App) statutoryRedraw(w http.ResponseWriter, r *http.Request, in store.RequestInput, stored *store.Request) {
	rows, ok := applySplitOp(editorSplitRows(r.Form), r.FormValue("split_op"))
	if !ok || tooManySplitRows(r.Form) {
		a.respondError(w, r, http.StatusBadRequest, msgSplitLineGone, nil)
		return
	}
	var data PageData
	var err error
	page := "statutory_request_form"
	if stored == nil {
		data, err = a.statutoryPageData(r, "Statutory payment", in, rows, r.FormValue("penalty_amount"), r.FormValue("amount"))
		if err == nil {
			data.SubmissionKey, err = submissionKeyFor(r)
		}
	} else {
		page = "statutory_request_edit"
		data, err = a.statutoryEditData(r, *stored, in, rows, r.FormValue("penalty_amount"), r.FormValue("amount"))
		data.RequestRevision = r.FormValue("revision") // a stale form stays stale
	}
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	followAuthority(&data, in.VendorPayee)
	data.DuplicateReason = in.DuplicateReason
	data.DroppedAttachment = droppedAttachmentName(r, nil)
	a.render(w, r, page, data)
}

// readStatutoryFields reads the statutory form's own fields into in, and
// builds the short title from the category and period ("TDS for October
// 2026"), since the form has none. An interest or penalty that does not parse
// is returned as a validation error.
func readStatutoryFields(r *http.Request, in *store.RequestInput) error {
	in.Treatment = "budget"
	in.StatutoryCategory = r.FormValue("statutory_category")
	in.StatutoryPeriod = strings.TrimSpace(r.FormValue("statutory_period"))
	in.ChallanRef = r.FormValue("challan_ref")
	in.ShortTitle = "Statutory payment"
	if in.StatutoryCategory != "" && in.StatutoryPeriod != "" {
		in.ShortTitle = store.StatutoryShortName(in.StatutoryCategory) + " for " + store.StatutoryPeriodLabel(in.StatutoryPeriod, false)
	}
	if tooManySplitRows(r.Form) {
		return fmt.Errorf("%w: %s", store.ErrValidation, store.MsgTooManySplitLines)
	}
	var err error
	if in.Splits, err = splitsOf(splitRowsFromForm(r.Form)); err != nil {
		return err
	}
	penalty := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(r.FormValue("penalty_amount")), "₹"))
	if penalty == "" || zeroAmount(penalty) {
		in.PenaltyAmount = 0
		return nil
	}
	if in.PenaltyAmount, err = money.ParsePaise(penalty); err != nil {
		if strings.HasPrefix(penalty, "-") {
			return fmt.Errorf("%w: interest or penalty can't be negative", store.ErrValidation)
		}
		return fmt.Errorf("%w: enter the interest or penalty as an amount, or leave it empty", store.ErrValidation)
	}
	return nil
}

// zeroAmount reports whether s is a zero written as digits, such as "0" or
// "0.00", which ParsePaise refuses as not positive. Text like "0.0.0" or ",,"
// is not a zero, so it goes to ParsePaise and is refused (INP-11).
func zeroAmount(s string) bool {
	whole, fraction, _ := strings.Cut(s, ".")
	return whole+fraction != "" && len(fraction) <= 2 && strings.Trim(whole+fraction, "0") == ""
}

// splitRowsFromForm reads the split editor's lines in order, dropping lines
// left completely empty.
func splitRowsFromForm(form url.Values) []statutorySplitRow {
	return slices.DeleteFunc(editorSplitRows(form), func(row statutorySplitRow) bool {
		return row.ProjectID == 0 && row.HeadID == 0 && row.Amount == ""
	})
}

// splitRowCount is how many lines the split editor posted.
func splitRowCount(form url.Values) int {
	return max(len(form["split_project_id"]), len(form["split_head_id"]), len(form["split_amount"]))
}

// tooManySplitRows reports whether the form posted more split lines than a
// statutory request may have (INP-01): each line is drawn with every head,
// so the form refuses them instead of drawing them.
func tooManySplitRows(form url.Values) bool {
	return splitRowCount(form) > store.MaxSplitLines
}

// editorSplitRows reads the lines of the split editor in order, empty ones
// too: re-drawing the form keeps a line the person has not filled in yet. It
// reads no more than store.MaxSplitLines, so a refused form re-draws a
// bounded editor.
func editorSplitRows(form url.Values) []statutorySplitRow {
	projects, heads, amounts := form["split_project_id"], form["split_head_id"], form["split_amount"]
	n := min(splitRowCount(form), store.MaxSplitLines)
	var out []statutorySplitRow
	at := func(vs []string, i int) string {
		if i < len(vs) {
			return strings.TrimSpace(vs[i])
		}
		return ""
	}
	for i := 0; i < n; i++ {
		out = append(out, statutorySplitRow{ProjectID: parseID(at(projects, i)), HeadID: parseID(at(heads, i)), Amount: at(amounts, i)})
	}
	return out
}

// splitsOf turns the editor's lines into store split lines. A line with an
// amount that does not parse is a validation error; a missing amount is left
// at zero for the store to refuse.
func splitsOf(rows []statutorySplitRow) ([]store.Split, error) {
	var out []store.Split
	for _, row := range rows {
		sp := store.Split{ProjectID: row.ProjectID, HeadID: row.HeadID}
		if row.Amount != "" {
			amount, err := money.ParsePaise(row.Amount)
			switch {
			case errors.Is(err, money.ErrAmountZero) || errors.Is(err, money.ErrAmountNegative):
				// A ₹0 line is a real number, just not one a line may carry
				// (V-req-30).
				return nil, fmt.Errorf("%w: each project line's amount must be more than ₹0; remove a line that has nothing to pay", store.ErrValidation)
			case err != nil:
				return nil, fmt.Errorf("%w: enter each project line's amount in rupees", store.ErrValidation)
			}
			sp.Amount = amount
		}
		out = append(out, sp)
	}
	return out, nil
}

// statutoryPageData builds a statutory form page from what was typed (or
// stored): the shared request-form lists, the active categories, the chosen
// category, the split lines with the heads each may use, and the line total.
// rawPenalty and rawAmount are the fields as typed, shown back unchanged.
func (a *App) statutoryPageData(r *http.Request, title string, in store.RequestInput, rows []statutorySplitRow, rawPenalty, rawAmount string) (PageData, error) {
	ctx := r.Context()
	data, err := a.requestFormData(r, title)
	if err != nil {
		return PageData{}, err
	}
	cats, err := a.st.ListStatutoryCategories(ctx, true)
	if err != nil {
		return PageData{}, err
	}
	f := &statutoryForm{Categories: cats, Period: in.StatutoryPeriod, Challan: in.ChallanRef, Amount: in.Amount, Penalty: rawPenalty}
	if rawPenalty == "" {
		f.Penalty = amountValue(in.PenaltyAmount)
	}
	for _, c := range cats {
		if c.Code == in.StatutoryCategory {
			f.Category = c
		}
	}
	if f.Category.Code == "" && in.StatutoryCategory != "" {
		// A request whose category was retired after it was raised still
		// shows it; the store refuses to save it until another is chosen.
		if c, err := a.st.StatutoryCategoryByCode(ctx, in.StatutoryCategory); err == nil {
			c.Name += " (retired)"
			f.Categories = append(f.Categories, c)
			f.Category = c
		}
	}
	if f.ReviewOn, err = a.st.AccountsReviewEnabled(ctx); err != nil {
		return PageData{}, err
	}
	if f.Category.CountsInBudget() {
		if len(rows) == 0 {
			rows = []statutorySplitRow{{}}
		}
		for i := range rows {
			for _, h := range data.Heads {
				if rows[i].ProjectID == 0 || h.ProjectID == rows[i].ProjectID {
					rows[i].Heads = append(rows[i].Heads, h)
				}
			}
			if amount, err := money.ParsePaise(rows[i].Amount); err == nil {
				f.LinesTotal += amount
				if amount > 0 {
					rows[i].Amount = amountValue(amount) // "100000" comes back as "1,00,000.00"
				}
			}
		}
		f.Splits = rows
	}
	if f.Category.PeriodKind == "quarter_or_fy" {
		f.PeriodOptions = fyPeriodOptions(time.Now(), in.StatutoryPeriod)
	}
	data.Statutory = f
	data.FormType = "statutory"
	data.RequestRawAmount = rawAmount
	req := requestFromInput(in)
	req.Type, req.Treatment = "statutory", "budget"
	req.StatutoryCategory, req.StatutoryPeriod, req.ChallanRef, req.PenaltyAmount = in.StatutoryCategory, in.StatutoryPeriod, in.ChallanRef, in.PenaltyAmount
	if in.ManagerID == 0 {
		req.ManagerID = data.Request2.ManagerID
	}
	data.Request2 = req
	return data, nil
}

// fyPeriodOptions offers the current and previous financial years (April to
// March), each as a whole year and as its four quarters, plus current when it
// is a valid period not otherwise listed.
func fyPeriodOptions(now time.Time, current string) []periodOption {
	start := now.Year()
	if now.Month() < time.April {
		start--
	}
	var out []periodOption
	for _, y := range []int{start, start - 1} {
		fy := fmt.Sprintf("FY%d-%02d", y, (y+1)%100)
		out = append(out, periodOption{fy, store.StatutoryPeriodLabel(fy, false) + " (whole year)"})
		for q, months := range []string{"Apr–Jun", "Jul–Sep", "Oct–Dec", "Jan–Mar"} {
			v := fmt.Sprintf("%s-Q%d", fy, q+1)
			out = append(out, periodOption{v, store.StatutoryPeriodLabel(v, false) + " (" + months + ")"})
		}
	}
	if current != "" && store.ValidPeriod("quarter_or_fy", current) &&
		!slices.ContainsFunc(out, func(o periodOption) bool { return o.Value == current }) {
		out = append(out, periodOption{current, store.StatutoryPeriodLabel(current, false)})
	}
	return out
}

// statutoryFieldErrors repeats the basic rules of the statutory form, keyed by
// field id, so every missing field is shown at once. The store decides.
func statutoryFieldErrors(in store.RequestInput) map[string]string {
	out := map[string]string{}
	if in.StatutoryCategory == "" {
		out["st-category"] = "Choose a category."
	}
	if in.StatutoryPeriod == "" {
		out["st-period"] = "Choose the period the payment belongs to."
	}
	if !validDateInput(in.NeededBy) {
		out["st-due"] = "Enter the date it is due by."
	}
	if store.IsBlank(in.VendorPayee) {
		out["st-authority"] = "Say which authority is paid."
	}
	if in.Amount <= 0 {
		out["amount"] = "Enter an amount greater than zero."
	}
	if in.PenaltyAmount > in.Amount && in.Amount > 0 {
		out["st-penalty"] = "Interest or penalty can't be more than the amount."
	}
	if store.IsBlank(in.Purpose) {
		out["purpose"] = "Explain the purpose."
	}
	if in.ManagerID <= 0 {
		out["approver"] = "Choose an approver."
	}
	return out
}

// applyStatutoryRefusal puts a store refusal where the form shows it: the
// split banner (F2), the duplicate warning with its reason field, or the
// page's error alert.
func (a *App) applyStatutoryRefusal(r *http.Request, data *PageData, in store.RequestInput, refusal error) {
	data.RequestFieldErrors = statutoryFieldErrors(in)
	addStoreFieldError(data.RequestFieldErrors, refusal)
	data.DuplicateReason = in.DuplicateReason
	var split *store.SplitTotalError
	var dup *store.StatutoryDuplicateError
	switch {
	case errors.As(refusal, &split):
		gap := split.Amount - split.Lines
		data.Statutory.MismatchTitle = "The project lines add up to " + money.FormatPaise(split.Lines)
		data.Statutory.MismatchBody = "They must equal the amount, " + money.FormatPaise(split.Amount) + ". Add " + money.FormatPaise(gap) + " to a line, or add another project."
		if gap < 0 {
			data.Statutory.MismatchBody = "They must equal the amount, " + money.FormatPaise(split.Amount) + ". Take " + money.FormatPaise(-gap) + " off the lines."
		}
	case errors.As(refusal, &dup):
		data.Statutory.Duplicate = a.statutoryDuplicateText(r, dup)
	default:
		data.Error = upperFirst(friendly(refusal))
	}
}

// statutoryRejectedNew shows the new statutory form again after a refusal.
func (a *App) statutoryRejectedNew(w http.ResponseWriter, r *http.Request, status int, in store.RequestInput, refusal error) {
	if !a.canRaiseStatutory(r) || errors.Is(refusal, store.ErrForbidden) {
		a.refuseStatutory(w, r)
		return
	}
	data, err := a.statutoryPageData(r, "Statutory payment", in, splitRowsFromForm(r.Form), r.FormValue("penalty_amount"), r.FormValue("amount"))
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.applyStatutoryRefusal(r, &data, in, refusal)
	data.DroppedAttachment = droppedAttachmentName(r, refusal)
	if data.SubmissionKey, err = submissionKeyFor(r); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.renderStatus(w, r, status, "statutory_request_form", data)
}

// statutoryEditPage shows the statutory edit screen for a stored request (also
// the correction screen of a returned one).
func (a *App) statutoryEditPage(w http.ResponseWriter, r *http.Request, req store.Request) {
	rows, err := a.storedSplitRows(r, req.ID)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data, err := a.statutoryEditData(r, req, requestInputOf(req), rows, "", "")
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "statutory_request_edit", data)
}

// storedSplitRows is a stored statutory request's project lines as the split
// editor shows them.
func (a *App) storedSplitRows(r *http.Request, id int64) ([]statutorySplitRow, error) {
	splits, err := a.st.RequestSplits(r.Context(), id)
	if err != nil {
		return nil, err
	}
	rows := make([]statutorySplitRow, 0, len(splits))
	for _, sp := range splits {
		rows = append(rows, statutorySplitRow{ProjectID: sp.ProjectID, HeadID: sp.HeadID, Amount: amountValue(sp.Amount)})
	}
	return rows, nil
}

// statutoryEditKeys are the statutory form's single-value fields somebody
// else can change while it is open: the RequestInput (and Request) field, by
// the name audit rows store it under, and the form field.
var statutoryEditKeys = []struct{ key, form string }{
	{"ManagerID", "manager_id"}, {"Amount", "amount"}, {"PenaltyAmount", "penalty_amount"}, {"NeededBy", "needed_by"},
	{"VendorPayee", "vendor_payee"}, {"StatutoryCategory", "statutory_category"}, {"StatutoryPeriod", "statutory_period"},
	{"ChallanRef", "challan_ref"}, {"Purpose", "purpose"}, {"AttachmentExceptionReason", "attachment_exception_reason"},
}

// statutoryRejectedEdit shows the statutory edit screen again after a refusal.
// After a stale refusal a field somebody else changed shows its value now,
// with what the form said beside it (ruling R2-17), as on the request edit.
func (a *App) statutoryRejectedEdit(w http.ResponseWriter, r *http.Request, stored store.Request, in store.RequestInput, status int, refusal error) {
	rows, rawPenalty, rawAmount := splitRowsFromForm(r.Form), r.FormValue("penalty_amount"), r.FormValue("amount")
	typedIn, typedRows := in, rows
	var changed map[string]bool
	var stale store.StaleRevisionError
	if errors.As(refusal, &stale) {
		changes, err := a.st.RequestChangesSince(r.Context(), stored.ID, r.FormValue("revision"))
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		changed = changes.Fields
		current := requestInputOf(stored)
		for _, k := range statutoryEditKeys {
			if changed[k.key] {
				// RequestInput and Request name these fields alike.
				reflect.ValueOf(&in).Elem().FieldByName(k.key).Set(reflect.ValueOf(current).FieldByName(k.key))
			}
		}
		if changed["Amount"] {
			rawAmount = ""
		}
		if changed["PenaltyAmount"] {
			rawPenalty = ""
		}
		if changed["Splits"] {
			if rows, err = a.storedSplitRows(r, stored.ID); err != nil {
				a.respondStoreError(w, r, err)
				return
			}
		}
	}
	data, err := a.statutoryEditData(r, stored, in, rows, rawPenalty, rawAmount)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.applyStatutoryRefusal(r, &data, in, refusal)
	if _, err := a.refusedRevision(r, &data, stored, refusal); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if changed != nil {
		data.StaleTyped = statutoryTyped(data, changed, typedIn, in, typedRows, rows)
	}
	data.DroppedAttachment = droppedAttachmentName(r, refusal)
	a.renderStatus(w, r, status, "statutory_request_edit", data)
}

// statutoryTyped is what a stale statutory form said in each field somebody
// else changed, where that differs from the value now shown, keyed by form
// field: the "You typed" notes.
func statutoryTyped(data PageData, changed map[string]bool, typed, shown store.RequestInput, typedRows, shownRows []statutorySplitRow) map[string]string {
	notes := map[string]string{}
	for _, k := range statutoryEditKeys {
		was, now := reflect.ValueOf(typed).FieldByName(k.key), reflect.ValueOf(shown).FieldByName(k.key)
		if !changed[k.key] || was.Equal(now) {
			continue
		}
		switch k.key {
		case "ManagerID":
			notes[k.form] = editFieldText(data, "manager_id", store.Request{ManagerID: typed.ManagerID})
		case "Amount", "PenaltyAmount":
			notes[k.form] = amountValue(was.Int())
		default:
			notes[k.form] = was.String()
		}
	}
	if changed["Splits"] && !slices.EqualFunc(typedRows, shownRows, func(a, b statutorySplitRow) bool {
		return a.ProjectID == b.ProjectID && a.HeadID == b.HeadID && a.Amount == b.Amount
	}) {
		var lines []string
		for _, row := range typedRows {
			lines = append(lines, splitRowText(data, row))
		}
		notes["splits"] = strings.Join(lines, ", ")
	}
	return notes
}

// splitRowText names one project line as "Project / Head 68,000.00", with
// "?" for a project or head the form's lists do not hold.
func splitRowText(data PageData, row statutorySplitRow) string {
	project, head := "?", "?"
	for _, p := range data.Projects {
		if p.ID == row.ProjectID {
			project = p.Name
		}
	}
	for _, h := range data.Heads {
		if h.ID == row.HeadID {
			head = h.Name
		}
	}
	amount := row.Amount
	if paise, err := money.ParsePaise(row.Amount); err == nil {
		amount = amountValue(paise) // as the editor shows it: "68,000.00"
	}
	return project + " / " + head + " " + amount
}

// statutoryEditData is statutoryPageData for the edit screen: the stored
// request's number, status, approver, documents and edit revision.
func (a *App) statutoryEditData(r *http.Request, stored store.Request, in store.RequestInput, rows []statutorySplitRow, rawPenalty, rawAmount string) (PageData, error) {
	data, err := a.statutoryPageData(r, "Edit "+stored.Number, in, rows, rawPenalty, rawAmount)
	if err != nil {
		return PageData{}, err
	}
	edited := editedRequest(stored, in)
	edited.StatutoryCategory, edited.StatutoryPeriod, edited.ChallanRef, edited.PenaltyAmount = in.StatutoryCategory, in.StatutoryPeriod, in.ChallanRef, in.PenaltyAmount
	edited.Type, edited.Treatment = "statutory", "budget"
	data.Request2, data.Stored = edited, stored
	markEditApprover(&data, stored, auth.CurrentUser(r))
	if data.RequestRevision, err = a.st.RequestEditRevision(r.Context(), stored); err != nil {
		return PageData{}, err
	}
	if data.RequestAtts, err = a.st.RequestAttachments(r.Context(), stored.ID); err != nil {
		return PageData{}, err
	}
	if data.DecidedBy, err = a.decidedBy(r.Context(), stored); err != nil {
		return PageData{}, err
	}
	return data, nil
}

// requestInputOf is a stored statutory request as its form posts it.
func requestInputOf(req store.Request) store.RequestInput {
	return store.RequestInput{
		Type: req.Type, Treatment: req.Treatment, VendorPayee: req.VendorPayee, ShortTitle: req.ShortTitle,
		Amount: req.Amount, Purpose: req.Purpose, NeededBy: req.NeededBy, ManagerID: req.ManagerID,
		Urgent: req.Urgent, UrgencyReason: req.UrgencyReason, AttachmentExceptionReason: req.AttachmentExceptionReason,
		StatutoryCategory: req.StatutoryCategory, StatutoryPeriod: req.StatutoryPeriod,
		ChallanRef: req.ChallanRef, PenaltyAmount: req.PenaltyAmount,
	}
}
