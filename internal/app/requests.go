package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// Payment request screens: raising a request, editing and correcting it, the
// request list and detail page, the approver's decisions (approve, return,
// reject), withdrawal, cancellation and the approvals queue.
//
// Two rules shape this file:
//   - There are no drafts. Creating a request also submits it, in one POST, so
//     a request exists only once it has gone to an approver, and it gets its
//     number then.
//   - The request type comes from the URL (?type=), never from a form control.
//     The type decides which fields the form shows. Changing the treatment or
//     the recoverable category reloads the middle of the form from the server
//     (htmx), so the show/hide rules live only in Go. Hiding a field is not
//     validation: the store checks every field again on save.

// requestTypeOption is one card on the "new request" chooser.
type requestTypeOption struct {
	Key, Label, Icon, Blurb, Tag, TagClass string
}

// requestTypeOptions lists every request type in the order the chooser shows
// them. A type missing here cannot be raised from the UI.
var requestTypeOptions = []requestTypeOption{
	{Key: "vendor_invoice", Label: "Vendor invoice payment", Icon: "▤",
		Blurb: "You have an invoice from a vendor and it needs paying.",
		Tag:   "Needs invoice number and date", TagClass: "neutral no-dot"},
	{Key: "vendor_advance", Label: "Vendor advance", Icon: "◷",
		Blurb: "Money to a vendor before any invoice exists — a deposit against an order.",
		Tag:   "Needs a reason for the advance", TagClass: "neutral no-dot"},
	{Key: "reimbursement", Label: "Reimbursement", Icon: "↺",
		Blurb: "You already spent your own money for the company and want it back.",
		Tag:   "Paid to you · needs the expense date", TagClass: "neutral no-dot"},
	{Key: "employee_advance", Label: "Employee advance", Icon: "₹",
		Blurb: "Money to you up front for organisation spending you are about to make.",
		Tag:   "Paid to you · usually recoverable", TagClass: "recoverable"},
	// A deposit or guarantee is paid to another company or authority (not a
	// vendor, not the requester) and is expected back.
	{Key: "recoverable", Label: "Deposit or guarantee", Icon: "⇄",
		Blurb: "EMD, PBG, ICD or a security deposit — money paid to another company or authority that comes back.",
		Tag:   "Paid to the counterparty · always recoverable", TagClass: "recoverable"},
}

// requestTypeLabels maps a type key to its label, built from
// requestTypeOptions. Its keys are the only types the form will render.
var requestTypeLabels = func() map[string]string {
	out := make(map[string]string, len(requestTypeOptions))
	for _, option := range requestTypeOptions {
		out[option.Key] = option.Label
	}
	// Its card is shown only to request:create_statutory holders
	// (statutory_request.go), so it is not in requestTypeOptions.
	out["statutory"] = "Statutory payment"
	return out
}()

// unofferedRequestType is the error shown on the chooser, with status 400, when
// /requests/new?type= names a type that has no card.
const unofferedRequestType = "That is not a request type this system raises. Pick one below — a deposit or guarantee has its own card, and an advance to yourself is an employee advance."

// requestNew serves /requests/new. With no ?type= it shows the type chooser;
// with a known type it shows the form for that type; with an unknown type it
// shows the chooser with an error (400).
func (a *App) requestNew(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("type")
	if kind == "statutory" {
		a.statutoryNew(w, r)
		return
	}
	label, known := requestTypeLabels[kind]
	if !known {
		if kind != "" {
			a.renderStatus(w, r, http.StatusBadRequest, "request_new_type", PageData{
				Title: "New request", Error: unofferedRequestType,
			})
			return
		}
		a.render(w, r, "request_new_type", PageData{Title: "New request"})
		return
	}
	data, err := a.requestFormData(r, label)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.FormType = kind
	data.Request2.Type = kind
	data.Request2.Treatment = "budget"
	data.Categories = categoriesForType(kind, data.Categories)
	// An employee advance opens as recoverable, in its own category; the
	// requester may still switch it to a budget expense. A deposit or guarantee
	// is always recoverable and opens with no category chosen.
	if kind == "employee_advance" || kind == "recoverable" {
		data.Request2.Treatment = "recoverable"
		data.Request2.RecoverableCategory = normalizeRecoverableCategory("", kind, data.Categories)
	}
	data.RecCategory = resolveRecoverableCategory(data.Request2.RecoverableCategory, data.Categories)
	if err = a.setVendorChoices(r, &data, kind); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if err = a.chooseReturnedVendor(r, &data); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if data.SubmissionKey, err = submissionKeyFor(r); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "request_form", data)
}

// submissionKeyFor is the one-time key a new-request form carries (DAT-01):
// the key a refused form posted, so its next press is still the same
// submission, or a fresh key for a new form.
func submissionKeyFor(r *http.Request) (string, error) {
	if key := r.PostFormValue("submission_key"); store.ValidSubmissionKey(key) {
		return key, nil
	}
	return newFormToken()
}

// droppedAttachmentName is the name of the file a refused form posted, or ""
// when none was chosen. A browser cannot refill a file input, so a refused form
// names the file the person has to choose again (USR-04). A refusal of the file
// itself already asks for it again, so it gets "" too. The name is the one an
// upload would be stored under (attachmentName).
func droppedAttachmentName(r *http.Request, refusal error) string {
	var fileRefused attachmentRefusal
	if r.MultipartForm == nil || errors.As(refusal, &fileRefused) {
		return ""
	}
	for _, h := range r.MultipartForm.File["attachment"] {
		if strings.TrimSpace(h.Filename) != "" {
			return attachmentName(h.Filename)
		}
	}
	return ""
}

// attachmentRefusal marks a refusal of the chosen file itself, whose message
// already asks for the file again.
type attachmentRefusal struct{ error }

func (e attachmentRefusal) Unwrap() error { return e.error }

// requestFormFields returns the middle of the request form (the part that
// depends on treatment and category) as an htmx fragment. The browser asks for
// it whenever the treatment, category or project changes.
func (a *App) requestFormFields(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	data, err := a.requestFormData(r, "")
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.FormType = q.Get("type")
	data.Request2.Type = data.FormType
	data.Request2.Treatment = "budget"
	data.Categories = categoriesForType(data.FormType, data.Categories)
	if q.Get("treatment") == "recoverable" {
		data.Request2.Treatment = "recoverable"
		data.Request2.RecoverableCategory = normalizeRecoverableCategory(q.Get("recoverable_category"), data.FormType, data.Categories)
		data.RecCategory = resolveRecoverableCategory(data.Request2.RecoverableCategory, data.Categories)
		// A retired category the form already shows stays shown (d-L02).
		if err := a.keepRetiredCategory(r, &data, data.FormType, q.Get("recoverable_category")); err != nil {
			a.respondStoreError(w, r, err)
			return
		}
	}
	// Keep what the requester already typed in these fields.
	data.Request2.ProjectID = optionalID(parseID(q.Get("project_id")))
	data.Request2.HeadID = optionalID(parseID(q.Get("head_id")))
	data.Request2.Counterparty = q.Get("counterparty")
	// A counterparty is posted only from a drawn field; one drawn because
	// the store would refuse it stays drawn across the swap (ruling R3-12).
	data.Stored.Counterparty = data.Request2.Counterparty
	data.Request2.ExpectedReturnDate = q.Get("expected_return_date")
	data.Request2.RepaymentNotes = q.Get("repayment_notes")
	a.renderPartial(w, r, "request_form_fields", data)
}

// normalizeRecoverableCategory returns code if it is one of the active
// categories in cats. An unknown or inactive code becomes "" (nothing chosen),
// so the person has to pick one; it is never swapped for another category. An
// empty code takes the category named like the form type, if active (this is
// how an employee advance opens already categorised).
func normalizeRecoverableCategory(code, formType string, cats []store.RecoverableCategory) string {
	for _, c := range cats {
		if c.Code == code {
			return code
		}
	}
	if code != "" {
		return ""
	}
	for _, c := range cats {
		if c.Code == formType {
			return c.Code
		}
	}
	return ""
}

// categoriesForType returns the recoverable categories a request type may use.
// An employee advance pays the requester, so it may only use the "Employee
// advance" category; a deposit or guarantee pays a counterparty, so it may use
// any category except that one. The store enforces the same rule on save.
// Other types get the full list.
func categoriesForType(kind string, cats []store.RecoverableCategory) []store.RecoverableCategory {
	if kind != "employee_advance" && kind != "recoverable" {
		return cats
	}
	out := make([]store.RecoverableCategory, 0, len(cats))
	for _, c := range cats {
		if (c.Code == "employee_advance") == (kind == "employee_advance") {
			out = append(out, c)
		}
	}
	return out
}

// resolveRecoverableCategory returns the category row for code, so the form can
// show the fields that category requires. An unknown code returns the zero
// value, which requires nothing, the same as "no category chosen".
func resolveRecoverableCategory(code string, cats []store.RecoverableCategory) store.RecoverableCategory {
	for _, c := range cats {
		if c.Code == code {
			return c
		}
	}
	return store.RecoverableCategory{}
}

// requestCreate raises and submits a new request in one step: it saves any
// uploaded file to a staging path, creates the request (already pending, with
// its number) together with the attachment, and redirects to the confirmation.
// If anything fails nothing is saved, the staged file is deleted, and the form
// is shown again with the message (or the error page for a server fault).
func (a *App) requestCreate(w http.ResponseWriter, r *http.Request) {
	in, err := requestInput(r)
	if in.Type == "statutory" && !a.canRaiseStatutory(r) {
		a.refuseStatutory(w, r)
		return
	}
	if in.Type == "statutory" && r.FormValue("split_op") != "" {
		a.statutoryRedraw(w, r, in, nil) // a line button without JavaScript
		return
	}
	var stagedPath string
	if err == nil {
		var attachment *store.AttachmentInput
		attachment, stagedPath, err = a.stageUploadedAttachment(r)
		if err == nil && attachment != nil {
			in.Attachments = []store.AttachmentInput{*attachment}
		} else if err != nil {
			err = attachmentRefusal{err}
		}
	}
	var id int64
	if err == nil {
		id, err = a.st.CreateRequest(r.Context(), auth.CurrentUser(r), in)
	}
	if err != nil {
		removeStagedAttachment(a.log, r, stagedPath)
		if errors.Is(err, store.ErrAlreadySubmitted) {
			if first, lookErr := a.st.RequestBySubmission(r.Context(), auth.CurrentUser(r).ID, in.SubmissionKey); lookErr == nil {
				http.Redirect(w, r, fmt.Sprintf("/requests/%d/submitted?again=1", first), http.StatusSeeOther)
				return
			}
		}
		if status, ok := userError(err); ok {
			a.renderRejectedRequestForm(w, r, status, in, err)
		} else {
			a.respondStoreError(w, r, err)
		}
		return
	}
	a.fire(r, notify.EventRequestSubmitted, id)
	http.Redirect(w, r, fmt.Sprintf("/requests/%d/submitted", id), http.StatusSeeOther)
}

// userError reports whether err is a refusal the person can fix (any 4xx
// status), so the form is shown again with the message, and returns that
// status. Anything else is a server fault and gets the error page.
func userError(err error) (int, bool) {
	status := storeErrorStatus(err)
	return status, status < http.StatusInternalServerError
}

// renderRejectedRequestForm shows the new-request form again with the error
// message, per-field errors and everything the requester typed. If the posted
// type has no card, it answers 400 when the store did not know the type at all,
// and otherwise shows the chooser with the store's message.
func (a *App) renderRejectedRequestForm(w http.ResponseWriter, r *http.Request, status int, in store.RequestInput, refusal error) {
	if in.Type == "statutory" {
		a.statutoryRejectedNew(w, r, status, in, refusal)
		return
	}
	message := friendly(refusal)
	label, known := requestTypeLabels[in.Type]
	if !known {
		// The store's own message tells an unknown type apart from a type the
		// store knows but the chooser lacks, so the type list is not repeated here.
		if strings.Contains(message, "unknown request type") {
			a.respondError(w, r, http.StatusBadRequest, "That is not a kind of request this system raises.", nil)
			return
		}
		a.renderStatus(w, r, status, "request_new_type", PageData{
			Title: "New request",
			Error: message + " — start again from a request type.",
		})
		return
	}
	data, err := a.requestFormData(r, label)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Error = message
	data.UrgencyReasonError = errors.Is(refusal, store.ErrUrgencyReasonRequired)
	data.DuplicateReason = in.DuplicateReason
	data.DroppedAttachment = droppedAttachmentName(r, refusal)
	errors.As(refusal, &data.RecentRepeat)
	data.RepeatConfirmed = in.RepeatConfirmed
	if data.SubmissionKey, err = submissionKeyFor(r); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.RequestRawAmount = r.FormValue("amount")
	data.RequestFieldErrors = requestFieldErrors(in)
	addStoreFieldError(data.RequestFieldErrors, refusal)
	if err := a.showDuplicateInvoices(r, &data, in, 0, refusal); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Request2 = requestFromInput(in)
	if err := a.setFormType(r, &data, in.Type, in.RecoverableCategory); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.renderStatus(w, r, status, "request_form", data)
}

// setFormType narrows a request form to one request type: the recoverable
// categories that type may use, the row of the chosen category (so the form
// shows the fields it requires) and, for the vendor types, the vendor list.
func (a *App) setFormType(r *http.Request, data *PageData, kind, category string) error {
	data.FormType = kind
	data.Categories = categoriesForType(kind, data.Categories)
	data.RecCategory = resolveRecoverableCategory(category, data.Categories)
	if err := a.keepRetiredCategory(r, data, kind, category); err != nil {
		return err
	}
	return a.setVendorChoices(r, data, kind)
}

// requestFromInput copies the posted fields into a store.Request, the shape
// the form renders from, so a rejected submission shows what was typed.
func requestFromInput(in store.RequestInput) store.Request {
	req := store.Request{
		Treatment: in.Treatment, Type: in.Type, RecoverableCategory: in.RecoverableCategory,
		VendorPayee: in.VendorPayee, ShortTitle: in.ShortTitle, Amount: in.Amount,
		Purpose: in.Purpose, NeededBy: in.NeededBy, InvoiceNo: in.InvoiceNo,
		InvoiceDate: in.InvoiceDate, ExpenseDate: in.ExpenseDate, AdvanceReason: in.AdvanceReason,
		Counterparty: in.Counterparty, ExpectedReturnDate: in.ExpectedReturnDate,
		RepaymentNotes: in.RepaymentNotes, Urgent: in.Urgent, UrgencyReason: in.UrgencyReason,
		AttachmentExceptionReason: in.AttachmentExceptionReason, ManagerID: in.ManagerID,
	}
	req.ProjectID = optionalID(in.ProjectID)
	req.HeadID = optionalID(in.HeadID)
	req.VendorID = optionalID(in.VendorID)
	return req
}

// requestSubmitted is the confirmation page after a request is raised. Its
// "what happens next" text quotes the configured reminder wait.
func (a *App) requestSubmitted(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	thresholds, err := a.st.ReminderThresholds(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data := PageData{Title: "Request submitted", Request2: req, Reminders: thresholds}
	if r.URL.Query().Get("again") == "1" {
		data.Notice = "This form was already submitted; this is the request it raised."
	}
	// A re-raised copy whose original approver could no longer decide it went
	// to someone else (ReraiseRequest); say so.
	sourceID, err := a.st.ReraisedSourceID(r.Context(), req.ID)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if sourceID > 0 {
		src, err := a.st.Request(r.Context(), sourceID)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		if src.ManagerID != req.ManagerID {
			data.Notice = "Raised again. It goes to " + req.ManagerName + ", because " + src.ManagerName + " can no longer approve it."
		}
		// Urgency switched off since: the copy went in as a normal request
		// (V-req-19).
		if src.Urgent && !req.Urgent {
			data.Notice = strings.TrimSpace(data.Notice + " Raised as a normal request, because urgent requests are switched off.")
		}
	}
	a.render(w, r, "request_submitted", data)
}

// canSeeRequest reports whether the signed-in user's request data scope
// ("own", "assigned" or "all") covers req. It uses store.RequestInScope, the
// same rule the store's list queries use, so lists and detail pages agree.
//
// It checks only the scope, not the request:view permission: each route
// already requires its own permission (request:view, payment:view,
// recoverable_report:view …) before the handler runs. Notifications, which
// have no route in front of them, use store.CanViewRequest, which checks both.
func (a *App) canSeeRequest(r *http.Request, req store.Request) bool {
	return a.userSeesRequest(auth.CurrentUser(r), req)
}

// loadRequestByID reads request id and returns it if the signed-in user's data
// scope covers it. Otherwise it has already answered and returns false. A
// request outside the scope gets the same 404 as a missing one, so status codes
// never reveal which request ids exist.
func (a *App) loadRequestByID(w http.ResponseWriter, r *http.Request, id int64) (store.Request, bool) {
	req, err := a.st.Request(r.Context(), id)
	if err != nil {
		a.respondStoreError(w, r, err)
		return store.Request{}, false
	}
	if !a.visibleOr404(w, r, req) {
		return store.Request{}, false
	}
	return req, true
}

// visibleOr404 reports whether the signed-in user may see req. When they may
// not, it answers 404 with the same sentence a missing request gets, and logs
// the attempt.
func (a *App) visibleOr404(w http.ResponseWriter, r *http.Request, req store.Request) bool {
	if a.canSeeRequest(r, req) {
		return true
	}
	a.respondError(w, r, http.StatusNotFound, "The requested record was not found.",
		fmt.Errorf("request %d is outside the caller's data scope", req.ID))
	return false
}

// loadViewableRequest is loadRequestByID for the {id} in the URL path.
func (a *App) loadViewableRequest(w http.ResponseWriter, r *http.Request) (store.Request, bool) {
	return a.loadRequestByID(w, r, pathID(r))
}

// showDuplicateInvoices fills the possible-duplicate panel of a refused
// vendor-invoice form with the matching requests the reader may open, other
// than excludeID (the request being edited). When the save was refused as a
// duplicate but the reader may open none of the matches, the message says so
// instead of pointing at a request they cannot see (USR-13).
func (a *App) showDuplicateInvoices(r *http.Request, data *PageData, in store.RequestInput, excludeID int64, refusal error) error {
	if in.Type != "vendor_invoice" {
		return nil
	}
	u := auth.CurrentUser(r)
	similar, err := a.st.DuplicateInvoices(r.Context(), in, excludeID, store.RequestListOptions{Scope: a.auth.Scope(u, "request"), ViewerID: u.ID})
	if err != nil {
		return err
	}
	data.Similar = similar
	data.DuplicateRefused = errors.Is(refusal, store.ErrDuplicateInvoice)
	if len(similar) == 0 && data.DuplicateRefused {
		data.Error = "This vendor invoice is already on a request you can't open. Check with Accounts that it is not a repeat, then give an override reason of at least 10 characters."
	}
	return nil
}

// statutoryDuplicateText is a statutory duplicate refusal as the reader may
// see it: the store's sentence, which names the matching request, or the
// showDuplicateInvoices wording when the reader may not open that request.
func (a *App) statutoryDuplicateText(r *http.Request, dup *store.StatutoryDuplicateError) string {
	if match, err := a.st.Request(r.Context(), dup.MatchID); err == nil && a.userSeesRequest(auth.CurrentUser(r), match) {
		return dup.Msg
	}
	return "This statutory payment is already on a request you can't open. Check with Accounts that it is not a repeat, then give a reason of at least 10 characters to raise it again."
}

// requestDuplicateCheck returns the "possible duplicate" warning fragment for
// the form being filled in. It is only advice: it always answers 200, saving a
// request never depends on it, and a failed check is logged and shows nothing.
// Only matches the reader may see are listed.
func (a *App) requestDuplicateCheck(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	// An amount still being typed, or one that does not parse, is not
	// matched on: the check falls back to the invoice number, and the submit
	// refuses the amount itself with its reason.
	var amount int64
	if parsed, err := money.ParsePaise(r.FormValue("amount")); err == nil {
		amount = parsed
	}
	payee := r.FormValue("vendor_payee")
	// Reimbursements and employee advances are paid to the requester, so that
	// is the payee to look for.
	if payeeIsRequester(r.FormValue("type")) {
		payee = u.Name
	}
	similar, err := a.st.SimilarRequests(r.Context(), store.SimilarRequestOptions{
		ExcludeID: parseID(r.FormValue("request_id")),
		VendorID:  parseID(r.FormValue("vendor_id")),
		Payee:     payee,
		Amount:    amount,
		InvoiceNo: r.FormValue("invoice_no"),
		Scope:     a.auth.Scope(u, "request"),
		ViewerID:  u.ID,
	})
	if err != nil {
		a.log.ErrorContext(r.Context(), "duplicate check failed", "request_id", requestID(r), "error", err)
		return
	}
	if len(similar) == 0 {
		return
	}
	a.renderPartial(w, r, "request_duplicates", PageData{Similar: similar})
}

// payeeIsRequester reports whether requests of type t are always paid to the
// requester (the store applies the same rule when saving).
func payeeIsRequester(t string) bool {
	return t == "reimbursement" || t == "employee_advance"
}

// requestInput reads every field the request form can show, whether or not
// the form showed it; the store decides which fields a request may carry. An
// amount that does not parse is returned as a validation error.
func requestInput(r *http.Request) (store.RequestInput, error) {
	in := store.RequestInput{
		DuplicateReason:           r.FormValue("duplicate_reason"),
		Treatment:                 r.FormValue("treatment"),
		Type:                      r.FormValue("type"),
		RecoverableCategory:       r.FormValue("recoverable_category"),
		ProjectID:                 parseID(r.FormValue("project_id")),
		HeadID:                    parseID(r.FormValue("head_id")),
		VendorID:                  parseID(r.FormValue("vendor_id")),
		VendorPayee:               r.FormValue("vendor_payee"),
		ShortTitle:                r.FormValue("short_title"),
		Purpose:                   r.FormValue("purpose"),
		NeededBy:                  r.FormValue("needed_by"),
		InvoiceNo:                 r.FormValue("invoice_no"),
		InvoiceDate:               r.FormValue("invoice_date"),
		ExpenseDate:               r.FormValue("expense_date"),
		AdvanceReason:             r.FormValue("advance_reason"),
		Counterparty:              r.FormValue("counterparty"),
		ExpectedReturnDate:        r.FormValue("expected_return_date"),
		RepaymentNotes:            r.FormValue("repayment_notes"),
		Urgent:                    r.FormValue("urgent") == "on",
		UrgencyReason:             r.FormValue("urgency_reason"),
		AttachmentExceptionReason: r.FormValue("attachment_exception_reason"),
		ManagerID:                 parseID(r.FormValue("manager_id")),
		SubmissionKey:             r.PostFormValue("submission_key"),
		RepeatConfirmed:           r.PostFormValue("repeat_confirmed") == "1",
	}
	if in.Type == "statutory" {
		if err := readStatutoryFields(r, &in); err != nil {
			in.Amount, _ = money.ParsePaise(r.FormValue("amount"))
			return in, err
		}
	}
	amount, err := money.ParsePaise(r.FormValue("amount"))
	in.Amount = amount
	if err != nil {
		return in, amountRefusal("enter the amount you are requesting", err)
	}
	return in, nil
}

// keepUnshownFields gives in the stored value of each field the edit form did
// not draw, so a save never clears a value it did not display (ruling R3-12).
// A text input the form draws always posts, even blank, so a missing one was
// not drawn. An unticked box posts nothing, so the urgent box posts
// urgent_shown beside it; a post with neither a tick nor urgent_shown keeps
// the stored urgency. The urgency reason input posts urgency_reason_shown
// beside it, because the returned form carries the reason as a hidden copy
// and a crafted post may send it blank: only a drawn reason posted blank is
// a deliberate clear. A kept value belongs to the field values it was given
// for, so it is kept only while they stay as they were:
//   - the urgency reason (drawn only under the "reason" urgency policy) while
//     the urgency is unchanged; the store clears it when urgency is turned off
//   - the counterparty (drawn only while the category requires one) while the
//     category is unchanged; a switch to a category that does not draw it
//     drops it
//   - the reason for having no document (drawn only while documents are
//     required), which belongs to the attachment rule rather than to another
//     field; while documents are required the form draws it
//
// The statutory forms draw none of these fields. Keeping the urgency also
// keeps its verbal approval, which the store clears only when the urgency or
// another field it was given for changes. A kept value the store refuses is
// drawn on the refused form, so it can be seen and corrected.
func keepUnshownFields(r *http.Request, in *store.RequestInput, stored store.Request) {
	if !r.PostForm.Has("urgent") && !r.PostForm.Has("urgent_shown") {
		in.Urgent = stored.Urgent
	}
	if !r.PostForm.Has("urgency_reason_shown") && in.Urgent == stored.Urgent {
		in.UrgencyReason = stored.UrgencyReason
	}
	if !r.PostForm.Has("counterparty") && in.RecoverableCategory == stored.RecoverableCategory {
		in.Counterparty = stored.Counterparty
	}
	if !r.PostForm.Has("attachment_exception_reason") {
		in.AttachmentExceptionReason = stored.AttachmentExceptionReason
	}
}

// effectiveScope lets a URL narrow the caller's scope and never widen it, so
// "?scope=own" is a filter an admin may use and "?scope=all" is not a way in.
func (a *App) effectiveScope(u store.User, requested string) string {
	scope := a.auth.Scope(u, "request")
	if scopeRank[requested] > 0 && scopeRank[requested] < scopeRank[scope] {
		return requested
	}
	return scope
}

// scopeRank orders the request data scopes from narrowest to widest.
var scopeRank = map[string]int{store.ScopeOwn: 1, store.ScopeAssigned: 2, store.ScopeAll: 3}

// requestFormData loads what every request form needs: active projects and
// heads, the approvers (never the requester), settings, active recoverable
// categories and reminder thresholds. The user's default approver is
// preselected.
func (a *App) requestFormData(r *http.Request, title string) (PageData, error) {
	u := auth.CurrentUser(r)
	ctx := r.Context()
	projects, err := a.st.ListProjects(ctx, true)
	if err != nil {
		return PageData{}, err
	}
	heads, err := a.st.ListHeads(ctx, true)
	if err != nil {
		return PageData{}, err
	}
	approvers, err := a.st.ListApprovers(ctx, u.ID)
	if err != nil {
		return PageData{}, err
	}
	settings, err := a.st.AppSettings(ctx)
	if err != nil {
		return PageData{}, err
	}
	// The forms read urgency_mode as the store does: a stored value that is
	// not an option means "reason", so the reason field a save will ask for
	// is drawn (INT-08).
	if settings["urgency_mode"], err = a.st.UrgencyMode(ctx); err != nil {
		return PageData{}, err
	}
	cats, err := a.st.ListRecoverableCategories(ctx, true)
	if err != nil {
		return PageData{}, err
	}
	thresholds, err := a.st.ReminderThresholds(ctx)
	if err != nil {
		return PageData{}, err
	}
	data := PageData{Title: title, Projects: projects, Heads: heads, Approvers: approvers,
		Settings: settings, Categories: cats, Reminders: thresholds}
	// 0 means no default approver; the select then opens on "Choose an approver".
	if u.DefaultApproverID > 0 {
		data.Request2.ManagerID = u.DefaultApproverID
	}
	return data, nil
}

// requestCardData is the data for the "request_card" template: the request and
// the id and permissions of the person viewing it (needed for the "waiting on"
// line, and not reachable from inside a {{range}} over requests).
type requestCardData struct {
	Req      store.Request
	ViewerID int64
	Perms    store.PermissionSet
}

// requestTab is one tab on the /requests list. Key is the store's bucket name.
type requestTab struct{ Key, Label string }

// requestTabs are the tabs on the /requests list, in display order.
var requestTabs = []requestTab{
	{"open", "Open"}, {"needs-me", "Needs me"}, {"closed", "Closed"}, {"all", "All"},
}

// requestListOptions reads the request-list filters from the URL. The list
// screen and its CSV export both use it, so the file always holds what the
// screen shows. The bucket (tab) defaults to "open". A ?status= other than
// "all" goes in Statuses, which the store applies instead of the bucket's own
// statuses.
func (a *App) requestListOptions(r *http.Request) store.RequestListOptions {
	u := auth.CurrentUser(r)
	q := r.URL.Query()
	opts := store.RequestListOptions{Scope: a.effectiveScope(u, q.Get("scope")), ViewerID: u.ID,
		Bucket: queryDefault(r, "bucket", "open"), Type: q.Get("type"), Treatment: q.Get("treatment"),
		ProjectID: parseID(q.Get("project_id")), VendorID: parseID(q.Get("vendor_id")), Query: q.Get("q")}
	if status := q.Get("status"); status != "" && status != "all" {
		opts.Statuses = []string{status}
	}
	return opts
}

// requests is the /requests list: one page of the reader's requests with a
// count on every tab. The page reports its total so the screen can say how
// many there are and link to the next page.
func (a *App) requests(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	opts := a.requestListOptions(r)
	// Each tab's count uses the same filters as the rows, with only the bucket
	// changed (and no status filter); all of them are counted in one pass.
	page, counts, err := a.st.ListRequestsWithTabCounts(r.Context(), store.RequestPageOptions{
		RequestListOptions: opts, Offset: int(parseID(q.Get("offset")))})
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	projects, err := a.st.ListProjects(r.Context(), true)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "requests", PageData{Title: "Requests", Requests: page.Requests, Page: page,
		Scope: opts.Scope, Bucket: opts.Bucket, Status: q.Get("status"),
		TypeFilter: opts.Type, Treatment: opts.Treatment, Query: opts.Query,
		RequestClearHref: requestClearURL(r, opts), Counts: counts, Projects: projects, RequestProjectID: opts.ProjectID, RequestVendorID: opts.VendorID})
}

// requestDetail is the request page, the same for everyone who may see the
// request; which action buttons appear depends on the reader's permissions.
// The requester of a returned request (with request:edit) gets the correction
// form instead.
func (a *App) requestDetail(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if a.showsReturnedCorrection(r, req) {
		if req.Type == "statutory" {
			a.statutoryEditPage(w, r, req)
			return
		}
		data, err := a.requestEditData(r, req)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		a.render(w, r, "request_returned", data)
		return
	}
	data, err := a.requestDetailData(r, req, req.Number)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Notice = holdNotice(r.URL.Query().Get("already"), req)
	a.render(w, r, "request_detail", data)
}

// showsReturnedCorrection reports whether the reader should get the correction
// form for req: it is returned, they raised it, and they hold request:edit.
func (a *App) showsReturnedCorrection(r *http.Request, req store.Request) bool {
	u := auth.CurrentUser(r)
	return req.Status == "returned" && req.RequesterID == u.ID && a.auth.Can(u, "request", "edit")
}

// requestDetailData loads what every single-request screen shows: the history
// thread, documents, edit revision, payments, the latest payment (if any) and,
// for a reader who may reassign the approval, the list of possible approvers.
func (a *App) requestDetailData(r *http.Request, req store.Request, title string) (PageData, error) {
	thread, err := a.requestThread(r.Context(), req.ID)
	if err != nil {
		return PageData{}, err
	}
	atts, err := a.st.RequestAttachments(r.Context(), req.ID)
	if err != nil {
		return PageData{}, err
	}
	data := PageData{Title: title, Request2: req, Thread: thread, RequestAtts: atts,
		MayAskCancellation: a.mayAskCancellation(auth.CurrentUser(r), req), MayRejectReturned: a.mayRejectReturned(auth.CurrentUser(r), req), MayHold: a.mayHold(r, req), MayUnhold: a.mayUnhold(r, req), MayCloseBalance: a.mayCloseBalance(r, req)}
	data.RequestRevision, err = a.st.RequestEditRevision(r.Context(), req)
	if err != nil {
		return PageData{}, err
	}
	// Whoever reversed one of its payments is not offered "Record payment"
	// (store.ErrPayAfterReversing). Only an approved request offers it.
	if req.Status == "approved" {
		if data.ReversedByMe, err = a.st.ReversedOnRequest(r.Context(), req.ID, auth.CurrentUser(r).ID); err != nil {
			return PageData{}, err
		}
	}
	data.RequestPayments, err = a.st.RequestPayments(r.Context(), req.ID)
	if err != nil {
		return PageData{}, err
	}
	// Possible new approvers: reassignApproverChoices, the same rules
	// store.ReassignRequest enforces.
	if data.CanReassignApprover = a.mayReassignApprover(auth.CurrentUser(r), req); data.CanReassignApprover {
		approvers, aerr := a.reassignApproverChoices(r.Context(), req)
		if aerr != nil {
			return PageData{}, aerr
		}
		data.Approvers = approvers
	}
	// A reservation someone else holds can be handed on from here too, by
	// whoever the queue's Reassign allows (d-L05).
	u := auth.CurrentUser(r)
	data.CanReassignReservation = req.Status == "processing" && req.ProcessingBy != nil && *req.ProcessingBy != u.ID && a.mayHandOn(u, req)
	if data.MarkUrgent, err = a.markUrgentSheetFor(r, req); err != nil {
		return PageData{}, err
	}
	if data.PayDeductions, err = a.requestDetailDeductions(r, req); err != nil {
		return PageData{}, err
	}
	if err := a.fillRequestPage(r, req, &data); err != nil {
		return PageData{}, err
	}
	if req.Status == "rejected" {
		if data.ReraisedAs, err = a.st.ReraisedCopyID(r.Context(), req.ID); err != nil {
			return PageData{}, err
		}
		// Re-raise is offered only when it can work (d-L07).
		if data.ReraisedAs == 0 {
			if data.ReraiseBlocked, err = a.st.ReraiseBlocker(r.Context(), req); err != nil {
				return PageData{}, err
			}
		}
	}
	// Most requests have no payment yet; that is not an error.
	pay, perr := a.st.PaymentForRequest(r.Context(), req.ID)
	switch {
	case perr == nil:
		data.Payment = pay
	case !errors.Is(perr, store.ErrNotFound):
		return PageData{}, perr
	}
	// The latest payment is one of RequestPayments.
	data.PaymentAccess = a.readablePayments(r, req, data.RequestPayments...)
	return data, nil
}

// mayReassignApprover reports whether u may hand req's approval to another
// approver. It needs approval:reassign, a status the store allows reassigning
// from, and either being req's current approver or holding user:edit (an
// administrator, who may move any of them, also from an approver who can
// still act: decision 4). Other managers may not, or they could take and approve each other's
// requests. The detail page and the route both use this.
func (a *App) mayReassignApprover(u store.User, req store.Request) bool {
	return mayReassignApproverWith(a.auth.Permissions(u), u.ID, req)
}

// mayReassignApproverWith is mayReassignApprover for the reader viewerID
// holding perms (the waiting line's advice, waitingOn). nil perms may not.
func mayReassignApproverWith(perms store.PermissionSet, viewerID int64, req store.Request) bool {
	if perms == nil || !perms.Can("approval", "reassign") || !store.ReassignableRequest(req) {
		return false
	}
	return req.ManagerID == viewerID || perms.Can("user", "edit")
}

// requestEditForm shows the edit form for a pending or returned request. Only
// the requester may open it; an approver who wants changes returns the request.
func (a *App) requestEditForm(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadEditableRequest(w, r)
	if !ok {
		return
	}
	if req.Type == "statutory" {
		a.statutoryEditPage(w, r, req)
		return
	}
	data, err := a.requestEditData(r, req)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Stored = req
	markEditApprover(&data, req, auth.CurrentUser(r))
	if err := a.chooseReturnedVendor(r, &data); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "request_edit", data)
}

// loadEditableRequest loads the request in the URL for editing. It answers 403
// unless the reader raised it, and 400 (with the reason) unless it is pending
// or returned, the only statuses the store lets a requester edit.
func (a *App) loadEditableRequest(w http.ResponseWriter, r *http.Request) (store.Request, bool) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return store.Request{}, false
	}
	if req.RequesterID != auth.CurrentUser(r).ID {
		a.respondError(w, r, http.StatusForbidden, "Only the person who raised a request may edit it.", nil)
		return store.Request{}, false
	}
	if req.Status != "pending" && req.Status != "returned" {
		message := "This request can no longer be edited. " + reqStatusExplain(req.Status)
		if a.mayAskCancellation(auth.CurrentUser(r), req) {
			message += " Ask for it to be cancelled instead."
		}
		a.respondError(w, r, http.StatusBadRequest, message, nil)
		return store.Request{}, false
	}
	return req, true
}

// mayAskCancellation reports whether u may ask for req to be cancelled. It is
// the one home of that rule: the edit refusal uses it, and the request page
// gets it as PageData.MayAskCancellation for its Request cancellation button.
// Nothing may be paid against it yet.
func (a *App) mayAskCancellation(u store.User, req store.Request) bool {
	return req.RequesterID == u.ID && store.CancellationAskable(req) && req.PaidAmount == 0 && a.auth.Can(u, "request", "cancel")
}

// reqStatusExplain is a short sentence saying why a request in status cannot
// be edited or cancelled, and what to do instead. Whether an approved request
// may still be cancelled depends on the reader and on what is paid, so the
// caller adds that.
func reqStatusExplain(status string) string {
	switch status {
	case "approved", "accounts_review":
		return "It is approved and locked."
	case "cancellation_requested":
		return "A cancellation is already pending on it."
	case "rejected":
		return "A rejected request is final — raise a new one."
	case "pending":
		return "It is still awaiting approval; withdraw it instead."
	default:
		return "It is " + strings.ToLower(requestStatusText(status)) + "."
	}
}

// requestEditData builds the edit form for req: the same lists the new-request
// form uses, plus the request as it stands, its history and its documents. It
// also adds the warnings about legacy deposits and retired projects or heads.
func (a *App) requestEditData(r *http.Request, req store.Request) (PageData, error) {
	data, err := a.requestFormData(r, "Edit "+req.Number)
	if err != nil {
		return PageData{}, err
	}
	data.Request2 = req
	data.RequestRevision, err = a.st.RequestEditRevision(r.Context(), req)
	if err != nil {
		return PageData{}, err
	}
	if err := a.setFormType(r, &data, req.Type, req.RecoverableCategory); err != nil {
		return PageData{}, err
	}
	noteLegacyDeposit(&data, req)
	if err := a.offerRetiredRefs(r, &data, req); err != nil {
		return PageData{}, err
	}
	if data.Thread, err = a.requestThread(r.Context(), req.ID); err != nil {
		return PageData{}, err
	}
	if data.RequestAtts, err = a.st.RequestAttachments(r.Context(), req.ID); err != nil {
		return PageData{}, err
	}
	if data.DecidedBy, err = a.decidedBy(r.Context(), req); err != nil {
		return PageData{}, err
	}
	return data, nil
}

// legacyDepositCategory returns the deposit category of an older employee
// advance that was filed under a deposit category (EMD, ICD …) before deposits
// and guarantees had their own request type, or "" for any other request. It
// checks the stored code, not whether that category is still active.
func legacyDepositCategory(req store.Request) string {
	if req.Type == "employee_advance" && req.Treatment == "recoverable" &&
		req.RecoverableCategory != "" && req.RecoverableCategory != "employee_advance" {
		return req.RecoverableCategory
	}
	return ""
}

// noteLegacyDeposit handles such a legacy employee advance on the edit and
// returned screens: the form offers it as an Employee advance (saving will
// refile it that way), and a warning explains this before the user saves. If
// the money really goes to a counterparty, the warning says how to raise a
// deposit instead: a pending request can be withdrawn now, while a returned
// one must be resubmitted first, since that is its only allowed next step.
func noteLegacyDeposit(data *PageData, req store.Request) {
	code := legacyDepositCategory(req)
	if code == "" || data.LegacyCategory != "" {
		return
	}
	data.LegacyCategory = code
	data.Request2.RecoverableCategory = normalizeRecoverableCategory("", req.Type, data.Categories)
	data.RecCategory = resolveRecoverableCategory(data.Request2.RecoverableCategory, data.Categories)
	body := "This employee advance was recorded under the " + recoverableLabel(code) +
		" category before deposits and guarantees became their own request type. Saving files it as an Employee advance, which pays the person raising it — " + req.RequesterName + ", not "
	if strings.TrimSpace(req.Counterparty) != "" {
		body += req.Counterparty + ". "
	} else {
		body += "a counterparty. "
	}
	if req.Status == "returned" {
		body += "If the money goes to a counterparty, resubmit it, withdraw it, and raise a deposit or guarantee instead."
	} else {
		body += "If the money goes to a counterparty, withdraw it and raise a deposit or guarantee instead."
	}
	data.Warnings = append(data.Warnings, Warning{
		Title: "Recorded before deposits and guarantees were their own request type",
		Body:  body,
	})
}

// offerRetiredRefs handles a request whose project or head was retired after
// it was raised. The form's selects list only active items, so the retired one
// is added back (marked inactive) and a warning asks the user to choose an
// open project and head, because the store will not save a retired one. A head
// counts as retired here when it or its project is inactive.
func (a *App) offerRetiredRefs(r *http.Request, data *PageData, req store.Request) error {
	var retired []string
	projectID := deref(req.ProjectID)
	isChargedProject := func(p store.Project) bool { return p.ID == projectID }
	if projectID > 0 && !slices.ContainsFunc(data.Projects, isChargedProject) {
		all, err := a.st.ListProjects(r.Context(), false)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(all, isChargedProject); i >= 0 {
			all[i].Active = false
			data.Projects = append(data.Projects, all[i])
			retired = append(retired, "project "+all[i].Name)
		}
	}
	headID := deref(req.HeadID)
	isChargedHead := func(h store.Head) bool { return h.ID == headID }
	if headID > 0 && !slices.ContainsFunc(data.Heads, isChargedHead) {
		all, err := a.st.ListHeads(r.Context(), false)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(all, isChargedHead); i >= 0 {
			// Name the head only when it was retired itself, not when only
			// its project was (V-bud-19).
			if all[i].Active {
				if len(retired) == 0 {
					retired = append(retired, "project "+all[i].Project)
				}
			} else {
				retired = append(retired, "head "+all[i].Name)
			}
			all[i].Active = false
			data.Heads = append(data.Heads, all[i])
		}
	}
	if len(retired) == 0 {
		return nil
	}
	verb := "were"
	if len(retired) == 1 {
		verb = "was"
	}
	data.Warnings = append(data.Warnings, Warning{
		Title: "This request charges something that has since been retired",
		Body: "The " + strings.Join(retired, " and ") + " this request charges " + verb +
			" retired after it was raised. Choose a project and head that are still open before saving.",
	})
	return nil
}

// requestEdit saves the requester's corrections. With submit_action=resubmit
// (the returned screen's main button) it also sends a returned request back
// for approval. The edit, a new attachment and the resubmit are saved in one
// store transaction: all of them or none. A refusal shows the form again.
func (a *App) requestEdit(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadEditableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	resubmitting := r.FormValue("submit_action") == "resubmit"
	in, err := requestInput(r)
	keepUnshownFields(r, &in, req)
	if req.Type == "statutory" && r.FormValue("split_op") != "" {
		a.statutoryRedraw(w, r, in, &req) // a line button without JavaScript
		return
	}
	revision := strings.TrimSpace(r.FormValue("revision"))
	if err == nil && revision == "" {
		err = fmt.Errorf("%w: this edit form has expired. Reload the request before saving corrections", store.ErrValidation)
	}
	var attachment *store.AttachmentInput
	var stagedPath string
	if err == nil {
		if attachment, stagedPath, err = a.stageUploadedAttachment(r); err != nil {
			err = attachmentRefusal{err}
		}
	}
	if err == nil {
		err = a.st.EditRequest(r.Context(), u, req.ID, store.RequestEdit{
			Input: in, Attachment: attachment, Resubmit: resubmitting, Revision: revision})
	}
	if err != nil {
		removeStagedAttachment(a.log, r, stagedPath)
		if status, ok := userError(err); ok {
			a.renderRejectedEdit(w, r, req, in, status, err)
		} else {
			a.respondStoreError(w, r, err)
		}
		return
	}
	// The approver is told the request "was edited and re-sent for approval".
	// That is true for a resubmit and for an edit of a pending request, but not
	// for "Save corrections" on a returned request, which stays returned.
	// When the edit sent it to a different approver, that approver hears the
	// same "edited and re-sent" (the more specific news, so not "reassigned
	// to you" as well), and the approver it left that it needs nothing more
	// from them (V-req-17).
	if resubmitting || req.Status == "pending" {
		after, aerr := a.st.Request(r.Context(), req.ID)
		// The approval asks already sent quote the old amount and payee; the
		// "edited and re-sent" notice below is the live one (a-L07).
		if aerr == nil && (after.Amount != req.Amount || after.Vendor != req.Vendor) {
			a.retireNotices(r, req.ID, true)
		}
		if aerr == nil && after.ManagerID != req.ManagerID {
			a.fireApproverChanged(r, req.ID, req.ManagerID, u.ID, notify.EventRequestEdited)
		} else {
			a.fire(r, notify.EventRequestEdited, req.ID)
		}
	}
	// Ticking "Marked urgent" on a pending request is urgent news for the approver.
	if req.Status == "pending" && !req.Urgent && in.Urgent {
		a.fire(r, notify.EventRequestUrgent, req.ID)
	}
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
}

// renderRejectedEdit shows the edit (or returned) screen again with the error
// message and what was typed; fields the form does not edit come from the
// stored request.
func (a *App) renderRejectedEdit(w http.ResponseWriter, r *http.Request, stored store.Request, in store.RequestInput, status int, refusal error) {
	if stored.Type == "statutory" {
		a.statutoryRejectedEdit(w, r, stored, in, status, refusal)
		return
	}
	data, err := a.requestEditData(r, editedRequest(stored, in))
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	// The posted values already say Employee advance, so the legacy-deposit
	// warning is based on the stored request.
	noteLegacyDeposit(&data, stored)
	data.Error = friendly(refusal)
	data.Stored = stored
	data.UrgencyReasonError = errors.Is(refusal, store.ErrUrgencyReasonRequired)
	if _, err := a.refusedRevision(r, &data, stored, refusal); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.RequestRawAmount = r.FormValue("amount")
	keepOthersChanges(&data, stored)
	markEditApprover(&data, stored, auth.CurrentUser(r))
	if data.StaleFields["VendorID"] {
		// The no-JS vendor list must offer the vendor now shown.
		if err := a.setVendorChoices(r, &data, data.FormType); err != nil {
			a.respondStoreError(w, r, err)
			return
		}
	}
	data.DroppedAttachment = droppedAttachmentName(r, refusal)
	data.RequestFieldErrors = requestFieldErrors(in)
	addStoreFieldError(data.RequestFieldErrors, refusal)
	data.DuplicateReason = in.DuplicateReason
	if err := a.showDuplicateInvoices(r, &data, in, stored.ID, refusal); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	name := "request_edit"
	if stored.Status == "returned" {
		name = "request_returned"
	}
	a.renderStatus(w, r, status, name, data)
}

// editFormField is one field of the correction form: the Request field it
// edits, by the name audit rows store it under, and how to copy the stored
// value over the typed one. The form field name keys PageData.StaleTyped.
type editFormField struct {
	form, key string
	keep      func(edited *store.Request, stored store.Request)
}

// editFormFields are the correction form's fields that somebody else can
// change while the form is open.
var editFormFields = []editFormField{
	{"short_title", "ShortTitle", func(e *store.Request, s store.Request) { e.ShortTitle = s.ShortTitle }},
	{"amount", "Amount", func(e *store.Request, s store.Request) { e.Amount = s.Amount }},
	{"purpose", "Purpose", func(e *store.Request, s store.Request) { e.Purpose = s.Purpose }},
	{"needed_by", "NeededBy", func(e *store.Request, s store.Request) { e.NeededBy = s.NeededBy }},
	{"invoice_no", "InvoiceNo", func(e *store.Request, s store.Request) { e.InvoiceNo = s.InvoiceNo }},
	{"invoice_date", "InvoiceDate", func(e *store.Request, s store.Request) { e.InvoiceDate = s.InvoiceDate }},
	{"expense_date", "ExpenseDate", func(e *store.Request, s store.Request) { e.ExpenseDate = s.ExpenseDate }},
	{"advance_reason", "AdvanceReason", func(e *store.Request, s store.Request) { e.AdvanceReason = s.AdvanceReason }},
	{"urgent", "Urgent", func(e *store.Request, s store.Request) { e.Urgent = s.Urgent }},
	{"urgency_reason", "UrgencyReason", func(e *store.Request, s store.Request) { e.UrgencyReason = s.UrgencyReason }},
	{"attachment_exception_reason", "AttachmentExceptionReason", func(e *store.Request, s store.Request) {
		e.AttachmentExceptionReason = s.AttachmentExceptionReason
	}},
	{"manager_id", "ManagerID", func(e *store.Request, s store.Request) { e.ManagerID, e.ManagerName = s.ManagerID, s.ManagerName }},
	{"project_id", "ProjectID", func(e *store.Request, s store.Request) { e.ProjectID = s.ProjectID }},
	{"head_id", "HeadID", func(e *store.Request, s store.Request) { e.HeadID = s.HeadID }},
	{"vendor_id", "VendorID", func(e *store.Request, s store.Request) { e.VendorID, e.Vendor = s.VendorID, s.Vendor }},
	{"vendor_payee", "VendorPayee", func(e *store.Request, s store.Request) { e.VendorPayee = s.VendorPayee }},
}

// keepOthersChanges applies ruling R2-17 to a stale correction form: a field
// somebody else changed since the form was drawn (data.StaleFields) shows its
// value now, and what the form said there, when different, goes in
// data.StaleTyped as "You typed". Fields only the requester changed keep
// what they typed.
func keepOthersChanges(data *PageData, stored store.Request) {
	if !data.StaleRefusal {
		return
	}
	data.StaleTyped = map[string]string{}
	for _, f := range editFormFields {
		if !data.StaleFields[f.key] {
			continue
		}
		typed := data.Request2
		f.keep(&data.Request2, stored)
		if shown, was := editFieldText(*data, f.form, data.Request2), editFieldText(*data, f.form, typed); was != shown {
			data.StaleTyped[f.form] = was
		}
		if f.form == "amount" {
			data.RequestRawAmount = "" // the amount field shows the stored amount
		}
	}
}

// editFieldText is field of req as the correction form shows it to a reader:
// a person's, project's, head's or vendor's name in place of its id.
func editFieldText(data PageData, field string, req store.Request) string {
	switch field {
	case "manager_id":
		for _, u := range data.Approvers {
			if u.ID == req.ManagerID {
				return u.Name
			}
		}
		return req.ManagerName
	case "project_id":
		for _, p := range data.Projects {
			if p.ID == deref(req.ProjectID) {
				return p.Name
			}
		}
	case "head_id":
		for _, h := range data.Heads {
			if h.ID == deref(req.HeadID) {
				return h.Name
			}
		}
	case "vendor_id":
		// data.Vendors holds the vendor the form posted (setVendorChoices).
		for _, v := range data.Vendors {
			if v.ID == deref(req.VendorID) {
				return v.Name
			}
		}
		return req.Vendor
	case "amount":
		return amountValue(req.Amount)
	case "urgent":
		if req.Urgent {
			return "marked urgent"
		}
		return "not urgent"
	case "short_title":
		return req.ShortTitle
	case "purpose":
		return req.Purpose
	case "needed_by":
		return req.NeededBy
	case "invoice_no":
		return req.InvoiceNo
	case "invoice_date":
		return req.InvoiceDate
	case "expense_date":
		return req.ExpenseDate
	case "advance_reason":
		return req.AdvanceReason
	case "urgency_reason":
		return req.UrgencyReason
	case "attachment_exception_reason":
		return req.AttachmentExceptionReason
	case "vendor_payee":
		return req.VendorPayee
	}
	return ""
}

// refusedRevision sets the revision a refused form about req is drawn with,
// and reports whether the refusal was that the request changed after the form
// was drawn. Such a form gets req's current revision and the list of what
// changed (ruling R2-17), so it can be sent again once the changes are read;
// req must be the request as it stands now. Any other refusal keeps the
// posted revision, so a form that was already out of date stays refused.
func (a *App) refusedRevision(r *http.Request, data *PageData, req store.Request, refusal error) (bool, error) {
	var stale store.StaleRevisionError
	if !errors.As(refusal, &stale) {
		data.RequestRevision = r.FormValue("revision")
		return false, nil
	}
	var err error
	if data.RequestRevision, err = a.st.RequestEditRevision(r.Context(), req); err != nil {
		return true, err
	}
	changes, err := a.st.RequestChangesSince(r.Context(), req.ID, r.FormValue("revision"))
	data.StaleRefusal, data.StaleChanges, data.StaleFields = true, changes.Entries, changes.Fields
	return true, err
}

// editedRequest returns the posted values laid over the stored request. The
// number, status, names, decisions and dates are not form fields, so they come
// from stored.
func editedRequest(stored store.Request, in store.RequestInput) store.Request {
	edited := requestFromInput(in)
	edited.ID, edited.Number, edited.Status = stored.ID, stored.Number, stored.Status
	edited.RequesterID, edited.RequesterName = stored.RequesterID, stored.RequesterName
	edited.ManagerName = stored.ManagerName
	edited.Vendor, edited.VendorGSTIN = stored.Vendor, stored.VendorGSTIN
	edited.Project, edited.Head = stored.Project, stored.Head
	edited.DecisionReason, edited.CancelReason = stored.DecisionReason, stored.CancelReason
	edited.ApprovedAmount, edited.ApprovedAt = stored.ApprovedAmount, stored.ApprovedAt
	edited.CreatedAt, edited.UpdatedAt, edited.SubmittedAt = stored.CreatedAt, stored.UpdatedAt, stored.SubmittedAt
	return edited
}

// requestApprove approves a pending request, possibly for less than was
// asked. Only the request's approver may; anyone else gets 404. An amount the store
// refuses shows the approve sheet again with the message. The store also
// refuses a requester approving their own request.
func (a *App) requestApprove(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	req, err := a.st.Request(r.Context(), pathID(r))
	if err != nil {
		a.respondStoreError(w, r, store.ErrNotFound)
		return
	}
	if req.ManagerID != u.ID {
		// Moved to someone else since the page was drawn: say where it went,
		// to a reader who may still see it (V-req-17).
		if a.canSeeRequest(r, req) && a.postedFromOlderPage(r, req) {
			a.renderNotYours(w, r, req)
			return
		}
		a.respondStoreError(w, r, store.ErrNotFound)
		return
	}
	if !a.visibleOr404(w, r, req) {
		return
	}
	amount, err := money.ParsePaise(r.FormValue("approved_amount"))
	if err != nil {
		a.refuseRequestApproval(w, r, amountRefusal("enter the amount you are approving", err), false)
		return
	}
	if err := a.st.ApproveRequestAtRevision(r.Context(), u, req.ID, amount, r.FormValue("note"), r.FormValue("revision")); err != nil {
		if errors.Is(err, store.ErrValidation) {
			a.refuseRequestApproval(w, r, err, true)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	a.fire(r, notify.EventRequestApproved, req.ID)
	a.fireAccountsReviewNeeded(r, req.ID)
	http.Redirect(w, r, "/approvals", http.StatusSeeOther)
}

// refuseRequestApproval shows the request page again with the approve sheet
// open and the refusal on it (400). The request is re-read first, so if
// someone else decided it meanwhile the sheet is not offered again: a refusal
// from the store (fromStore) then shows the request as it stands now, and any
// other refusal (an unreadable amount) is answered on its own. A request that
// changed since the page was drawn is shown as it stands now, with what
// changed and the sheet shut, keeping what was typed in it (ruling R2-17).
func (a *App) refuseRequestApproval(w http.ResponseWriter, r *http.Request, refusal error, fromStore bool) {
	message := sentence(friendly(refusal))
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	if req.ManagerID != u.ID || req.RequesterID == u.ID {
		a.respondStoreError(w, r, store.ErrForbidden)
		return
	}
	if req.Status != "pending" && fromStore {
		a.renderMovedOn(w, r, req, friendly(refusal))
		return
	}
	if req.Status != "pending" {
		a.respondError(w, r, http.StatusBadRequest, message, nil)
		return
	}
	data, err := a.requestDetailData(r, req, req.Number)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	stale, err := a.refusedRevision(r, &data, req, refusal)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	// What was typed is kept, except that a stale sheet whose request's
	// amount changed offers the amount asked for now, and says so.
	if stale {
		data.Error = message
		data.StaleAmount = data.StaleFields["Amount"]
	} else {
		data.ApprovalError = message
	}
	if !data.StaleAmount {
		data.ApprovalRawAmount = r.FormValue("approved_amount")
	}
	data.ApprovalNote = r.FormValue("note")
	a.renderStatus(w, r, http.StatusBadRequest, "request_detail", data)
}

// decisionSheet is the sheet a decision is typed in: its element id, the
// form field holding the typed reason or note, and the page that carries it
// ("request_detail" or "request_cancellation").
type decisionSheet struct{ ID, Field, Page string }

// decideRequest is changeRequest for an approver's decision. decidable says
// whether the request is still in a state the decision applies to. When the
// store refuses the decision and the request has moved on meanwhile (decided
// in another tab, withdrawn, cancelled), the approver sees the request as it
// stands now with a message saying what happened, instead of a bare error
// page. Any other refusal draws the page again with what was typed kept in
// sheet (refuseDecision).
func (a *App) decideRequest(w http.ResponseWriter, r *http.Request, event, dest string, decidable func(store.Request) bool, sheet decisionSheet, change requestChange) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if err := change(r.Context(), auth.CurrentUser(r), req.ID); err != nil {
		if !a.refuseMovedApprover(w, r, err) && !a.refuseMovedOn(w, r, err, decidable) && !a.refuseDecision(w, r, err, sheet) {
			a.respondStoreError(w, r, err)
		}
		return
	}
	a.fire(r, event, req.ID)
	http.Redirect(w, r, strings.ReplaceAll(dest, "{id}", strconv.FormatInt(req.ID, 10)), http.StatusSeeOther)
}

// refuseMovedApprover answers a decision the store refused as not the
// reader's (ErrForbidden) because the request now has a different approver,
// and reports whether it did: the reader, who may still see it, gets the
// request as it stands with where it went (V-req-17) instead of a bare 403.
func (a *App) refuseMovedApprover(w http.ResponseWriter, r *http.Request, err error) bool {
	if !errors.Is(err, store.ErrForbidden) {
		return false
	}
	req, rerr := a.st.Request(r.Context(), pathID(r))
	if rerr != nil || !a.canSeeRequest(r, req) || req.ManagerID == auth.CurrentUser(r).ID || !a.postedFromOlderPage(r, req) {
		return false
	}
	a.renderNotYours(w, r, req)
	return true
}

// postedFromOlderPage reports whether the post carries the revision of a page
// drawn before req last changed: a decision sheet that was open when the
// request moved. Someone who was never its approver has no such sheet, so
// their post keeps its plain refusal.
func (a *App) postedFromOlderPage(r *http.Request, req store.Request) bool {
	posted := strings.TrimSpace(r.FormValue("revision"))
	if posted == "" {
		return false
	}
	current, err := a.st.RequestEditRevision(r.Context(), req)
	return err == nil && posted != current
}

// renderNotYours shows req as it stands now (400) to an approver it has moved
// away from, saying who has it and that nothing was saved.
func (a *App) renderNotYours(w http.ResponseWriter, r *http.Request, req store.Request) {
	data, err := a.requestDetailData(r, req, req.Number)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Error = "This request is now with " + req.ManagerName + ", so nothing was saved. This is the request as it stands now."
	a.renderStatus(w, r, http.StatusBadRequest, "request_detail", data)
}

// refuseMovedOn answers a decision refused with err when the request in the
// URL is no longer decidable, and reports whether it did. The request is read
// again because the store's refusal says only that it could not decide.
func (a *App) refuseMovedOn(w http.ResponseWriter, r *http.Request, err error, decidable func(store.Request) bool) bool {
	if !errors.Is(err, store.ErrValidation) {
		return false
	}
	req, rerr := a.st.Request(r.Context(), pathID(r))
	if rerr != nil || !a.canSeeRequest(r, req) || decidable(req) {
		return false
	}
	a.renderMovedOn(w, r, req, friendly(err))
	return true
}

// refuseDecision draws the page a decision was made on again (400) after the
// store refused it with a validation error, with what was typed kept in its
// sheet, and reports whether it did. A request that changed since the page
// was drawn is shown at its current revision with what changed, and the sheet
// stays shut so the changes are read first (ruling R2-17); any other refusal
// opens the sheet again.
func (a *App) refuseDecision(w http.ResponseWriter, r *http.Request, err error, sheet decisionSheet) bool {
	if !errors.Is(err, store.ErrValidation) {
		return false
	}
	req, rerr := a.st.Request(r.Context(), pathID(r))
	if rerr != nil || !a.canSeeRequest(r, req) {
		return false
	}
	title := req.Number
	if sheet.Page == "request_cancellation" {
		title = "Cancellation · " + req.Number
	}
	data, derr := a.requestDetailData(r, req, title)
	if derr != nil {
		a.respondStoreError(w, r, derr)
		return true
	}
	stale, derr := a.refusedRevision(r, &data, req, err)
	if derr != nil {
		a.respondStoreError(w, r, derr)
		return true
	}
	// A stale refusal is said on the page, above what changed; any other is
	// said once, inside the sheet it reopens.
	if stale {
		data.Error = friendly(err)
	} else {
		data.DecisionError = sentence(friendly(err))
	}
	data.DecisionSheet, data.DecisionText, data.DecisionOpen = sheet.ID, r.FormValue(sheet.Field), !stale
	a.renderStatus(w, r, http.StatusBadRequest, sheet.Page, data)
	return true
}

// renderMovedOn shows req as it stands now (400, as the refusal it is), with
// a message saying what happened to it, that nothing was saved, and the
// store's refusal.
func (a *App) renderMovedOn(w http.ResponseWriter, r *http.Request, req store.Request, refusal string) {
	data, err := a.requestDetailData(r, req, req.Number)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Error = movedOnMessage(req, auth.CurrentUser(r).ID) + ", so nothing was saved (" + strings.TrimSuffix(refusal, ".") + "). This is the request as it stands now."
	a.renderStatus(w, r, http.StatusBadRequest, "request_detail", data)
}

// movedOnMessage says what happened to a request since the approver opened
// it, naming who acted ("you" when it was the reader, in another tab). It has
// no full stop, so renderMovedOn can go on with the sentence.
func movedOnMessage(req store.Request, viewerID int64) string {
	who := func(id int64, name string) string {
		if id == viewerID {
			return "you"
		}
		return name
	}
	switch {
	case req.Status == "rejected":
		return "This request was already rejected by " + who(req.ManagerID, req.ManagerName)
	case req.Status == "returned":
		return "This request was already sent back for correction by " + who(req.ManagerID, req.ManagerName)
	case req.Status == "withdrawn":
		return "This request was withdrawn by " + who(req.RequesterID, req.RequesterName)
	case req.Status == "cancelled":
		return "This request was already cancelled"
	case req.ApprovedBy != nil:
		return "This request was already approved by " + who(*req.ApprovedBy, req.ApprovedByName)
	default:
		return "This request has moved on and is now " + strings.ToLower(requestStatusText(req.Status))
	}
}

// requestChange is one store call that moves a request to a new state.
type requestChange func(ctx context.Context, u store.User, id int64) error

// changeRequest is the shared body of the simple state-change handlers
// (return, reject, withdraw, cancel, hold, release …). It loads the request in
// the URL (404 if the reader's data scope does not reach it), runs change,
// sends the event's notifications and redirects to dest. "{id}" in dest is
// replaced by the request id. A refusal from the store is answered by
// respondStoreError and nothing is sent.
func (a *App) changeRequest(w http.ResponseWriter, r *http.Request, event, dest string, change requestChange) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if err := change(r.Context(), auth.CurrentUser(r), req.ID); err != nil {
		if !a.refuseOnRequestPage(w, r, err) {
			a.respondStoreError(w, r, err)
		}
		return
	}
	a.fire(r, event, req.ID)
	http.Redirect(w, r, strings.ReplaceAll(dest, "{id}", strconv.FormatInt(req.ID, 10)), http.StatusSeeOther)
}

// refuseOnRequestPage answers a refusal (a validation error) by drawing the
// request as it stands now, the page the reader acted from, with the refusal
// as a sentence (V-req-23), instead of a bare error page; it reports whether
// it did. The requester of a returned request gets its correction screen, as
// requestDetail shows it.
func (a *App) refuseOnRequestPage(w http.ResponseWriter, r *http.Request, err error) bool {
	if !errors.Is(err, store.ErrValidation) {
		return false
	}
	req, rerr := a.st.Request(r.Context(), pathID(r))
	if rerr != nil || !a.canSeeRequest(r, req) || req.Type == "statutory" {
		return false
	}
	page, data := "request_detail", PageData{}
	var derr error
	if a.showsReturnedCorrection(r, req) {
		page = "request_returned"
		data, derr = a.requestEditData(r, req)
	} else {
		data, derr = a.requestDetailData(r, req, req.Number)
	}
	if derr != nil {
		a.respondStoreError(w, r, derr)
		return true
	}
	data.Error = sentence(friendly(err))
	a.renderStatus(w, r, storeErrorStatus(err), page, data)
	return true
}

// requestReturn sends a pending request back to its requester for correction.
func (a *App) requestReturn(w http.ResponseWriter, r *http.Request) {
	a.decideRequest(w, r, notify.EventRequestReturned, "/approvals", pendingDecision, decisionSheet{"return-sheet", "comment", "request_detail"}, func(ctx context.Context, u store.User, id int64) error {
		return a.st.ReturnRequestAtRevision(ctx, u, id, r.FormValue("comment"), r.FormValue("revision"))
	})
}

// requestReject rejects a pending request. A rejection is final. A returned
// request may be rejected too (decision 10), by its approver or by an
// administrator (mayRejectReturned), from its own sheet; the reader goes back
// to the request.
func (a *App) requestReject(w http.ResponseWriter, r *http.Request) {
	if req, err := a.st.Request(r.Context(), pathID(r)); err == nil && req.Status == "returned" {
		a.decideRequest(w, r, notify.EventRequestRejected, "/requests/{id}", returnedDecision, decisionSheet{"reject-returned-sheet", "reason", "request_detail"}, func(ctx context.Context, u store.User, id int64) error {
			return a.st.RejectReturnedRequest(ctx, u, id, r.FormValue("reason"), r.FormValue("revision"), req.ManagerID != u.ID && a.auth.Can(u, "user", "edit"))
		})
		return
	}
	a.decideRequest(w, r, notify.EventRequestRejected, "/approvals", pendingDecision, decisionSheet{"reject-sheet", "reason", "request_detail"}, func(ctx context.Context, u store.User, id int64) error {
		return a.st.RejectRequestAtRevision(ctx, u, id, r.FormValue("reason"), r.FormValue("revision"))
	})
}

// mayRejectReturned reports whether u may reject req while it is returned
// for correction (decision 10): its approver, or an administrator (user:edit)
// rescuing a request its requester will not correct, holding approval:reject;
// never its requester, who withdraws it instead.
func (a *App) mayRejectReturned(u store.User, req store.Request) bool {
	return req.Status == "returned" && req.RequesterID != u.ID && a.auth.Can(u, "approval", "reject") &&
		(req.ManagerID == u.ID || a.auth.Can(u, "user", "edit"))
}

func returnedDecision(req store.Request) bool { return req.Status == "returned" }

// pendingDecision and cancellableDecision say whether a request is still in a
// state the approver's decision applies to: returning and rejecting decide a
// pending request; cancelling outright ends one approved and not yet paid, or
// one whose cancellation the requester asked for.
func pendingDecision(req store.Request) bool { return req.Status == "pending" }

func cancellableDecision(req store.Request) bool {
	return req.AwaitingPayment() || req.Status == "cancellation_requested"
}

// requestWithdraw lets the requester take back a request that is not yet
// approved. The approver is notified, because the item leaves their queue
// without a decision.
func (a *App) requestWithdraw(w http.ResponseWriter, r *http.Request) {
	a.changeRequest(w, r, notify.EventRequestWithdrawn, "/requests/{id}", func(ctx context.Context, u store.User, id int64) error {
		return a.st.WithdrawRequest(ctx, u, id)
	})
}

// requestReraise raises a rejected request again as a new pending request
// with its own number, notifies the approver about the new one, and shows its
// confirmation page. When the request's approver can no longer decide the
// copy and the requester has no default approver who can, the request page is
// shown again with the reason and an approver choice on its re-raise form
// (manager_id); a refused choice is shown the same way. While approver choice
// is off a choice would be refused, so the page gives the reason alone. The
// confirmation page says when the copy went to a different approver
// (requestSubmitted).
func (a *App) requestReraise(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	chosen := parseID(r.FormValue("manager_id"))
	id, created, err := a.st.ReraiseRequest(r.Context(), auth.CurrentUser(r), req.ID, chosen, r.FormValue("duplicate_reason"))
	var statutoryDuplicate *store.StatutoryDuplicateError
	if errors.Is(err, store.ErrDuplicateInvoice) || errors.As(err, &statutoryDuplicate) {
		// The refusal asks for an override reason, so the page offers the
		// field, keeps what was typed and names the matching requests the
		// reader may open (USR-06).
		data, derr := a.requestDetailData(r, req, req.Number)
		if derr != nil {
			a.respondStoreError(w, r, derr)
			return
		}
		data.Error = friendly(err)
		if statutoryDuplicate != nil {
			data.Error = a.statutoryDuplicateText(r, statutoryDuplicate)
		}
		data.ReraiseDuplicate, data.ReraiseManagerID, data.DuplicateReason = true, chosen, r.FormValue("duplicate_reason")
		in := store.RequestInput{Type: req.Type, InvoiceNo: req.InvoiceNo, InvoiceDate: req.InvoiceDate}
		if req.VendorID != nil {
			in.VendorID = *req.VendorID
		}
		if derr := a.showDuplicateInvoices(r, &data, in, req.ID, err); derr != nil {
			a.respondStoreError(w, r, derr)
			return
		}
		a.renderStatus(w, r, http.StatusBadRequest, "request_detail", data)
		return
	}
	var blocked store.ReraiseBlockedError
	needsApprover := errors.Is(err, store.ErrReraiseNeedsApprover) || (chosen > 0 && errors.Is(err, store.ErrValidation) && !errors.As(err, &blocked))
	if needsApprover || errors.Is(err, store.ErrReraiseNoDefaultApprover) {
		data, derr := a.requestDetailData(r, req, req.Number)
		if derr == nil && needsApprover {
			data.ReraiseApprovers, derr = a.st.ListApprovers(r.Context(), req.RequesterID)
		}
		if derr != nil {
			a.respondStoreError(w, r, derr)
			return
		}
		data.Error = friendly(err)
		a.renderStatus(w, r, http.StatusBadRequest, "request_detail", data)
		return
	}
	if err != nil {
		// A validation refusal (such as the throttle) is a banner on the
		// request's own page, where the Re-raise button is.
		if !errors.Is(err, store.ErrValidation) {
			a.respondStoreError(w, r, err)
			return
		}
		data, derr := a.requestDetailData(r, req, req.Number)
		if derr != nil {
			a.respondStoreError(w, r, derr)
			return
		}
		data.Error = friendly(err)
		a.renderStatus(w, r, http.StatusBadRequest, "request_detail", data)
		return
	}
	if created {
		a.fire(r, notify.EventRequestReraised, id)
	}
	http.Redirect(w, r, fmt.Sprintf("/requests/%d/submitted", id), http.StatusSeeOther)
}

// requestComment adds a comment to the request's conversation.
func (a *App) requestComment(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	_, repeated, err := a.st.AddRequestCommentOnce(r.Context(), u, req.ID, r.FormValue("body"))
	if err != nil {
		if errors.Is(err, store.ErrValidation) && r.FormValue("return_to") != "partial-review" {
			a.renderRefusedComment(w, r, req, err)
			return
		}
		// One posted from the partial-review screen is refused there, with
		// what was typed (br2-B04).
		if errors.Is(err, store.ErrValidation) && req.Status == "partial_review" {
			if data, derr := a.partialReviewData(r, req); derr == nil {
				data.Error = sentence(friendly(err))
				data.CommentBody = r.FormValue("body")
				a.renderStatus(w, r, http.StatusBadRequest, "partial_review", data)
				return
			}
		}
		a.respondStoreError(w, r, err)
		return
	}
	// A second press of the same comment added nothing, so nobody is told
	// again (V-req-29).
	if !repeated {
		// The people on the request hear of it in-app: the requester, the
		// approver and the accountant holding it, never the author
		// (decision 13).
		// The requester's first comment on a request on hold is their answer
		// to Accounts, who are waiting for it; later ones are not news. It is
		// the more specific notice, so whoever it reaches is not also told
		// of the comment (one action, one notice per person).
		events := []string{notify.EventRequestComment}
		if activeHold(req) && req.RequesterID == u.ID && !req.HoldAnswered {
			events = []string{notify.EventHoldAnswered, notify.EventRequestComment}
		}
		a.fireAction(r, req.ID, u.ID, events...)
	}
	dest := fmt.Sprintf("/requests/%d", req.ID)
	// A comment made from the partial-review screen returns there. return_to
	// is a fixed token, not a URL, so the form cannot redirect anywhere else.
	if r.FormValue("return_to") == "partial-review" && req.Status == "partial_review" {
		dest += "/partial-review"
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

// renderRefusedComment shows the request page again with the refusal and the
// comment as it was typed (400), so a comment that is too long is not lost.
func (a *App) renderRefusedComment(w http.ResponseWriter, r *http.Request, req store.Request, refusal error) {
	data, err := a.requestDetailData(r, req, req.Number)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Error = friendly(refusal)
	data.CommentBody = r.FormValue("body")
	a.renderStatus(w, r, http.StatusBadRequest, "request_detail", data)
}

// requestAttachmentUpload adds one document to a request that Accounts has put
// on hold (for example "Need GST receipt"), without changing anything else.
// Only the requester may, and only while it is on hold. These checks run
// before the file is saved; the store repeats them inside its transaction.
func (a *App) requestAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	if req.RequesterID != u.ID {
		a.respondError(w, r, http.StatusForbidden, "Only the person who raised a request may add documents to it.", nil)
		return
	}
	if !req.OnHold {
		how := "Add a comment if there is something to say about it."
		if req.Status == "pending" || req.Status == "returned" {
			how = "Edit the request to attach it instead."
		}
		a.respondError(w, r, http.StatusBadRequest, "This request is not on hold, so no document can be added to it. "+how, nil)
		return
	}
	attachment, stagedPath, err := a.stageUploadedAttachment(r)
	if err == nil && attachment == nil {
		err = fmt.Errorf("%w: choose a file to attach", store.ErrValidation)
	}
	if err == nil {
		_, err = a.st.AddHeldRequestAttachment(r.Context(), u, req.ID, *attachment)
	}
	if err != nil {
		removeStagedAttachment(a.log, r, stagedPath)
		a.respondStoreError(w, r, err)
		return
	}
	if !req.HoldAnswered { // only the first answer to this hold is news
		a.fire(r, notify.EventHoldAnswered, req.ID)
	}
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
}

// Cancellation. An approved request cannot simply be withdrawn: the requester
// asks for cancellation, payment is frozen, and the approver accepts or
// declines. The approver may also cancel a request outright, with a reason.

// requestCancelForm shows the requester the "ask to cancel" form. Only the
// requester (403 for anyone else) and only for an approved request (400).
func (a *App) requestCancelForm(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if req.RequesterID != auth.CurrentUser(r).ID {
		a.respondError(w, r, http.StatusForbidden,
			"Only the person who raised a request may ask for it to be cancelled.", nil)
		return
	}
	if !store.CancellationAskable(req) {
		a.respondError(w, r, http.StatusBadRequest,
			"Only an approved request is cancelled this way. "+reqStatusExplain(req.Status), nil)
		return
	}
	// The request page says so in place of the button; the form is not
	// offered either (br2-B05).
	if req.PaidAmount > 0 {
		a.respondError(w, r, http.StatusBadRequest,
			"Part of it has already been paid, so it can no longer be cancelled. Continue the remaining balance, or resolve it through partial review.", nil)
		return
	}
	a.render(w, r, "request_cancel", PageData{Title: "Request cancellation", Request2: req})
}

// requestCancelAsk records the requester's request to cancel an approved
// request. Payment is frozen until the approver decides.
func (a *App) requestCancelAsk(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	if err := a.st.RequestCancellation(r.Context(), u, req.ID, r.FormValue("reason")); err != nil {
		// A reason to correct is asked for again on the same form, with
		// what was typed (V-req-23); a request that moved on is shown as it
		// stands.
		if errors.Is(err, store.ErrValidation) && req.RequesterID == u.ID && store.CancellationAskable(req) {
			if now, rerr := a.st.Request(r.Context(), req.ID); rerr == nil && store.CancellationAskable(now) {
				a.renderStatus(w, r, http.StatusBadRequest, "request_cancel", PageData{Title: "Request cancellation", Request2: now,
					Error: sentence(friendly(err)), DecisionText: r.FormValue("reason")})
				return
			}
		}
		if !a.refuseOnRequestPage(w, r, err) {
			a.respondStoreError(w, r, err)
		}
		return
	}
	a.fire(r, notify.EventCancellationRequested, req.ID)
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
}

// requestCancellationForm shows the approver's cancellation screen, used both
// to decide a requested cancellation and to cancel outright. Only the
// request's approver may open it (403 otherwise).
func (a *App) requestCancellationForm(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if req.ManagerID != auth.CurrentUser(r).ID {
		a.respondError(w, r, http.StatusForbidden,
			"Only the approver this request was sent to can decide its cancellation.", nil)
		return
	}
	data, err := a.requestDetailData(r, req, "Cancellation · "+req.Number)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "request_cancellation", data)
}

// requestCancellationDecide records the approver's decision on a requested
// cancellation (decision=accept, or decline) and tells the requester which it
// was: accepted means nothing will be paid, declined means payment resumes.
func (a *App) requestCancellationDecide(w http.ResponseWriter, r *http.Request) {
	before, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	id := pathID(r)
	accept := r.FormValue("decision") == "accept"
	if err := a.st.DecideCancellationAtRevision(r.Context(), auth.CurrentUser(r), id, accept, r.FormValue("note"), r.FormValue("revision")); err != nil {
		sheet := decisionSheet{"decline-sheet", "note", "request_cancellation"}
		if accept {
			sheet.ID = "accept-sheet"
		}
		if !a.refuseMovedOn(w, r, err, func(q store.Request) bool { return q.Status == "cancellation_requested" }) && !a.refuseDecision(w, r, err, sheet) {
			a.respondStoreError(w, r, err)
		}
		return
	}
	if accept {
		// Accepting ended the reservation; the accountant who held it is
		// still the one told (br1-U6).
		a.fireActionHeldBy(r, id, 0, before.ProcessingBy, notify.EventCancellationAccepted)
	} else {
		a.fire(r, notify.EventCancellationDeclined, id)
	}
	http.Redirect(w, r, "/approvals?bucket=cancellations", http.StatusSeeOther)
}

// requestCancelOutright is the approver cancelling a request nobody asked to
// cancel. The requester is notified, since they did not see it coming.
func (a *App) requestCancelOutright(w http.ResponseWriter, r *http.Request) {
	a.decideRequest(w, r, notify.EventRequestCancelled, "/requests/{id}", cancellableDecision, decisionSheet{"outright-sheet", "reason", "request_cancellation"}, func(ctx context.Context, u store.User, id int64) error {
		return a.st.CancelRequestAtRevision(ctx, u, id, r.FormValue("reason"), r.FormValue("revision"))
	})
}

// approvalTab is one tab on the approvals queue, selecting requests by status.
// Decided has none: it is the approver's history (approvalTabOptions).
type approvalTab struct {
	Key, Label string
	Statuses   []string
}

// approvalTabs are the approvals queue's tabs, in display order.
var approvalTabs = []approvalTab{
	{"to-approve", "To approve", []string{"pending"}},
	{"cancellations", "Cancellations", []string{"cancellation_requested"}},
	// A partial payment waits on the same approver to accept the shortfall.
	{"partial-review", "Partial review", []string{"partial_review"}},
	{"decided", "Decided", nil},
}

// approvals is the approver's queue: requests sent to the reader as approver,
// within their request data scope, one tab per status group with a count on
// each. Requests the reader raised themselves never appear here. Each request
// is decided on its own page; there is no bulk approval.
func (a *App) approvals(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	query := r.URL.Query().Get("q")
	bucket := r.URL.Query().Get("bucket")
	if !knownApprovalTab(bucket) {
		bucket = approvalTabs[0].Key
	}
	counts := map[string]int{}
	var page store.RequestPage
	for _, tab := range approvalTabs {
		opts := approvalTabOptions(tab, a.auth.Scope(u, "request"), u.ID, query)
		if tab.Key != bucket {
			n, err := a.st.CountRequests(r.Context(), opts)
			if err != nil {
				a.respondStoreError(w, r, err)
				return
			}
			counts[tab.Key] = n
			continue
		}
		// The tab on screen is paged like /requests. Decided is a history,
		// read from the latest back; the waiting tabs keep the longest-waiting
		// first.
		var err error
		page, err = a.st.ListRequestsPage(r.Context(), store.RequestPageOptions{RequestListOptions: opts,
			Offset: int(parseID(r.URL.Query().Get("offset"))), NewestFirst: tab.Key == "decided"})
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		counts[tab.Key] = page.Total
	}
	paidOn, err := a.verbalPaidOn(r.Context(), page.Requests)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	notice, err := a.reassignedNotice(r)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "approvals", PageData{Title: "Approvals", Requests: page.Requests, Page: page, Bucket: bucket,
		Counts: counts, Query: query, VerbalPaidOn: paidOn, Notice: notice})
}

// knownApprovalTab reports whether key names one of approvalTabs.
func knownApprovalTab(key string) bool {
	return slices.ContainsFunc(approvalTabs, func(tab approvalTab) bool { return tab.Key == key })
}

// requestsExport downloads the list the export was offered on as
// requests.csv, using the same filters and order as that screen but with no
// row limit: an export for reconciliation must not drop rows. The rows are
// streamed to the response as they are read (R2-26), a batch at a time. The
// export is audited.
func (a *App) requestsExport(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	opts, summary := a.requestExportOptions(r)
	// Audited once the query has run (its first row, or its end with none),
	// so an export that failed at the start logs nothing.
	audit := sync.OnceFunc(func() {
		a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "export",
			EntityType: "payment_request", Summary: summary})
	})
	a.streamCSV(w, r, "requests.csv",
		append([]string{"Number", "Status", "Type", "Title", "Amount", "Approved amount", "Payee", "Requester", "Approver", "Created"}, verbalCSVHeader...),
		func(write func([]string) error) error {
			batch := make([]store.Request, 0, 500)
			// Only a recorded verbal approval needs its first payment day, for
			// the gap; a batch's are read in one query.
			flush := func() error {
				var verbalIDs []int64
				for _, req := range batch {
					if req.PaidOnVerbal && req.ApprovalRecordedAt != nil {
						verbalIDs = append(verbalIDs, req.ID)
					}
				}
				firstPaid, err := a.st.FirstPaidOn(r.Context(), verbalIDs)
				if err != nil {
					return err
				}
				for _, req := range batch {
					// The approved amount is empty until the request is decided.
					approved := ""
					if req.ApprovedAmount != nil {
						approved = csvAmount(*req.ApprovedAmount)
					}
					if err := write(append([]string{csvText(req.Number), heldStatusText(csvText(req.Status), req.OnHold), typeLabel(req.Type), csvText(req.ShortTitle),
						csvAmount(req.Amount), approved, csvText(req.Vendor), csvText(req.RequesterName), csvText(req.ManagerName),
						req.CreatedAt.Local().Format(time.DateOnly)}, verbalCSVCells(req, firstPaid[req.ID])...)); err != nil {
						return err
					}
				}
				batch = batch[:0]
				return nil
			}
			// No heavy-read slot (store.heavyRead): a slow download must not hold one of the searches' slots.
			err := a.st.EachRequest(r.Context(), opts, func(req store.Request) error {
				audit()
				if batch = append(batch, req); len(batch) == cap(batch) {
					return flush()
				}
				return nil
			})
			if err != nil {
				return err
			}
			audit()
			return flush()
		})
}

// requestExportOptions is the filter and order of the screen an export was
// offered on, and the audit summary naming it. ?approvals=<tab> is an
// /approvals tab: requests routed to the reader in that tab's statuses, with
// its search and order, exactly as approvals lists them (R4-9, INT-01); an
// unknown tab is the first, as on that page. Otherwise it is the /requests
// list (requestListOptions).
func (a *App) requestExportOptions(r *http.Request) (store.RequestPageOptions, string) {
	q := r.URL.Query()
	if !q.Has("approvals") {
		return store.RequestPageOptions{RequestListOptions: a.requestListOptions(r)}, "Exported request list"
	}
	tab := approvalTabs[0]
	if i := slices.IndexFunc(approvalTabs, func(t approvalTab) bool { return t.Key == q.Get("approvals") }); i >= 0 {
		tab = approvalTabs[i]
	}
	u := auth.CurrentUser(r)
	return store.RequestPageOptions{RequestListOptions: approvalTabOptions(tab, a.auth.Scope(u, "request"), u.ID, q.Get("q")),
		NewestFirst: tab.Key == "decided"}, "Exported approvals: " + tab.Label
}

// searchCount is a /requests count as the screen shows it: a search's counts
// stop past store.SearchCountCap (R4-8), so one beyond it reads as the cap
// with a plus, "1,000+", grouped as amounts are.
func searchCount(query string, n int) string {
	if strings.TrimSpace(query) != "" && n > store.SearchCountCap {
		grouped := strings.TrimSuffix(strings.TrimPrefix(money.FormatPaise(int64(store.SearchCountCap)*100), "₹"), ".00")
		return grouped + "+"
	}
	return strconv.Itoa(n)
}

// optionalID returns nil for an id of 0 or less, else a pointer to id.
func optionalID(id int64) *int64 {
	if id <= 0 {
		return nil
	}
	return &id
}

// requestClearURL is the "clear filters" link on /requests. It drops the
// user's filters but keeps the scope, the current tab, and the vendor or
// report the reader came from.
func requestClearURL(r *http.Request, opts store.RequestListOptions) string {
	q := url.Values{"scope": {opts.Scope}, "bucket": {opts.Bucket}}
	if opts.VendorID > 0 {
		q.Set("vendor_id", fmt.Sprint(opts.VendorID))
	}
	if back := safeReportBack(r.URL.Query().Get("back")); back != "" {
		q.Set("back", back)
		if opts.ProjectID > 0 {
			q.Set("project_id", fmt.Sprint(opts.ProjectID))
		}
	}
	if target := auth.SafeReturnPath(r.URL.Query().Get("return_to")); target != "" && target != "/" {
		q.Set("return_to", target)
	}
	return "/requests?" + q.Encode()
}
