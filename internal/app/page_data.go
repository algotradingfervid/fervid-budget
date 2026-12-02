package app

// PageData, the one value every page template receives, and the small types
// it carries. The functions that draw a page from it live in render.go.

import (
	"html/template"
	"strings"
	"unicode"

	"fervidbudget/internal/store"
)

// Warning is one caution above a form, with the heading that says what it is
// about. The body says what to do before saving.
type Warning struct {
	Title string
	Body  string
}

// PageData is the one value every page template receives. A handler fills
// the fields its screen uses and leaves the rest empty; renderStatus (or
// renderPartial) then adds what every page shares: the signed-in User, Perms,
// the CSRF token, the request id and the navigation Shell.
type PageData struct {
	AccountsReview     AccountsReviewView // CR-03/05 Accounts review screens
	AttachmentMaxMB    int64
	PaymentModeChoices []PaymentModeChoice
	ContextBackHref    string
	ContextBackLabel   string
	Title              string
	User               store.User
	Shell              Shell
	// Perms is how a template asks whether the signed-in user may do
	// something: a gated control names the resource and action its route
	// needs. It is never nil, so a signed-out page simply hides every control.
	Perms  store.PermissionSet
	CSRF   string
	Error  string
	Notice string
	// Warning is a notice about something that went wrong but is no error of
	// the form, such as a change lost to a sign-out; it is drawn as a warning.
	Warning  string
	Month    string
	Status   string
	Query    string
	Show     string // the payment ledger's "Show" filter: "" or "verbal" (CR-01)
	Grid     store.GridData
	Projects []store.Project
	// AllProjects is every project, retired ones included. Projects is the
	// active set a new record may choose from; AllProjects is what the select
	// on an existing record offers, so a record under a retired project keeps
	// its own project selected.
	AllProjects          []store.Project
	Heads                []store.Head
	Users                []store.User
	Payments             []store.Payment
	PaymentPage          store.PaymentPage
	Payment              store.Payment
	PaymentAmount        string
	SubmissionKey        string
	RequestPayments      []store.Payment
	PaymentAccess        PaymentAccess   // what a request screen may show of each payment (readablePayments, R3-6)
	PayDeductions        *DeductionsView // CR-03/05: deductions on payments (deductions.go)
	RequestFieldErrors   map[string]string
	RequestClearHref     string
	RequestProjectID     int64
	RequestVendorID      int64
	RequestRawAmount     string
	ApprovalError        string
	DroppedAttachment    string // the file a refused request form had chosen, which the browser will not post again (USR-04)
	CommentBody          string // a refused comment, shown again in the comment box
	ApprovalRawAmount    string
	ApprovalNote         string
	RequestRevision      string
	StaleRefusal         bool                // the form was refused because the request changed after it was drawn (R2-17)
	StaleChanges         []store.ThreadEntry // what changed since the refused form's revision
	StaleFields          map[string]bool     // the Request fields those changes touched, by their audit JSON name
	StaleTyped           map[string]string   // a stale edit form: what was typed in a field somebody else changed, by form field
	StaleAmount          bool                // a stale approve sheet: the amount asked for changed since it was drawn
	DecisionSheet        string              // a refused decision's sheet (element id), drawn again
	DecisionText         string              // what was typed in it
	DecisionError        string              // why it was refused, said inside the reopened sheet
	DecisionOpen         bool                // it opens on load; not after a stale refusal, so the changes are read first
	DuplicateReason      string
	DuplicateRefused     bool                     // the save was refused as a duplicate vendor invoice (showDuplicateInvoices)
	RecentRepeat         *store.RecentRepeatError // the new request repeats one the requester raised minutes ago (V-req-07)
	RepeatConfirmed      bool                     // the requester ticked "This is a separate request"
	Attachments          []store.Attachment
	MonthPlans           []store.MonthPlan
	Audit                []store.AuditEntry
	AuditNames           auditNames // names behind the ids in Audit's snapshots, read once per page
	Reports              []store.ReportRow
	ReportPage           reportPage
	StatutoryReport      *StatutoryReportView // Reports → Statutory (CR-03/05)
	Summary              ReportSummary
	Backups              []string
	BackupRows           []BackupRow
	BackupLocation       string
	BackupDBPath         string
	BackupAttachmentPath string
	RecoveryContact      string
	RecoveryName         string
	LoginNext            string
	ResetEmailAvailable  bool
	ResetToken           string
	VendorTab            string
	VendorModeOptions    []string
	VendorFieldErrors    map[string]string  // form field name → message
	VendorUnknownMode    string             // the vendor's stored mode when it is not a known mode
	VendorTDSOptions     []store.TDSSection // the TDS sections the vendor form offers
	VendorUnknownTDS     string             // the vendor's stored TDS section when it is not offered
	From                 string
	To                   string
	Mode                 string
	TargetMonth          string
	SourceMonth          string
	SelectedHeadID       int64
	IncludeVoided        bool
	AuditEntity          string
	AuditAction          string
	AuditActor           string
	AuditFrom            string
	AuditTo              string
	AuditID              string
	AuditPage            store.AuditPage
	CloseGrid            store.GridData
	Locked               bool
	BudgetPlannerJSON    template.JS
	BudgetLineHeads      map[int64]bool
	BudgetInputs         map[int64]string
	BudgetErrors         map[int64]string
	BudgetSaved          int
	BudgetSaveFailed     bool
	BudgetReleasable     bool // a future month: a retired head's budget may be released to ₹0
	// FormRevision and FormSeen are the revision and audit mark the page's
	// whole-screen form (Budgets, Configuration, Email delivery) is drawn at
	// (formStamp); a refused save keeps the posted ones (ruling R4-3).
	FormRevision    string
	FormSeen        int64
	ReportProjectID int64
	ReportHeadID    int64
	ReportBack      string
	ReportURL       string
	ReportContext   string
	ErrorCode       int
	// ReportPaymentsPrevURL and ReportPaymentsNextURL page the payments listed
	// under a one-head report ("" when there is no page that way).
	ReportPaymentsPrevURL, ReportPaymentsNextURL string
	// UrgencyReasonError marks .Error as the missing urgency reason, so the
	// shell ties the alert to that field (data-server-error-for) for the script.
	UrgencyReasonError bool
	RequestID          string

	// Roles admin screen.
	Roles          []store.Role
	Role           store.Role
	PermColumns    []permColumn
	PermMatrix     []permRow
	RoleUserCounts map[int64]int
	NewRole        newRoleForm
	CopyRole       newRoleForm
	RolePosted     *postedRole

	// Users screen.
	AllRoles      []store.Role
	UserRoleIDs   map[int64]map[int64]bool
	Approvers     []store.User
	ApproverNames map[int64]string
	// CanReassignApprover is mayReassignApprover's answer for this request,
	// worked out once so the button and the sheet agree with the route.
	CanReassignApprover bool
	// CanReassignReservation offers the request page's Reassign for a
	// reservation someone else holds, to a reader mayHandOn allows: the
	// Accounts queue's rule, so the page and the route agree (d-L05).
	CanReassignReservation bool
	// ReraiseApprovers, when set, puts an approver choice on the re-raise
	// form: the request's approver can no longer decide a copy of it.
	ReraiseApprovers []store.User
	// ReraiseDuplicate puts the duplicate override reason (DuplicateReason)
	// on the re-raise form, after a re-raise was refused as a duplicate, and
	// ReraiseManagerID keeps the approver that re-raise chose (USR-06).
	ReraiseDuplicate bool
	ReraiseManagerID int64
	NewUser          newUserForm
	// EditUser is the user whose edit sheet the users screen serves open: a
	// refused save (with Error and what was posted), or ?edit= (only ID), the
	// Edit button's way in without JavaScript.
	EditUser editUserForm
	// EditSheet holds EditUser's user: the one edit sheet the users screen
	// draws. Every other row's sheet is drawn when its Edit button asks.
	EditSheet []store.User
	// MarkUrgent is the requester's "Mark as urgent" window (verbal_mark.go);
	// nil when the reader may not use it on this request.
	MarkUrgent *markUrgentSheet
	// Statutory is the statutory payment form's own data (CR-03/05,
	// statutory_request.go); nil on every other screen.
	Statutory *statutoryForm

	// Vendor master. Vendor.Bank is nil for a caller without vendor_bank:view:
	// the store does not even read the bank columns for them.
	Vendors          []store.Vendor
	Vendor           store.Vendor
	VendorStats      store.VendorStats
	VendorCategories []string
	VendorTotals     store.VendorListTotals
	VendorQuery      string // the request form's no-JavaScript vendor search (vendor_q)
	VendorType       string
	VendorCategory   string
	VendorGap        string
	// VendorEditable is vendor:create on a new vendor and vendor:edit on an
	// existing one, so the template asks one question.
	VendorEditable bool

	// Deactivation is the warning shown before retiring a project, a head or a
	// person that unfinished requests still depend on.
	Deactivation *DeactivationConfirm

	// MasterForm is a refused project or head save, shown back on its screen.
	MasterForm *masterForm

	// Payment requests. Request2 is the request a screen is about (named so
	// it is not confused with the *http.Request every handler holds).
	Requests []store.Request
	Request2 store.Request
	// Stored is, on the request edit screens, the request as it is stored.
	// A field the form keeps without drawing is drawn when its stored value
	// would be refused, so it can be seen and corrected (ruling R3-12).
	Stored     store.Request
	ReraisedAs int64 // the request a rejected Request2 was re-raised as, or 0
	Similar    []store.Request
	Settings   map[string]string
	Scope      string
	Bucket     string
	FormType   string
	TypeFilter string
	Treatment  string
	Counts     map[string]int

	// ReraiseBlocked is why a rejected Request2 cannot be re-raised as it
	// stands (store.ReraiseBlocker), shown in place of the Re-raise button.
	ReraiseBlocked string
	// EditApprover marks, on the edit forms, a stored approver who can no
	// longer approve (d-L01); see markEditApprover.
	EditApprover editApprover
	// RestoreDraft asks fervid-app.js to put back the request form's typed
	// values after "+ Add a new vendor" came back (d-L08).
	RestoreDraft bool
	// VendorReturn is the request form a new vendor returns to (d-L08).
	VendorReturn string

	// VerbalPaidOn is the first payment day of each listed request paid on a
	// verbal approval the approver has still to record (the approvals cards).
	VerbalPaidOn map[int64]string
	// Page describes the part of the requests list on screen (total, offset,
	// whether more rows exist), so the list can say what it is not showing and
	// offer the next page.
	Page store.RequestPage
	// Reminders are the admin-configured reminder thresholds, which the text
	// explaining the wait to a requester quotes.
	Reminders store.ReminderThresholds
	// MayAskCancellation is whether the reader may ask for Request2 to be
	// cancelled (mayAskCancellation): the request page's one rule for its
	// Request cancellation button and the lock banner's offer.
	MayAskCancellation bool
	MayRejectReturned  bool // the reader may reject this returned request (decision 10)
	// MayHold, MayUnhold and MayCloseBalance are whether the reader may put
	// Request2 on hold or lift it (ruling R3-10), or close its unpaid balance
	// (ruling R3-3): the request page's one rule for each button and sheet.
	MayHold, MayUnhold, MayCloseBalance bool
	// ReversedByMe is whether the reader reversed a payment on the request,
	// so may not pay it again (store.ErrPayAfterReversing).
	ReversedByMe bool
	// LaterPaymentID is the request's latest live payment recorded after the
	// one shown, which must be reversed first; 0 when there is none.
	LaterPaymentID int64
	// ReopenedByReversal is whether the partial review is a written-off
	// balance sent back to its approver by a reversal (decision 2).
	ReopenedByReversal bool
	// RecCategory is the recoverable category the form is on. Its Requires
	// flags decide whether the project and counterparty fields are shown.
	RecCategory store.RecoverableCategory
	// Thread is the merged history-and-conversation stream the detail screens
	// render as one `.thread`; RequestAtts is that request's own documents.
	Thread      []store.ThreadEntry
	RequestAtts []store.RequestAttachment
	// SplitLines are a split statutory Request2's project lines (R4-11), and
	// DecidedBy who sent it back or raised its open concern (decidedBy).
	SplitLines []SplitLine
	DecidedBy  string
	// Areas are the dashboard's work areas, in the order they are shown.
	Areas []WorkArea

	// Paying requests. Linkable is the queue and picker data; Tab is the
	// queue's selected tab; Settlement is what the confirmation sheet shows
	// (nothing is saved from it); Holder names whoever holds a reservation the
	// reader does not.
	Linkable         store.LinkableSet
	Tab              string
	PayVerbal        store.VerbalApproval // the pay-on-verbal window's typed fields (CR-01)
	PayVerbalChanged bool                 // the redrawn window shows a request that changed since it was opened
	// PayVerbalRefusal is why the reader may not pay this request on its
	// verbal approval for who they are (store.VerbalPayerRefusal), shown in
	// place of the button; "" when they may (N6).
	PayVerbalRefusal string
	RecentPaid       []PaidRequestRow
	PickerMore       int // matching requests the capped payment picker leaves out (R4-9)
	Settlement       SettlementPreview
	ReserveMine      bool
	Holder           string
	// ConflictCause is why the reservation conflict screen is shown: "taken",
	// "hold" or "not-approved" (the store's three refusals), or "unclaimed"
	// when the request is free but the reader has not reserved it.
	ConflictCause string
	// Outcome is how the payment page was reached: "saved" straight after
	// recording it, "duplicate" after a repeated confirm, "immutable" after a
	// blocked edit, "" on any later visit. It comes from a one-time cookie (see
	// redirectToPayment) and decides the banner at the top.
	Outcome string
	// MayReversePayment shows the linked payment page's "Correct details" and
	// "Reverse payment" forms (mayReversePayment). PaymentFix is what those
	// forms show: the stored values, or what was typed into a refused one, and
	// PaymentFixForm names which one was refused ("correct" or "reverse") so it
	// opens again.
	MayReversePayment bool
	// ReverseRefusal is why a reader holding payment:reverse may not reverse
	// this payment (they raised, approved or handled the request), as a
	// sentence; "" when they may or lack the grant (N1).
	ReverseRefusal string
	PaymentFix        store.PaymentCorrection
	PaymentFixForm    string
	// Trail is the partial-review screen's history: the request's and the
	// payment's audit rows merged with the conversation, oldest first.
	Trail []TrailLine
	// Config is the values the Configuration screen edits. (Settings, above,
	// is the same kind of data read by a form that must follow those rules.)
	Config map[string]string

	// Recoverables. RecMetrics and the two rollups drive the dashboard;
	// Recoverables is the register list; Recoverable is the one row the detail
	// screen shows, read by the same query as the list so the two agree.
	RecMetrics      store.RecoverableMetrics
	ByCategory      []store.RecoverableRollup
	ByCounterparty  []store.RecoverableRollup
	Recoverables    []store.RecoverableRow
	RecoverablePage store.RecoverablePage
	Categories      []store.RecoverableCategory
	CategoryUsage   []store.RecoverableCategoryUsage
	CategoryID      int64
	// CategoryDraft is a refused category save, drawn back into its form.
	CategoryDraft *CategoryDraft
	// StatutoryCategories is the statutory category master on Configuration
	// (CR-03/05), empty when the reader may not view it.
	StatutoryCategories []store.StatutoryCategory
	// CategoryIDs maps a rollup's category label to its id, so a dashboard
	// row can link to the list filtered by ?category={id}.
	CategoryIDs          map[string]int64
	Ageing               string
	RecoveryCounterparty string
	RecoveryOrder        string
	RecoveryEvents       []store.RecoveryEvent
	RecoveryInput        store.RecoveryInput
	CanRecordRecovery    bool
	CanAdjustRecovery    bool
	RecoveryError        string
	Recoverable          store.RecoverableRow
	RecPayment           store.Payment
	HasPayment           bool

	// Notifications. Notifs is the user's own notification centre;
	// NotifSettings and MailCfg are the admin rules screen.
	Notifs []store.Notification
	// Tutorials is the help videos page (/help/tutorials); nil with no videos.
	Tutorials   *TutorialsPage
	NotifCounts store.NotificationCounts
	NotifScope  string
	// NotifPage describes the page of notifications on screen and
	// NotifOffset where it starts, so the centre can offer older rows.
	NotifPage     store.NotificationPage
	NotifOffset   int
	NotifSettings []store.NotificationSetting
	MailCfg       store.MailSettings
	// MailAdmin is whether the viewer is the built-in Admin, the only one who
	// may change the mail settings and the rules' fixed To and Cc (R3-1).
	MailAdmin bool
	// EmailAdmin is whether the viewer holds the Admin role, the only one who
	// may correct a user's sign-in email on the Users screen (decision 25).
	EmailAdmin bool
	// MailPortText is a refused SMTP port exactly as typed, shown in place of
	// MailCfg.SMTPPort when it was not a number.
	MailPortText string
	// MailWarnings are sentences about saved mail settings that send no
	// email or broken links, shown on the rules screen (R4-7).
	MailWarnings []string
	// MailOff is set while email is not set up (notify.MailSetUp): failed
	// emails can be dismissed but not retried.
	MailOff     bool
	NotifFields []string
	// FailedMailCount is how many emails the mail worker gave up on, and
	// FailedMail the newest of them, for the rules screen.
	FailedMailCount int
	FailedMail      []store.OutboxMail

	// Warnings are cautions shown above a form, each with its own heading
	// (one form can need two at once). The page draws them, not the shell.
	Warnings []Warning
	// LegacyCategory is the deposit category an employee advance was recorded
	// under before deposits and guarantees were their own request type, or ""
	// for every other request. The edit and returned screens use it to name what
	// saving does on their buttons.
	LegacyCategory string
	// NotifDraft is a rule the rules screen refused, with what the admin typed;
	// its sheet comes back open with NotifDraftError inside it.
	NotifDraft      *store.NotificationSetting
	NotifDraftError string

	// PayBank is the vendor's destination change on the pay form and its
	// confirmation (pay_bank.go); PaidTo is where a payment was sent, for a
	// reader with vendor_bank:view (nil otherwise).
	PayBank *PayBankView
	PaidTo  *store.PaymentDestination
	// Bud is what the budget fixes (V-bud-*) add to screens: see BudgetView.
	Bud BudgetView
}

// Initials renders the signed-in user's avatar text. Two letters at most, so
// the round avatar in the sidebar never overflows.
func (d PageData) Initials() string {
	initials := make([]rune, 0, 2)
	for _, word := range strings.Fields(d.User.Name) {
		for _, letter := range word {
			if unicode.IsLetter(letter) || unicode.IsDigit(letter) {
				initials = append(initials, unicode.ToUpper(letter))
			}
			break
		}
		if len(initials) == 2 {
			break
		}
	}
	if len(initials) == 0 {
		return "FB"
	}
	return string(initials)
}

// ReportSummary is the totals row of the reports screen: budget, actual and
// variance over the shown rows, and how many rows have each grid status.
type ReportSummary struct {
	Budget          int64
	Actual          int64
	Variance        int64
	VariancePercent string
	UsedPercent     string
	Rows            int
	Over            int
	Under           int
	OnTrack         int
	NotPaid         int
}
