// request_validation.go checks a request form before it is written: the pure
// field rules (validateRequestInput), clearing fields the chosen type does not
// use, database checks on the ids the form names (approver, project, head,
// vendor), the urgency and attachment policies, and the duplicate-invoice
// guard. prepareRequestInput runs them in one fixed order for a new request,
// an edit and a re-raise, so they can never validate differently.
// requireApproverChoice applies the allow_approver_choice setting inside each
// writer's transaction.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"fervidbudget/internal/money"
)

// requestTypes are the request types validateRequestInput accepts. The
// `recoverable` type is a deposit or guarantee (EMD, PBG, ICD, a security
// deposit). It is a type of its own because of its payee: an employee advance
// always pays the person raising it (forcesRequesterPayee), while a deposit is
// paid to the counterparty or tender authority the requester names.
var requestTypes = map[string]bool{
	"vendor_invoice": true, "vendor_advance": true, "reimbursement": true,
	"employee_advance": true, "recoverable": true, "statutory": true,
}

// budgetOnlyTypes are the types that are always a budget expense against a
// project head. The value names the type in the refusal message.
var budgetOnlyTypes = map[string]string{
	"vendor_invoice": "a vendor invoice",
	"vendor_advance": "a vendor advance",
	"reimbursement":  "reimbursement",
	"statutory":      "a statutory payment",
}

// recoverableRule is what one recoverable category demands of a request.
type recoverableRule struct{ RequiresProject, RequiresCounterparty bool }

// recoverableCategoryRules is the built-in default rule set. The live rules
// come from the recoverable_categories table (see recoverableRules), which the
// migration seeds from this map; the map also serves the pure validator tests.
// TestSeededCategoriesMatchPhase2Rules fails if the two ever drift.
var recoverableCategoryRules = map[string]recoverableRule{
	"emd":              {RequiresProject: true},
	"pbg":              {RequiresProject: true},
	"icd":              {RequiresCounterparty: true},
	"employee_advance": {},
	"security_deposit": {RequiresCounterparty: true},
	"other":            {},
}

// validateRequestInput checks a request form's own fields: amount, title,
// purpose, approver (never the requester), treatment, type, date formats, and
// then what each type requires (project and head, vendor, invoice details,
// recoverable details). It reads no database; the caller passes the
// recoverable category rules so they can come from the table.
func validateRequestInput(in RequestInput, rules map[string]recoverableRule) error {
	if in.Amount <= 0 || in.Amount > money.MaxAmount {
		return fmt.Errorf("%w: a positive amount is required", ErrValidation)
	}
	if IsBlank(in.ShortTitle) {
		return fmt.Errorf("%w: a short title is required — it is what your approver sees in their list", ErrValidation)
	}
	if IsBlank(in.Purpose) {
		return fmt.Errorf("%w: purpose is required", ErrValidation)
	}
	if in.ManagerID <= 0 {
		return fmt.Errorf("%w: choose an approver", ErrValidation)
	}
	// Nobody may approve their own request, whatever roles they hold. This is
	// a fixed rule, not a setting.
	if in.RequesterID > 0 && in.ManagerID == in.RequesterID {
		return fmt.Errorf("%w: you cannot approve your own request — choose another approver", ErrValidation)
	}
	if in.Treatment != "budget" && in.Treatment != "recoverable" {
		return fmt.Errorf("%w: treatment must be budget or recoverable", ErrValidation)
	}
	if !requestTypes[in.Type] {
		return fmt.Errorf("%w: unknown request type", ErrValidation)
	}
	for _, d := range []struct{ label, value string }{
		{"needed-by date", in.NeededBy},
		{"expected return date", in.ExpectedReturnDate},
		{"invoice date", in.InvoiceDate},
		{"expense date", in.ExpenseDate},
	} {
		if d.value != "" && !validDate(d.value) {
			return fmt.Errorf("%w: %s is invalid", ErrValidation, d.label)
		}
	}
	needsProjectHead := func() error {
		if in.ProjectID <= 0 || in.HeadID <= 0 {
			return fmt.Errorf("%w: project and head are required for this type", ErrValidation)
		}
		return nil
	}
	needsVendor := func() error {
		if in.VendorID <= 0 {
			return fmt.Errorf("%w: choose a vendor from the vendor master", ErrValidation)
		}
		return nil
	}
	needsRecoverable := func() error {
		rule, ok := rules[in.RecoverableCategory]
		if !ok {
			return fmt.Errorf("%w: choose a recoverable category", ErrValidation)
		}
		if !validDate(in.ExpectedReturnDate) {
			return fmt.Errorf("%w: expected return date is required for recoverables", ErrValidation)
		}
		if IsBlank(in.RepaymentNotes) {
			return fmt.Errorf("%w: repayment or refund terms are required for recoverables", ErrValidation)
		}
		if rule.RequiresProject && in.ProjectID <= 0 {
			return fmt.Errorf("%w: this recoverable category always belongs to a project", ErrValidation)
		}
		if rule.RequiresCounterparty && IsBlank(in.Counterparty) {
			return fmt.Errorf("%w: this recoverable category needs a counterparty company", ErrValidation)
		}
		return nil
	}
	if noun, ok := budgetOnlyTypes[in.Type]; ok {
		if in.Treatment != "budget" {
			return fmt.Errorf("%w: %s is a budget expense", ErrValidation, noun)
		}
		// A statutory payment is charged through its split lines, or not at
		// all when its category is outside the budget; validateStatutoryTx
		// checks which, so it is the one budget type without this rule.
		if in.Type != "statutory" {
			if err := needsProjectHead(); err != nil {
				return err
			}
		}
	}
	switch in.Type {
	case "vendor_invoice":
		if err := needsVendor(); err != nil {
			return err
		}
		if strings.TrimSpace(in.InvoiceNo) == "" {
			return fmt.Errorf("%w: the invoice number is required", ErrValidation)
		}
		if !validDate(in.InvoiceDate) {
			return fmt.Errorf("%w: the invoice date is required", ErrValidation)
		}
	case "vendor_advance":
		if err := needsVendor(); err != nil {
			return err
		}
		if IsBlank(in.AdvanceReason) {
			return fmt.Errorf("%w: say what the advance is for", ErrValidation)
		}
	case "reimbursement":
		if !validDate(in.ExpenseDate) {
			return fmt.Errorf("%w: the expense date is required", ErrValidation)
		}
	case "employee_advance":
		if IsBlank(in.AdvanceReason) {
			return fmt.Errorf("%w: say what the money is for", ErrValidation)
		}
		if in.Treatment == "budget" {
			return needsProjectHead()
		}
		// An employee advance pays the person raising it, so its category is
		// fixed: an EMD, PBG or ICD filed under this type would be a deposit
		// recorded as owed to the employee. The seeded category code is the
		// stable identity, so renaming the category keeps this rule working.
		if in.RecoverableCategory != employeeAdvanceCategory {
			return fmt.Errorf("%w: an employee advance is always in the Employee advance category — a deposit, guarantee or loan is raised as its own request type", ErrValidation)
		}
		return needsRecoverable()
	case "recoverable":
		if in.Treatment != "recoverable" {
			return fmt.Errorf("%w: recoverable type requires recoverable treatment", ErrValidation)
		}
		if in.RecoverableCategory == employeeAdvanceCategory {
			return fmt.Errorf("%w: an advance to an employee is raised as an Employee advance, which pays the person raising it", ErrValidation)
		}
		if err := needsRecoverable(); err != nil {
			return err
		}
		// The payee is free text but may not be blank: it is who Accounts pays.
		if IsBlank(in.VendorPayee) {
			return fmt.Errorf("%w: say who receives the money — the counterparty company or the authority holding the deposit", ErrValidation)
		}
	}
	return nil
}

// validateRequestText applies the request text limits (R2-7) to every text
// field the request form posts.
func validateRequestText(in RequestInput) error {
	return checkLengths(
		lengthRule{"short title", in.ShortTitle, MaxTitleRunes},
		lengthRule{"purpose", in.Purpose, MaxPurposeRunes},
		lengthRule{"payee name", in.VendorPayee, MaxTitleRunes},
		lengthRule{"counterparty name", in.Counterparty, MaxTitleRunes},
		lengthRule{"invoice number", in.InvoiceNo, MaxInvoiceNoRunes},
		lengthRule{"challan reference", in.ChallanRef, MaxReferenceRunes},
		lengthRule{"reason for the advance", in.AdvanceReason, MaxReasonRunes},
		lengthRule{"repayment or refund terms", in.RepaymentNotes, MaxReasonRunes},
		lengthRule{"reason it is urgent", in.UrgencyReason, MaxReasonRunes},
		lengthRule{"reason there is no document", in.AttachmentExceptionReason, MaxReasonRunes},
		lengthRule{"duplicate override reason", in.DuplicateReason, MaxReasonRunes},
	)
}

// validateRequestDates keeps a request's dates in a sensible range (R2-8),
// in local time: an invoice or expense happened between 1 January 2000 and
// today, and the money is required between today and five years from now. It
// runs after validateRequestInput, so every date is already a YYYY-MM-DD,
// and those compare as strings.
//
// The required-by date may have passed in two cases: a statutory request's is
// the statutory due date, which a late payment is past (R2-8a), and a re-raise
// (allowPassedRequiredBy) copies a date the requester cannot correct first.
// The five-year upper bound always applies.
//
// A recoverable's expected return date runs from the request's date (today,
// when it is raised or corrected) to five years from today (R4-4), so a slip
// in the year cannot age it absurdly on the register. A re-raise copies it
// with the same allowance as the required-by date.
func validateRequestDates(in RequestInput, now time.Time, allowPassedRequiredBy bool) error {
	today := now.Format("2006-01-02")
	for _, d := range []struct{ field, label, value string }{
		{"invoice_date", "invoice date", in.InvoiceDate},
		{"expense_date", "expense date", in.ExpenseDate},
	} {
		if d.value != "" && (d.value < "2000-01-01" || d.value > today) {
			return DateRangeError{Field: d.field, Msg: "the " + d.label + " must be between 1 January 2000 and today"}
		}
	}
	passed := in.NeededBy < today && !allowPassedRequiredBy && in.Type != "statutory"
	if in.NeededBy != "" && (passed || in.NeededBy > now.AddDate(5, 0, 0).Format("2006-01-02")) {
		return DateRangeError{Field: "needed_by", Msg: "the needed-by date must be between today and five years from today"}
	}
	fiveYears := now.AddDate(5, 0, 0).Format("2006-01-02")
	if in.ExpectedReturnDate != "" && ((in.ExpectedReturnDate < today && !allowPassedRequiredBy) || in.ExpectedReturnDate > fiveYears) {
		return DateRangeError{Field: "expected_return", Msg: "the expected return date must be between today and five years from today"}
	}
	return nil
}

// DateRangeError is validateRequestDates' refusal: an ErrValidation that
// names the form field it is about (invoice_date, expense_date, needed_by or
// expected_return), so the form can highlight it.
type DateRangeError struct{ Field, Msg string }

func (e DateRangeError) Error() string { return ErrValidation.Error() + ": " + e.Msg }

func (e DateRangeError) Unwrap() error { return ErrValidation }

// employeeAdvanceCategory is the code of the seeded Employee advance category.
// Codes never change (see RecoverableCategory), so it survives a rename.
const employeeAdvanceCategory = "employee_advance"

// forcesRequesterPayee reports whether the payee must be the requester. These
// types never carry a vendor row; the payee name is the only payee. The
// `recoverable` type is not one of them: a deposit or guarantee is paid to the
// counterparty or tender authority the requester names.
func forcesRequesterPayee(t string) bool {
	return t == "reimbursement" || t == "employee_advance"
}

// scrubFieldsNotOwned clears the fields that the request's treatment and type
// do not use, before anything is validated or written.
//
// The form shows these fields as alternatives, but hiding a field is not
// validation: a crafted POST could otherwise store both halves, and the detail
// page prints every non-empty column, so one request could read as recoverable
// while every query treats it as a budget expense. Clearing first also means the
// validator sees exactly what will be stored, and a value about to be dropped
// cannot be refused for being malformed.
func scrubFieldsNotOwned(in RequestInput) RequestInput {
	// Recoverable columns belong to the treatment, not the type: an employee
	// advance is recoverable or budget depending on how it was raised.
	if in.Treatment != "recoverable" {
		in.RecoverableCategory = ""
		in.Counterparty = ""
		in.ExpectedReturnDate = ""
		in.RepaymentNotes = ""
	}
	// The rest belong to the type, and mirror validateRequestInput's per-type
	// requirements exactly — whatever a type is asked for, it keeps.
	if in.Type != "vendor_invoice" {
		in.InvoiceNo = ""
		in.InvoiceDate = ""
	}
	if in.Type != "vendor_advance" && in.Type != "employee_advance" {
		in.AdvanceReason = ""
	}
	if in.Type != "reimbursement" {
		in.ExpenseDate = ""
	}
	// A deposit or guarantee names its payee in text. The form offers no vendor
	// control for it, so a vendor_id in the body is a forged link to the vendor
	// master that would put that vendor's name over the payee the requester typed.
	if in.Type == "recoverable" {
		in.VendorID = 0
	}
	// A statutory payment (CR-03/05) is paid to the authority it names and is
	// charged only through its split lines: the row carries the first line's
	// project and head for display, or none. Other types never keep its fields.
	if in.Type == "statutory" {
		in.VendorID, in.ProjectID, in.HeadID = 0, 0, 0
		if len(in.Splits) > 0 {
			in.ProjectID, in.HeadID = in.Splits[0].ProjectID, in.Splits[0].HeadID
		}
	} else {
		in.StatutoryCategory, in.StatutoryPeriod, in.ChallanRef = "", "", ""
		in.PenaltyAmount = 0
		in.Splits = nil
	}
	return in
}

// requireApprover refuses an approver who could not decide the request: the
// person must pass approverSQL (active, approval:approve, and a request scope
// that reaches the requests routed to them). The form only offers such people
// (ListApprovers), but a hand-made POST could name anybody, and a request
// routed to someone who cannot approve or see it would be stuck for good. It
// reads through q (the database or the caller's transaction). The refusal
// says when the person approves but cannot see the requests sent to them.
func requireApprover(ctx context.Context, q rowQuerier, managerID int64) error {
	approves, eligible, err := approverStanding(ctx, q, managerID)
	switch {
	case err != nil:
		return err
	case eligible:
		return nil
	case approves:
		return fmt.Errorf("%w: %s — choose one of the approvers offered", ErrValidation, msgApproverCannotSee)
	default:
		return fmt.Errorf("%w: that person cannot approve requests — choose one of the approvers offered", ErrValidation)
	}
}

// validateRequestRefs re-checks against the database the ids that the form
// only narrows with a <select>: the approver must be able to approve, the head
// must be open and belong to the project the request names (or, with no head,
// the project must be open), and the vendor must still be active. The head test
// uses the same condition as ListHeads(ctx, true), which builds the form's list.
func validateRequestRefs(ctx context.Context, q rowQuerier, in RequestInput) error {
	if err := requireApprover(ctx, q, in.ManagerID); err != nil {
		return err
	}
	if in.HeadID > 0 {
		var projectID int64
		var headActive, projectActive int
		err := q.QueryRowContext(ctx, `SELECT h.project_id, h.active, p.active
 FROM heads h JOIN projects p ON p.id=h.project_id WHERE h.id=?`, in.HeadID).
			Scan(&projectID, &headActive, &projectActive)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: that budget head does not exist", ErrValidation)
		}
		if err != nil {
			return err
		}
		if in.ProjectID > 0 && projectID != in.ProjectID {
			// Every budget and variance figure is keyed on the head, so a request
			// that names one project and charges another project's head
			// misattributes the spend the moment it is paid.
			return fmt.Errorf("%w: that budget head belongs to a different project — choose a head under the project you named", ErrValidation)
		}
		if headActive != 1 || projectActive != 1 {
			// A head removed with a deleted draft, or still only in a draft,
			// is no head the requester could have been offered.
			var gone bool
			if err := q.QueryRowContext(ctx, `SELECT h.removed_at IS NOT NULL OR h.draft_plan IS NOT NULL OR p.removed_at IS NOT NULL OR p.draft_plan IS NOT NULL
 FROM heads h JOIN projects p ON p.id=h.project_id WHERE h.id=?`, in.HeadID).Scan(&gone); err != nil {
				return err
			}
			if gone {
				return fmt.Errorf("%w: that budget head does not exist — choose one of the heads offered", ErrValidation)
			}
			return fmt.Errorf("%w: that budget head has been retired — choose a head that is still open", ErrValidation)
		}
	} else if in.ProjectID > 0 {
		// A recoverable may link a project without a head, so the project is
		// checked on its own: the register groups recoverables by it.
		var active int
		err := q.QueryRowContext(ctx, `SELECT active FROM projects WHERE id=?`, in.ProjectID).Scan(&active)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: that project does not exist", ErrValidation)
		}
		if err != nil {
			return err
		}
		if active != 1 {
			return fmt.Errorf("%w: that project has been retired — choose a project that is still open", ErrValidation)
		}
	}
	if in.VendorID > 0 {
		var status string
		err := q.QueryRowContext(ctx, `SELECT status FROM vendors WHERE id=?`, in.VendorID).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: that vendor does not exist", ErrValidation)
		}
		if err != nil {
			return err
		}
		if status != "active" {
			// An inactive vendor is one the business has decided not to pay.
			return fmt.Errorf("%w: that vendor is no longer active — choose an active vendor", ErrValidation)
		}
	}
	return nil
}

// prepareRequestInput normalises and validates a request form for both a new
// request and an edit, in one fixed order: the requester is the actor, types
// that pay the requester get the actor as payee, unused fields are cleared,
// then the field rules, the database references and the urgency policy are
// checked. It returns the cleaned input and the recoverable category's row id
// (nil when the request is not recoverable). It reads through q: the database,
// or the caller's write transaction (ReraiseRequest validates inside its own).
func prepareRequestInput(ctx context.Context, q querier, actor User, in RequestInput, reraise bool) (RequestInput, any, error) {
	in.RequesterID = actor.ID
	if forcesRequesterPayee(in.Type) {
		in.VendorID = 0
		in.VendorPayee = actor.Name
	}
	in = scrubFieldsNotOwned(in)
	in.InvoiceNo, in.ChallanRef = CleanToken(in.InvoiceNo), CleanToken(in.ChallanRef)
	in.ShortTitle, in.VendorPayee, in.Counterparty = CleanLine(in.ShortTitle), CleanLine(in.VendorPayee), CleanLine(in.Counterparty)
	// Free text drops NUL, control and bidi characters too, keeping line
	// breaks, tabs, ZWJ and ZWNJ (br3-B04).
	in.Purpose, in.AdvanceReason, in.RepaymentNotes = CleanMultiline(in.Purpose), CleanMultiline(in.AdvanceReason), CleanMultiline(in.RepaymentNotes)
	in.UrgencyReason = CleanLine(in.UrgencyReason)
	rules, err := recoverableRules(ctx, q)
	if err != nil {
		return in, 0, err
	}
	// A retired category is refused by name (d-L02); the forms keep it shown.
	if _, active := rules[in.RecoverableCategory]; in.Treatment == "recoverable" && !active {
		if err := retiredCategory(ctx, q, in.RecoverableCategory); err != nil {
			return in, 0, err
		}
	}
	if err := validateRequestInput(in, rules); err != nil {
		return in, 0, err
	}
	if err := validateRequestText(in); err != nil {
		return in, 0, err
	}
	if err := validateRequestDates(in, time.Now(), reraise); err != nil {
		return in, 0, err
	}
	refs := in
	if in.Type == "statutory" {
		// The row carries its first split line's project and head only for
		// display; validateStatutoryTx checks every line, naming it ("Line 1:
		// … is not a head of …"), so the row's copy is not checked here.
		refs.ProjectID, refs.HeadID = 0, 0
	}
	if err := validateRequestRefs(ctx, q, refs); err != nil {
		return in, 0, err
	}
	categoryID, err := recoverableCategoryLink(ctx, q, in.Treatment, in.RecoverableCategory)
	if err != nil {
		return in, 0, err
	}
	mode, err := urgencyMode(ctx, q)
	if err != nil {
		return in, 0, err
	}
	if err := validateUrgency(in, mode); err != nil {
		return in, 0, err
	}
	return in, categoryID, nil
}

// ErrApproverNotDefault refuses a request routed to anybody but the
// requester's default approver while the allow_approver_choice setting is off.
// It is a sentinel so the request forms can show it on the approver field.
var ErrApproverNotDefault = fmt.Errorf("%w: requests must go to your default approver — ask an administrator if your default approver is missing or should change", ErrValidation)

// requireApproverChoice applies the allow_approver_choice setting ('1', the
// default, lets the requester choose; '0' does not) to the approver the
// requester is sending a request to. With choice off the approver must be the
// requester's current users.default_approver_id. current is the approver the
// request already has (0 for a new request): keeping it is not a choice, so an
// edit that leaves it alone passes even when an approver's reassignment, or a
// request raised while choice was on, means it is not the default. It reads
// through q, so writers call it with their transaction.
func requireApproverChoice(ctx context.Context, q rowQuerier, requesterID, managerID, current int64) error {
	choice, err := appSetting(ctx, q, "allow_approver_choice")
	if err != nil {
		return err
	}
	if choice != "0" || (current > 0 && managerID == current) {
		return nil
	}
	var defaultApprover sql.NullInt64
	if err := q.QueryRowContext(ctx, `SELECT default_approver_id FROM users WHERE id=?`, requesterID).Scan(&defaultApprover); err != nil {
		return err
	}
	if !defaultApprover.Valid || defaultApprover.Int64 != managerID {
		return ErrApproverNotDefault
	}
	return nil
}

// UrgencyMode is urgencyMode for the forms, so they offer exactly what a
// save will ask for (INT-08).
func (s *Store) UrgencyMode(ctx context.Context) (string, error) {
	return urgencyMode(ctx, s.db)
}

// urgencyMode returns the configured urgency policy: "reason" (the default:
// an urgent request must say why), "free" (no reason needed) or "disabled"
// (nothing may be marked urgent).
func urgencyMode(ctx context.Context, q rowQuerier) (string, error) {
	mode, err := appSetting(ctx, q, "urgency_mode")
	if err != nil {
		return "", err
	}
	switch mode {
	case "free", "disabled", "reason":
		return mode, nil
	default:
		return "reason", nil
	}
}

// ErrUrgencyReasonRequired refuses an urgent request with no reason when the
// configuration asks for one. It is a sentinel so the request form can tie the
// message to the reason field with errors.Is instead of matching its wording.
var ErrUrgencyReasonRequired = fmt.Errorf("%w: say why this is urgent", ErrValidation)

// validateUrgency applies the urgency policy to an urgent request. It is kept
// apart from validateRequestInput because the policy is a setting, and
// validateRequestInput reads no database.
func validateUrgency(in RequestInput, mode string) error {
	if !in.Urgent {
		return nil
	}
	switch mode {
	case "disabled":
		return fmt.Errorf("%w: urgent requests are switched off", ErrValidation)
	case "free":
		return nil
	default:
		if IsBlank(in.UrgencyReason) {
			return ErrUrgencyReasonRequired
		}
	}
	return nil
}

// validateAttachmentPolicy applies the "attachments required" setting. It never
// blocks outright: with no document the requester must give a written reason,
// because a real document is sometimes genuinely unavailable.
func validateAttachmentPolicy(required bool, attachmentCount int, exceptionReason string) error {
	if !required || attachmentCount > 0 {
		return nil
	}
	if IsBlank(exceptionReason) {
		return fmt.Errorf("%w: attach a supporting document, or say why you cannot", ErrValidation)
	}
	return nil
}

// attachmentsRequired reports whether the "attachments required" setting is on.
func (s *Store) attachmentsRequired(ctx context.Context) (bool, error) {
	v, err := s.AppSetting(ctx, "require_attachments")
	return v == "1", err
}

// minDuplicateReasonRunes is how many characters an override reason for a
// duplicate vendor invoice or statutory period needs. R2-10 counts
// characters, not bytes.
const minDuplicateReasonRunes = 10

// shortDuplicateReason reports whether reason has too few visible characters
// to override a duplicate warning (R3-15).
func shortDuplicateReason(reason string) bool {
	return visibleRunes(reason) < minDuplicateReasonRunes
}

// ErrDuplicateInvoice refuses a vendor invoice that is already on another live
// request when no long enough override reason was given.
var ErrDuplicateInvoice = fmt.Errorf("%w: this vendor invoice already exists; review the matching request and give an override reason of at least 10 characters", ErrValidation)

// InvoiceKey is the one form of an invoice number that every duplicate check
// compares (R2-10), stored as payment_requests.invoice_key: the CleanToken'd
// number in NFKC, with every space, dash (U+2212 too) and punctuation mark
// removed, and Unicode case folded (V-req-12). So "ＤＵＰ－７７", "dup 77",
// "DUP–77", "DUP/77", "DUP.77" and "DUP77" are one invoice; "DUP-78" is not.
//
// The key is stored, so any change to this function needs a new migration
// that back-fills invoice_key for every existing row (as v33 and v60 did);
// otherwise old and new rows stop matching. The load-test seed writes it too.
func InvoiceKey(invoiceNo string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || foldDash(r) == '-' {
			return -1
		}
		return r
	}, norm.NFKC.String(CleanToken(invoiceNo)))
	// Folding can leave a string that is not NFKC, so normalise again.
	return norm.NFKC.String(cases.Fold().String(s))
}

// foldDash makes every Unicode dash (U+2010 to U+2015, U+2212) "-" and
// leaves any other rune as it is. InvoiceKey and NameKey both use it.
func foldDash(r rune) rune {
	if r >= '‐' && r <= '―' || r == '−' {
		return '-'
	}
	return r
}

// duplicateInvoiceSQL is the predicate on payment_requests r for "another
// live request for the same vendor invoice": a vendor invoice with the same
// vendor (or a stored twin with the same name key) and invoice key, an
// invoice date within a year either side (decision 11, V-req-13: 31 December
// and 1 January are one invoice), and not withdrawn, rejected or cancelled.
// The save check and the warning panel both use it. It reads through
// idx_requests_invoice_key. ok is false when in has no vendor, invoice number
// or invoice date to match on.
func duplicateInvoiceSQL(in RequestInput, excludeID int64) (clause string, args []any, ok bool) {
	key := InvoiceKey(in.InvoiceNo)
	if in.VendorID <= 0 || key == "" {
		return "", nil, false
	}
	day, err := time.Parse("2006-01-02", in.InvoiceDate)
	if err != nil {
		return "", nil, false
	}
	// A date range rather than a function of invoice_date, so the index is used.
	// The vendor is the picked one or a stored twin with the same name key
	// (R3-15), so the look-alike vendor is no way round the check. The unary +
	// keeps the planner off the type index, which the IN list would otherwise
	// make it prefer to idx_requests_invoice_key.
	return `r.id<>? AND +r.type='vendor_invoice' AND r.vendor_id IN (SELECT ? UNION SELECT t.id FROM vendors v JOIN vendors t ON t.name_key=v.name_key WHERE v.id=? AND v.name_key<>'')
 AND r.invoice_key=? AND r.invoice_date>=? AND r.invoice_date<=?
 AND r.status NOT IN ('withdrawn','rejected','cancelled')`,
		[]any{excludeID, in.VendorID, in.VendorID, key, day.AddDate(-1, 0, 0).Format("2006-01-02"), day.AddDate(1, 0, 0).Format("2006-01-02")}, true
}

// requireDuplicateReasonTx refuses a vendor invoice that matches another live
// request (duplicateInvoiceSQL) unless the requester gives an override reason
// of at least 10 characters. A duplicate is a warning with a recorded reason,
// never a ban. excludeID is the request being edited (0 for a new one). The
// check counts every request, not only those the requester may see, but
// reveals none of them.
func requireDuplicateReasonTx(ctx context.Context, tx *sql.Tx, in RequestInput, excludeID int64) error {
	if in.Type != "vendor_invoice" || !shortDuplicateReason(in.DuplicateReason) {
		return nil
	}
	clause, args, ok := duplicateInvoiceSQL(in, excludeID)
	if !ok {
		return nil
	}
	var found bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payment_requests r WHERE `+clause+`)`, args...).Scan(&found); err != nil {
		return err
	}
	if found {
		return ErrDuplicateInvoice
	}
	return nil
}

// validateVerbalApproval checks a verbal approval and returns it trimmed. The
// day must be a real YYYY-MM-DD no later than todayLocal and no earlier than
// submittedLocalDay (both server-local days, the way validatePaymentTx reads
// "today"; an empty submittedLocalDay skips the lower bound). Every failure is
// an ErrValidation with a plain message.
func validateVerbalApproval(v VerbalApproval, submittedLocalDay, todayLocal string) (VerbalApproval, error) {
	v.How = strings.TrimSpace(v.How)
	v.On = strings.TrimSpace(v.On)
	v.Note = strings.TrimSpace(v.Note)
	if !slices.Contains(VerbalHows, v.How) {
		return v, fmt.Errorf("%w: choose how the verbal approval was given: by phone, in person or by message", ErrValidation)
	}
	if !validDate(v.On) {
		return v, fmt.Errorf("%w: enter the date of the verbal approval", ErrValidation)
	}
	// YYYY-MM-DD strings compare as dates.
	if v.On > todayLocal {
		return v, fmt.Errorf("%w: the verbal approval date cannot be in the future", ErrValidation)
	}
	if submittedLocalDay != "" && v.On < submittedLocalDay {
		return v, fmt.Errorf("%w: the verbal approval date cannot be before the request was submitted", ErrValidation)
	}
	if utf8.RuneCountInString(v.Note) > MaxVerbalNoteRunes {
		return v, fmt.Errorf("%w: keep the verbal approval note to %d characters", ErrValidation, MaxVerbalNoteRunes)
	}
	return v, nil
}
