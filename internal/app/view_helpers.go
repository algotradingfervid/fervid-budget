package app

import (
	"encoding/json"
	"fmt"
	"html/template"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// Template helpers for the request, payment and recoverable screens. Each one
// turns a stored value (a status, an audit action, a time, an amount) into the
// words or CSS class a person sees. They are registered in the template
// FuncMap, so every screen spells a status or an action the same way.

// Waiting is the "waiting on" line of a request: a short sentence naming who
// must act next, and a CSS class ("you" when it is the reader, "closed" or
// "done" when nobody has to act).
type Waiting struct {
	Text  string
	Class string
}

// waitingOn works out the "waiting on" line for req as seen by viewerID. The
// request list, the approvals queue and the request page all use it.
//
// Money paid on a verbal approval the approver has not yet recorded also waits
// on that approver (R1-13). The line promises them the Record approval step
// only when perms, the reader's permissions, hold approval:approve, which the
// page's button needs; otherwise it says neutrally that the approval is still
// to be recorded. perms is required, so a template that forgets it fails when
// drawn; nil (a signed-out reader) gets the neutral wording. On hold the
// approver reads the requester's step and their own. Once nothing else is
// pending everyone else reads whom it waits on. A turn the reader already has
// keeps its wording.
func waitingOn(req store.Request, viewerID int64, perms store.PermissionSet) Waiting {
	w := waitingOnStatus(req, viewerID, perms)
	if !req.ApprovalToRecord() || w.Class == "you" {
		return w
	}
	if req.ManagerID != viewerID || req.RequesterID == viewerID {
		// An approver who can no longer record it is marked, with who can
		// move it (the stranded rule, decision 3).
		if req.ApproverCannotAct {
			who := req.ManagerName + " (" + cantActMark(req.ManagerInactive) + ") to record their approval. " +
				reassignAdvice(mayReassignApproverWith(perms, viewerID, req), "Use Reassign approval to send it to another approver")
			if w.Class == "done" {
				return Waiting{Text: "Waiting on " + who}
			}
			return Waiting{Text: w.Text + ", and on " + who}
		}
		if w.Class == "done" {
			return Waiting{Text: "Waiting on " + req.ManagerName + " to record their approval"}
		}
		return w
	}
	mayRecord := perms != nil && perms.Can("approval", "approve")
	switch {
	case activeHold(req) && mayRecord:
		return Waiting{Text: w.Text + ", and on you to record your approval", Class: "you"}
	case activeHold(req):
		return Waiting{Text: w.Text + ". Your approval is still to be recorded"}
	case mayRecord:
		return Waiting{Text: "Waiting on you to record your approval", Class: "you"}
	default:
		return Waiting{Text: "Your approval is still to be recorded"}
	}
}

// waitingOnStatus is the "waiting on" line that req's status alone gives.
// perms, the reader's, only choose the advice on a request waiting on
// someone who can no longer act (reassignAdvice).
func waitingOnStatus(req store.Request, viewerID int64, perms store.PermissionSet) Waiting {
	you := Waiting{Text: "Waiting on you", Class: "you"}
	// Money paid on a verbal approval its giver disputed waits for an
	// administrator to reverse it, whatever else is true: nothing more is
	// paid on it, it is neither approved for payment nor sent back, and a
	// hold's answer would not move it (store.WaitsForReversal, N1).
	if req.WaitsForReversal() {
		return Waiting{Text: "Waiting on an administrator to reverse its payments"}
	}
	// An approved request on hold waits on the requester to answer Accounts'
	// question, whatever else is true, and then on Accounts to read the reply.
	if activeHold(req) {
		if req.HoldAnswered {
			whose := req.RequesterName + "'s"
			if req.RequesterID == viewerID {
				whose = "your"
			}
			return Waiting{Text: "Waiting on Accounts to read " + whose + " reply"}
		}
		if req.RequesterID == viewerID {
			return you
		}
		text := "Waiting on " + req.RequesterName + " to clarify"
		if req.RequesterCannotAct {
			text = "Waiting on " + req.RequesterName + " (" + cantActMark(req.RequesterInactive) + ") to clarify. Accounts can release it, or the approver can cancel it"
		}
		// A hold kept by an accountant who can no longer act is listed as
		// stranded for that too, so the line says why (r2e-U1).
		if req.HolderCannotAct && req.ProcessingByName != "" {
			text += ". It is held by " + req.ProcessingByName + " (Accounts, " + cantActMark(req.HolderAccountInactive) + "). " +
				reassignAdvice(mayHandOnWith(perms, viewerID, req), "Use Reassign to hand it to someone who can pay it")
		}
		return Waiting{Text: text}
	}
	switch req.Status {
	case "pending", "cancellation_requested":
		if req.ManagerID == viewerID && !req.ApproverCannotAct {
			return you
		}
		return approverWaiting(req, viewerID, perms)
	case "returned":
		if req.RequesterID == viewerID {
			return you
		}
		if req.RequesterCannotAct {
			return Waiting{Text: "Waiting on " + req.RequesterName + " (" + cantActMark(req.RequesterInactive) + "). The approver or an administrator can reject it with a reason"}
		}
		return Waiting{Text: "Waiting on " + req.RequesterName}
	case "approved":
		return Waiting{Text: "Waiting on Accounts"}
	case "accounts_review":
		return Waiting{Text: "Waiting on the Accounts Manager"}
	case "rejected":
		return Waiting{Text: "Closed. Raise a new request if needed", Class: "closed"}
	case "withdrawn":
		return Waiting{Text: "Withdrawn by the requester", Class: "closed"}
	case "cancelled":
		return Waiting{Text: "Cancelled. Nothing can be paid against it", Class: "closed"}
	case "processing":
		if req.ProcessingBy != nil && *req.ProcessingBy == viewerID {
			return you
		}
		// Name the accountant who reserved it, when the name was loaded. A
		// deactivated holder will never pay it; say so, and who can move it
		// (d-L05).
		if req.ProcessingByName != "" && req.HolderCannotAct {
			return Waiting{Text: "Waiting on " + req.ProcessingByName + " (Accounts, " + cantActMark(req.HolderAccountInactive) + "). " +
				reassignAdvice(mayHandOnWith(perms, viewerID, req), "Use Reassign to hand it to someone who can pay it")}
		}
		if req.ProcessingByName != "" {
			return Waiting{Text: "Waiting on " + req.ProcessingByName + " (Accounts)"}
		}
		return Waiting{Text: "Waiting on Accounts"}
	case "partial_review":
		// With an open concern both must act: the accountant holding it must
		// answer, then the approver decides.
		if req.ConcernOpen {
			switch {
			case req.ProcessingBy != nil && *req.ProcessingBy == viewerID:
				return you
			case req.ManagerID == viewerID:
				return Waiting{Text: "Waiting on you and Accounts", Class: "you"}
			default:
				return Waiting{Text: "Waiting on " + req.ManagerName + " and Accounts"}
			}
		}
		if req.ManagerID == viewerID && !req.ApproverCannotAct {
			return you
		}
		return approverWaiting(req, viewerID, perms)
	case "completed", "completed_partial":
		return Waiting{Text: "Nothing pending", Class: "done"}
	default:
		return Waiting{}
	}
}

// cantActMark is how a waiting line marks someone who can no longer act on
// the step it waits for (the one can-act test, store/stranded_requests.go):
// "inactive" for a deactivated account, else "can't act" (a lost grant or
// scope).
func cantActMark(inactive bool) string {
	if inactive {
		return "inactive"
	}
	return "can't act"
}

// askAdminToReassign closes a waiting line naming someone who can no longer
// act on the request, for a reader who may not move it themselves.
const askAdminToReassign = "Ask an administrator to reassign it"

// reassignAdvice closes that waiting line: the reader who may move the
// request (the same rule as the Reassign button they are shown) is told to
// use it, and everyone else to ask an administrator (F10).
func reassignAdvice(mayReassign bool, useButton string) string {
	if mayReassign {
		return useButton
	}
	return askAdminToReassign
}

// declineReturnsTo says where declining a cancellation of req sends it, as
// it reads after "it returns to": the status the decline restores
// (pre_cancel_status while a cancellation is pending, DecideCancellation),
// or req's own status on the requester's cancel page before one is asked.
// A request held to pay goes back to its holder; one whose holder is
// deactivated (holderInactiveSQL, the stranded rule) is said to need
// reassigning. The cancel page, the approver's decision page and its
// decline sheet all say it this way (F4).
//
// A request on hold goes back on hold (N4), as store.AfterDecline tells the
// notice's readers: while the cancellation is pending the hold is suspended
// with its question kept (hold_reason), which DecideCancellation restores
// on a decline. viewerID, the reader, reads "you" for themselves as the
// requester.
func declineReturnsTo(req store.Request, viewerID int64) template.HTML {
	status := req.Status
	if status == "cancellation_requested" {
		status = req.PreCancelStatus
	}
	if declineRestoresHold(req) {
		who := template.HTMLEscapeString(req.RequesterName)
		if req.RequesterID == viewerID {
			who = "you"
		}
		return template.HTML("<b>On hold</b>, waiting on " + who + " to answer Accounts' question before it can be paid")
	}
	switch status {
	case "accounts_review":
		return "<b>Accounts review</b> and the Accounts Manager can proceed"
	case "processing":
		holder := "the accountant holding it"
		if req.ProcessingByName != "" {
			holder = template.HTMLEscapeString(req.ProcessingByName)
		}
		if req.HolderAccountInactive {
			return template.HTML(holder + " (Accounts, inactive), so it will need reassigning to someone who can pay it")
		}
		return template.HTML(holder + ", who can go on paying it")
	}
	return "<b>Approved — awaiting payment</b> and Accounts can proceed"
}

// declineRestoresHold reports whether declining a cancellation of req puts
// it back on hold: one on hold now (the requester's cancel page), or, while
// the cancellation is pending, one whose suspended hold kept its question
// (hold_reason), which DecideCancellation restores on a decline.
func declineRestoresHold(req store.Request) bool {
	if req.Status == "cancellation_requested" {
		return req.HoldReason != ""
	}
	return activeHold(req)
}

// declineSubmit is the decline sheet's button, saying what the decline does:
// a held request stays on hold, anything else is unfrozen to be paid.
func declineSubmit(req store.Request) string {
	if declineRestoresHold(req) {
		return "Decline (stays on hold)"
	}
	return "Decline and unfreeze"
}

// approverWaiting is the waiting line of a request waiting on its approver,
// read by someone else. An approver who will never act, deactivated
// (V-req-22) or no longer allowed to approve (d-L05), is marked so, with who
// can move it: the reader, with Reassign approval, or an administrator.
func approverWaiting(req store.Request, viewerID int64, perms store.PermissionSet) Waiting {
	advice := func() string {
		return reassignAdvice(mayReassignApproverWith(perms, viewerID, req), "Use Reassign approval to send it to another approver")
	}
	switch {
	case req.ManagerInactive:
		return Waiting{Text: "Waiting on " + req.ManagerName + " (inactive). " + advice()}
	case req.ApproverCannotAct:
		return Waiting{Text: "Waiting on " + req.ManagerName + " (can't act). " + advice()}
	}
	return Waiting{Text: "Waiting on " + req.ManagerName}
}

// sentence shows a message on its own as a sentence: a capital first letter
// and a closing full stop. friendly() keeps the store's lower-case wording
// because screens also embed it mid-line; the page's error banner does not.
// A message already closed by . ! ? or …, also inside a closing quote or
// bracket (`name "Foo."`), gets no second full stop.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	if !strings.ContainsAny(lastRuneBefore(s, `"'”’)]`), ".!?…") {
		s += "."
	}
	return upperFirst(s)
}

// withStop closes typed text (a reason, a note) with a full stop unless it
// already ends with . ! ? or …, also inside a closing quote or bracket, as
// sentence does; unlike sentence it leaves the first letter as typed.
func withStop(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(lastRuneBefore(s, `"'”’)]`), ".!?…") {
		return s
	}
	return s + "."
}

// lastRuneBefore is the last rune of s that is not one of the closing runes in
// skip, as a string; empty when s holds nothing else.
func lastRuneBefore(s, skip string) string {
	for s != "" {
		r, size := utf8.DecodeLastRuneInString(s)
		if !strings.ContainsRune(skip, r) {
			return string(r)
		}
		s = s[:len(s)-size]
	}
	return ""
}

// pillClasses are the `.pill` CSS classes whose name differs from the status.
// Every other status is its own class name.
var pillClasses = map[string]string{
	"pending":                "awaiting",
	"accounts_review":        "review no-dot", // the mock-up draws it without a dot everywhere
	"cancellation_requested": "cancelreq",
	"withdrawn":              "cancelled",
	"partial_review":         "partial",
	"completed_partial":      "completed-partial",
}

// pillClass is the `.pill` CSS class for a request status.
func pillClass(status string) string {
	if class, ok := pillClasses[status]; ok {
		return class
	}
	return status
}

// requestStatusText is the status as a person reads it (store.RequestStatusText).
// (statusText is a different helper, for the budget grid.)
func requestStatusText(status string) string { return store.RequestStatusText(status) }

// Pill is a status pill: its CSS class and its text.
type Pill struct{ Class, Text string }

// statusPill is the pill for a request. A request on hold reads "On hold"
// whatever its status (ruling R4-12): the hold is what blocks payment, so no
// list may say payment is pending. Three more cases need more than the status:
// money paid on a verbal approval the approver has not yet recorded reads
// "Paid · approval to be recorded" (CR-01) while it is approved (or in Accounts
// review), processing or completed; any other status keeps its own pill,
// a reserved request names who has it ("With Accounts — taken by you"), and a
// partial review with an open concern reads "Partial — under discussion".
// Every screen showing a request's pill uses this.
func statusPill(req store.Request, viewerID int64) Pill {
	switch {
	case activeHold(req):
		return Pill{Class: "hold", Text: "On hold"}
	case req.ApprovalToRecord() && req.PaidAmount > 0 &&
		(req.AwaitingPayment() || req.Status == "processing" || req.Status == "completed"):
		return Pill{Class: "paidwait", Text: "Paid · approval to be recorded"}
	case req.Status == "processing" && req.ProcessingByName != "":
		holder := req.ProcessingByName
		if req.ProcessingBy != nil && *req.ProcessingBy == viewerID {
			holder = "you"
		}
		// Assigned by the Accounts Manager (CR-03/05) rather than taken.
		if req.AssignedBy != nil {
			by := req.AssignedByName
			if *req.AssignedBy == viewerID {
				by = "you"
			}
			// The assignee reads it as theirs (mock-up wording).
			if holder == "you" && by != "you" {
				return Pill{Class: "processing", Text: "Assigned to you by " + by}
			}
			return Pill{Class: "processing", Text: requestStatusText(req.Status) + " — assigned to " + holder + " by " + by}
		}
		return Pill{Class: "processing", Text: requestStatusText(req.Status) + " — taken by " + holder}
	case req.Status == "partial_review" && req.ConcernOpen:
		return Pill{Class: "discussion", Text: "Partial — under discussion"}
	default:
		return Pill{Class: pillClass(req.Status), Text: requestStatusText(req.Status)}
	}
}

// rowStatusPill is statusPill for a row of the recoverables list.
func rowStatusPill(row store.RecoverableRow, viewerID int64) Pill {
	return statusPill(store.Request{
		Status:           row.Status,
		ProcessingBy:     row.ProcessingBy,
		ProcessingByName: row.ProcessingByName,
		ConcernOpen:      row.ConcernOpen,
		OnHold:           row.OnHold,
	}, viewerID)
}

// heldStatusText is requestStatusText for a list or export row, which reads
// "On hold" while a hold is in effect, as its pill does (store.HeldStatusText).
func heldStatusText(status string, onHold bool) string { return store.HeldStatusText(status, onHold) }

// typeLabel is the label of a request type, or the type itself if unknown.
func typeLabel(t string) string {
	if label, ok := requestTypeLabels[t]; ok {
		return label
	}
	return t
}

// recoverableCategoryLabels are the names of the six seeded recoverable
// categories. They are used where the category rows are not loaded (the
// "recoverable" template helper and the legacy-deposit warning). Categories an
// admin adds or renames later show their code there instead.
var recoverableCategoryLabels = map[string]string{
	"emd":              "EMD — earnest money deposit",
	"pbg":              "PBG — performance bank guarantee",
	"icd":              "ICD — inter-corporate deposit",
	"employee_advance": "Employee advance",
	"security_deposit": "Security deposit",
	"other":            "Other",
}

// recoverableLabel is the name of a seeded recoverable category, or the code.
func recoverableLabel(code string) string {
	if label, ok := recoverableCategoryLabels[code]; ok {
		return label
	}
	return code
}

// formatLongDate turns a stored YYYY-MM-DD into the date a person would say.
func formatLongDate(iso string) string {
	t, err := time.Parse(time.DateOnly, iso)
	if err != nil {
		return iso
	}
	return t.Format("2 January 2006")
}

// dayLong is a stored timestamp's local day as formatLongDate writes a day,
// "27 November 2026", for a time.Time or *time.Time; nil shows as "".
func dayLong(t any) string {
	switch v := t.(type) {
	case time.Time:
		return v.Local().Format("2 January 2006")
	case *time.Time:
		if v != nil {
			return v.Local().Format("2 January 2006")
		}
	}
	return ""
}

// amountValue formats paise for a money input box, without the ₹ sign (the
// box shows its own). Zero or less gives an empty box.
func amountValue(paise int64) string {
	if paise <= 0 {
		return ""
	}
	return strings.TrimPrefix(money.FormatPaise(paise), "₹")
}

// amountInWordsAsk is amountInWords for a money field that is not the amount
// requested: an empty field shows ask, the field's own prompt (br3-B02), as
// fervid-app.js does from the line's data-empty-words.
func amountInWordsAsk(ask, shown string) string {
	if words := amountInWords(shown); words != amountInWords("") {
		return words
	}
	return ask
}

// amountWordsPattern is moneyValue's amount pattern in fervid-app.js: plain
// digits with an optional decimal part, no exponent and no "+" (V-req-06).
var amountWordsPattern = regexp.MustCompile(`^(\d*)(?:\.(\d*))?$`)

// amountInWords is the line under a money field for the value the field
// shows (as typed, or as amountValue writes it): exactly what fervid-app.js
// writes there (formatMoney, moneyValue and amountInWords), so a refused form
// reads the same with JavaScript off. A value that is not an amount gets the
// script's message for it, and an empty field its prompt.
func amountInWords(shown string) string {
	raw := strings.TrimSpace(shown)
	if rest, ok := strings.CutPrefix(raw, "₹"); ok {
		raw = strings.TrimLeftFunc(rest, unicode.IsSpace)
	}
	raw = strings.ReplaceAll(raw, ",", "")
	const tooLarge = "This amount is too large."
	switch {
	case raw == "":
		return "Enter the amount you are requesting"
	case strings.HasPrefix(raw, "-") || strings.HasPrefix(raw, "−"):
		return "Enter a positive amount; negative amounts are not supported."
	}
	m := amountWordsPattern.FindStringSubmatch(raw)
	if m == nil || !strings.ContainsAny(raw, "0123456789") {
		return "Enter a valid amount using digits and up to two decimal places."
	}
	fraction := m[2]
	if len(fraction) > 2 {
		return "Use no more than two decimal places; the amount has not been rounded."
	}
	digits := strings.TrimLeft(m[1]+fraction+strings.Repeat("0", 2-len(fraction)), "0")
	switch {
	case digits == "":
		return "Enter an amount greater than zero."
	case len(digits) > 19:
		return tooLarge
	}
	paise, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return tooLarge
	}
	// The script spells only rupees it can hold exactly (Number.isSafeInteger).
	if paise/100 > 1<<53-1 {
		return "Amount too large to display in words"
	}
	return money.InWords(paise)
}

// threadDot is the colour class of a line's dot in the request conversation
// (the thread on the request page).
func threadDot(e store.ThreadEntry) string {
	switch e.Action {
	case "submit", "reraise", "unhold", "reserve_verbal":
		return "brand"
	case "approve", "record_approval", "accounts_approve", "settle":
		return "ok"
	case "return", "accounts_return", "cancel_request", "cancel_decline", "hold", "mark_urgent", "verbal_lapsed":
		return "warn"
	case "reject", "cancel", "withdraw", "reverse", "dispute_verbal":
		return "bad"
	default:
		return ""
	}
}

// threadGlyph is the symbol in a conversation line's dot. A comment shows its
// author's initials and an attachment the upload symbol, whatever the action.
func threadGlyph(e store.ThreadEntry) string {
	switch e.Kind {
	case "comment":
		return e.Initials
	case "attachment":
		return "⇪"
	}
	switch e.Action {
	case "submit", "reraise":
		return "＋"
	case "approve", "record_approval", "accounts_approve":
		return "✓"
	case "settle": // "recorded ₹98,000.00 paid to the bank" (mock-up E)
		return "₹"
	case "mark_urgent", "dispute_verbal", "verbal_lapsed":
		return "!"
	case "return", "accounts_return", "reverse":
		return "↩"
	case "reject", "withdraw":
		return "✕"
	case "update", "correct_payment":
		return "✎"
	case "cancel", "cancel_request", "cancel_decline", "hold":
		return "⏸"
	case "unhold", "reserve_verbal":
		return "◷"
	default:
		return "·"
	}
}

// threadValue formats one old or new value of a changed field. The audit
// stores raw JSON, so amounts (in paise, possibly like 2.35e+07) are formatted
// as money and the urgent flag as Urgent/Normal; empty values show "—".
func threadValue(field, raw string) string {
	switch raw {
	case "", "<nil>", "null":
		return "—"
	}
	switch field {
	case "amount", "approved_amount":
		if paise, err := strconv.ParseFloat(raw, 64); err == nil {
			return money.FormatPaise(int64(paise))
		}
	case "urgent":
		if raw == "true" || raw == "1" {
			return "Urgent"
		}
		return "Normal"
	}
	return raw
}

// threadField is the label for a changed column, falling back to the column
// name with spaces for underscores.
func threadField(column string) string {
	if label, ok := threadFieldLabels[column]; ok {
		return label
	}
	return strings.ReplaceAll(column, "_", " ")
}

// threadFieldLabels are the labels threadField knows.
var threadFieldLabels = map[string]string{
	"amount": "Amount", "approved_amount": "Approved amount", "needed_by": "Needed by",
	"invoice_no": "Invoice number", "invoice_date": "Invoice date", "expense_date": "Expense date",
	"manager_id": "Approver", "short_title": "Short title", "purpose": "Purpose",
	"urgent": "Urgency", "vendor": "Vendor", "project": "Project", "head": "Head",
	"treatment": "Treatment", "recoverable_category": "Recoverable category", "counterparty": "Counterparty",
	"expected_return_date": "Expected return date", "verbal_approval": "Verbal approval",
}

// fileKind is the file-type tag shown on a document icon: the file extension
// in capitals, at most four letters, or "FILE".
func fileKind(name string) string {
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(name), "."))
	if ext == "" {
		return "FILE"
	}
	if len(ext) > 4 {
		ext = ext[:4]
	}
	return ext
}

// deref returns *p, or 0 for nil.
func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// activeHold reports whether req is on hold in effect: the flag is set and the
// request is in one of store.HoldStatuses. (Leaving them clears the flag, but
// older rows may still carry it.) The pill, the waiting line and the controls
// all ask this rather than reading the flag.
func activeHold(req store.Request) bool {
	return store.HoldInEffect(req.Status, req.OnHold)
}

// approvedOf is the amount payments are measured against: the approved amount,
// or the requested amount if none was recorded.
func approvedOf(req store.Request) int64 {
	if req.ApprovedAmount != nil {
		return *req.ApprovedAmount
	}
	return req.Amount
}

// subPaise is a - b, for templates (the "sub" helper).
func subPaise(a, b int64) int64 { return a - b }

// hhmm is t's local clock time ("14:02"), or "" for nil.
func hhmm(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Local().Format("15:04")
}

// since is how long ago t was: "just now", "N m" under an hour, else "N h".
func since(t *time.Time) string {
	if t == nil {
		return ""
	}
	d := time.Since(*t)
	if d < time.Hour {
		if m := int(d.Minutes()); m > 0 {
			return fmt.Sprintf("%d m", m)
		}
		return "just now"
	}
	return fmt.Sprintf("%d h", int(d.Hours()))
}

// reservedLabel describes when a reservation was made: the clock time within
// the last day, and the elapsed hours after that, when a bare clock time
// would no longer say which day.
func reservedLabel(t *time.Time) string {
	if t == nil {
		return ""
	}
	if time.Since(*t) < 24*time.Hour {
		return hhmm(t)
	}
	return since(t)
}

// stale reports whether a reservation made at t is stale by the configured
// rule (store.ReminderThresholds.StaleBefore, JOB-06), so the queue can link
// that row to the "reserved too long" screen.
func stale(t *time.Time, th store.ReminderThresholds) bool {
	return th.ReservationStale(t, time.Now())
}

// staleAge names the configured stale age for a sentence: "a day" or
// "3 days", as in "open over a day".
func staleAge(th store.ReminderThresholds) string {
	if th.StaleAfterDays <= 1 {
		return "a day"
	}
	return fmt.Sprintf("%d days", th.StaleAfterDays)
}

// trailAction is the action name used to draw an audit entry on a merged
// request-and-payment trail. A payment's "create", "update", "attach" and
// "reverse" mean something different from the same words on a request, so
// they become record_payment, amend_payment, attach_payment and
// reverse_payment (names no store writer uses). Everything else is unchanged.
func trailAction(e store.AuditEntry) string {
	if e.EntityType != "payment" {
		return e.Action
	}
	switch e.Action {
	case "create":
		return "record_payment"
	case "update":
		return "amend_payment"
	case "attach":
		return "attach_payment"
	case "reverse":
		return "reverse_payment"
	default:
		return e.Action
	}
}

// trailBody is an audit entry's summary as printed on a trail, below a heading
// that already names the actor. Request summaries start with the actor's name
// ("Priya Nair approved …"), so that name is removed and the next letter
// capitalised; summaries that do not start with it are left as they are. Any
// note on the entry is appended.
func trailBody(e store.AuditEntry) string {
	body := e.Summary
	// A payment that carried deductions (CR-03/05) records its settled gross;
	// the trail says what went to the bank and what that settled.
	if e.EntityType == "payment" && e.Action == "create" {
		var after struct{ Amount, DeductionsTotal int64 }
		if json.Unmarshal([]byte(e.AfterJSON), &after) == nil && after.DeductionsTotal > 0 {
			return "Recorded payment " + money.FormatPaise(after.Amount-after.DeductionsTotal) + " to the bank (settles " + money.FormatPaise(after.Amount) + ")"
		}
	}
	if e.Action == "approve" {
		if title, then := approvalTitle(body); then != "" {
			body = title + ". " + then
		} else {
			body = title
		}
	}
	if e.ActorName != "" {
		rest := strings.TrimPrefix(body, e.ActorName+" ")
		if rest != body && rest != "" {
			letters := []rune(rest)
			letters[0] = unicode.ToUpper(letters[0])
			body = string(letters)
		}
	}
	if note := store.RequestAuditNote(e); note != "" {
		body += " — Note: " + note
	}
	return body
}

// initials is the first letters of the first two words of name, in capitals
// ("··" for an empty name); a comment's dot shows it.
func initials(name string) string {
	out := make([]rune, 0, 2)
	for _, word := range strings.Fields(name) {
		for _, letter := range word {
			out = append(out, unicode.ToUpper(letter))
			break
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "··"
	}
	return string(out)
}
