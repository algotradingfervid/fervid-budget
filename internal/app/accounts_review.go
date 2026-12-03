package app

// Accounts review (CR-03/05, mock-up screens A, B, B2 and C): the Accounts
// Manager's list of approved requests waiting for review, the review page with
// its deductions and assignee picker, the send-back window, and the
// colleague's "Assigned to me" queue tab.

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// AccountsReviewView is everything the Accounts review screens show beyond the
// request itself. PageData carries it as AccountsReview.
type AccountsReviewView struct {
	Enabled bool // the accounts_review_enabled switch
	// MayPayVerbal is whether the reader may pay on a verbal approval now
	// (store.MayPayVerbal): the payment queue offers its verbal tab.
	MayPayVerbal bool
	// VerbalPayRefusal is, per request id on the verbal tab, why the reader
	// may not pay that request on its verbal approval
	// (store.VerbalPayerRefusal), shown in place of the button; "" when they
	// may.
	VerbalPayRefusal map[int64]string

	// The review list (screen A). Rows are one page of Page; the figures are
	// the whole list's.
	Page                        store.AccountsReviewPage
	Rows                        []AccountsReviewRow
	Total                       int64 // what the list leaves to pay
	TotalPartPaid               bool  // some request is partly paid, so Total is "unpaid"
	VerbalCount                 int
	OldestWait, OldestNumber    string
	OldestLong                  bool // the oldest has waited over a day: amber
	AssignedOpen, AssignedStale int

	// "Check before you approve" on the review page (screen B).
	PayeeNote  string // "Bank details on file · TDS 194C at 2% on file"
	BudgetLeft string // "₹2,10,000.00 left in November"
	DupChecked bool   // a vendor invoice, so duplicates were looked for
	Duplicates []store.Request
	CheckCount int // rows of the check list, for the phone's summary line

	// The review page (screens B and B2).
	Verbal      bool // a pending urgent request on a verbal approval
	Deduct      bool // CR-06: "Deduct from this payment" is chosen, else "No deductions"
	Lines       []ReviewDeductionLine
	Suggestion  string
	Approved    int64 // the approved amount the request completes at
	PaidEarlier int64 // settled by earlier payments (installments)
	// Applied are the deductions earlier payments carried, shown read-only
	// (ruling R1-10); the lines typed now come off the unpaid balance.
	Applied     []DeductionSummaryLine
	Gross       int64 // what is left to pay: the deductions come off this
	Summary     []DeductionSummaryLine
	Net         int64
	Candidates  []AssigneeOption
	AssigneeID  int64
	FirstName   string // the chosen assignee's first name, for the button and the note label
	Note        string
	Checked     bool // the verbal approval tick
	Waited      string
	Error       string // the banner's title
	ErrorBody   string
	LineError   string
	DedError    string // CR-06 D3: "Deduct" chosen with only blank lines
	ChoiceError string // CR-06 D4: no valid deductions choice was posted
	SendBack    bool   // reopen the send-back window
	SendBackErr string
	Comment     string
	// NewApprovers is the send-back window's approver choice, offered when
	// the request's approver can no longer approve (ruling R3-13), and
	// NewApproverID the one chosen.
	NewApprovers  []store.User
	NewApproverID int64
	// OtherReviewers names who reviews a statutory request the reader raised
	// while another Accounts Manager can (decision 14): the page offers no
	// decision. SelfReview is the reader reviewing their own statutory
	// request because nobody else can.
	OtherReviewers string
	SelfReview     bool
	// OwnReview: the reader raised or approved the request, so another
	// Accounts Manager or an admin reviews it (store.OwnReview, reqj-F10).
	// The page offers no decision.
	OwnReview bool
	// SelfException: the reader only approved the request
	// (store.ApproverOnlyReview) and the separation-of-duties exception is
	// on, so the page offers the decision with a required reason
	// (SelfReviewReason, refused with SelfReasonError). ExceptionHint: the
	// exception is off, the reader is refused only because they approved it
	// and may switch it on in Configuration.
	SelfException    bool
	SelfReviewReason string
	SelfReasonError  string
	ExceptionHint    bool

	// The "Assigned to me" queue tab (screen C).
	Assigned      []AssignedRow
	AssignedTotal int64
}

// AccountsReviewRow is one row of the review list.
type AccountsReviewRow struct {
	Req       store.Request
	Verbal    bool
	Statutory string // "Statutory · TDS" for a statutory payment request
	Waited    string
	LongWait  bool // waited more than a day: shown amber
	// Unpaid is what is left to pay: the approved amount less earlier
	// installments (ruling R1-10).
	Unpaid int64
	// OtherReviewers names who reviews a statutory request the reader raised
	// (decision 14); "" when the reader may review it.
	OtherReviewers string
	// OwnReview: the reader raised or approved it (store.OwnReview), so
	// someone else reviews it.
	OwnReview bool
}

// ReviewDeductionLine is one deduction row of the review form, as typed.
type ReviewDeductionLine struct {
	Kind, Section, Rate, Amount, Note string
	Bad                               bool // the amount is refused
	BadRate                           bool // the rate is refused (INP-08)
}

// DeductionSummaryLine is one "TDS 194C at 2%  − ₹2,000" row of the net block.
type DeductionSummaryLine struct {
	Label  string
	Amount int64
	// Warn says the amount is not its rate of the gross (V-pay-28,
	// decision 6): a warning only, since rounding and lower-deduction
	// certificates are legitimate. "" when they agree.
	Warn string
}

// rateMismatch is the warning for a deduction of amount at rate on gross,
// when the two differ by more than ₹1, or "".
func rateMismatch(gross int64, rate string, amount int64) string {
	f, ok := ratePercent(rate)
	if !ok || f <= 0 || gross <= 0 {
		return ""
	}
	want := rateAmount(gross, rate)
	if diff := want - amount; diff >= -100 && diff <= 100 {
		return ""
	}
	return "At " + strings.TrimSuffix(strings.TrimSpace(rate), "%") + "% of " + money.FormatPaise(gross) + " this would be " +
		money.FormatPaise(want) + ". Check the amount or the rate; it is saved as typed."
}

// AssigneeOption is one person in the assignee picker.
type AssigneeOption struct {
	ID          int64
	Name, First string
	Sub         string
	Open, Stale int
	You, Hi     bool
	Pct         int
}

// AssignedRow is one row of "Assigned to me".
type AssignedRow struct {
	Req        store.Request
	Net        int64
	Deductions string // "TDS ₹2,000.00", or "" for none
}

// reviewEnabled reads the switch; an unreadable setting counts as off.
func (a *App) reviewEnabled(r *http.Request) bool {
	on, err := a.st.AccountsReviewEnabled(r.Context())
	return err == nil && on
}

// selfExceptionOn reports whether the separation-of-duties exception for
// Accounts review is switched on; an unreadable setting counts as off.
func (a *App) selfExceptionOn(r *http.Request) bool {
	on, err := a.st.SelfReviewExceptionEnabled(r.Context())
	return err == nil && on
}

// verbalReviewable reports whether req is a pending urgent request on a
// verbal approval, which the Accounts Manager reviews in place of the
// approver (spec §7.4).
func verbalReviewable(req store.Request) bool {
	return req.VerbalPayable() && !req.PaidOnVerbal && req.VerbalOn != ""
}

// reviewable reports whether the review page applies to req. A request in
// review with money paid on a disputed verbal approval does not: it can be
// neither approved nor sent back, and waits for an administrator to reverse
// its payments (store.Request.DisputedNeedsReversal, r2b-L02), so its own
// page, which shows the dispute, is where the reader goes.
func reviewable(req store.Request) bool {
	return (req.Status == "accounts_review" && !req.DisputedNeedsReversal()) || verbalReviewable(req)
}

// waitedText is how long a request has waited: "25 min", "18 h", "2 d".
func waitedText(t *time.Time) (string, bool) {
	if t == nil {
		return "", false
	}
	d := time.Since(*t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes())), false
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours())), false
	}
	return fmt.Sprintf("%d d", int(d.Hours()/24)), true
}

// waitedSince is when a review row started waiting: the approval, or the
// submission of a verbal one.
func waitedSince(req store.Request) *time.Time {
	if req.ApprovedAt != nil {
		return req.ApprovedAt
	}
	return req.SubmittedAt
}

// accountsReviewPageSize is how many rows one page of the review list shows.
const accountsReviewPageSize = 100

// accountsReviewList is the review list (GET /accounts-review).
func (a *App) accountsReviewList(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	q := r.URL.Query().Get("q")
	// The count, the total and the oldest wait are the whole list's, from
	// SQL; only the rows are a page.
	page, err := a.st.AccountsReviewList(r.Context(), store.AccountsReviewOptions{ViewerID: u.ID, Scope: a.auth.Scope(u, "request"),
		Query: q, Limit: accountsReviewPageSize, Offset: int(parseID(r.URL.Query().Get("offset")))})
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	view := AccountsReviewView{Enabled: a.reviewEnabled(r), Page: page, Total: page.Unpaid, TotalPartPaid: page.PartPaid,
		VerbalCount: page.Verbal, OldestNumber: page.OldestNumber}
	exceptionOn := a.selfExceptionOn(r)
	for _, req := range page.Requests {
		row := AccountsReviewRow{Req: req, Verbal: verbalReviewable(req), Unpaid: approvedOf(req) - req.PaidAmount}
		if req.Type == "statutory" {
			row.Statutory = strings.TrimSuffix("Statutory · "+strings.ToUpper(req.StatutoryCategory), " · ")
		}
		row.Waited, row.LongWait = waitedText(waitedSince(req))
		// Under the exception a row the reader only approved is theirs to
		// review, with a reason.
		row.OwnReview = store.OwnReview(u.ID, req) && !(exceptionOn && store.ApproverOnlyReview(u.ID, req))
		if req.Type == "statutory" && req.RequesterID == u.ID {
			// Only the reader's own statutory rows, a few, are read again
			// with who approved them (PastApprovers).
			others, err := a.otherReviewers(r, u, req.ID)
			if err != nil {
				a.respondStoreError(w, r, err)
				return
			}
			row.OtherReviewers = others
		}
		view.Rows = append(view.Rows, row)
	}
	view.OldestWait, view.OldestLong = waitedText(page.OldestAt)
	cands, err := a.st.AssigneeCandidates(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	for _, c := range cands {
		view.AssignedOpen += c.Open
		view.AssignedStale += c.Stale
	}
	// The stale age the metric names follows "Reservation goes stale after
	// (days)" (JOB-06), the rule AssigneeCandidates counted Stale with.
	thresholds, err := a.st.ReminderThresholds(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	notice := ""
	if id := parseID(r.URL.Query().Get("assigned")); id > 0 {
		if req, err := a.st.Request(r.Context(), id); err == nil && a.canSeeRequest(r, req) {
			notice = req.Number + " is approved for payment and assigned to " + req.ProcessingByName + "."
		}
	}
	if id := parseID(r.URL.Query().Get("sent_back")); id > 0 {
		if req, err := a.st.Request(r.Context(), id); err == nil && a.canSeeRequest(r, req) {
			notice = req.Number + " went back to " + req.ManagerName + " for approval."
		}
	}
	a.render(w, r, "accounts_review", PageData{Title: "Accounts review", Query: q, Notice: notice, AccountsReview: view, Reminders: thresholds})
}

// accountsReviewPage is the review page for one request (GET
// /requests/{id}/accounts-review). A request that is no longer waiting for
// review sends the reader to its own page.
func (a *App) accountsReviewPage(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if !reviewable(req) {
		http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
		return
	}
	lines, deduct, err := a.savedOrSuggestedLines(r, req)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.renderReview(w, r, http.StatusOK, req, nil, func(v *AccountsReviewView) {
		v.Lines, v.Deduct = lines, deduct
		if len(lines) == 1 && v.Suggestion == "" {
			v.Suggestion = a.vendorSuggestion(r, req)
		}
	})
}

// renderReview draws the review page for req with status, after edit has
// filled in what differs from a fresh page (typed values, errors). refusal is
// the store's refusal of a posted form, nil for a fresh page; req must then be
// the request as it stands now (see refusedRevision).
func (a *App) renderReview(w http.ResponseWriter, r *http.Request, status int, req store.Request, refusal error, edit func(*AccountsReviewView)) {
	data, err := a.requestDetailData(r, req, "Accounts review · "+req.Number)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	u := auth.CurrentUser(r)
	view := AccountsReviewView{Enabled: a.reviewEnabled(r), Verbal: verbalReviewable(req), Approved: approvedOf(req),
		PaidEarlier: req.PaidAmount, Gross: approvedOf(req) - req.PaidAmount}
	view.Waited, _ = waitedText(waitedSince(req))
	if view.Applied, err = a.appliedDeductions(r, req); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	cands, err := a.st.AssigneeCandidates(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	thresholds, err := a.st.ReminderThresholds(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	view.Candidates = a.assigneeOptions(r, u, req, cands, thresholds)
	view.OwnReview = store.OwnReview(u.ID, req)
	if store.ApproverOnlyReview(u.ID, req) {
		if a.selfExceptionOn(r) {
			view.OwnReview, view.SelfException = false, true
		} else {
			view.ExceptionHint = a.auth.Can(u, "config", "edit")
		}
	}
	if req.Type == "statutory" && req.RequesterID == u.ID {
		if view.OtherReviewers, err = a.otherReviewers(r, u, req.ID); err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		view.SelfReview = view.OtherReviewers == ""
	}
	if view.NewApprovers, err = a.sendBackApprovers(r, u, req); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if err := a.reviewChecks(r, u, req, &view); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if edit != nil {
		edit(&view)
	}
	// A posted form may carry any number of lines; the editor draws no more
	// than one approval may carry, and says so (INP-08).
	if len(view.Lines) > maxDeductionLines {
		view.Lines = view.Lines[:maxDeductionLines]
		if view.Error == "" {
			view.Error = msgTooManyDeductions
		}
	}
	if view.Note == "" && req.AssignNote != "" && view.AssigneeID == 0 {
		view.Note = req.AssignNote
	}
	for _, c := range view.Candidates {
		if c.ID == view.AssigneeID {
			view.FirstName = c.First
		}
	}
	// Under "No deductions" the lines stay in the editor but count for
	// nothing, so the net drawn without JS is what will be paid (CR-06 D2).
	view.Net = view.Gross
	if view.Deduct || view.ChoiceError != "" {
		view.Summary, view.Net = deductionSummary(view.Gross, view.Lines)
	}
	data.AccountsReview = view
	if refusal != nil {
		if _, err := a.refusedRevision(r, &data, req, refusal); err != nil {
			a.respondStoreError(w, r, err)
			return
		}
	} else if r.Method == http.MethodPost {
		data.RequestRevision = r.FormValue("revision") // a no-JS line redraw keeps the form's revision
	}
	a.renderStatus(w, r, status, "accounts_review_page", data)
}

// otherReviewers names who reviews request id instead of u, a statutory
// request u raised (store.OtherStatutoryReviewers), or "" when u may.
func (a *App) otherReviewers(r *http.Request, u store.User, id int64) (string, error) {
	req, err := a.st.Request(r.Context(), id)
	if err != nil {
		return "", err
	}
	others, err := a.st.OtherStatutoryReviewers(r.Context(), u.ID, req)
	if err != nil || len(others) == 0 {
		return "", err
	}
	return store.OthersPhrase(others), nil
}

// sendBackApprovers is the send-back window's approver choice: nil while the
// approver of req in Accounts review can still approve, else everyone who may
// (ListApprovers) except the requester and u, as the store accepts.
func (a *App) sendBackApprovers(r *http.Request, u store.User, req store.Request) ([]store.User, error) {
	if req.Status != "accounts_review" || !a.auth.Can(u, "accounts_review", "return") {
		return nil, nil
	}
	approvers, err := a.st.ListApprovers(r.Context(), req.RequesterID)
	if err != nil || approverAvailable(req.ManagerID, approvers) {
		return nil, err
	}
	out := make([]store.User, 0, len(approvers))
	for _, p := range approvers {
		if p.ID != u.ID {
			out = append(out, p)
		}
	}
	return out, nil
}

// appliedDeductions lists the deduction lines the request's live payments
// carried, each with the day of its payment: "TDS 194C at 2% · paid 4
// November 2026".
func (a *App) appliedDeductions(r *http.Request, req store.Request) ([]DeductionSummaryLine, error) {
	if req.PaidAmount == 0 {
		return nil, nil
	}
	payments, err := a.st.RequestPayments(r.Context(), req.ID)
	if err != nil {
		return nil, err
	}
	var out []DeductionSummaryLine
	for _, p := range payments {
		if p.VoidedAt != nil || p.DeductionsTotal == 0 {
			continue
		}
		ds, err := a.st.PaymentDeductions(r.Context(), p.ID)
		if err != nil {
			return nil, err
		}
		for _, d := range ds {
			out = append(out, DeductionSummaryLine{Label: store.DeductionLabel(d) + " · paid " + formatLongDate(p.PaidOn), Amount: d.Amount})
		}
	}
	return out, nil
}

// assigneeOptions orders the picker: colleagues by fewest open requests (the
// store's order), the reader last as "You" (N5). Anyone canWorkTheQueue
// refuses is left out, as the store would refuse them: who cannot see the
// request (ruling R2-2), and who raised or approved it (ruling R3-5).
func (a *App) assigneeOptions(r *http.Request, u store.User, req store.Request, cands []store.AssigneeLoad, th store.ReminderThresholds) []AssigneeOption {
	var out []AssigneeOption
	var you *AssigneeOption
	for _, c := range cands {
		if !canWorkTheQueue(a.auth, c.User, req) {
			continue
		}
		o := AssigneeOption{ID: c.User.ID, Name: c.User.Name, First: firstName(c.User.Name), Open: c.Open, Stale: c.Stale,
			Pct: min(100, c.Open*100/8+4), Hi: c.Open >= 5 || c.Stale > 0}
		roles := ""
		if rs, err := a.st.UserRoles(r.Context(), c.User.ID); err == nil {
			names := make([]string, 0, len(rs))
			for _, role := range rs {
				names = append(names, role.Name)
			}
			roles = strings.Join(names, " · ")
		}
		o.Sub = roles
		if c.Stale > 0 {
			o.Sub = fmt.Sprintf("! %d open over %s", c.Stale, staleAge(th))
		}
		if c.User.ID == u.ID {
			o.You, o.First = true, "yourself"
			o.Sub = c.User.Name
			if roles != "" {
				o.Sub += " · " + roles
			}
			you = &o
			continue
		}
		out = append(out, o)
	}
	if you != nil {
		out = append(out, *you)
	}
	return out
}

// reviewChecks fills "Check before you approve" (mock-up B): the payee's bank
// details and TDS on file, what is left of the head's budget this month, and
// whether another request has the same vendor and invoice number.
func (a *App) reviewChecks(r *http.Request, u store.User, req store.Request, v *AccountsReviewView) error {
	ctx := r.Context()
	v.CheckCount = 3 // approved, payee, charge to
	if req.InvoiceNo != "" {
		v.CheckCount++
	}
	if v.Verbal {
		v.CheckCount++
	}
	if req.VendorID != nil {
		var notes []string
		if vendor, err := a.st.Vendor(ctx, *req.VendorID, a.auth.Permissions(u)); err == nil {
			switch {
			case vendor.Bank == nil:
				notes = append(notes, bankHiddenNotice)
			case vendor.Bank.AccountNumber != "" || vendor.Bank.UPIID != "":
				notes = append(notes, "Bank details on file")
			default:
				notes = append(notes, "No bank details on file")
			}
		}
		if section, rate, ok := a.vendorTDS(r, req); ok {
			notes = append(notes, "TDS "+section+" at "+rate+"% on file")
		}
		v.PayeeNote = strings.Join(notes, " · ")
	}
	// A split statutory request has a hint per line (RequestSplits, R4-11).
	if req.HeadID != nil && req.Treatment != "recoverable" && req.Type != "statutory" {
		var err error
		if v.BudgetLeft, err = a.headBudgetHint(r, *req.HeadID); err != nil {
			return err
		}
	}
	if req.Type == "vendor_invoice" && req.VendorID != nil && req.InvoiceNo != "" {
		v.DupChecked = true
		dups, err := a.st.DuplicateInvoices(ctx, store.RequestInput{VendorID: *req.VendorID, InvoiceNo: req.InvoiceNo, InvoiceDate: req.InvoiceDate},
			req.ID, store.RequestListOptions{Scope: a.auth.Scope(u, "request"), ViewerID: u.ID})
		if err != nil {
			return err
		}
		v.Duplicates = dups
	}
	return nil
}

// bankHiddenNotice stands where a vendor's bank details would be for a reader
// without vendor_bank:view (the pay screen and the Accounts-review checks), so
// the gap is explained rather than silent. The grant's name is the one the
// Roles screen shows.
const bankHiddenNotice = "Bank details are hidden for your role. An administrator can grant 'Vendor bank details: View'."

// typedAmount is an amount as the form shows it: "2,000", or "2,000.50".
func typedAmount(paise int64) string {
	return strings.TrimSuffix(amountValue(paise), ".00")
}

func firstName(name string) string {
	if f := strings.Fields(name); len(f) > 0 {
		return f[0]
	}
	return name
}

// savedOrSuggestedLines is what the deductions editor starts with: the lines
// saved on the request (a draft kept from an earlier review, or the lines
// pending after an installment), else one TDS line suggested from the vendor
// master (never for a statutory payment), else one empty line. deduct is
// the switch's default (CR-06 D1): "Deduct" exactly when lines were
// pre-filled, so saved lines are never hidden and then cleared on approve.
func (a *App) savedOrSuggestedLines(r *http.Request, req store.Request) ([]ReviewDeductionLine, bool, error) {
	saved, err := a.st.RequestDeductions(r.Context(), req.ID)
	if err != nil {
		return nil, false, err
	}
	if len(saved) > 0 {
		lines := make([]ReviewDeductionLine, len(saved))
		for i, d := range saved {
			lines[i] = ReviewDeductionLine{Kind: d.Kind, Section: d.Section, Rate: d.Rate, Amount: typedAmount(d.Amount), Note: d.Note}
		}
		return lines, true, nil
	}
	if section, rate, ok := a.vendorTDS(r, req); ok && req.Type != "statutory" {
		return []ReviewDeductionLine{{Kind: "tds", Section: section, Rate: rate, Amount: typedAmount(rateAmount(approvedOf(req), rate))}}, true, nil
	}
	return []ReviewDeductionLine{{Kind: "tds"}}, false, nil
}

// vendorTDS is the TDS section and rate on the request's vendor, when both are
// on file and the rate is a valid percentage above zero; a rate that is not
// (text, NaN, over 100) is ignored (ruling R1-4). It offers nothing once a
// payment exists: that payment's deductions are locked (C14), and no
// suggested line is shown then (spec R7).
func (a *App) vendorTDS(r *http.Request, req store.Request) (section, rate string, ok bool) {
	if req.VendorID == nil || req.PaidAmount > 0 {
		return "", "", false
	}
	v, err := a.st.Vendor(r.Context(), *req.VendorID, a.auth.Permissions(auth.CurrentUser(r)))
	if err != nil || strings.TrimSpace(v.TDSSection) == "" {
		return "", "", false
	}
	rate = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v.TDSRate), "%"))
	if f, ok := ratePercent(rate); !ok || f == 0 {
		return "", "", false
	}
	return strings.TrimSpace(v.TDSSection), rate, true
}

// rateText is a plain decimal: "2", "0.75", "10.5".
var rateText = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// ratePercent reads a rate typed as a plain decimal from 0 to 100 ("2",
// "2%", "0.75"). Anything else, NaN, Inf and "1e2" among them, is not a rate.
func ratePercent(rate string) (float64, bool) {
	rate = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rate), "%"))
	if !rateText.MatchString(rate) {
		return 0, false
	}
	f, err := strconv.ParseFloat(rate, 64)
	return f, err == nil && f <= 100
}

// vendorSuggestion is the hint under a line pre-filled from the vendor
// master; a statutory payment gets none (CR-06 D1).
func (a *App) vendorSuggestion(r *http.Request, req store.Request) string {
	section, rate, ok := a.vendorTDS(r, req)
	if !ok || req.Type == "statutory" {
		return ""
	}
	return "Suggested from the vendor master: " + section + " at " + rate + "% of " + money.FormatPaise(approvedOf(req)) + ". Change it if this invoice is different."
}

// rateAmount is gross × rate %, rounded to the rupee (N3), or 0 for a rate
// that is not a valid percentage.
func rateAmount(gross int64, rate string) int64 {
	f, ok := ratePercent(rate)
	if !ok {
		return 0
	}
	return int64(math.Round(float64(gross)*f/100/100)) * 100
}

// parseSigned reads a typed amount, allowing a leading minus so a negative
// deduction can be refused with its own message.
func parseSigned(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		p, err := money.ParsePaise(rest)
		return -p, err
	}
	return money.ParsePaise(s)
}

// postedLines reads the deduction rows of the review form. A row left wholly
// blank is dropped.
func postedLines(r *http.Request) []ReviewDeductionLine {
	var out []ReviewDeductionLine
	for _, l := range postedRows(r) {
		if l.Section == "" && l.Rate == "" && l.Amount == "" && l.Note == "" {
			continue
		}
		out = append(out, l)
	}
	return out
}

// postedRows reads every deduction row of the review form in order, blank
// ones too, so redrawing the editor keeps a row the person has not filled in.
func postedRows(r *http.Request) []ReviewDeductionLine {
	kinds, sections, rates, amounts, notes := r.Form["ded_kind"], r.Form["ded_section"], r.Form["ded_rate"], r.Form["ded_amount"], r.Form["ded_note"]
	at := func(xs []string, i int) string {
		if i < len(xs) {
			return strings.TrimSpace(xs[i])
		}
		return ""
	}
	out := make([]ReviewDeductionLine, 0, len(kinds))
	for i := range kinds {
		out = append(out, ReviewDeductionLine{Kind: at(kinds, i), Section: at(sections, i), Rate: at(rates, i), Amount: at(amounts, i), Note: at(notes, i)})
	}
	return out
}

// lineDeductions converts typed lines; a line whose amount is not a number
// is marked and reported.
func lineDeductions(lines []ReviewDeductionLine) ([]store.Deduction, error) {
	out := make([]store.Deduction, 0, len(lines))
	var bad error
	for i := range lines {
		amount, err := parseSigned(lines[i].Amount)
		if err != nil {
			lines[i].Bad = true
			bad = fmt.Errorf("%w: Enter each deduction's amount in rupees, for example 2,000.", store.ErrValidation)
			if zeroAmount(strings.TrimSpace(lines[i].Amount)) {
				bad = fmt.Errorf("%w: Each deduction needs an amount above zero. Remove a line you do not need.", store.ErrValidation)
			}
			continue
		}
		out = append(out, store.Deduction{Kind: lines[i].Kind, Section: lines[i].Section, Rate: lines[i].Rate, Note: lines[i].Note, Amount: amount})
	}
	return out, bad
}

// deductionLabel is how one line reads in the net block: "TDS 194C at 2%",
// "GST", "TDS at 1%".
func deductionLabel(kind, section, rate string) string {
	label := store.DeductionKindLabel(kind)
	if section != "" {
		label += " " + section
	}
	if _, ok := ratePercent(rate); ok { // a refused rate is not repeated (INP-08)
		label += " at " + strings.TrimSuffix(rate, "%") + "%"
	}
	return label
}

// deductionSummary is the net block: one row per typed line with an amount,
// and the net to transfer.
func deductionSummary(gross int64, lines []ReviewDeductionLine) ([]DeductionSummaryLine, int64) {
	var out []DeductionSummaryLine
	net := gross
	for _, l := range lines {
		amount, err := parseSigned(l.Amount)
		if err != nil || amount == 0 {
			continue
		}
		out = append(out, DeductionSummaryLine{Label: deductionLabel(l.Kind, l.Section, l.Rate), Amount: amount, Warn: rateMismatch(gross, l.Rate, amount)})
		net -= amount
	}
	return out, net
}

// The deductions switch's refusals (CR-06 D3, D4).
const (
	msgAddADeduction    = "Add a deduction, or choose No deductions."
	msgChooseDeductions = "Choose whether to deduct anything from this payment."
)

// maxDeductionLines is how many deduction lines one approval may carry
// (R3-15), as many as a statutory request's split lines.
const maxDeductionLines = store.MaxSplitLines

// msgTooManyDeductions refuses more than maxDeductionLines lines.
var msgTooManyDeductions = fmt.Sprintf("A payment can carry at most %d deduction lines. Combine some of them.", maxDeductionLines)

// accountsApprove approves a request for payment and assigns it (POST
// /requests/{id}/accounts-approve). A verbal-approval request is taken on its
// verbal approval in the same step (spec §7.4).
func (a *App) accountsApprove(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if op := r.FormValue("ded_op"); op != "" {
		a.redrawReview(w, r, req, op)
		return
	}
	u := auth.CurrentUser(r)
	lines := postedLines(r)
	choice := r.FormValue("deductions")
	var ds []store.Deduction
	var err error
	switch choice {
	case "none":
		// D2: the lines stay on the form for switching back, but none is saved.
	case "deduct":
		switch {
		case len(lines) == 0:
			err = fmt.Errorf("%w: %s", store.ErrValidation, msgAddADeduction)
		case len(lines) > maxDeductionLines:
			err = fmt.Errorf("%w: %s", store.ErrValidation, msgTooManyDeductions)
		default:
			ds, err = lineDeductions(lines)
		}
	default:
		err = fmt.Errorf("%w: %s", store.ErrValidation, msgChooseDeductions)
	}
	d := store.AccountsDecision{AssigneeID: parseID(r.FormValue("assignee_id")), Deductions: ds, Note: r.FormValue("note"), Revision: r.FormValue("revision"),
		SelfReviewReason: r.FormValue("self_review_reason")}
	// A pending request can only be taken on its verbal approval. It goes to
	// that path even when its verbal approval no longer stands, so the store
	// says why the page is out of date (ruling R2-5).
	verbal := req.Status == "pending"
	if err == nil {
		mayAssign := a.auth.Can(u, "reservation", "assign")
		if verbal {
			err = a.st.PayOnVerbalAndAssign(r.Context(), u, req.ID, r.FormValue("checked") == "on", nil, d,
				store.MayPayVerbal(a.auth.Permissions(u), true))
		} else {
			err = a.st.AccountsApprove(r.Context(), u, req.ID, d, a.auth.Can(u, "accounts_review", "approve") && mayAssign)
		}
	}
	if err != nil {
		status, ok := userError(err)
		if !ok {
			a.respondStoreError(w, r, err)
			return
		}
		fresh, ferr := a.st.Request(r.Context(), req.ID)
		if ferr != nil {
			a.respondStoreError(w, r, ferr)
			return
		}
		if !reviewable(fresh) {
			// Someone else decided it meanwhile, or an edit voided its verbal
			// approval: say so on the request page.
			data, derr := a.requestDetailData(r, fresh, fresh.Number)
			if derr != nil {
				a.respondStoreError(w, r, derr)
				return
			}
			data.Error = sentence(friendly(err))
			a.renderStatus(w, r, http.StatusConflict, "request_detail", data)
			return
		}
		a.renderReview(w, r, status, fresh, err, func(v *AccountsReviewView) {
			v.Lines, v.AssigneeID, v.Note, v.Checked = lines, d.AssigneeID, r.FormValue("note"), r.FormValue("checked") == "on"
			v.SelfReviewReason = d.SelfReviewReason
			// What was checked is no longer what is shown, so the check
			// is asked for again (ruling R2-17).
			var stale store.StaleRevisionError
			if errors.As(err, &stale) {
				v.Checked = false
			}
			v.Deduct = choice == "deduct"
			if len(v.Lines) == 0 {
				v.Lines = []ReviewDeductionLine{{Kind: "tds"}}
			}
			v.Error = sentence(friendly(err))
			switch v.Error {
			case msgAddADeduction:
				v.DedError, v.ErrorBody = v.Error, "You chose to deduct from this payment, but every deduction line is blank. Nothing was saved."
				v.Lines[0].Bad = true
			case msgChooseDeductions:
				v.ChoiceError, v.ErrorBody = v.Error, "Nothing was saved."
			case store.MsgSelfReviewReason:
				v.SelfReasonError, v.ErrorBody = v.Error, "Nothing was saved."
			}
			if strings.HasPrefix(v.Error, strings.TrimSuffix(store.MsgNetNotPositive, ".")) {
				markAmounts(v.Lines, func(int64) bool { return true })
				_, net := deductionSummary(v.Gross, v.Lines)
				total := v.Gross - net
				v.Error = strings.TrimSuffix(store.MsgNetNotPositive, ".")
				of := "approved amount"
				if v.PaidEarlier > 0 {
					of = "unpaid balance"
				}
				v.ErrorBody = "The deductions add up to " + money.FormatPaise(total) + ", the whole " + of + ". Correct the amount to approve."
				if total > v.Gross {
					v.ErrorBody = "The deductions add up to " + money.FormatPaise(total) + ", more than the " + of + ". Correct the amount to approve."
				}
				if len(v.Lines) == 1 && v.Gross > 0 {
					v.LineError = fmt.Sprintf("This is %d%% of the %s.", total*100/v.Gross, of)
					if v.Lines[0].Rate != "" {
						v.LineError += " At " + strings.TrimSuffix(v.Lines[0].Rate, "%") + "% it would be " + money.FormatPaise(rateAmount(v.Gross, v.Lines[0].Rate)) + "."
					}
				}
			}
			if strings.Contains(v.Error, "can't be negative") {
				markAmounts(v.Lines, func(p int64) bool { return p < 0 })
			}
			if v.Error == store.MsgBadDeductionRate {
				for i := range v.Lines {
					if _, ok := ratePercent(v.Lines[i].Rate); v.Lines[i].Rate != "" && !ok {
						v.Lines[i].BadRate = true
					}
				}
			}
		})
		return
	}
	if verbal {
		a.fire(r, notify.EventApprovalToRecord, req.ID)
		// Taking it on its verbal approval stands in for the approval, which
		// is when an urgent request's management copy goes out (R3-16). The
		// assignee is told by request_assigned below, not by this.
		if req.Urgent {
			a.fire(r, notify.EventRequestUrgent, req.ID)
		}
	}
	a.fire(r, notify.EventRequestAssigned, req.ID)
	if !verbal {
		a.fireSelfReview(r, req.ID, u.ID, true)
	}
	http.Redirect(w, r, fmt.Sprintf("/accounts-review?assigned=%d", req.ID), http.StatusSeeOther)
}

// redrawReview answers the review form's own buttons when JavaScript is off
// (R2-18): "＋ Add a deduction" (ded_op=add), a line's ✕ (remove:N) and
// "Update the net" (refresh). It draws the page again from what was posted,
// with the net worked out from the typed lines, and saves nothing.
func (a *App) redrawReview(w http.ResponseWriter, r *http.Request, req store.Request, op string) {
	if !reviewable(req) {
		http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
		return
	}
	lines := postedRows(r)
	switch {
	case op == "add":
		lines = append(lines, ReviewDeductionLine{Kind: "tds"})
	case op == "refresh":
	case strings.HasPrefix(op, "remove:"):
		i, err := strconv.Atoi(strings.TrimPrefix(op, "remove:"))
		if err != nil || i < 0 || i >= len(lines) {
			a.respondError(w, r, http.StatusBadRequest, "That deduction line is no longer on the form. Reload the page and try again.", nil)
			return
		}
		lines = slices.Delete(lines, i, i+1)
	default:
		a.respondError(w, r, http.StatusBadRequest, "That button is not on this form. Reload the page and try again.", nil)
		return
	}
	if len(lines) == 0 {
		lines = []ReviewDeductionLine{{Kind: "tds"}}
	}
	a.renderReview(w, r, http.StatusOK, req, nil, func(v *AccountsReviewView) {
		v.Lines, v.Deduct = lines, r.FormValue("deductions") == "deduct"
		v.AssigneeID, v.Note, v.Checked = parseID(r.FormValue("assignee_id")), r.FormValue("note"), r.FormValue("checked") == "on"
		v.SelfReviewReason = r.FormValue("self_review_reason")
	})
}

// markAmounts flags the lines whose parsed amount matches.
func markAmounts(lines []ReviewDeductionLine, bad func(int64) bool) {
	for i := range lines {
		if p, err := parseSigned(lines[i].Amount); err == nil && bad(p) {
			lines[i].Bad = true
		}
	}
}

// accountsSendBack sends a request in review back to its approver (POST
// /requests/{id}/accounts-send-back).
func (a *App) accountsSendBack(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	comment := r.FormValue("comment")
	newApprover := parseID(r.FormValue("approver_id"))
	selfReason := r.FormValue("self_review_reason")
	exception, err := a.st.AccountsSendBackAs(r.Context(), u, req.ID, comment, r.FormValue("revision"), newApprover, selfReason, a.auth.Can(u, "accounts_review", "return"))
	if err != nil {
		status, ok := userError(err)
		if !ok || !reviewable(req) || errors.Is(err, store.ErrForbidden) {
			a.respondStoreError(w, r, err)
			return
		}
		fresh, ferr := a.st.Request(r.Context(), req.ID)
		if ferr != nil {
			a.respondStoreError(w, r, ferr)
			return
		}
		if !reviewable(fresh) {
			// Someone decided it meanwhile: answered as before.
			a.respondStoreError(w, r, err)
			return
		}
		a.renderReview(w, r, status, fresh, err, func(v *AccountsReviewView) {
			lines, deduct, _ := a.savedOrSuggestedLines(r, fresh)
			v.Lines, v.Deduct, v.Comment, v.NewApproverID = lines, deduct, comment, newApprover
			v.SelfReviewReason = selfReason
			// A stale send-back keeps the comment in the shut window, so the
			// changes on the page are read first (ruling R2-17).
			var stale store.StaleRevisionError
			if errors.As(err, &stale) {
				v.Error = sentence(friendly(err))
				return
			}
			v.SendBack = true
			v.SendBackErr = sentence(friendly(err))
			if v.SendBackErr == store.MsgSelfReviewReason {
				v.SelfReasonError, v.SendBackErr = v.SendBackErr, ""
			}
			if strings.HasPrefix(v.SendBackErr, "Write what needs fixing") {
				v.SendBackErr = "Write what needs fixing. " + req.ManagerName + " and " + req.RequesterName + " will read it."
			}
		})
		return
	}
	a.fire(r, notify.EventRequestSentBack, req.ID)
	if exception {
		a.fireSelfReview(r, req.ID, u.ID, false)
	}
	http.Redirect(w, r, fmt.Sprintf("/accounts-review?sent_back=%d", req.ID), http.StatusSeeOther)
}

// fireSelfReview tells the Accounts Managers and the administrators, never
// actor, that actor reviewed request id under the separation-of-duties
// exception (accounts_review_exception_used). After an approval (stored) it
// is sent only while the request records the exception, and the request's
// told flag, written as not told with the review, is flipped once the notice
// is queued (MarkSelfReviewTold). A send-back stores nothing to flip: its
// history line carries the reason. Like fire, a failure is logged, never
// shown: the review itself succeeded.
func (a *App) fireSelfReview(r *http.Request, id, actor int64, stored bool) {
	if a.notify == nil {
		return
	}
	ctx := notifyContext(r)
	req, err := a.st.Request(ctx, id)
	if err != nil {
		a.log.WarnContext(ctx, "notification skipped: request unreadable", "request_id", requestID(r), "payment_request_id", id, "error", err)
		return
	}
	if stored && (req.SelfReviewBy == nil || *req.SelfReviewBy != actor) {
		return
	}
	if err := a.notify.NotifyExcept(ctx, notify.EventAccountsReviewException, req, actor); err != nil {
		a.log.WarnContext(ctx, "notification not delivered", "request_id", requestID(r),
			"event", notify.EventAccountsReviewException, "payment_request", req.Number, "error", err)
		return
	}
	if stored {
		if err := a.st.MarkSelfReviewTold(ctx, id); err != nil {
			a.log.WarnContext(ctx, "exception notice not marked told", "request_id", requestID(r), "payment_request_id", id, "error", err)
		}
	}
}

// deductionRow is one empty deduction row for the "＋ Add a deduction"
// button (GET /requests/{id}/deductions/row, htmx).
func (a *App) deductionRow(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.loadViewableRequest(w, r); !ok {
		return
	}
	a.renderPartial(w, r, "deduction_row", PageData{AccountsReview: AccountsReviewView{Lines: []ReviewDeductionLine{{Kind: "tds"}}}})
}

// fireAccountsReviewNeeded tells the Accounts Managers about a request a
// manager just approved into Accounts review.
func (a *App) fireAccountsReviewNeeded(r *http.Request, id int64) {
	if req, err := a.st.Request(r.Context(), id); err == nil && req.Status == "accounts_review" {
		a.fire(r, notify.EventAccountsReviewNeeded, id)
	}
}

// fireBalanceReview tells the Accounts Managers that a partly paid request's
// balance is back in Accounts review (after an installment), in words about
// the balance rather than the approval (V-pay-20).
func (a *App) fireBalanceReview(r *http.Request, id int64) {
	if req, err := a.st.Request(r.Context(), id); err == nil && req.Status == "accounts_review" {
		a.fire(r, notify.EventAccountsReviewBalance, id)
	}
}

// defaultQueueTab is the payment queue's tab when none is asked for:
// "Assigned to me" while Accounts review is on (N8), else the first tab.
func (a *App) defaultQueueTab(r *http.Request) string {
	if a.reviewEnabled(r) {
		return "mine"
	}
	return queueTabs[0].Key
}

// accountsQueueReview fills the queue's Accounts review parts: the switch,
// and the "Assigned to me" rows with their net amounts. The tab's total is
// summed in SQL over everything the reader holds, not over the page's rows
// (R1-5).
func (a *App) accountsQueueReview(r *http.Request, data *PageData) error {
	data.AccountsReview.Enabled = a.reviewEnabled(r)
	if data.Tab != "mine" {
		return nil
	}
	u := auth.CurrentUser(r)
	total, err := a.st.AssignedToTransfer(r.Context(), a.auth.Scope(u, "request"), u.ID)
	if err != nil {
		return err
	}
	data.AccountsReview.AssignedTotal = total
	reqs := append(append([]store.Request{}, data.Linkable.Available...), data.Linkable.Unavailable...)
	ids := make([]int64, len(reqs))
	for i, req := range reqs {
		ids[i] = req.ID
	}
	deductions, err := a.st.RequestDeductionsFor(r.Context(), ids)
	if err != nil {
		return err
	}
	for _, req := range reqs {
		// The lines the next payment carries come off what is left to pay,
		// after an installment too (ruling R1-10).
		row := AssignedRow{Req: req, Net: approvedOf(req) - req.PaidAmount}
		var parts []string
		for _, d := range deductions[req.ID] {
			parts = append(parts, store.DeductionKindLabel(d.Kind)+" "+money.FormatPaise(d.Amount))
			row.Net -= d.Amount
		}
		row.Deductions = strings.Join(parts, " + ")
		data.AccountsReview.Assigned = append(data.AccountsReview.Assigned, row)
	}
	return nil
}
