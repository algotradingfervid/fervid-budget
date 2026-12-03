package app

// Audit log helpers: writing an audit row from a handler, and turning the
// before/after JSON stored on vendor and role audit rows into the readable
// "field: old → new" lines the audit screens show.

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// vendorAuditFields are the vendor fields the audit log describes, in display
// order, as {JSON key, label}: the vendor form's own labels.
var vendorAuditFields = [][2]string{{"name", "Vendor name"}, {"display_name", "Short name"}, {"vendor_type", "Type"}, {"status", "Status"}, {"categories", "Categories"}, {"gstin", "GSTIN"}, {"pan", "PAN"}, {"msme_udyam", "MSME / Udyam number"}, {"tds_section", "TDS section"}, {"tds_rate", "Default TDS rate"}, {"contact_person", "Contact person"}, {"phone", "Phone"}, {"email", "Email"}, {"address", "Billing address"}, {"city", "City"}, {"state", "State"}, {"state_code", "State code"}, {"notes", "Internal notes"}}

// vendorAuditChanges lists what a vendor audit row recorded: every set field
// for a create, and each changed field as "old → new" for an update. Bank and
// UPI values are never shown, only the fact that they changed. Rows written
// before full snapshots were stored (no audit_version 2) get one sentence
// saying so; they are never filled in from today's vendor.
func vendorAuditChanges(entry store.AuditEntry) []string {
	var before, after map[string]any
	_ = json.Unmarshal([]byte(entry.BeforeJSON), &before)
	_ = json.Unmarshal([]byte(entry.AfterJSON), &after)
	if after["audit_version"] != float64(2) {
		return []string{"Detailed field changes were not captured for this earlier entry."}
	}
	display := func(value string) string {
		if value == "" {
			return "Not set"
		}
		return "“" + value + "”"
	}
	// Type and Status are stored as codes; the history shows the form's words.
	labelled := map[string]func(string) string{"vendor_type": vendorTypeText, "status": vendorStatusText}
	out := []string{}
	for _, field := range vendorAuditFields {
		old, oldKnown := before[field[0]].(string)
		value, newKnown := after[field[0]].(string)
		if !newKnown {
			continue
		}
		if label := labelled[field[0]]; label != nil {
			if old != "" {
				old = label(old)
			}
			if value != "" {
				value = label(value)
			}
		}
		if entry.Action == "create" {
			if value != "" {
				out = append(out, field[1]+": "+display(value))
			}
			continue
		}
		if oldKnown && old != value {
			out = append(out, field[1]+": "+display(old)+" → "+display(value))
		}
	}
	if changed, _ := after["bank_changed"].(bool); changed {
		// Rows since v57 name the changed parts (never the values), so a new
		// account reads differently from a new default mode (V-adm-13).
		var parts []string
		if list, ok := after["bank_changed_parts"].([]any); ok {
			for _, p := range list {
				if name, ok := p.(string); ok {
					parts = append(parts, name)
				}
			}
		}
		switch destination, _ := after["bank_destination_changed"].(bool); {
		case entry.Action == "create" && len(parts) == 0:
			// A new vendor was given its payment details; nothing changed.
			out = append(out, "Payment details given. Bank and UPI values are kept out of the audit log.")
		case entry.Action == "create":
			out = append(out, "Payment details given: "+strings.Join(parts, ", ")+". Bank and UPI values are kept out of the audit log.")
		case len(parts) == 0:
			out = append(out, "Payment details changed. Bank and UPI values are kept out of the audit log.")
		case destination:
			out = append(out, "Where the vendor is paid changed: "+strings.Join(parts, ", ")+". Bank and UPI values are kept out of the audit log.")
		default:
			out = append(out, "Payment details changed: "+strings.Join(parts, ", ")+". Bank and UPI values are kept out of the audit log.")
		}
	}
	if len(out) == 0 {
		out = append(out, "No field values changed.")
	}
	return out
}

// auditResourceLabels names each permission resource in role audit lines.
// A resource missing here falls back to entityText.
var auditResourceLabels = map[string]string{"request": "Payment requests", "payment": "Payments", "approval": "Approvals", "attachment": "Attachments", "vendor": "Vendors", "vendor_bank": "Vendor bank details", "role": "Roles", "user": "Users", "recoverable_report": "Recoverables", "recoverable_category": "Recoverable categories", "grid": "Variance grid", "budget": "Budgets", "month": "Months", "head": "Heads", "project": "Projects", "config": "Configuration", "notification": "Notifications", "audit": "Audit log", "backup": "Backups", "reservation": "Reservations", "report": "Reports"}

// auditResourceLabel returns the display name of a permission resource.
func auditResourceLabel(resource string) string {
	if label := auditResourceLabels[resource]; label != "" {
		return label
	}
	return entityText(resource)
}

// roleAuditChanges lists what a role audit row changed: each permission
// granted or removed ("Payments · Create: Not granted → Granted"), then each
// changed record-access scope ("… · Record access: Own → All"), each in key
// order. A row without both permission lists gets one sentence saying the
// details were not captured.
func roleAuditChanges(entry store.AuditEntry) []string {
	var before, after map[string]any
	_ = json.Unmarshal([]byte(entry.BeforeJSON), &before)
	_ = json.Unmarshal([]byte(entry.AfterJSON), &after)
	oldList, oldOK := before["permissions"].([]any)
	newList, newOK := after["permissions"].([]any)
	if !oldOK || !newOK {
		return []string{"Detailed permission changes were not captured for this entry."}
	}
	oldSet, newSet := stringSet(oldList), stringSet(newList)
	grantText := func(granted bool) string {
		if granted {
			return "Granted"
		}
		return "Not granted"
	}
	out := []string{}
	for _, key := range sortedKeyUnion(oldSet, newSet) {
		if oldSet[key] == newSet[key] {
			continue
		}
		resource, action, ok := strings.Cut(key, ":")
		if !ok {
			continue
		}
		out = append(out, auditResourceLabel(resource)+" · "+entityText(action)+": "+grantText(oldSet[key])+" → "+grantText(newSet[key]))
	}

	oldScopes, _ := before["data_scopes"].(map[string]any)
	newScopes, _ := after["data_scopes"].(map[string]any)
	scopeText := func(raw any) string {
		value, _ := raw.(string)
		if value == "" {
			return "None"
		}
		return entityText(value)
	}
	for _, key := range sortedKeyUnion(oldScopes, newScopes) {
		oldValue, newValue := scopeText(oldScopes[key]), scopeText(newScopes[key])
		if oldValue != newValue {
			out = append(out, auditResourceLabel(key)+" · Record access: "+oldValue+" → "+newValue)
		}
	}
	if len(out) == 0 {
		return []string{"No permissions or record access changed."}
	}
	return out
}

// stringSet returns the strings in list as a set, skipping other values.
func stringSet(list []any) map[string]bool {
	set := map[string]bool{}
	for _, v := range list {
		if s, ok := v.(string); ok {
			set[s] = true
		}
	}
	return set
}

// sortedKeyUnion returns every key found in a or b, once each, sorted.
func sortedKeyUnion[V any](a, b map[string]V) []string {
	keys := slices.Collect(maps.Keys(a))
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

// recordAudit writes an audit row for a handler. A failed write is logged
// with the request id and does not fail the request.
func (a *App) recordAudit(r *http.Request, in store.AuditInput) {
	if err := a.st.RecordAudit(r.Context(), in); err != nil {
		a.log.ErrorContext(r.Context(), "audit write failed",
			"request_id", requestID(r),
			"action", in.Action,
			"entity_type", in.EntityType,
			"error", err,
		)
	}
}

// approvalReworded matches a manager's approval summary, "Kavita Rao approved
// request PR-2026-000141 for ₹1,00,000.00", up to the amount.
var approvalReworded = regexp.MustCompile(`^(.+?) approved request \S+ for `)

// approvalTitle words a manager's approval as the mock-up's history line,
// "Kavita Rao approved it for ₹1,00,000.00" (the page is already about the
// request), and returns what followed the amount ("Now waiting for Accounts
// review.") separately, for the line's body.
func approvalTitle(summary string) (title, then string) {
	title = approvalReworded.ReplaceAllString(summary, "$1 approved it for ")
	// Cut after the amount, never inside a name such as "R. Kumar".
	at := strings.Index(title, " approved it for ")
	if at < 0 {
		return title, ""
	}
	if amount, tail, ok := strings.Cut(title[at:], ". "); ok {
		return title[:at] + amount, tail
	}
	return title, ""
}

// accountsApproveBody is the body of an Accounts Manager's approve-and-assign
// line: "Net to transfer ₹98,000.00." and the note to the assignee in quotes,
// one paragraph each, read from the audit row's after snapshot. After an
// installment the net is of the unpaid balance (DAT-04).
func accountsApproveBody(e store.AuditEntry) string {
	var after struct {
		Amount         int64
		ApprovedAmount *int64
		PaidAmount     int64
		AssignNote     string
		Deductions     []store.Deduction
	}
	if json.Unmarshal([]byte(e.AfterJSON), &after) != nil || after.Amount == 0 {
		return ""
	}
	gross := after.Amount
	if after.ApprovedAmount != nil {
		gross = *after.ApprovedAmount
	}
	// After an installment the deductions came off the unpaid balance.
	gross -= after.PaidAmount
	lines := []string{"Net to transfer " + money.FormatPaise(gross-store.DeductionsTotal(after.Deductions)) + "."}
	if note := strings.TrimSpace(after.AssignNote); note != "" {
		lines = append(lines, "“"+note+"”")
	}
	return strings.Join(lines, "\n")
}

// requestThread is store.RequestThread worded as the CR-03/05 mock-up: a
// manager's approval reads "approved it for …" with what happens next below
// it, and the Accounts Manager's approve-and-assign line carries the net to
// transfer and the quoted note. An event body's lines are its paragraphs.
func (a *App) requestThread(ctx context.Context, id int64) ([]store.ThreadEntry, error) {
	thread, err := a.st.RequestThread(ctx, id)
	if err != nil {
		return nil, err
	}
	var decisions []store.AuditEntry
	if slices.ContainsFunc(thread, func(e store.ThreadEntry) bool { return e.Action == "accounts_approve" }) {
		// The events the thread itself read, so the n-th decision here is the
		// thread's n-th accounts_approve line however many comments there are.
		audit, err := a.st.RequestEvents(ctx, id, store.ThreadEventsMax)
		if err != nil {
			return nil, err
		}
		for _, e := range audit {
			if e.Action == "accounts_approve" {
				decisions = append(decisions, e)
			}
		}
		// The store lists newest first; the thread runs oldest first.
		slices.SortStableFunc(decisions, func(x, y store.AuditEntry) int {
			if c := x.CreatedAt.Compare(y.CreatedAt); c != 0 {
				return c
			}
			return cmp.Compare(x.ID, y.ID)
		})
	}
	next := 0
	for i := range thread {
		e := &thread[i]
		if e.Kind != "event" {
			continue
		}
		switch e.Action {
		case "approve":
			title, then := approvalTitle(e.Title)
			e.Title = title
			if then != "" {
				e.Body = strings.TrimSpace(then + "\n" + e.Body)
			}
		case "accounts_approve":
			if next < len(decisions) {
				e.Body = accountsApproveBody(decisions[next])
				next++
			}
		}
	}
	return thread, nil
}

// bodyLines splits an event body into its paragraphs.
func bodyLines(body string) []string {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	return strings.Split(body, "\n")
}

// auditField describes one key of an audit snapshot: its display Label and
// the Kind of value it holds, which picks how the value is shown. Name is the
// key of the same snapshot that already holds the name behind an id field
// ("Project" beside "ProjectID"); that key is then not listed on its own.
//
// Kinds: "" text as stored; "money" paise as ₹; "time" a timestamp in the
// app's local time (a zero time counts as not set); "date" a date string as
// stored; "bool" Yes/No; "status", "type", "mode", "recoverable", "deduction"
// and "word" the label of a request status, request type, payment mode,
// recoverable category, deduction kind or other code; "option" the label of
// a Configuration choice; "skip" never listed;
// "user", "project", "head", "vendor", "role" and "request" an id (or a list
// of ids) shown as the record's name; "payment" a payment id as PAY-n.
type auditField struct{ Key, Label, Kind, Name string }

// auditNameKinds are the id kinds whose names AuditNames can look up.
var auditNameKinds = map[string]bool{"user": true, "project": true, "head": true, "vendor": true, "role": true, "request": true}

// auditCommonFields describe keys several entities share. An entity's own
// table comes first and wins for a key both name.
var auditCommonFields = []auditField{
	{"name", "Name", "", ""}, {"code", "Code", "", ""}, {"description", "Description", "", ""},
	{"amount", "Amount", "money", ""}, {"month", "Month", "", ""}, {"reason", "Reason", "", ""},
	{"note", "Note", "", ""}, {"active", "Active", "bool", ""}, {"sort_order", "Sort order", "", ""},
	{"status", "Status", "word", ""}, {"lines", "Budget lines", "", ""},
	// Never listed: the row's own id and timestamps, and the snapshot format.
	{"id", "", "skip", ""}, {"created_at", "", "skip", ""}, {"updated_at", "", "skip", ""}, {"audit_version", "", "skip", ""},
}

// auditEntityFields are each entity's own snapshot keys, in display order.
// Keys match whatever their spelling: "ProcessingBy" and "processing_by" are
// one key (auditKey), so a request's Go-struct snapshots and the small maps
// some actions record share one table.
var auditEntityFields = map[string][]auditField{
	"payment_request": {
		{"Number", "Request number", "", ""}, {"Status", "Status", "status", ""}, {"Type", "Type", "type", ""},
		{"Treatment", "Treatment", "word", ""}, {"RecoverableCategory", "Recoverable category", "recoverable", ""},
		{"ProjectID", "Project", "project", "Project"}, {"HeadID", "Head", "head", "Head"},
		{"VendorID", "Vendor", "vendor", "Vendor"}, {"VendorPayee", "Payee", "", ""},
		{"ShortTitle", "Short title", "", ""}, {"Amount", "Amount", "money", ""}, {"Purpose", "Purpose", "", ""},
		{"NeededBy", "Needed by", "date", ""}, {"InvoiceNo", "Invoice number", "", ""},
		{"InvoiceDate", "Invoice date", "date", ""}, {"ExpenseDate", "Expense date", "date", ""},
		{"AdvanceReason", "Advance reason", "", ""}, {"Counterparty", "Counterparty", "", ""},
		{"ExpectedReturnDate", "Expected return date", "date", ""}, {"RepaymentNotes", "Repayment notes", "", ""},
		{"Urgent", "Urgent", "bool", ""}, {"UrgencyReason", "Urgency reason", "", ""},
		{"AttachmentExceptionReason", "Reason for no document", "", ""},
		{"duplicate_override_reason", "Reason for raising a possible duplicate", "", ""},
		{"RequesterID", "Requester", "user", "RequesterName"}, {"ManagerID", "Approver", "user", "ManagerName"},
		{"ApprovedAmount", "Approved amount", "money", ""}, {"ApprovedBy", "Approved by", "user", "ApprovedByName"},
		{"ApprovedAt", "Approved at", "time", ""}, {"DecisionReason", "Decision note", "", ""},
		{"CancelReason", "Cancellation reason", "", ""}, {"PreCancelStatus", "Status before cancellation", "status", ""},
		{"OnHold", "On hold", "bool", ""}, {"HoldReason", "Hold reason", "", ""}, {"HoldAnswered", "Hold answered", "bool", ""},
		{"ProcessingBy", "Reserved by", "user", "ProcessingByName"}, {"ProcessingAt", "Reserved at", "time", ""},
		{"ConcernOpen", "Concern open", "bool", ""},
		{"VerbalHow", "Verbal approval given", "word", ""}, {"VerbalOn", "Verbal approval on", "date", ""},
		{"VerbalNote", "Verbal approval note", "", ""},
		{"VerbalRecordedBy", "Verbal approval recorded by", "user", "VerbalRecordedByName"},
		{"VerbalCheckedBy", "Verbal approval checked by", "user", "VerbalCheckedByName"},
		{"VerbalApproverID", "Verbal approval given by", "user", "VerbalApproverName"},
		{"VerbalDisputedAt", "Verbal approval disputed at", "time", ""}, {"VerbalDisputeNote", "Dispute note", "", ""},
		{"VerbalBarAt", "Never to be paid on a verbal approval since", "time", ""}, {"VerbalBarByName", "Verbal approval disputed by", "", ""},
		{"VerbalBarNote", "Disputed verbal approval note", "", ""},
		{"VerbalLapsedAt", "Verbal approval lapsed at", "time", ""}, {"VerbalLapseReason", "Why the verbal approval lapsed", "", ""},
		{"PaidOnVerbal", "Paid on verbal approval", "bool", ""}, {"ApprovalRecordedAt", "Approval recorded at", "time", ""},
		{"AccountsReviewedBy", "Approved for payment by", "user", "AccountsReviewedByName"},
		{"AccountsReviewedAt", "Approved for payment at", "time", ""},
		{"AssignedBy", "Assigned by", "user", "AssignedByName"}, {"AssignNote", "Note to the assignee", "", ""},
		{"SelfReviewBy", "Reviewed under the separation-of-duties exception by", "user", "SelfReviewByName"},
		{"SelfReviewAt", "Reviewed under the exception at", "time", ""},
		{"SelfReviewReason", "Reason for reviewing a request they approved", "", ""}, {"SelfReviewTold", "", "skip", ""},
		{"StatutoryCategory", "Statutory category", "word", ""}, {"StatutoryPeriod", "Statutory period", "", ""},
		{"ChallanRef", "Challan reference", "", ""}, {"PenaltyAmount", "Interest or penalty", "money", ""},
		{"PaidAmount", "Paid so far", "money", ""}, {"payment_id", "Payment", "payment", ""},
		{"Deductions", "Deductions", "", ""}, {"Kind", "Kind", "deduction", ""}, {"Section", "Section", "", ""},
		{"Rate", "Rate", "", ""},
		{"outstanding", "Outstanding", "money", ""}, {"occurred_on", "Date", "date", ""}, {"reference", "Reference", "", ""},
		{"source", "Raised again from", "", ""}, {"name", "Document", "", ""}, {"comment_id", "", "skip", ""},
		{"reminder", "Reminder", "", ""}, {"recipients", "Recipients", "", ""}, {"emailed", "Emailed", "bool", ""},
		{"sent_at", "Sent at", "time", ""},
		// A settlement records whether a payment destination was recorded and
		// whether a changed one was confirmed, never the details (FIX3); a
		// reversal records what had been paid and the deduction lines it put
		// back. The bank revision is an internal counter.
		{"destination_recorded", "Payment destination recorded", "bool", ""},
		{"bank_change_confirmed", "Changed bank details confirmed with the vendor", "bool", ""},
		{"bank_revision", "", "skip", ""}, {"paid", "Paid so far", "money", ""},
		{"deduction_lines_restored", "Deduction lines restored", "", ""},
		// Joined from other records or derived when the snapshot was taken, so
		// a change there is not a change to the request.
		{"RecoverableCategoryID", "", "skip", ""}, {"VendorGSTIN", "", "skip", ""}, {"VendorInactive", "", "skip", ""},
		{"RequesterInactive", "", "skip", ""}, {"ManagerInactive", "", "skip", ""}, {"ReminderLastSent", "", "skip", ""}, {"SubmittedAt", "Submitted at", "time", ""},
	},
	"payment": {
		{"ProjectID", "Project", "project", "Project"}, {"HeadID", "Head", "head", "Head"},
		{"PaidOn", "Paid on", "date", ""}, {"Amount", "Amount", "money", ""}, {"VendorPayee", "Paid to", "", ""},
		{"PaymentMode", "Payment mode", "mode", ""}, {"InvoiceNo", "Invoice number", "", ""},
		{"ReferenceNo", "Reference number", "", ""}, {"Remarks", "Remarks", "", ""},
		{"EnteredBy", "Entered by", "user", "EnteredByName"}, {"UpdatedBy", "Edited by", "user", ""},
		{"VoidedBy", "Voided by", "user", "VoidedByName"}, {"VoidReason", "Void reason", "", ""}, {"VoidedAt", "Voided at", "time", ""},
		{"RequestID", "Request", "request", ""}, {"Settlement", "Settlement", "word", ""},
		{"PartialReason", "Partial payment reason", "", ""}, {"DeductionsTotal", "Deductions", "money", ""},
		{"name", "Document", "", ""},
		{"Treatment", "", "skip", ""}, {"PaidOnVerbal", "", "skip", ""}, {"ApprovalRecordedAt", "", "skip", ""},
		{"VerbalDisputedAt", "", "skip", ""}, {"RequestFirstPaidOn", "", "skip", ""}, {"SplitTotal", "", "skip", ""}, {"SplitHeads", "", "skip", ""},
		// The payee's current name, joined when read: a rename is not a change
		// to the payment.
		{"Payee", "", "skip", ""},
	},
	"budget": {{"HeadID", "Head", "head", ""}, {"Month", "Month", "", ""}, {"Amount", "Amount", "money", ""}},
	"budget_month": {
		{"month", "Month", "", ""}, {"source_month", "Copied from", "", ""}, {"copied_budgets", "Budgets copied", "", ""},
		{"locked", "Locked", "bool", ""}, {"readOnly", "Retired", "bool", ""}, {"projects", "Projects", "", ""},
		{"heads", "Heads", "", ""}, {"revision", "", "skip", ""}, {"exists", "", "skip", ""},
		// Publish and delete-draft record the month's total in paise.
		{"budget", "Budget", "money", ""}, {"budgets", "Budgets", "", ""},
	},
	"head":    {{"project_id", "Project", "project", ""}, {"name", "Name", "", ""}, {"due_day", "Due day", "", ""}},
	"project": {{"name", "Name", "", ""}},
	"user": {
		{"name", "Name", "", ""}, {"email", "Email", "", ""}, {"role", "Role", "word", ""}, {"active", "Active", "bool", ""},
		{"role_ids", "Roles", "role", ""}, {"default_approver_id", "Default approver", "user", ""},
		{"password_changed", "Password changed", "bool", ""},
	},
	"role":                 {{"name", "Name", "", ""}, {"description", "Description", "", ""}, {"source", "Copied from", "", ""}},
	"recoverable_category": {{"requires_project", "Needs a project", "bool", ""}, {"requires_counterparty", "Needs a counterparty", "bool", ""}},
	"statutory_category":   {{"period_kind", "Period", "word", ""}, {"budget_scope", "Budget scope", "word", ""}, {"default_authority", "Default authority", "", ""}},
	"notification_setting": {
		{"email_enabled", "Email on", "bool", ""}, {"to_recipients", "To", "", ""}, {"cc_recipients", "Cc", "", ""},
		{"include_requester", "Include the requester", "bool", ""}, {"include_manager", "Include the approver", "bool", ""},
		{"include_accounts", "Include Accounts", "bool", ""}, {"subject_template", "Subject", "", ""}, {"body_template", "Body", "", ""},
	},
	"month_lock": {{"month", "Month", "", ""}, {"reason", "Reason", "", ""}},
	// Configuration settings are named by the screen's own labels (FIX3).
	"app_setting": append([]auditField{{store.SettingAccountsReview, "Accounts review", "bool", ""},
		{store.SettingSelfReviewException, "Let an Accounts Manager review a request they approved", "bool", ""}}, configAuditFields()...),
}

// auditKey is the spelling-free form of a snapshot key: lower case with no
// underscores, so "ProcessingBy" and "processing_by" match.
func auditKey(key string) string { return strings.ToLower(strings.ReplaceAll(key, "_", "")) }

// auditFieldTable is one entity's fields by auditKey, with their order.
type auditFieldTable struct {
	byKey map[string]auditField
	order map[string]int
}

// auditFieldTables index auditEntityFields (plus auditCommonFields) once.
var auditFieldTables = func() map[string]auditFieldTable {
	out := map[string]auditFieldTable{}
	build := func(entity string, fields []auditField) {
		t := auditFieldTable{byKey: map[string]auditField{}, order: map[string]int{}}
		for _, f := range append(slices.Clone(fields), auditCommonFields...) {
			k := auditKey(f.Key)
			if _, dup := t.byKey[k]; !dup {
				t.byKey[k], t.order[k] = f, len(t.order)
			}
		}
		out[entity] = t
	}
	for entity, fields := range auditEntityFields {
		build(entity, fields)
	}
	build("", nil)
	return out
}()

// auditTable is entity's field table; an entity without one gets the common
// fields alone.
func auditTable(entity string) auditFieldTable {
	if t, ok := auditFieldTables[entity]; ok {
		return t
	}
	return auditFieldTables[""]
}

// auditLeaf is one listed value of a snapshot: its path (for matching the
// same value on the other side), its label, its field, the value as decoded
// from JSON, and the name the snapshot itself holds for an id ("" if none).
// Nested is set inside a list, where a value missing on one side was added
// or removed.
type auditLeaf struct {
	path, label string
	field       auditField
	value       any
	named       string
	nested      bool
}

// auditFlatten lists the values of one snapshot object in display order:
// fields of the table first, then unknown keys sorted. An object inside the
// snapshot adds its keys under its label; a list of objects adds each element
// under its name (or description), or "<label> n" when it has neither; a
// list of plain values stays one value.
func auditFlatten(t auditFieldTable, obj map[string]any) []auditLeaf {
	var out []auditLeaf
	var walk func(path, label string, obj map[string]any, nested bool, skipKey string)
	walk = func(path, label string, obj map[string]any, nested bool, skipKey string) {
		keys := slices.Collect(maps.Keys(obj))
		rank := func(k string) int {
			if i, ok := t.order[auditKey(k)]; ok {
				return i
			}
			return len(t.order)
		}
		slices.SortFunc(keys, func(a, b string) int { return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b)) })
		// A key that holds the name behind an id field present here is
		// shown as that field's value, not on its own.
		consumed := map[string]bool{auditKey(skipKey): skipKey != ""}
		for _, k := range keys {
			if f, ok := t.byKey[auditKey(k)]; ok && f.Name != "" {
				consumed[auditKey(f.Name)] = true
			}
		}
		for _, k := range keys {
			f, known := t.byKey[auditKey(k)]
			if !known {
				f = auditField{Key: k, Label: entityText(k)}
			}
			if f.Kind == "skip" || consumed[auditKey(k)] {
				continue
			}
			p, l := path+"/"+k, f.Label
			if label != "" {
				l = label + " › " + f.Label
			}
			switch v := obj[k].(type) {
			case map[string]any:
				walk(p, l, v, nested, "")
				continue
			case []any:
				if slices.ContainsFunc(v, func(e any) bool { _, isObj := e.(map[string]any); return isObj }) {
					seen := map[string]int{}
					for i, e := range v {
						elem, _ := e.(map[string]any)
						seg, key := auditElementName(elem)
						elemLabel := l + " " + strconv.Itoa(i+1)
						if seg != "" {
							elemLabel = cmp.Or(label, f.Label) + " › " + seg
						}
						// Two elements of one name are told apart by count.
						seen[seg]++
						walk(p+"/"+seg+"#"+strconv.Itoa(seen[seg]), elemLabel, elem, true, key)
					}
					continue
				}
			}
			leaf := auditLeaf{path: p, label: l, field: f, value: obj[k], nested: nested}
			if f.Name != "" {
				leaf.named, _ = obj[f.Name].(string)
			}
			out = append(out, leaf)
		}
	}
	walk("", "", obj, false, "")
	return out
}

// auditElementName is how a list element is named in labels: its name, else
// its description, with the key it came from ("" when it has neither).
func auditElementName(elem map[string]any) (name, key string) {
	for k, v := range elem {
		if s, ok := v.(string); ok && s != "" && (auditKey(k) == "name" || auditKey(k) == "description") {
			if name == "" || auditKey(k) == "name" {
				name, key = s, k
			}
		}
	}
	return name, key
}

// auditParse reads one snapshot. ok is false for text that is not a JSON
// object; an empty or "null" snapshot is a nil map with ok true.
func auditParse(s string) (map[string]any, bool) {
	if !hasText(s) {
		return nil, true
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(s), &obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

// auditIDs returns the ids an id value holds: one number, or a list of them.
func auditIDs(v any) []int64 {
	switch v := v.(type) {
	case float64:
		if v > 0 && v == float64(int64(v)) {
			return []int64{int64(v)}
		}
	case []any:
		var out []int64
		for _, e := range v {
			out = append(out, auditIDs(e)...)
		}
		return out
	}
	return nil
}

// auditNameIDs collects, by kind, the ids on these audit rows whose names the
// snapshots do not already hold, for one AuditNames lookup per page.
func auditNameIDs(entries []store.AuditEntry) map[string][]int64 {
	seen := map[string]map[int64]bool{}
	out := map[string][]int64{}
	for _, e := range entries {
		if auditUsesOwnHelper(e) {
			continue
		}
		t := auditTable(e.EntityType)
		for _, side := range []string{e.BeforeJSON, e.AfterJSON} {
			obj, _ := auditParse(side)
			for _, leaf := range auditFlatten(t, obj) {
				kind := leaf.field.Kind
				if !auditNameKinds[kind] || leaf.named != "" {
					continue
				}
				for _, id := range auditIDs(leaf.value) {
					if seen[kind] == nil {
						seen[kind] = map[int64]bool{}
					}
					if !seen[kind][id] {
						seen[kind][id] = true
						out[kind] = append(out[kind], id)
					}
				}
			}
		}
	}
	return out
}

// auditNames are the names AuditNames read for one page, by kind and id.
type auditNames map[string]map[int64]string

// auditNamesFor reads the names behind the ids on one page of audit rows,
// with one query per kind of record for the whole page.
func (a *App) auditNamesFor(ctx context.Context, entries []store.AuditEntry) (auditNames, error) {
	names, err := a.st.AuditNames(ctx, auditNameIDs(entries))
	return auditNames(names), err
}

// auditEmpty reports whether a leaf holds no value: null, "", a zero time or
// an empty list, or an id of 0 (Go's "no row"). False and 0 are values and
// are shown, so a deactivation or an amount of ₹0 is never lost.
func auditEmpty(leaf auditLeaf) bool {
	switch v := leaf.value.(type) {
	case nil:
		return true
	case string:
		return v == "" || strings.HasPrefix(v, "0001-01-01")
	case float64:
		return v == 0 && (auditNameKinds[leaf.field.Kind] || leaf.field.Kind == "payment")
	case []any:
		return len(v) == 0
	}
	return false
}

// auditTimeLayouts are the timestamp forms snapshots hold: Go's JSON time
// and SQLite's CURRENT_TIMESTAMP (UTC).
var auditTimeLayouts = []string{time.RFC3339Nano, time.DateTime}

// auditSameIDs reports whether two leaves of a named kind (roles, users…)
// hold the same ids, in any order.
func auditSameIDs(a, b auditLeaf) bool {
	if !auditNameKinds[a.field.Kind] {
		return false
	}
	x, xok := a.value.([]any)
	y, yok := b.value.([]any)
	if !xok || !yok || len(x) != len(y) {
		return false
	}
	ids := func(list []any) []string {
		out := make([]string, len(list))
		for i, v := range list {
			out[i] = auditRaw(v)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(ids(x), ids(y))
}

// auditValue shows one snapshot value as its field's kind says.
func auditValue(leaf auditLeaf, names auditNames) string {
	v := leaf.value
	// No default approver is stored as null, or as 0 on older rows.
	if leaf.field.Key == "default_approver_id" && auditEmpty(leaf) {
		return "None"
	}
	if v == nil || v == "" {
		return "Not set"
	}
	switch kind := leaf.field.Kind; kind {
	case "money":
		if f, ok := v.(float64); ok {
			return money.FormatPaise(int64(f))
		}
	case "time":
		if s, ok := v.(string); ok {
			for _, layout := range auditTimeLayouts {
				if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
					if t.Year() <= 1 {
						return "Not set"
					}
					return dateText(t)
				}
			}
		}
	case "bool":
		switch v {
		case true, float64(1), "1", "true":
			return "Yes"
		case false, float64(0), "0", "false":
			return "No"
		}
	case "status", "type", "mode", "recoverable", "deduction", "word":
		if s, ok := v.(string); ok {
			return map[string]func(string) string{
				"status": requestStatusText, "type": typeLabel, "mode": paymentModeText,
				"recoverable": recoverableLabel, "deduction": deductionKindText, "word": entityText,
			}[kind](s)
		}
	case "option":
		if s, ok := v.(string); ok {
			if label, found := configOptionLabel(leaf.field.Key, s); found {
				return label
			}
		}
	case "payment":
		if ids := auditIDs(v); len(ids) == 1 {
			return "PAY-" + strconv.FormatInt(ids[0], 10)
		}
	default:
		if auditNameKinds[kind] {
			if leaf.named != "" {
				return leaf.named
			}
			if ids := auditIDs(v); len(ids) > 0 {
				shown := make([]string, len(ids))
				for i, id := range ids {
					shown[i] = names[kind][id]
					if shown[i] == "" {
						shown[i] = "#" + strconv.FormatInt(id, 10)
					}
				}
				return strings.Join(shown, ", ")
			}
		}
	}
	return auditRaw(v)
}

// auditRaw shows a value with no kind: text as stored, numbers in full,
// true/false as Yes/No, a list joined with commas, anything else as JSON.
func auditRaw(v any) string {
	switch v := v.(type) {
	case nil:
		return "Not set"
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		if v {
			return "Yes"
		}
		return "No"
	case []any:
		if len(v) == 0 {
			return "Not set"
		}
		parts := make([]string, len(v))
		for i, e := range v {
			parts[i] = auditRaw(e)
		}
		return strings.Join(parts, ", ")
	}
	out, _ := json.Marshal(v)
	return string(out)
}

// auditUsesOwnHelper reports whether a row is worded by its entity's own
// helper: every vendor row, and a role row that records permissions.
func auditUsesOwnHelper(e store.AuditEntry) bool {
	if e.EntityType == "vendor" {
		return true
	}
	if e.EntityType != "role" {
		return false
	}
	after, _ := auditParse(e.AfterJSON)
	_, ok := after["permissions"]
	return ok
}

// auditUnreadable is shown for a snapshot that is not a JSON object.
const auditUnreadable = "These details could not be read. Technical details shows them as recorded."

// auditChanges words what one audit row recorded, one line each, for the
// audit log and a payment's own trail. Vendor and role permission rows use
// their own helpers. Otherwise, with both snapshots, each changed value reads
// "Label: old → new"; with only the after snapshot (a create) each value
// that is set reads "Label: value", and with only the before snapshot (a
// delete) each value it had. Money shows in rupees, times in local time, ids
// as names (from the snapshot, else names), and a key no table knows as its
// own words with its value as stored. A row without snapshots has no lines.
func auditChanges(e store.AuditEntry, names auditNames) []string {
	if e.EntityType == "vendor" {
		return vendorAuditChanges(e)
	}
	if auditUsesOwnHelper(e) {
		return roleAuditChanges(e)
	}
	before, okBefore := auditParse(e.BeforeJSON)
	after, okAfter := auditParse(e.AfterJSON)
	if !okBefore || !okAfter {
		return []string{auditUnreadable}
	}
	if before == nil && after == nil {
		return nil
	}
	t := auditTable(e.EntityType)
	beforeLeaves, afterLeaves := auditFlatten(t, before), auditFlatten(t, after)
	var out []string
	if before == nil || after == nil {
		for _, leaf := range append(beforeLeaves, afterLeaves...) {
			if !auditEmpty(leaf) {
				out = append(out, leaf.label+": "+auditValue(leaf, names))
			}
		}
		return out
	}
	old := map[string]auditLeaf{}
	for _, leaf := range beforeLeaves {
		old[leaf.path] = leaf
	}
	for _, now := range afterLeaves {
		was, had := old[now.path]
		delete(old, now.path)
		switch {
		case !had && auditEmpty(now):
		case !had && now.field.Kind == "bool" && auditValue(now, names) == "No":
			// A flag recorded only on the after side and off ("Password
			// changed: No" on older user rows) changed nothing (V-adm-20).
		case !had && now.nested:
			out = append(out, now.label+": Not set → "+auditValue(now, names))
		case !had:
			out = append(out, now.label+": "+auditValue(now, names))
		case auditEmpty(was) && auditEmpty(now):
			// Both not set (null beside ""): no change to show.
		case auditSameIDs(was, now):
			// The same ids in another order (older user rows listed the roles
			// in form order after, sorted before; V-adm-20).
		case auditRaw(was.value) != auditRaw(now.value):
			out = append(out, now.label+": "+auditValue(was, names)+" → "+auditValue(now, names))
		}
	}
	for _, was := range beforeLeaves {
		if _, gone := old[was.path]; !gone {
			continue
		}
		if auditEmpty(was) {
			continue
		}
		if was.nested {
			out = append(out, was.label+": "+auditValue(was, names)+" → Not set")
		} else {
			out = append(out, was.label+": "+auditValue(was, names))
		}
	}
	if len(out) == 0 {
		return []string{"No field values changed."}
	}
	return out
}

// auditSummary is an audit row's summary as shown. A backup row written
// before backups were audited by file name alone names the whole server
// path; only the file name is shown. A Configuration save lists its settings
// by their labels on the screen, not their keys (FIX3). The stored row is
// never changed.
func auditSummary(e store.AuditEntry) string {
	if rest, ok := strings.CutPrefix(e.Summary, "Created backup "); ok && e.EntityType == "backup" {
		return "Created backup " + filepath.Base(rest)
	}
	const configPrefix = "Updated configuration: "
	if rest, ok := strings.CutPrefix(e.Summary, configPrefix); ok && e.EntityType == "app_setting" {
		keys := strings.Split(rest, ", ")
		for i, key := range keys {
			if field, found := configFieldByKey(key); found {
				keys[i] = field.Label
			}
		}
		return configPrefix + strings.Join(keys, ", ")
	}
	return e.Summary
}

// deductionKindText names a deduction kind ("TDS"), or, for a kind that is
// not a deduction's (a recovery's "refund"), its own words.
func deductionKindText(kind string) string {
	if label := store.DeductionKindLabel(kind); label != kind {
		return label
	}
	return entityText(kind)
}
