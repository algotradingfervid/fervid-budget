package app

// The Configuration screen: one form with a fieldset per section, saved into
// app_settings, plus the recoverable categories sub-form. To add a setting,
// add a ConfigField to configSections; the save handler writes only declared
// keys.

import (
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// ConfigField is one control. Kind is "text", "number", "toggle" or "select";
// Span is its width in the twelve-column .form-grid.
type ConfigField struct {
	Key, Label, Hint, Kind string
	Min, Max               string
	Options                []ConfigOption
	Span                   int
}

// ConfigOption is one choice of a "select" field.
type ConfigOption struct{ Value, Label string }

// HasOption reports whether value is one of the field's options. The screen
// shows a stored value that is not, marked, and the save refuses it (ADM-09).
func (f ConfigField) HasOption(value string) bool {
	return slices.ContainsFunc(f.Options, func(o ConfigOption) bool { return o.Value == value })
}

// optionLabels lists the field's option labels for a refusal, separated by
// semicolons because a label may hold a comma.
func (f ConfigField) optionLabels() string {
	labels := make([]string, len(f.Options))
	for i, o := range f.Options {
		labels[i] = o.Label
	}
	return strings.Join(labels, "; ")
}

// numberPrefixPattern is what a request-number prefix may be: up to 10 ASCII
// letters, digits, hyphens, underscores, slashes or full stops (ADM-08).
// Request numbers are permanent, and appear in search, CSV, email subjects
// and file names. Blank means the default "PR".
var numberPrefixPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]{0,10}$`)

// ConfigSection is one <fieldset>: a <legend>, a .form-grid of fields, and an
// optional note underneath for the rule the fields cannot express.
type ConfigSection struct {
	Title  string
	Fields []ConfigField
	Note   string
}

// configSections is the whole screen, in display order. Each field's Key is
// the app_settings key it reads and writes, and the form can write nothing
// outside this table.
var configSections = []ConfigSection{
	{Title: "Request numbering", Fields: []ConfigField{
		{Key: "number_prefix", Label: "Prefix", Kind: "text", Span: 4,
			Hint: "Up to 10 letters, digits, hyphens, underscores, slashes or full stops."},
		{Key: "number_year_mode", Label: "Year segment", Kind: "select", Span: 4, Options: []ConfigOption{
			{Value: "calendar", Label: "Calendar year"},
			{Value: "financial", Label: "Financial year"},
			{Value: "none", Label: "None"}}},
		{Key: "number_width", Label: "Number width", Kind: "number", Span: 4, Min: "1", Max: "12",
			Hint: "How many digits the running number is padded to. Whole numbers from 1 to 12."},
	}},
	{Title: "Attachments", Fields: []ConfigField{
		{Key: "require_attachments", Label: "Require a supporting document on every request", Kind: "toggle", Span: 12,
			Hint: "Turning it on does not block submission — it asks for an exception reason when no document is attached, because legitimate documents are sometimes genuinely unavailable."},
		{Key: "attachment_max_mb", Label: "Maximum file size (MiB)", Kind: "number", Span: 6, Hint: "Whole numbers from 1 to 20. One MiB is 1,048,576 bytes."},
	}},
	{Title: "Urgency", Fields: []ConfigField{
		{Key: "urgency_mode", Label: "Marking a request urgent", Kind: "select", Span: 6, Options: []ConfigOption{
			{Value: "reason", Label: "Requires a reason"},
			{Value: "free", Label: "Free to mark, no reason"},
			{Value: "disabled", Label: "Disabled"}}},
	}, Note: "Urgent requests follow the same approval rules. Urgency changes who is told and how soon, never who may decide."},
	{Title: "Approvals", Fields: []ConfigField{
		{Key: "allow_approver_choice", Label: "Let the employee choose a different approver", Kind: "toggle", Span: 12,
			Hint: "Off means everyone must use the default approver set on their user record."},
	}, Note: "Self-approval is blocked always. A person can never approve a request they raised, whatever roles they hold."},
	// There is deliberately no "allow direct payments" setting: every payment
	// must start from an approved request. An old app_settings row for it may
	// exist and is never read.
	{Title: "Payments", Fields: []ConfigField{
		{Key: "payment_modes", Label: "Payment modes offered", Kind: "text", Span: 12,
			Hint: "Comma separated, in the order the payment form should offer them. Known modes: NEFT, RTGS, Bank transfer, Cheque, UPI, Cash, Card, DD (or Demand draft), Other."},
	}, Note: "Every payment starts from an approved request. There is no direct-entry path, and no setting that opens one."},
	// Read by the reminder scheduler through store.ReminderThresholds. A blank
	// or non-positive value means the default, so reminders cannot be switched
	// off by accident.
	{Title: "Reminders and ageing", Fields: []ConfigField{
		{Key: "reminder_pending_days", Label: "Remind after (days pending)", Kind: "number", Span: 4,
			Hint: "How long a request may sit with an approver before the first reminder. Default 3."},
		{Key: "reminder_repeat_days", Label: "Then repeat every (days)", Kind: "number", Span: 4,
			Hint: "How often the reminder returns while nothing happens. Default 1."},
		{Key: "reminder_stale_days", Label: "Reservation goes stale after (days)", Kind: "number", Span: 4,
			Hint: "How long an accountant may hold a reservation with no payment recorded. Default 1."},
	}, Note: "Reminders are counted in days, not working hours. A request on hold is waiting on the requester, so its approver, the Accounts Managers and the accountant holding its reservation are not reminded about it. One reminder carries on during a hold: an approver who gave a verbal approval is still asked to record it."},
}

// configNumberRules are the whole-number bounds checked on save, in the order
// they are checked, with the message shown when a posted value is outside
// them. blankOK accepts an empty value, which means the default. Other number
// fields are not range-checked here.
var configNumberRules = []struct {
	key      string
	min, max int64
	blankOK  bool
	message  string
}{
	{"attachment_max_mb", 1, maxAttachmentMB, false, "Maximum file size must be a whole number from 1 to 20 MiB."},
	{"number_width", 1, 12, false, "Number width must be a whole number from 1 to 12."},
	// The reminder job reads a value it cannot use as its default, so a
	// typed 0, word or negative would be saved, shown and silently ignored
	// (INT-08).
	{"reminder_pending_days", 1, 365, true, "Remind after (days pending) must be a whole number of days from 1 to 365, or blank for the default of 3."},
	{"reminder_repeat_days", 1, 365, true, "Then repeat every (days) must be a whole number of days from 1 to 365, or blank for the default of 1."},
	{"reminder_stale_days", 1, 365, true, "Reservation goes stale after (days) must be a whole number of days from 1 to 365, or blank for the default of 1."},
}

// configuration shows the Configuration screen.
func (a *App) configuration(w http.ResponseWriter, r *http.Request) {
	a.renderConfiguration(w, r, http.StatusOK, "")
}

// renderConfiguration renders the screen with status and an optional error
// message. The categories are always re-read, so after a refused delete the
// "In use" count shown is the one that refused it.
func (a *App) renderConfiguration(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	a.renderConfigurationWith(w, r, status, errMsg, nil, nil, nil)
}

// CategoryDraft is a recoverable category save the store refused, drawn back
// into the row it came from (ID) or the new-category form (ID 0) so the admin
// keeps what they typed. SortOrder is the posted text, so a value the save
// refused is shown as it was sent.
type CategoryDraft struct {
	ID                        int64
	Name, Requires, SortOrder string
	Active                    bool
	// Revision is the row's revision as posted: a refused row keeps it, so
	// a row older than the category stays refused until reloaded (R4-3).
	Revision string
}

// renderConfigurationDraft is renderConfiguration with a refused category
// save's draft, when there is one.
func (a *App) renderConfigurationDraft(w http.ResponseWriter, r *http.Request, status int, errMsg string, draft *CategoryDraft) {
	a.renderConfigurationWith(w, r, status, errMsg, nil, draft, nil)
}

// renderConfigurationTyped is renderConfiguration with typed laid over the
// saved settings, so a refused save shows what the admin entered.
func (a *App) renderConfigurationTyped(w http.ResponseWriter, r *http.Request, status int, errMsg string, typed map[string]string) {
	a.renderConfigurationWith(w, r, status, errMsg, typed, nil, nil)
}

// renderConfigurationWith draws the screen with any typed settings laid over
// the saved ones, any refused category draft, and any refused statutory
// category row (statutory, laid over its row).
// The settings form is drawn at a fresh revision, except when it shows typed
// values from a refused save: it then keeps the posted revision, so a form
// older than the settings stays refused until reloaded (ruling R4-3).
func (a *App) renderConfigurationWith(w http.ResponseWriter, r *http.Request, status int, errMsg string, typed map[string]string, draft *CategoryDraft, statutoryRow *store.StatutoryCategory) {
	revision, seen, err := a.formStamp(r.Context(), func() (string, error) { return a.st.SettingsRevision(r.Context(), configKeys()) })
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if typed != nil {
		revision = r.FormValue("revision")
	}
	if typed != nil || draft != nil || statutoryRow != nil {
		seen = postedSeen(r)
	}
	settings, err := a.st.AppSettings(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	maps.Copy(settings, typed)
	// Recoverable categories are table rows, not app_settings values, so they
	// have their own fieldset and sub-form instead of a ConfigSection. The
	// list is read only for holders of recoverable_category:view (ruling R2-3).
	var catUsage []store.RecoverableCategoryUsage
	if a.auth.Can(auth.CurrentUser(r), "recoverable_category", "view") {
		if catUsage, err = a.st.ListRecoverableCategoriesWithUsage(r.Context()); err != nil {
			a.respondStoreError(w, r, err)
			return
		}
	}
	statutory, err := a.statutoryCategoriesFor(r)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	for i := range statutory {
		if statutoryRow != nil && statutory[i].ID == statutoryRow.ID {
			statutory[i].Name, statutory[i].DefaultAuthority, statutory[i].Active, statutory[i].SortOrder, statutory[i].Revision =
				statutoryRow.Name, statutoryRow.DefaultAuthority, statutoryRow.Active, statutoryRow.SortOrder, statutoryRow.Revision
		}
	}
	a.renderStatus(w, r, status, "configuration", PageData{
		Title: "Configuration", Config: settings, CategoryUsage: catUsage, Error: errMsg,
		StatutoryCategories: statutory, CategoryDraft: draft,
		FormRevision: revision, FormSeen: seen,
	})
}

// recoverableCategorySave creates or updates one recoverable category from
// its own sub-form, so a category can be saved without re-posting the rest of
// the screen. The form's single "requires" select (none, project,
// counterparty or both) is turned into the two stored flags here. Adding a
// category needs recoverable_category:create and changing one needs :edit
// (canSave, ruling R2-3); the page offers each form only to its holders. A
// refusal is a sentence on the Configuration screen, with the typed values
// kept.
func (a *App) recoverableCategorySave(w http.ResponseWriter, r *http.Request) {
	draft := &CategoryDraft{ID: parseID(r.FormValue("id")), Name: r.FormValue("name"), Requires: r.FormValue("requires"),
		SortOrder: r.FormValue("sort_order"), Active: r.FormValue("active") == "on", Revision: r.FormValue("revision")}
	if !a.canSave(r, "recoverable_category", draft.ID) {
		a.respondStoreError(w, r, store.ErrForbidden)
		return
	}
	var requiresProject, requiresCounterparty bool
	switch draft.Requires {
	case "project":
		requiresProject = true
	case "counterparty":
		requiresCounterparty = true
	case "both":
		requiresProject, requiresCounterparty = true, true
	case "none", "":
		// nothing extra
	default:
		a.renderConfigurationDraft(w, r, http.StatusBadRequest, "That category requirement is not recognised.", draft)
		return
	}
	// The order travels in a hidden field, so a refusal is the page alert.
	sortOrder, err := parseSortOrder(draft.SortOrder)
	if err != nil {
		a.renderConfigurationDraft(w, r, http.StatusBadRequest, sortOrderMessage, draft)
		return
	}
	_, err = a.st.UpsertRecoverableCategoryAtRevision(r.Context(), auth.CurrentUser(r), draft.ID, draft.Revision,
		draft.Name, requiresProject, requiresCounterparty, draft.Active, sortOrder)
	var stale store.StaleRevisionError
	switch {
	case errors.As(err, &stale):
		msg, descErr := a.staleRefusal(r, "This recoverable category changed since you opened it",
			"What you entered is shown in its row; reload the page to see the other change.",
			func(store.AuditEntry) string { return "changed it" }, draft.ID, "recoverable_category")
		if descErr != nil {
			a.respondStoreError(w, r, descErr)
			return
		}
		a.renderConfigurationDraft(w, r, http.StatusBadRequest, msg, draft)
		return
	case errors.Is(err, store.ErrDuplicate):
		a.renderConfigurationDraft(w, r, http.StatusBadRequest,
			"A recoverable category named "+strings.TrimSpace(draft.Name)+" already exists. Choose another name.", draft)
		return
	case errors.Is(err, store.ErrValidation):
		a.renderConfigurationDraft(w, r, http.StatusBadRequest, friendly(err), draft)
		return
	case errors.Is(err, store.ErrNotFound):
		a.renderConfiguration(w, r, http.StatusNotFound, recoverableCategoryGone)
		return
	case err != nil:
		a.respondStoreError(w, r, err)
		return
	}
	http.Redirect(w, r, "/configuration", http.StatusSeeOther)
}

// recoverableCategoryGone answers a save or delete of a category another
// admin has deleted since the page was opened (ADM-08).
const recoverableCategoryGone = "That recoverable category no longer exists. It may have been deleted by someone else."

// recoverableCategoryDelete deletes a category. If requests still use it the
// store refuses with the count, and the Configuration screen is shown again
// with that message, next to the row's "In use" column and the Active toggle
// the admin can use instead.
func (a *App) recoverableCategoryDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.st.DeleteRecoverableCategory(r.Context(), auth.CurrentUser(r), pathID(r)); err != nil {
		if errors.Is(err, store.ErrForbidden) {
			a.renderConfiguration(w, r, storeErrorStatus(err), friendly(err))
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			a.renderConfiguration(w, r, http.StatusNotFound, recoverableCategoryGone)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	http.Redirect(w, r, "/configuration", http.StatusSeeOther)
}

// configurationSave writes only the keys declared in configSections, so a
// hand-made POST cannot add other settings. Toggles are always written (an
// unchecked box posts nothing, which means off); other fields only when
// posted. A number outside its configNumberRules bounds, a prefix outside
// numberPrefixPattern (ADM-08), a select value that is not one of its options
// (ADM-09), a payment mode the app cannot record (ADM-05), or a numbering
// format that would repeat issued request numbers (R2-6) is refused with 400 and nothing is saved; the screen
// is shown again with what was typed. So is a save from a screen drawn before
// one of its settings last changed, with a sentence naming the change
// (ruling R4-3).
func (a *App) configurationSave(w http.ResponseWriter, r *http.Request) {
	values := map[string]string{}
	for _, section := range configSections {
		for _, field := range section.Fields {
			if field.Kind == "toggle" {
				values[field.Key] = boolSetting(r.FormValue(field.Key))
				continue
			}
			if _, posted := r.Form[field.Key]; posted {
				values[field.Key] = strings.TrimSpace(r.FormValue(field.Key))
			}
		}
	}
	for _, rule := range configNumberRules {
		raw, posted := values[rule.key]
		if !posted || (rule.blankOK && raw == "") {
			continue
		}
		if n, err := strconv.ParseInt(raw, 10, 64); err != nil || n < rule.min || n > rule.max {
			a.renderConfigurationTyped(w, r, http.StatusBadRequest, rule.message, values)
			return
		}
	}
	if raw, posted := values["number_prefix"]; posted && !numberPrefixPattern.MatchString(raw) {
		a.renderConfigurationTyped(w, r, http.StatusBadRequest,
			"Request numbering: the prefix must be at most 10 characters, using only letters A to Z, digits, hyphens, underscores, slashes and full stops.", values)
		return
	}
	for _, section := range configSections {
		for _, field := range section.Fields {
			if raw, posted := values[field.Key]; posted && field.Kind == "select" && !field.HasOption(raw) {
				a.renderConfigurationTyped(w, r, http.StatusBadRequest,
					section.Title+": "+strconv.Quote(raw)+" is not one of the choices for "+field.Label+". Choose one of: "+field.optionLabels()+".", values)
				return
			}
		}
	}
	if raw, posted := values["payment_modes"]; posted {
		if unknown := unknownPaymentModes(raw); len(unknown) > 0 {
			a.renderConfigurationTyped(w, r, http.StatusBadRequest,
				"Payment modes offered: "+strings.Join(unknown, ", ")+" is not a payment mode the app can record. Use NEFT, RTGS, Bank transfer, Cheque, UPI, Cash, Card, DD (or Demand draft) or Other.", values)
			return
		}
		// An empty list would offer every mode the app knows on the pay
		// form (V-adm-17), so at least one is required.
		if len(store.CompanyPaymentModes(raw)) == 0 {
			a.renderConfigurationTyped(w, r, http.StatusBadRequest,
				"Payment modes offered: list at least one payment mode, such as NEFT, RTGS, UPI or Cheque.", values)
			return
		}
		values["payment_modes"] = distinctPaymentModes(raw)
	}
	clash, err := a.numberFormatClash(r, values)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if clash != "" {
		a.renderConfigurationTyped(w, r, http.StatusBadRequest,
			"Request numbering: this format would make request number "+clash+" again, and that number is already issued. Change the prefix, year segment or number width so new numbers differ from the ones already issued.", values)
		return
	}
	if err := a.st.SetAppSettingsAtRevision(r.Context(), auth.CurrentUser(r), values, configKeys(), r.FormValue("revision")); err != nil {
		var stale store.StaleRevisionError
		if !errors.As(err, &stale) {
			a.respondStoreError(w, r, err)
			return
		}
		labels, order := configLabels()
		msg, descErr := a.staleRefusal(r, "The configuration changed since you opened it",
			"Your entries are shown below; reload the page to see the other change.",
			func(e store.AuditEntry) string { return changedKeys(e, labels, order) }, 0, "app_setting")
		if descErr != nil {
			a.respondStoreError(w, r, descErr)
			return
		}
		a.renderConfigurationTyped(w, r, storeErrorStatus(err), msg, values)
		return
	}
	// Urgency switched off ends every verbal approval Accounts were told
	// they may pay on (d-L06): those told hear it now.
	if values["urgency_mode"] == "disabled" {
		a.followUpVerbalLapses(r, auth.CurrentUser(r).ID)
	}
	http.Redirect(w, r, "/configuration", http.StatusSeeOther)
}

// configFieldByKey is the Configuration field that saves key.
func configFieldByKey(key string) (ConfigField, bool) {
	for _, section := range configSections {
		for _, field := range section.Fields {
			if field.Key == key {
				return field, true
			}
		}
	}
	return ConfigField{}, false
}

// configOptionLabel is the screen's label for value of the select field key;
// found is false for a value the field does not offer.
func configOptionLabel(key, value string) (label string, found bool) {
	field, ok := configFieldByKey(key)
	if !ok {
		return "", false
	}
	for _, o := range field.Options {
		if o.Value == value {
			return o.Label, true
		}
	}
	return "", false
}

// configAuditFields describe the Configuration settings to the audit log
// (audit_text.go): each by its label, a toggle as Yes/No and a choice by its
// option's label.
func configAuditFields() []auditField {
	var out []auditField
	for _, section := range configSections {
		for _, field := range section.Fields {
			kind := ""
			switch field.Kind {
			case "toggle":
				kind = "bool"
			case "select":
				kind = "option"
			}
			out = append(out, auditField{field.Key, field.Label, kind, ""})
		}
	}
	return out
}

// configKeys are the settings the Configuration form shows and saves, for
// its revision.
func configKeys() []string {
	_, order := configLabels()
	return order
}

// configLabels names each Configuration setting by its label, quoted, for a
// stale refusal, with the keys in screen order.
func configLabels() (map[string]string, []string) {
	labels := map[string]string{}
	var order []string
	for _, section := range configSections {
		for _, field := range section.Fields {
			labels[field.Key] = "“" + field.Label + "”"
			order = append(order, field.Key)
		}
	}
	return labels, order
}

// numberFormatClash returns an issued request number that the numbering
// format being saved would make again, or "" (R2-6). A numbering field that
// was not posted keeps its saved value.
func (a *App) numberFormatClash(r *http.Request, values map[string]string) (string, error) {
	format := map[string]string{}
	for _, key := range []string{"number_prefix", "number_year_mode", "number_width"} {
		value, posted := values[key]
		if !posted {
			saved, err := a.st.AppSetting(r.Context(), key)
			if err != nil {
				return "", err
			}
			value = saved
		}
		format[key] = value
	}
	return a.st.RequestNumberClash(r.Context(), format["number_prefix"], format["number_year_mode"], format["number_width"])
}

// unknownPaymentModes lists the entries of a comma-separated "Payment modes
// offered" value that are not in the store's payment-mode vocabulary, in any
// spelling it accepts. Blank entries are ignored.
func unknownPaymentModes(raw string) []string {
	var unknown []string
	for _, mode := range strings.Split(raw, ",") {
		if mode = strings.TrimSpace(mode); mode != "" && !store.IsPaymentMode(mode) {
			unknown = append(unknown, mode)
		}
	}
	return unknown
}

// distinctPaymentModes is the "Payment modes offered" list as typed, with
// blanks and later spellings of a mode already listed ("NEFT, neft") left
// out, so the pay form offers each mode once.
func distinctPaymentModes(raw string) string {
	var out []string
	seen := map[string]bool{}
	for _, label := range strings.Split(raw, ",") {
		label = strings.TrimSpace(label)
		mode := store.CanonicalPaymentMode(label)
		if label == "" || seen[mode] {
			continue
		}
		seen[mode] = true
		out = append(out, label)
	}
	return strings.Join(out, ", ")
}

// boolSetting stores a checkbox value as "1" (on, 1, true, yes) or "0".
func boolSetting(v string) string {
	switch v {
	case "on", "1", "true", "yes":
		return "1"
	default:
		return "0"
	}
}
