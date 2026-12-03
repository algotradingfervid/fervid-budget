// models.go holds the plain data types the store reads and writes and the
// sentinel errors callers branch on. The types carry no behaviour. Money is
// always int64 paise (1/100 rupee); months are "YYYY-MM" and dates
// "YYYY-MM-DD" strings.

package store

import (
	"errors"
	"slices"
	"time"
)

// Sentinel errors. Store methods wrap them with a readable message
// (fmt.Errorf("%w: ...")), so callers test them with errors.Is and the
// handlers map them to HTTP answers.
var (
	// ErrNotFound means the requested row does not exist (a 404).
	ErrNotFound = errors.New("not found")
	// ErrForbidden means the actor may not do this to this row (a 403), or the
	// row is not in a state that allows it.
	ErrForbidden = errors.New("forbidden")
	// ErrLockedMonth means the change falls in a month an administrator locked.
	ErrLockedMonth = errors.New("month is locked")
	// ErrValidation means the input is wrong; the message says what to fix.
	ErrValidation = errors.New("validation failed")
	// ErrDuplicate means a unique value (email, name, number) is already taken.
	ErrDuplicate = errors.New("duplicate value")
	// ErrInactiveHead means the payment names a head or project that is inactive.
	ErrInactiveHead = errors.New("project or head is inactive")
)

// User is one account. Role is the older single-role column, kept in step with
// the assigned roles ("admin" or "data_entry"); permissions come from the roles.
type User struct {
	ID           int64
	Email        string
	Name         string
	PasswordHash string
	Role         string
	Active       bool
	// DefaultApproverID is who approves this user's requests unless the request
	// names someone else; 0 means none. A user is never their own default
	// approver — SaveUser refuses it.
	DefaultApproverID int64
	// SessionVersion goes up when the password changes or the account is
	// deactivated, which ends every existing session.
	SessionVersion int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
	// requestCache is an opaque value the auth layer attaches to the signed-in
	// user for the length of one request (its permission cache). The store
	// never reads it; users loaded from the database never carry one.
	requestCache any
}

// WithRequestCache returns a copy of u carrying c. See User.requestCache.
func (u User) WithRequestCache(c any) User {
	u.requestCache = c
	return u
}

// RequestCache returns the value WithRequestCache attached, or nil.
func (u User) RequestCache() any { return u.requestCache }

// Project groups budget heads.
type Project struct {
	ID        int64
	Name      string
	Active    bool
	SortOrder int
	CreatedAt time.Time
	Revision  string // the row's form revision (ruling R4-3), set by ListProjects
	// DraftMonth is set for a draft-only project: the month of the Draft that
	// created it, which is not yet published.
	DraftMonth string
}

// Head is a budget line inside a project that budgets and payments are
// recorded against. DueDay is an optional day of the month ("1"–"31").
type Head struct {
	ID        int64
	ProjectID int64
	Project   string
	Name      string
	DueDay    string
	Active    bool
	SortOrder int
	CreatedAt time.Time
	Revision  string // the row's form revision (ruling R4-3), set by ListHeads
	// DraftMonth is set for a draft-only head, as for Project.
	DraftMonth string
}

// RecoverableCategory is one admin-configurable kind of recoverable payment.
//
// Code is the stable identity and never changes once created: requests store it
// in payment_requests.recoverable_category and the request validator resolves
// the field rules by it, so renaming a category must not orphan its requests.
// Name is the display label an admin is free to edit.
type RecoverableCategory struct {
	ID                   int64
	Code                 string
	Name                 string
	RequiresProject      bool
	RequiresCounterparty bool
	Active               bool
	SortOrder            int
	CreatedAt            time.Time
	// Revision is the row's revision on the Configuration screen (R4-3).
	Revision string
}

// RecoverableCategoryUsage is a category plus the number of payment requests
// that reference it. The Configuration screen's "In use" column shows it so an
// admin can see what deactivating a category would strand.
type RecoverableCategoryUsage struct {
	RecoverableCategory
	InUse int
}

// Budget is the amount planned for one head in one month.
type Budget struct {
	ID        int64
	HeadID    int64
	Month     string
	Amount    int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// MonthPlan is one row of the monthly plans screen: a month's status, who
// created it, and its budget-versus-actual totals.
type MonthPlan struct {
	Month         string
	Status        string
	SourceMonth   string
	CreatedByName string
	CreatedAt     *time.Time
	Budget        int64
	Actual        int64
	Variance      int64
	UsedPercent   string
	HeadCount     int
	// BudgetedHeads is how many heads are in the month's plan (have a budget
	// row): the rows of its Budgets sheet, and the count Monthly plans shows
	// under the month (HeadCount counts every grid row).
	BudgetedHeads int
	// SourceGone is true when the plan was copied from a month that no longer
	// has a budget: a Draft deleted since.
	SourceGone bool
	Locked     bool
	LockedAt   *time.Time
	LockReason string
	LockOnly   bool // listed only because it is locked: no plan, budget or payment
}

// Payment is one ledger row: money that left the bank against a head (or, for
// a recoverable request, against no head).
type Payment struct {
	ID        int64
	HeadID    int64
	ProjectID int64
	Project   string
	Head      string
	PaidOn    string
	Amount    int64
	// VendorPayee is the payee text stored with the payment, the fallback
	// name for a payment with no record to follow and what a legacy ledger
	// payment's edit form shows. Screens name the payee with Payee.
	VendorPayee string
	// Payee is who the payment paid as screens name it (paymentPayeeSQL): the
	// vendor's or employee's current name, else VendorPayee.
	Payee         string
	PaymentMode   string
	InvoiceNo     string
	ReferenceNo   string
	Remarks       string
	EnteredBy     int64
	EnteredByName string
	UpdatedBy     *int64
	VoidedBy      *int64
	// VoidedByName names who reversed or removed it ("" while live).
	VoidedByName string
	VoidReason   string
	VoidedAt     *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
	// RequestID is nil for a payment entered directly in the ledger, which
	// keeps it editable and voidable. A payment that settles a request has it
	// set and cannot be edited, voided or given new attachments.
	RequestID     *int64
	Settlement    string // "" (historical) | "settled" | "partial"
	PartialReason string
	// Treatment is the linked request's treatment ("" for a payment with no
	// request). A "recoverable" payment has no head, so a screen reads this to
	// name it rather than print an empty "Project / Head".
	Treatment string
	// The linked request's verbal-approval facts (CR-01), read so the ledger
	// and CSV need no request per row: whether Accounts paid on a verbal
	// approval, when the approver recorded it, and the request's earliest
	// payment day that is not voided ("" with no request).
	PaidOnVerbal       bool
	ApprovalRecordedAt *time.Time
	// VerbalDisputedAt is when the verbal approval's giver disputed it, nil
	// when not disputed: disputed reads first on the ledger (r2e-L02).
	VerbalDisputedAt   *time.Time
	RequestFirstPaidOn string
	// DeductionsTotal is the part of Amount withheld for TDS, TCS, GST or
	// other deductions (CR-03/05). Amount stays the settled (gross) amount, so
	// every sum over payments is unchanged; BankAmount is what left the bank.
	DeductionsTotal int64
	// SplitTotal is set only on a head- or project-filtered list (the report
	// drill-down) for a split statutory payment: Amount, Head and Project are
	// then that head's or project's share, and SplitTotal is the whole bank
	// payment, for the "share of ₹X split payment" marker. It is 0 otherwise.
	SplitTotal int64
	// SplitHeads is how many heads a split statutory payment is charged to
	// (its payment_splits lines); 0 for an ordinary payment. Lists show such
	// a payment as "Split across N heads", not under its first line's head
	// (V-bud-07).
	SplitHeads int
}

// BankAmount is the money that actually left the bank: the settled amount
// less the deductions withheld from it.
func (p Payment) BankAmount() int64 {
	return p.Amount - p.DeductionsTotal
}

// Attachment is a file stored against a ledger payment.
type Attachment struct {
	ID           int64
	PaymentID    int64
	OriginalName string
	StoredPath   string
	MimeType     string
	SizeBytes    int64
	UploadedBy   int64
	CreatedAt    time.Time
}

// AttachmentInput contains attachment metadata after the application has
// safely persisted the uploaded file outside the database.
type AttachmentInput struct {
	OriginalName string
	StoredPath   string
	MimeType     string
	SizeBytes    int64
}

// BudgetInput is one head's amount on the budget form.
type BudgetInput struct {
	HeadID int64
	Amount int64
}

// MonthLock records who locked a month, when, and why.
type MonthLock struct {
	Month     string
	LockedBy  int64
	ActorName string
	LockedAt  time.Time
	Reason    string
}

// AuditEntry is one audit-log row as read back. BeforeJSON and AfterJSON are
// the stored snapshots ("" when none).
type AuditEntry struct {
	ID         int64
	ActorID    *int64
	ActorName  string
	Action     string
	EntityType string
	EntityID   *int64
	Summary    string
	BeforeJSON string
	AfterJSON  string
	IP         string
	CreatedAt  time.Time
}

// GridRow is one head on the budget-versus-actual grid. Status is one of
// "over", "under", "on-track", "unbudgeted", "not-paid" or "no-activity".
type GridRow struct {
	ProjectID       int64
	Project         string
	HeadID          int64
	Head            string
	Active          bool
	DueDay          string
	Budget          int64
	Actual          int64
	Variance        int64
	VariancePercent string
	Status          string
}

// ProjectTotal is the budget, actual and variance summed over a set of rows:
// one project, or the whole grid.
type ProjectTotal struct {
	ProjectID       int64
	Project         string
	Budget          int64
	Actual          int64
	Variance        int64
	VariancePercent string
}

// GridData is the whole budget-versus-actual grid for one month.
type GridData struct {
	Month    string
	Rows     []GridRow
	Groups   []GridGroup
	Projects []ProjectTotal // each group's total, in the same order
	Total    ProjectTotal
	// Filtered is true when a status or search filter is on; ScopeLabel then
	// reads "Filtered subtotal" instead of "Company total".
	Filtered   bool
	ScopeLabel string
	Locked     bool
	Lock       MonthLock
	// Draft is true when the month's budget is a Draft, not yet published:
	// Grid then counts no budget for it (liveBudgetRule).
	Draft bool
	// Row counts by status, for the summary chips.
	Over       int
	Under      int
	OnTrack    int
	Unbudgeted int
	NotPaid    int
	NoActivity int
}

// GridGroup is one project's rows on the grid with their total.
type GridGroup struct {
	ProjectID int64
	Project   string
	Rows      []GridRow
	Total     ProjectTotal
}

// ReportRow is one line of the budget report: a head, a project or a whole
// month, depending on the report mode.
type ReportRow struct {
	Period          string
	ProjectID       int64
	HeadID          int64
	Project         string
	Head            string
	Budget          int64
	Actual          int64
	Variance        int64
	VariancePercent string
}

// RecoverableRow is one line of the outstanding-recoverables register. Ageing
// fields are computed against RecoverableReportOptions.AsOf, never time.Now(),
// so both the screens and their tests are deterministic.
type RecoverableRow struct {
	RequestID          int64
	Number             string
	Category           string
	Counterparty       string
	Project            string
	Amount             int64
	PaidAmount         int64
	RecoveredAmount    int64
	PaidOn             string // "" when approved but not yet paid
	ExpectedReturnDate string
	RepaymentNotes     string
	Status             string
	Requester          string
	OnHold             bool
	// ProcessingBy, ProcessingByName and ConcernOpen are what the status pill
	// turns on beyond the status itself — who holds the reservation, and
	// whether a partial review has an unanswered concern — so the register
	// reads "With Accounts — taken by …" and "Partial — under discussion"
	// exactly as the request behind it does.
	ProcessingBy     *int64
	ProcessingByName string
	ConcernOpen      bool
	HasReturnDate    bool
	Overdue          bool
	DaysToReturn     int    // whole calendar days from AsOf; negative when overdue
	AgeingLabel      string // "25 days overdue", "174 days to go", "Awaiting payment", …
	AgeingTone       string // pill modifier: "bad" | "neutral" | "approved" | "hold"
}

// RecoverableReportOptions filters and orders the recoverables register.
type RecoverableReportOptions struct {
	From         string // optional YYYY-MM; filters on paid_on
	To           string // optional YYYY-MM
	CategoryID   int64
	Counterparty string
	Query        string
	Ageing       string    // "" | "outstanding" | "overdue" | "due30" | "later" | "unpaid" | "recovered"
	Order        string    // "" (overdue first, then soonest return) | "amount" | "paid_on" | "number"
	AsOf         time.Time // zero → time.Now().UTC() at normalisation
	Viewer       RecoverableViewer
	// RequestID, when set, reads that one request's row (the detail page).
	RequestID int64
	// Limit and Offset page the rows; Limit 0 reads every row (the CSV export).
	Limit, Offset int
}

// RecoverablePage is one page of the register. Total and Outstanding cover
// every row the filter matches, not only the rows on the page.
type RecoverablePage struct {
	Rows        []RecoverableRow
	Total       int
	Outstanding int64
	Offset      int
	Limit       int
	Truncated   bool
}

// RecoverableViewer is the caller a recoverable read is answered for.
//
// It exists as a named type rather than two loose fields because every one of the
// four readers over `payment_requests`-as-recoverables needs it and none of them
// can be trusted to default: the register is a second view over the requests
// table, so a read that forgets the viewer discloses every counterparty, amount
// and repayment note in the company.
//
// **The zero value sees nothing.** That is deliberate and it is the whole point of
// the type. `permissions.go` already documents an empty data scope as "no scope at
// all", and RequestInScope returns false for it, so denying matches both. It
// also fails in the safe direction: a caller who forgets to set Viewer gets an
// empty screen, which someone reports, rather than a silent disclosure, which
// nobody does.
type RecoverableViewer struct {
	// Scope is the caller's `request` data scope: ScopeAll, ScopeAssigned,
	// ScopeOwn, or "" for none. Narrower than the holder's real scope is allowed —
	// that is how a URL filter works — but the caller must never widen it here.
	Scope string
	// ViewerID is the reader's user id, consulted for "own" and "assigned".
	ViewerID int64
}

// RecoverableViewerAll reads as an administrator: every row, no filter. Named so
// that a caller intending "all" says so, and so that grepping for it finds every
// place the scope is deliberately bypassed.
func RecoverableViewerAll() RecoverableViewer { return RecoverableViewer{Scope: ScopeAll} }

// RecoverableMetrics is the four-number strip on the recoverables dashboard.
// Outstanding counts paid balances still owed; PaidThisMonth counts
// only money that actually left in the calendar month containing asOf.
type RecoverableMetrics struct {
	OutstandingAmount   int64
	OutstandingCount    int
	OverdueAmount       int64
	OverdueCount        int
	DueIn30Amount       int64
	DueIn30Count        int
	PaidThisMonthAmount int64
	PaidThisMonthCount  int
}

// RecoverableRollup is one grouped row of the dashboard's by-category or
// by-counterparty table. Detail is empty for category rows and lists the
// distinct categories for counterparty rows — the replacement for the mockup's
// unmodelled "Type" column.
type RecoverableRollup struct {
	Label        string
	Detail       string
	Count        int
	Outstanding  int64
	Overdue      int64
	Oldest       string // earliest paid_on in the group; "" when nothing is paid yet
	ExpectedBack string // earliest expected_return_date in the group
}

// PaymentInput is a payment as submitted by a form.
type PaymentInput struct {
	HeadID      int64
	PaidOn      string
	Amount      int64
	VendorPayee string
	PaymentMode string
	InvoiceNo   string
	ReferenceNo string
	Remarks     string
	// ExpectedPaid is the amount already paid that the form displayed; a
	// payment against a request is refused when it no longer matches, so a
	// stale installment form cannot overpay.
	ExpectedPaid *int64
	// SubmissionKey is a one-time key from the browser form, so a retried
	// submit cannot record the same installment twice.
	SubmissionKey string
	// Now is the clock PaidOn is checked against: a payment dated after Now's
	// day (server local time) is refused, because money cannot have left the
	// bank in the future. Zero means time.Now(). Tests set it to pin the day.
	Now time.Time
	// Verbal is "Paid earlier on verbal approval" (CR-01 B4): an urgent
	// request approved in the app whose money went out earlier on a verbal
	// approval. VerbalAuthorized is the handler-resolved payment:pay_verbal
	// grant; the store refuses Verbal without it.
	Verbal           *VerbalApproval
	VerbalAuthorized bool
	// BankRevision is the vendor's bank revision (BankChange.Revision) the
	// confirmation showed; a payment is refused when the vendor's payment
	// destination has changed since. Nil is not checked.
	// BankChangeConfirmed is the payer's tick "I confirmed the new bank
	// details with the vendor" (BankChange.NeedsConfirm).
	BankRevision        *int64
	BankChangeConfirmed bool
}

// PaymentListOptions filters the payment ledger.
type PaymentListOptions struct {
	Month     string
	ProjectID int64
	HeadID    int64
	Query     string
	Status    string // "" = not voided | "voided" | "all"
	Limit     int
	Offset    int
	// Scope and ViewerID apply the viewer's payment data scope. "own" and
	// "assigned" (which has no routed-to meaning on the ledger) both keep the
	// payments the viewer entered; only ScopeAll leaves the list unrestricted.
	// "" and any other value read no rows, so a role with payment:view and no
	// scope sees an empty ledger, never every payment.
	Scope    string
	ViewerID int64
	// RequestScope is the viewer's request data scope. A payment against a
	// request is listed only when this scope reaches that request too, the
	// request half of the payment rule (ruling R3-6), so the ledger lists
	// exactly the payments whose page opens. "" reaches no request.
	RequestScope string
	// ExcludeRecoverable leaves out payments that settle a recoverable request.
	// The variance grid sets it: a recoverable is a deposit, not budget spend.
	ExcludeRecoverable bool
	// PaidOnVerbal keeps only payments whose request was paid on a verbal
	// approval: the ledger's "Paid on verbal approval" filter.
	PaidOnVerbal bool
	// ToMonth, when it is a later month than Month, widens the list to the
	// range Month..ToMonth: one query for a whole report period.
	ToMonth string
}

// Request is one payment request with the names its screens show joined in.
//
// A request edit audits Request values as its before and after JSON, so the
// audit trail is keyed by these Go field names ("VendorID", "InvoiceNo"). The
// v27 back-fill (upReraiseLink) reads old audit rows by those names: do not
// add json tags or rename these fields without updating it.
type Request struct {
	ID                        int64
	Number                    string
	Status                    string
	Treatment                 string
	Type                      string
	RecoverableCategory       string // code: emd|pbg|icd|employee_advance|security_deposit|other
	RecoverableCategoryID     *int64
	ProjectID                 *int64
	Project                   string // joined name; retained even when project inactive
	HeadID                    *int64
	Head                      string // joined name; retained even when head inactive
	VendorID                  *int64
	Vendor                    string // COALESCE(vendors.name, vendor_payee) — the display payee
	VendorGSTIN               string
	VendorInactive            bool   // the vendor is deactivated; its open requests can still be paid (R2-19)
	VendorPayee               string // snapshot; the only payee for reimbursement / employee advance
	ShortTitle                string
	Amount                    int64
	Purpose                   string
	NeededBy                  string // YYYY-MM-DD, "" if unset
	InvoiceNo                 string
	InvoiceDate               string // YYYY-MM-DD, "" if unset
	ExpenseDate               string // YYYY-MM-DD, "" if unset
	AdvanceReason             string
	Counterparty              string
	ExpectedReturnDate        string // YYYY-MM-DD, "" if unset
	RepaymentNotes            string
	Urgent                    bool
	UrgencyReason             string
	AttachmentExceptionReason string
	RequesterID               int64
	RequesterName             string
	// RequesterInactive is true once the requester's account is deactivated;
	// lists mark the name so nobody waits on a reply that will not come. The
	// zero value (a Request built without the database) shows no mark.
	RequesterInactive bool
	ManagerID         int64
	ManagerName       string
	// ManagerInactive is true once the approver's account is deactivated, so
	// the requester's pages say who it waits on is inactive (V-req-22).
	ManagerInactive bool
	// ApproverCannotAct is true while the request waits on its approver (a
	// decision, or a verbal approval to record) and they can no longer act:
	// deactivated, or without the grant or scope (strandedApproverSQL).
	ApproverCannotAct bool `json:"-"`
	// HolderCannotAct is true while the request is held to pay by an
	// accountant who can no longer pay it: deactivated, or without the grant
	// or scope (strandedHolderSQL).
	HolderCannotAct bool `json:"-"`
	// RequesterCannotAct is true while the request waits on its requester
	// (returned, or on hold for an answer) and they can no longer act
	// (strandedRequesterSQL).
	RequesterCannotAct bool `json:"-"`
	// VerbalGiverCannotAct is true while its verbal approval waits to be
	// recorded and the person who gave it can no longer approve
	// (verbalGiverCannotActSQL): it may then be reassigned.
	VerbalGiverCannotAct bool `json:"-"`
	// HolderAccountInactive is true when the accountant named in
	// processing_by is deactivated, in any status (holderInactiveSQL): a
	// pending cancellation asked from processing returns to them on a decline.
	HolderAccountInactive bool `json:"-"`
	ApprovedAmount        *int64
	ApprovedBy            *int64
	ApprovedByName        string
	ApprovedAt            *time.Time
	PastApprovers         []int64 `json:"-"` // everyone who approved it at any point, from its history (RaisedOrApprovedBy)
	WrittenOffBy          string  `json:"-"` // who wrote off a completed_partial balance, from its history; only Request fills it, so revisions and audit snapshots leave it out
	// WrittenOffHow is how that balance was written off: "accept_partial"
	// (the approver accepted a shortfall) or "close_balance" (closed with the
	// balance unpaid). Filled with WrittenOffBy.
	WrittenOffHow   string `json:"-"`
	DecisionReason  string
	CancelReason    string
	PreCancelStatus string // where a declined cancellation returns it: 'accounts_review', or 'approved' ('' on older rows)
	OnHold          bool
	HoldReason      string
	// SplitHeads is how many heads a split statutory request charges, read
	// only for the Accounts queue and review rows (withSplitHeadsQ), which
	// then say "Split across N heads" rather than the first line's head.
	SplitHeads       int  `json:"-"`
	ChargesRetired   bool `json:"-"` // charges a head or project retired since (retiredChargeSQL): approvable with a warning, not payable until reactivated
	HoldAnswered     bool // on hold, and the requester has commented or added a document since; it now waits on Accounts
	ProcessingBy     *int64
	ProcessingAt     *time.Time
	ProcessingByName string // joined name of the reserver; "" when unreserved
	// ConcernOpen is set by RaiseConcern and cleared when the accountant who
	// holds the request answers in the conversation. It is a flag, not a status
	// (the request stays 'partial_review'), exactly as on_hold is a flag on
	// 'approved': the display reads "Partial — under discussion" from it.
	ConcernOpen bool
	// The verbal approval (CR-01): the approver was unavailable and approved
	// by phone, in person or by message. VerbalHow is "" when none was
	// recorded; VerbalOn is the local YYYY-MM-DD day it was given.
	VerbalHow            string
	VerbalOn             string
	VerbalNote           string
	VerbalRecordedBy     *int64
	VerbalRecordedByName string // joined; "" when nobody recorded one
	VerbalCheckedBy      *int64
	VerbalCheckedByName  string // joined; the accountant who checked it before paying
	// PaidOnVerbal is set when Accounts paid on the verbal approval. Until
	// ApprovalRecordedAt is set the approver still has to record it in the app.
	PaidOnVerbal       bool
	ApprovalRecordedAt *time.Time
	// VerbalApproverID is who gave the verbal approval, stored when it is
	// given (migration v59 back-filled older rows from their history), so a
	// later change of approver never rewrites it. VerbalGiverID reads it.
	VerbalApproverID       *int64
	VerbalApproverName     string // joined; "" when none is stored
	VerbalApproverInactive bool   `json:"-"` // the giver's account is deactivated
	// VerbalDisputedAt is set when the giver said they did not give the
	// verbal approval (DisputeVerbalApproval), with their note. The
	// approval is then no longer waiting to be recorded.
	VerbalDisputedAt  *time.Time
	VerbalDisputeNote string
	// VerbalPaymentReversed: paid on a verbal approval, every payment since
	// reversed (ReversePayment), so nothing stays paid on it.
	VerbalPaymentReversed bool `json:"-"`
	// VerbalBarAt is set once the giver of a verbal approval on this request
	// disputed it (migration v66, a-L02), with who disputed it and their
	// note. From then on the request is never paid on a verbal approval
	// (VerbalPayable). Forgetting a verbal approval (clearVerbalApprovalSQL)
	// never clears it.
	VerbalBarAt     *time.Time
	VerbalBarByName string // joined; "" when not barred
	VerbalBarNote   string
	// VerbalLapsedAt is set when Accounts were told not to pay on the verbal
	// approval because something outside the request ended it (migration
	// v74, user decision 2: urgency switched off, the approver deactivated or
	// no longer able to approve it), with the reason in VerbalLapseReason.
	// Like the bar, it never clears: undoing the cause does not make the
	// request payable on a verbal approval again (VerbalClosed).
	VerbalLapsedAt    *time.Time
	VerbalLapseReason string
	// UrgencyOff is set when the urgency policy is "disabled" (read with the
	// request): an urgent request is then an ordinary pending request,
	// not payable on a verbal approval (d-L06).
	UrgencyOff bool `json:"-"`
	// Accounts review (CR-03/05): the Accounts Manager who approved the
	// request for payment and when (AccountsReviewedAt is "" until then), and
	// who assigned it to the person in ProcessingBy, with their note.
	// AssignedBy is nil for a request an accountant reserved for themselves.
	AccountsReviewedBy     *int64
	AccountsReviewedByName string // joined; "" when nobody reviewed it
	AccountsReviewedAt     string
	AssignedBy             *int64
	AssignedByName         string // joined; "" when nobody assigned it
	AssignNote             string
	// SelfReviewBy is set when the latest Accounts review was completed by
	// someone who approved the request, under the separation-of-duties
	// exception (SettingSelfReviewException, v80), with when and why.
	// SelfReviewTold is whether the administrators' notice about it has
	// been queued. All clear when the request goes back to be approved or
	// reviewed again.
	SelfReviewBy     *int64
	SelfReviewByName string // joined; "" when not used
	SelfReviewAt     *time.Time
	SelfReviewReason string
	SelfReviewTold   bool
	// A statutory payment request (type "statutory"): the category code, the
	// period it pays ("2026-10", "FY2026-27-Q3" or "FY2026-27"), the challan
	// or reference, and how much of Amount is interest or penalty. All empty
	// or zero on every other type.
	StatutoryCategory string
	StatutoryPeriod   string
	ChallanRef        string
	PenaltyAmount     int64
	PaidAmount        int64 // sum of the request's payments that are not voided
	ReminderLastSent  *time.Time
	SubmittedAt       *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// ApprovalToRecord reports whether Accounts paid on a verbal approval that the
// approver has not yet recorded in the app. A cancelled request has nothing
// left to record.
func (r Request) ApprovalToRecord() bool {
	return r.PaidOnVerbal && r.ApprovalRecordedAt == nil && r.VerbalDisputedAt == nil && r.Status != "cancelled"
}

// approvalToRecordSQLFor is ApprovalToRecord in SQL for a request aliased a
// ("" for no alias). Its first two terms are idx_requests_approval_to_record's
// WHERE, so a query stating it can use that index.
func approvalToRecordSQLFor(a string) string {
	if a != "" {
		a += "."
	}
	return a + `paid_on_verbal=1 AND ` + a + `approval_recorded_at IS NULL AND ` + a + `verbal_disputed_at IS NULL AND ` + a + `status<>'cancelled'`
}

// VerbalGiverID is who gave r's verbal approval: the stored giver, or the
// approver on a request with none stored.
func (r Request) VerbalGiverID() int64 {
	if r.VerbalApproverID != nil {
		return *r.VerbalApproverID
	}
	return r.ManagerID
}

// VerbalGiverName is VerbalGiverID's name.
func (r Request) VerbalGiverName() string {
	if r.VerbalApproverID != nil && r.VerbalApproverName != "" {
		return r.VerbalApproverName
	}
	return r.ManagerName
}

// MayRecordVerbal reports whether uid may record r's approval to record
// (decision 7): only the person who gave the verbal approval, while they are
// the request's approver. Once the giver can no longer act (deactivated, or
// without the grant or scope: VerbalGiverCannotAct), an administrator may
// reassign it, and the approver it goes to records it in
// their place (StandsInForVerbalGiver). Never the requester.
func (r Request) MayRecordVerbal(uid int64) bool {
	if !r.ApprovalToRecord() || uid == r.RequesterID || uid != r.ManagerID {
		return false
	}
	return r.VerbalGiverID() == uid || r.VerbalGiverCannotAct
}

// StandsInForVerbalGiver reports whether uid would record r's verbal
// approval in place of a giver who can no longer act.
func (r Request) StandsInForVerbalGiver(uid int64) bool {
	return r.MayRecordVerbal(uid) && r.VerbalGiverID() != uid
}

// MayDisputeVerbal reports whether uid may say they never gave r's verbal
// approval (decision 9): the giver themselves, while it waits to be recorded.
func (r Request) MayDisputeVerbal(uid int64) bool {
	return r.MayRecordVerbal(uid) && r.VerbalGiverID() == uid
}

// AwaitingPaymentStatuses are the states of a request its approver has
// approved and no accountant holds yet: 'approved', and 'accounts_review'
// while the Accounts Manager checks it (CR-03/05). Both are locked for the
// requester, may be cancelled, and count as decided by the approver.
var AwaitingPaymentStatuses = []string{"approved", "accounts_review"}

// AwaitingPayment reports whether the request is in AwaitingPaymentStatuses.
func (r Request) AwaitingPayment() bool {
	return slices.Contains(AwaitingPaymentStatuses, r.Status)
}

// VerbalApproval is a verbal approval as entered on the Mark as urgent or Pay
// on verbal approval window: how it was given (one of VerbalHows), the local
// YYYY-MM-DD day, and an optional note. validateVerbalApproval checks it.
type VerbalApproval struct {
	How  string
	On   string
	Note string
}

// VerbalHows are the ways a verbal approval can be given, in form order.
var VerbalHows = []string{"phone", "in_person", "message"}

// MaxVerbalNoteRunes caps VerbalApproval.Note.
const MaxVerbalNoteRunes = 500

// RequestInput is a request as submitted by the new-request or edit form.
type RequestInput struct {
	Treatment                 string
	Type                      string
	RecoverableCategory       string
	ProjectID                 int64
	HeadID                    int64
	VendorID                  int64
	VendorPayee               string
	ShortTitle                string
	Amount                    int64
	Purpose                   string
	NeededBy                  string
	InvoiceNo                 string
	InvoiceDate               string
	ExpenseDate               string
	AdvanceReason             string
	Counterparty              string
	ExpectedReturnDate        string
	RepaymentNotes            string
	Urgent                    bool
	UrgencyReason             string
	AttachmentExceptionReason string
	ManagerID                 int64
	// SubmissionKey is the one-time key the new-request form carries, so a
	// double click, a retry or two tabs posting one form raise one request.
	SubmissionKey string
	// DuplicateReason explains why the requester went ahead although a similar
	// request exists.
	DuplicateReason string
	// RepeatConfirmed says the requester means a second request although
	// they raised the same one a few minutes ago (RecentRepeatError).
	RepeatConfirmed bool
	// RequesterID is filled by the store from the actor, never from the form,
	// so validateRequestInput can reject a requester approving their own request.
	RequesterID int64
	// Attachments are staged by the handler and written in the same transaction
	// as the request itself; there are no drafts, so there is no earlier moment
	// at which a file could be attached.
	Attachments []AttachmentInput
	// A statutory payment request's fields (CR-03/05); see Request. Splits
	// are its project lines, required for a category that counts in the
	// budget and refused for one that does not.
	StatutoryCategory string
	StatutoryPeriod   string
	ChallanRef        string
	PenaltyAmount     int64
	Splits            []Split
}

// RequestListOptions filters request lists.
type RequestListOptions struct {
	// Scope is the viewer's request data scope (ScopeOwn, ScopeAssigned or
	// ScopeAll, see request_scope.go). It says which requests the viewer may see
	// at all; a URL may narrow it and must never widen it. Anything else reads
	// no rows.
	Scope    string
	ViewerID int64
	// RoutedToViewer keeps only the requests whose approver is the viewer: the
	// approvals queue, its badge and the dashboard's "awaiting your approval"
	// area. It is a filter inside the scope, not a scope of its own, so an
	// approver's own raised requests never appear in their approval queue.
	RoutedToViewer bool
	// HeldByViewer keeps only the requests the viewer has reserved for payment:
	// the accountant's "concerns to answer" list. Also a filter inside the scope.
	HeldByViewer bool
	// DecidedByViewer keeps only the requests the viewer decided as approver
	// (decidedBySQL: approved, rejected, returned or cancelled), whatever
	// their status now, less those waiting on the viewer again: routed to
	// them in one of WaitingStatuses, or a verbal pay-out of theirs still to
	// record. The approvals queue's Decided tab, its count and its export.
	// Also a filter inside the scope.
	DecidedByViewer bool
	WaitingStatuses []string
	Status          string   // "" or "all" = any status; otherwise exact status
	Statuses        []string // optional explicit set; wins over Status when non-empty
	Bucket          string   // "" | "open" | "closed" | "needs-me" | "all"
	// OrApprovalToRecord widens Statuses to also match requests paid on a
	// verbal approval the approver has not yet recorded, whatever their
	// status. With RoutedToViewer (the approvals queue's "To approve" tab) that
	// is the viewer's own, read off idx_requests_approval_to_record; without
	// it, any approver's.
	OrApprovalToRecord bool
	// ConcernOpen narrows to partial reviews whose concern Accounts has not
	// yet answered — the accountant's "concerns to answer" list.
	ConcernOpen bool
	Type        string
	Treatment   string
	ProjectID   int64
	VendorID    int64
	Query       string
	Limit       int
}

// LinkableOptions selects rows for the Accounts queue and the payment picker.
type LinkableOptions struct {
	Scope    string // the viewer's request data scope (ScopeOwn | ScopeAssigned | ScopeAll), from auth.Scope
	ViewerID int64
	Status   string // "" (picker pool, including unavailable) | "approved" (unclaimed, not held) | "processing" | "hold" | "partial_review" | "paid" | "verbal" (pending urgent)
	Query    string
	Limit    int       // rows per page; 0 lists every matching row
	Offset   int       // rows to skip: the start of the page
	Now      time.Time // injected clock; zero means time.Now()
	// NoCounts leaves Counts zero, for a caller that draws only the rows (the
	// payment picker) or already has the counts (the dashboard's second area).
	NoCounts bool
	// ConcernsMine narrows the partial_review tab to the partial reviews the
	// viewer holds with a concern open: the dashboard's "Concerns to answer".
	ConcernsMine bool
	// HoldReplied narrows the hold tab to the holds the requester has
	// answered (Request.HoldAnswered): the dashboard's "Replies to read".
	HoldReplied bool
}

// LinkableCounts feeds the queue's .segmented tabs and .metric-strip. It is
// always computed over the caller's whole scope, never over the current page or
// the current search, so the tab numbers do not move as you type.
type LinkableCounts struct {
	Approved          int
	Processing        int
	Hold              int
	HoldReplied       int // of Hold, those the requester has answered (Request.HoldAnswered)
	PartialReview     int
	Paid              int
	ReservedByMe      int
	ReservedByOthers  int
	StaleReservations int
	ApprovedAmount    int64
	Verbal            int // pending and urgent: the "Urgent · verbal approval" tab
}

// LinkableSet splits what the caller may act on from what they may only see.
// Unavailable is deliberately not hidden: the picker renders it as .co.is-taken
// so an accountant learns the request exists and who holds it.
type LinkableSet struct {
	Available   []Request
	Unavailable []Request
	Counts      LinkableCounts
	// ConcernsMine is LinkableOptions.ConcernsMine as applied.
	ConcernsMine bool
	// Reminders are the thresholds the counts were drawn with, so the queue's
	// stale banner and Resume links follow the same rule (StaleBefore). Zero
	// with NoCounts.
	Reminders ReminderThresholds
	// Total is how many rows the tab and search match, ignoring Limit and
	// Offset; Offset and Limit are as applied. Truncated reports that matching
	// rows are on other pages, as on RequestPage.
	Total     int
	Offset    int
	Limit     int
	Truncated bool
}

// RequestComment is one message in a request's conversation.
type RequestComment struct {
	ID         int64
	RequestID  int64
	AuthorID   int64
	AuthorName string
	Body       string
	CreatedAt  time.Time
}

// RequestAttachment is a file stored against a request (not a payment).
type RequestAttachment struct {
	ID           int64
	RequestID    int64
	OriginalName string
	StoredPath   string
	MimeType     string
	SizeBytes    int64
	UploadedBy   int64
	CreatedAt    time.Time
}

// ThreadEntry is one line of the merged history-and-conversation stream that
// `.thread` renders. Events, comments and attachments are one chronological
// list, not three.
type ThreadEntry struct {
	Kind      string // "event" | "comment" | "attachment"
	Action    string // audit action for events; "" for comments
	ActorID   int64
	ActorName string
	Initials  string
	Title     string
	Body      string
	FileName  string
	FileSize  int64
	Changes   []ThreadChange
	CreatedAt time.Time
	seq       int64 // RequestThread's order within one second
}

// ThreadChange is one field an event changed, shown as "was → now".
type ThreadChange struct {
	Field string
	Was   string
	Now   string
}

// AuditInput is one audit-log row to write. Before and After are stored as JSON.
// Build it with auditBy inside the store.
type AuditInput struct {
	ActorID    *int64
	ActorName  string
	Action     string
	EntityType string
	EntityID   *int64
	Summary    string
	Before     any
	After      any
	IP         string
}

// SimilarRequestOptions drives the duplicate check. It is advisory: the result
// is shown to the person and never gates the submit.
type SimilarRequestOptions struct {
	ExcludeID int64
	VendorID  int64
	Payee     string
	Amount    int64
	InvoiceNo string
	Days      int // default 30
	Limit     int // default 5
	// Scope and ViewerID limit the matches to the requests the viewer may
	// open (requestScopeSQL), before Limit is applied.
	Scope    string
	ViewerID int64
}
