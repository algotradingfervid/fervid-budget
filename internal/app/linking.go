package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// Accounts' side of a request: the payment queue, reserving an approved request
// to pay it, the payment entry and settlement confirmation, the approver's
// partial-payment review, releasing or reassigning a reservation, and holds.
//
// Rules this file follows:
//   - A payment is recorded against one approved request, by the accountant
//     who has reserved it. Reserving is atomic in the store.
//   - Finding that someone else holds the request is not an error page: every
//     such path shows reservationConflict, which says who holds it and why.
//   - The settlement preview writes nothing. Only POST /payments saves.

// withHolderName fills in req.ProcessingByName (the name of the accountant who
// reserved it), which store.Request does not load. A failed lookup is logged
// and leaves the name empty.
func (a *App) withHolderName(r *http.Request, req store.Request) store.Request {
	if req.ProcessingBy == nil || req.ProcessingByName != "" {
		return req
	}
	holder, err := a.st.UserByID(r.Context(), *req.ProcessingBy)
	if err != nil {
		a.log.WarnContext(r.Context(), "reservation holder could not be named",
			"request_id", requestID(r), "request", req.ID, "error", err)
		return req
	}
	req.ProcessingByName = holder.Name
	return req
}

// Why a request could not be reserved or paid by the reader. The
// reservation_conflict template shows a different message for each.
const (
	conflictTaken       = "taken"        // somebody really does hold it
	conflictHold        = "hold"         // approved, but put on hold by Accounts
	conflictNotApproved = "not-approved" // any other status: completed, cancelled, frozen…
	conflictUnclaimed   = "unclaimed"    // approved and free: the reader simply does not hold it
)

// reservationConflict shows the 409 page for a request the reader cannot take
// or pay: who holds it (or "Someone else") and why. cause is the store's
// refusal, or nil when the conflict was found by reading the request. The
// queue, the picker and the payment form all use it.
func (a *App) reservationConflict(w http.ResponseWriter, r *http.Request, req store.Request, cause error) {
	req = a.withHolderName(r, req)
	holder := req.ProcessingByName
	if holder == "" {
		holder = "Someone else"
	}
	kind := conflictCause(req, cause)
	a.log.WarnContext(r.Context(), "reservation conflict",
		"request_id", requestID(r), "request", req.ID, "holder", holder,
		"cause", kind, "error", cause)
	title := "Already taken"
	switch kind {
	case conflictHold:
		title = "On hold"
	case conflictNotApproved:
		title = "Not available to process"
	case conflictUnclaimed:
		title = "Not reserved by you"
	}
	a.renderStatus(w, r, http.StatusConflict, "reservation_conflict", PageData{
		Title:         title,
		Request2:      req,
		Holder:        holder,
		ConflictCause: kind,
	})
}

// conflictCause decides which conflict to show, from the store's error and the
// request as re-read. The request's own status wins over the error: a paid
// request still has processing_by set, and the store reports it as "already
// reserved", but nobody is paying it any more. paymentEntry and
// settlementPreview pass a nil cause, so only the request is used there.
func conflictCause(req store.Request, cause error) string {
	switch {
	case activeHold(req) || errors.Is(cause, store.ErrRequestOnHold):
		return conflictHold
	case req.Status == "processing" && req.ProcessingBy != nil:
		return conflictTaken
	case req.Status == "approved" && cause != nil:
		// The reservation was refused but the request is free again: someone
		// else took it and has already let go.
		return conflictTaken
	case req.Status == "approved":
		// Nothing was refused: the reader opened the payment form for a
		// request nobody holds (after releasing it, or by URL). It is free.
		return conflictUnclaimed
	default:
		return conflictNotApproved
	}
}

// heldByCaller reports whether req is currently reserved (processing) by
// userID.
func heldByCaller(req store.Request, userID int64) bool {
	return req.Status == "processing" && req.ProcessingBy != nil && *req.ProcessingBy == userID
}

// requestRecordPayment reserves the request for the reader and opens the
// payment form. The route needs reservation:reserve, not payment:create:
// taking work from the queue is a separate permission from recording money.
// A refused reservation shows the conflict page.
func (a *App) requestRecordPayment(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	u := auth.CurrentUser(r)
	if _, ok := a.loadRequestByID(w, r, id); !ok {
		return
	}
	if err := a.st.ReserveRequest(r.Context(), u, id); err != nil {
		// Their own request is not a conflict with anybody: the request's
		// page says why, in a sentence (ruling R3-5).
		// So is a request charging a retired head or project (V-bud-02).
		if errors.Is(err, store.ErrPayOwnRaised) || errors.Is(err, store.ErrPayOwnApproved) ||
			errors.Is(err, store.ErrRetiredCharge) || errors.Is(err, store.ErrPayAfterReversing) {
			a.renderRequestRefusal(w, r, id, err)
			return
		}
		if errors.Is(err, store.ErrForbidden) {
			req, rerr := a.st.Request(r.Context(), id)
			if rerr != nil {
				a.respondStoreError(w, r, rerr)
				return
			}
			a.reservationConflict(w, r, req, err)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/payments/new?request=%d", id), http.StatusSeeOther)
}

// renderRequestRefusal draws request id's page again with the store's
// refusal as a sentence, at the refusal's status.
func (a *App) renderRequestRefusal(w http.ResponseWriter, r *http.Request, id int64, refusal error) {
	req, err := a.st.Request(r.Context(), id)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data, err := a.requestDetailData(r, req, req.Number)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.Error = sentence(friendly(refusal))
	a.renderStatus(w, r, storeErrorStatus(refusal), "request_detail", data)
}

// queueTab is one tab on the Accounts payment queue. Key is the status filter
// the store understands (LinkableOptions.Status).
type queueTab struct{ Key, Label string }

// queuePageSize is how many rows one queue page lists (R1-5): the Paid tab
// alone holds most of the database, so every tab pages rather than listing
// everything.
const queuePageSize = 200

// queueTabs are the payment queue's tabs, in display order. Each tab shows the
// same set its count badge counts; "approved" means approved, unreserved and
// not on hold.
var queueTabs = []queueTab{
	{"approved", "Approved, unclaimed"}, {"processing", "Processing"}, {"hold", "On hold"},
	{"partial_review", "Partial review"}, {"paid", "Paid"}, {"verbal", "Urgent · verbal approval"},
	{"mine", "Assigned to me"},
}

// SettlementPreview is what the settlement confirmation shows: the amount still
// approved, the amount being paid and the difference. It is never saved.
type SettlementPreview struct {
	Approved      int64
	Paid          int64
	Difference    int64 // approved - paid; > 0 means under-paid
	Match         bool
	Settlement    string
	PartialReason string
	Fields        map[string]string // every entry-form field, carried to the confirm POST
	// Fragment is true when the sheet is shown inside the entry form (htmx).
	// Closing it then keeps what was typed; on the no-JavaScript page the close
	// buttons are links back to the entry screen.
	Fragment bool
}

// PaidRequestRow is one row of "Recently paid by you" on the payment picker.
type PaidRequestRow struct {
	PaymentID  int64
	RequestID  int64
	Number     string
	Payee      string
	Amount     int64
	PaidOn     string
	Settlement string
	// Request is the request as it stands now, for its status pill: an
	// installment leaves it approved with a balance still to pay (USR-01).
	Request store.Request
	Voided  bool // the payment itself was voided
}

// accountsQueue is the Accounts payment queue (/accounts-queue?tab=). An
// unknown tab answers 400. The search box narrows the rows but not the tab
// counts, which always cover the reader's whole scope.
func (a *App) accountsQueue(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = a.defaultQueueTab(r)
	}
	if !slices.ContainsFunc(queueTabs, func(t queueTab) bool { return t.Key == tab }) {
		a.respondError(w, r, http.StatusBadRequest, "That queue tab does not exist.", nil)
		return
	}
	// The verbal tab is answered only for those who may pay from it (ruling
	// R3-16); anyone else, say from an old bookmark, gets a tab they can use
	// and the reason.
	if tab == "verbal" && !a.mayPayVerbal(r) {
		http.Redirect(w, r, "/accounts-queue?verbal=unavailable", http.StatusSeeOther)
		return
	}
	query := r.URL.Query().Get("q")
	set, err := a.st.LinkablePaymentRequests(r.Context(), store.LinkableOptions{
		Scope: a.auth.Scope(u, "request"), ViewerID: u.ID, Status: tab, Query: query, ConcernsMine: r.URL.Query().Get("concerns") == "mine",
		Limit: queuePageSize, Offset: int(parseID(r.URL.Query().Get("offset"))),
	})
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data := PageData{Title: "Accounts queue", Linkable: set, Tab: tab, Query: query, Error: a.verbalRefusal(r)}
	if err := a.accountsQueueReview(r, &data); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	data.AccountsReview.MayPayVerbal = a.mayPayVerbal(r)
	switch lock, err := a.st.MonthLock(r.Context(), currentMonth()); {
	case err == nil:
		data.Bud.LockedNow = lock
	case !errors.Is(err, store.ErrNotFound):
		a.respondStoreError(w, r, err)
		return
	}
	if tab == "verbal" {
		ps, review := a.auth.Permissions(u), a.reviewEnabled(r)
		ids := make([]int64, 0, len(set.Unavailable))
		for _, req := range set.Unavailable {
			ids = append(ids, req.ID)
		}
		reversed, err := a.st.ReversedRequestsBy(r.Context(), u.ID, ids)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		data.AccountsReview.VerbalPayRefusal = map[int64]string{}
		for _, req := range set.Unavailable {
			data.AccountsReview.VerbalPayRefusal[req.ID] = verbalPayerRefusalText(store.VerbalPayerRefusal(ps, u.ID, req, review, reversed[req.ID]))
		}
	}
	a.render(w, r, "accounts_queue", data)
}

// pickerData builds the payment picker (GET /payments/new with no request, and
// its search fragment): up to 20 requests that can be paid, those the reader
// may take first, how many more match, and the reader's five most recent
// payments.
func (a *App) pickerData(r *http.Request) (PageData, error) {
	u := auth.CurrentUser(r)
	q := r.URL.Query().Get("q")
	set, err := a.st.LinkablePaymentRequests(r.Context(), store.LinkableOptions{
		Scope: a.auth.Scope(u, "request"), ViewerID: u.ID, Query: q, Limit: 20, NoCounts: true,
	})
	if err != nil {
		return PageData{}, err
	}
	recent, err := a.recentPaidByActor(r, u.ID, 5)
	if err != nil {
		return PageData{}, err
	}
	return PageData{Title: "Record a payment", Linkable: set, RecentPaid: recent, Query: q,
		PickerMore: set.Total - len(set.Available) - len(set.Unavailable)}, nil
}

// recentPaidByActor lists the actor's most recently entered payments that are
// linked to a request, newest entry first, at most limit of them, voided ones
// included. The store ranks and limits them in SQL (QUA-04); each row is named
// from the request it paid.
func (a *App) recentPaidByActor(r *http.Request, actorID int64, limit int) ([]PaidRequestRow, error) {
	payments, err := a.st.RecentLinkedPayments(r.Context(), store.PaymentListOptions{Status: "all", Scope: "own", RequestScope: a.auth.Scope(auth.CurrentUser(r), "request"), ViewerID: actorID}, limit)
	if err != nil {
		return nil, err
	}
	out := make([]PaidRequestRow, 0, limit)
	for _, p := range payments {
		req, err := a.st.Request(r.Context(), *p.RequestID)
		if err != nil {
			return nil, err
		}
		out = append(out, PaidRequestRow{
			PaymentID: p.ID, RequestID: req.ID, Number: req.Number,
			Payee: p.Payee, Amount: p.Amount, PaidOn: p.PaidOn,
			Settlement: p.Settlement, Request: req, Voided: p.VoidedAt != nil,
		})
	}
	return out, nil
}

// paymentEntry is the payment form for one reserved request (GET
// /payments/new?request=). It saves nothing; its button opens the settlement
// confirmation. A request the reader has not reserved shows the conflict page.
// The form opens on today's date and says up front if that month is locked.
// When a rejected confirmation posts back here (POST), the typed values are
// shown again; they travel in the body so references and notes stay out of
// the URL.
func (a *App) paymentEntry(w http.ResponseWriter, r *http.Request, linkedID int64) {
	u := auth.CurrentUser(r)
	req, ok := a.loadRequestByID(w, r, linkedID)
	if !ok {
		return
	}
	if !heldByCaller(req, u.ID) {
		a.reservationConflict(w, r, req, nil)
		return
	}
	// Assigned to the reader but on hold (ruling R3-10): the request's page
	// says so, with the question asked.
	if activeHold(req) {
		a.renderRequestRefusal(w, r, req.ID, store.ErrPayHeld)
		return
	}
	// Holding the reservation is not enough to pay: the holder needs
	// payment:process too (store.ErrPayNeedsProcess, V-adm-16).
	if !a.auth.Can(u, "payment", "process") {
		a.renderRequestRefusal(w, r, req.ID, store.ErrPayNeedsProcess)
		return
	}
	headID := deref(req.HeadID)
	paidOn := time.Now().Format(time.DateOnly)
	token, err := newFormToken()
	if err != nil {
		a.respondError(w, r, http.StatusInternalServerError, "Could not prepare payment confirmation.", err)
		return
	}
	settings, err := a.st.AppSettings(r.Context())
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	choices := paymentModeChoices(settings, "")
	vendor := store.Vendor{}
	defaultMode := ""
	if req.VendorID != nil {
		vendor, err = a.st.Vendor(r.Context(), *req.VendorID, a.auth.Permissions(u))
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		// The vendor's usual mode is preselected when the form offers it.
		if vendor.Bank != nil {
			candidate := canonicalPaymentMode(vendor.Bank.DefaultPaymentMode)
			if slices.ContainsFunc(choices, func(c PaymentModeChoice) bool { return c.Value == candidate }) {
				defaultMode = candidate
			}
		}
	}
	data := PageData{
		PaymentModeChoices: choices, Vendor: vendor,
		Title:          "Record payment",
		SubmissionKey:  token,
		Request2:       req,
		SelectedHeadID: headID,
		ReserveMine:    true,
		Month:          paidOn[:7],
		Locked:         a.st.IsLocked(r.Context(), paidOn[:7]),
		Payment: store.Payment{
			PaymentMode: defaultMode,
			HeadID:      headID,
			PaidOn:      paidOn,
			Amount:      approvedOf(req) - req.PaidAmount,
			// The displayed payee: a vendor invoice names its vendor by id and
			// leaves the vendor_payee column empty.
			VendorPayee: req.Vendor,
			InvoiceNo:   req.InvoiceNo,
		},
	}
	if req.ChargesRetired {
		charges, cerr := a.st.RetiredCharges(r.Context(), req.ID)
		if cerr != nil {
			a.respondStoreError(w, r, cerr)
			return
		}
		data.Bud.RetiredCharges = store.RetiredChargesText(charges)
	}
	data.AccountsReview.MayPayVerbal = a.mayPayVerbal(r) // offers "Paid earlier on verbal approval" (B4)
	if data.PayDeductions, err = a.pendingDeductionsView(r, req); err != nil {
		a.respondStoreError(w, r, err)
		return
	} else if data.PayDeductions != nil {
		data.Payment.Amount = data.PayDeductions.Net
	}
	if data.PayBank, err = a.payBankView(r, req); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if r.Method == http.MethodPost {
		data.PaymentAmount = r.FormValue("amount")
		data.Payment.Amount, _ = money.ParsePaise(data.PaymentAmount)
		data.Payment.PaidOn = r.FormValue("paid_on")
		data.Payment.PaymentMode = r.FormValue("payment_mode")
		data.Payment.ReferenceNo = r.FormValue("reference_no")
		data.Payment.Remarks = r.FormValue("remarks")
		if validDateInput(data.Payment.PaidOn) {
			data.Month = data.Payment.PaidOn[:7]
			data.Locked = a.st.IsLocked(r.Context(), data.Month)
		}
	}
	a.render(w, r, "payment_form", data)
}

// newFormToken returns a random 48-character hex token. A form carries it so
// that the same submission sent twice is recorded only once.
func newFormToken() (string, error) {
	var token [24]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(token[:]), nil
}

// paymentLockStatus returns the "month is locked" banner fragment for the
// ?paid_on= date; the payment form asks for it whenever the date changes. An
// empty or invalid date gets an empty banner. A failed lock read is an error,
// never reported as an open month.
func (a *App) paymentLockStatus(w http.ResponseWriter, r *http.Request) {
	paidOn := r.URL.Query().Get("paid_on")
	data := PageData{}
	if validDateInput(paidOn) {
		locked, err := a.st.MonthIsLocked(r.Context(), paidOn[:7])
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		data.Month, data.Locked = paidOn[:7], locked
	}
	a.renderPartial(w, r, "payment_lock_banner", data)
}

// paymentPickerOptions returns the picker's result list as a fragment, for
// the search box.
func (a *App) paymentPickerOptions(w http.ResponseWriter, r *http.Request) {
	data, err := a.pickerData(r)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.renderPartial(w, r, "payment_pick_options", data)
}

// settlementPreview shows the settlement confirmation: the amount being paid
// against what is still approved. It writes nothing (the payment is saved
// only by POST /payments). It checks the reader still holds the reservation,
// and shows the conflict page if not.
func (a *App) settlementPreview(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	id := pathID(r)
	req, ok := a.loadRequestByID(w, r, id)
	if !ok {
		return
	}
	if !heldByCaller(req, u.ID) {
		a.reservationConflict(w, r, req, nil)
		return
	}
	if activeHold(req) {
		a.renderRequestRefusal(w, r, req.ID, store.ErrPayHeld)
		return
	}
	if !a.auth.Can(u, "payment", "process") {
		a.renderRequestRefusal(w, r, req.ID, store.ErrPayNeedsProcess)
		return
	}
	paid, perr := money.ParsePaise(r.FormValue("amount"))
	if perr != nil {
		a.settlementError(w, r, id, store.PaymentInput{}, r.FormValue("amount"), "", "",
			fmt.Errorf("%w: enter a valid amount", store.ErrValidation))
		return
	}
	preview := newSettlementPreview(r, req, paid)
	if preview.Match {
		preview.Settlement = "settled"
	}
	a.renderSettlement(w, r, http.StatusOK, req, preview, "")
}

// newSettlementPreview compares what is still approved on req (the approved
// amount less what has already been paid) with the amount being paid now, and
// carries the entry form's fields along for the confirm step.
func newSettlementPreview(r *http.Request, req store.Request, paid int64) SettlementPreview {
	approved := approvedOf(req) - req.PaidAmount
	return SettlementPreview{Approved: approved, Paid: paid, Difference: approved - paid,
		Match: approved == paid, Fields: settlementFields(r)}
}

// settlementFields copies the entry form's non-empty fields so the
// confirmation can post them all at once. The file is not included: it stays
// in the live form (htmx), and the no-JavaScript page asks for it again.
func settlementFields(r *http.Request) map[string]string {
	out := map[string]string{}
	for _, k := range []string{"amount", "paid_on", "payment_mode", "reference_no", "invoice_no", "remarks", "vendor_payee", "head_id", "submission_key", "expected_paid", "bank_rev",
		"verbal_paid_earlier", "verbal_how", "verbal_on", "verbal_note"} {
		if v := r.FormValue(k); v != "" {
			out[k] = v
		}
	}
	return out
}

// renderSettlement shows the settlement sheet: as a fragment for htmx, or as a
// full page otherwise. Both use the same markup.
func (a *App) renderSettlement(w http.ResponseWriter, r *http.Request, status int, req store.Request, p SettlementPreview, errMsg string) {
	name := "settlement_confirm"
	if isFragmentRequest(r) {
		name = "settlement_sheet"
		p.Fragment = true
	}
	ded, err := a.settlementDeductions(r, req, &p)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	bank, vendor, err := a.settlementBankView(r, req)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.renderStatus(w, r, status, name, PageData{
		Title: "Confirm the payment", Request2: a.withHolderName(r, req), Settlement: p, Error: errMsg,
		ReserveMine: heldByCaller(req, auth.CurrentUser(r).ID), PayDeductions: ded,
		PayBank: bank, Vendor: vendor,
	})
}

// settlementError shows the confirmation sheet again with the error message
// and the figures that were typed. If the reader no longer holds the
// reservation it answers 409 saying the payment was not saved. Server faults
// get the error page instead.
func (a *App) settlementError(w http.ResponseWriter, r *http.Request, linkedID int64, in store.PaymentInput, rawAmount, settlement, partialReason string, cause error) {
	status, ok := userError(cause)
	if !ok {
		a.respondStoreError(w, r, cause)
		return
	}
	req, ok := a.loadRequestByID(w, r, linkedID)
	if !ok {
		return
	}
	// A reversal ends the reservation too, but says so in its own words.
	if !heldByCaller(req, auth.CurrentUser(r).ID) {
		status = http.StatusConflict
		if !errors.Is(cause, store.ErrPaymentReversedMeanwhile) {
			cause = fmt.Errorf("%w: this request is no longer reserved by you. Your payment was not saved", store.ErrForbidden)
		}
	}
	// An amount that does not parse counts as zero here; the form field still
	// shows exactly what was typed.
	paid, _ := money.ParsePaise(rawAmount)
	if in.Amount != 0 {
		paid = in.Amount
	}
	preview := newSettlementPreview(r, req, paid)
	preview.Settlement, preview.PartialReason = settlement, partialReason
	a.renderSettlement(w, r, status, req, preview, sentence(friendly(cause)))
}

// Partial review. When Accounts pays less than was approved, the request waits
// in partial_review for its approver. The approver either accepts the partial
// payment (the balance is written off) or raises a concern (the request stays
// open). Neither moves money, and the payment itself cannot be changed here.

// requestPartialReview shows the partial-review screen: the payment, its
// documents and one history that mixes the request's and the payment's audit
// with the conversation. A request not in partial_review is redirected to its
// own page.
func (a *App) requestPartialReview(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if req.Status != "partial_review" {
		http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
		return
	}
	data, err := a.partialReviewData(r, req)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.respondError(w, r, http.StatusNotFound,
				"No payment has been recorded against this request yet, so there is nothing to review.", err)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "partial_review", data)
}

// partialReviewData is the partial-review screen for req: the payment, its
// documents, the merged history and who raised an open concern (decidedBy). A request with no payment is
// store.ErrNotFound.
func (a *App) partialReviewData(r *http.Request, req store.Request) (PageData, error) {
	// A request sent back to its approver by a reversal (decision 2) may have
	// no live payment left; its screen then shows none rather than a 404.
	reopened, err := a.st.PartialReviewAfterReversal(r.Context(), req.ID)
	if err != nil {
		return PageData{}, err
	}
	pay, err := a.st.PaymentForRequest(r.Context(), req.ID)
	if errors.Is(err, store.ErrNotFound) && reopened {
		pay, err = store.Payment{}, nil
	}
	if err != nil {
		return PageData{}, err
	}
	comments, err := a.st.RequestComments(r.Context(), req.ID)
	if err != nil {
		return PageData{}, err
	}
	trail, err := a.mergedTrail(r, req.ID)
	if err != nil {
		return PageData{}, err
	}
	// The payment's summary is shown to a party to the request or a reader
	// who may open the payment; its documents (such as the bank advice) only
	// to the latter (R3-6).
	access := a.readablePayments(r, req, pay)
	var atts []store.Attachment
	if pay.ID != 0 && access.Open[pay.ID] {
		if atts, err = a.st.Attachments(r.Context(), pay.ID); err != nil {
			return PageData{}, err
		}
	}
	decided, err := a.decidedBy(r.Context(), req)
	if err != nil {
		return PageData{}, err
	}
	return PageData{
		ReopenedByReversal: reopened,
		DecidedBy:          decided,
		Title:              "Partial payment " + req.Number,
		Request2:           req,
		Payment:            pay,
		PaymentAccess:      access,
		Attachments:        atts,
		Trail:              partialTrail(trail, comments),
	}, nil
}

// partialDecision runs one of the approver's partial-review decisions. A
// validation refusal draws the partial-review screen again (400) with the
// decision's sheet, or its form, open, what was typed in field kept and the
// refusal as a sentence inside it (USR-02). A request that has left partial
// review meanwhile shows as it stands now (renderMovedOn). Any other refusal
// is the error page, as before.
func (a *App) partialDecision(w http.ResponseWriter, r *http.Request, sheet, field string, decide func(u store.User, id int64) error) bool {
	id := pathID(r)
	err := decide(auth.CurrentUser(r), id)
	if err == nil {
		return true
	}
	if !errors.Is(err, store.ErrValidation) {
		a.respondStoreError(w, r, err)
		return false
	}
	req, rerr := a.st.Request(r.Context(), id)
	if rerr != nil || !a.canSeeRequest(r, req) {
		a.respondStoreError(w, r, err)
		return false
	}
	if req.Status != "partial_review" {
		a.renderMovedOn(w, r, req, friendly(err))
		return false
	}
	data, derr := a.partialReviewData(r, req)
	if derr != nil {
		a.respondStoreError(w, r, derr)
		return false
	}
	data.DecisionSheet, data.DecisionText, data.DecisionOpen = sheet, r.FormValue(field), true
	data.DecisionError = sentence(friendly(err))
	a.renderStatus(w, r, http.StatusBadRequest, "partial_review", data)
	return false
}

// TrailLine is one line of the partial-review history, which mixes the
// request's audit, the payment's audit and the conversation in time order.
type TrailLine struct {
	Comment   bool // a comment someone wrote, rather than a recorded event
	Action    string
	ActorID   int64
	ActorName string
	Body      string
	CreatedAt time.Time
}

// partialTrail merges the audit entries with the comments, oldest first. The
// request's own "comment", "attach" and "concern" audit rows are dropped,
// because the conversation already shows them (store.RequestThread does the
// same).
func partialTrail(entries []store.AuditEntry, comments []store.RequestComment) []TrailLine {
	out := make([]TrailLine, 0, len(entries)+len(comments))
	for _, e := range entries {
		if e.EntityType == "payment_request" && (e.Action == "comment" || e.Action == "attach" || e.Action == "concern") {
			continue
		}
		var actorID int64
		if e.ActorID != nil {
			actorID = *e.ActorID
		}
		out = append(out, TrailLine{Action: trailAction(e), ActorID: actorID,
			ActorName: e.ActorName, Body: trailBody(e), CreatedAt: e.CreatedAt})
	}
	for _, c := range comments {
		out = append(out, TrailLine{Comment: true, ActorID: c.AuthorID,
			ActorName: c.AuthorName, Body: c.Body, CreatedAt: c.CreatedAt})
	}
	// A stable sort keeps same-second entries in merge order (audit rows are
	// already ordered by id).
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// requestAcceptPartial records the approver's decision on a partial payment.
// decision=continue keeps the request open for more payment (ContinuePartial):
// the requester and Accounts are told the balance is payable again (USR-10),
// and while Accounts review is on the Accounts Managers are told it is back
// with them. Otherwise the partial payment is accepted and the request closes
// as completed_partial (not completed, so the written-off balance stays
// visible), and the requester and accountant are notified. A refusal draws the
// partial-review screen again (partialDecision).
func (a *App) requestAcceptPartial(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if _, ok := a.loadRequestByID(w, r, id); !ok {
		return
	}
	if r.FormValue("decision") == "continue" {
		if !a.partialDecision(w, r, "continue-form", "note", func(u store.User, id int64) error {
			return a.st.ContinuePartial(r.Context(), u, id, r.FormValue("note"))
		}) {
			return
		}
		a.fireExcept(r, notify.EventBalancePayable, id, auth.CurrentUser(r).ID)
		a.fireAccountsReviewNeeded(r, id)
		http.Redirect(w, r, fmt.Sprintf("/requests/%d", id), http.StatusSeeOther)
		return
	}
	if !a.partialDecision(w, r, "close-sheet", "note", func(u store.User, id int64) error {
		return a.st.AcceptPartial(r.Context(), u, id, r.FormValue("note"))
	}) {
		return
	}
	a.fire(r, notify.EventPaymentPartialAccepted, id)
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", id), http.StatusSeeOther)
}

// requestCloseBalance closes a partly paid request whose balance will not be
// paid (ruling R3-3) and returns to its page. A refused reason draws the page
// again with the close sheet open and what was typed kept. The requester and
// the approver are told, except whichever of them closed it. The route needs
// only a session: the approver (approval:accept_partial) and Accounts
// (payment:settle) hold different grants, and the store checks which.
func (a *App) requestCloseBalance(w http.ResponseWriter, r *http.Request) {
	a.decideRequest(w, r, "", "/requests/{id}", store.Request.BalanceClosable, decisionSheet{"close-balance-sheet", "reason", "request_detail"},
		func(ctx context.Context, u store.User, id int64) error {
			if err := a.st.CloseBalance(ctx, u, id, r.FormValue("reason")); err != nil {
				return err
			}
			a.fireExcept(r, notify.EventBalanceClosed, id, u.ID)
			return nil
		})
}

// requestRaiseConcern adds the approver's concern about a partial payment to
// the conversation and notifies Accounts. The request stays in review; nothing
// is reversed. (The request's scope is checked by the POST middleware.) A
// refusal draws the partial-review screen again (partialDecision).
func (a *App) requestRaiseConcern(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if !a.partialDecision(w, r, "concern-sheet", "comment", func(u store.User, id int64) error {
		return a.st.RaiseConcern(r.Context(), u, id, r.FormValue("comment"))
	}) {
		return
	}
	a.fire(r, notify.EventPaymentPartialConcern, id)
	http.Redirect(w, r, fmt.Sprintf("/requests/%d/partial-review", id), http.StatusSeeOther)
}

// Giving up a reservation. One screen offers two actions: release the request
// back to the queue, or hand it to a named colleague. Both need a reason (the
// requester and approver are told why) and the same confirmation that no
// payment has been started. The server checks every field itself; the form
// only shows or hides them.

// reservationForm shows the release/reassign screen for a reserved request. The
// reader need not hold the reservation (the conflict page links here to ask
// for a reassignment), but must be able to do one of the two actions: release
// their own reservation, or reassign it (see mayHandOn; 403 otherwise). The route only
// requires a signed-in user, because it cannot demand "either permission".
func (a *App) reservationForm(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	a.renderReservationForm(w, r, req, http.StatusOK, "", "")
}

// renderReservationForm draws the reservation page for req with status. A
// refused release (errMsg) comes back here with the refusal as a sentence
// and the typed reason kept.
func (a *App) renderReservationForm(w http.ResponseWriter, r *http.Request, req store.Request, status int, errMsg, reason string) {
	u := auth.CurrentUser(r)
	if req.Status != "processing" || req.ProcessingBy == nil {
		a.respondError(w, r, http.StatusConflict, "This request is not reserved by anyone.", nil)
		return
	}
	mine := heldByCaller(req, u.ID)
	mayRelease := a.auth.Can(u, "reservation", "release")
	mayReassign := a.mayHandOn(u, req)
	if !(mine && mayRelease) && !mayReassign {
		a.respondError(w, r, http.StatusForbidden,
			"Only the person holding this reservation can release it.", nil)
		return
	}
	var users []store.User
	if mayReassign {
		all, uerr := a.st.ListUsers(r.Context())
		if uerr != nil {
			a.respondStoreError(w, r, uerr)
			return
		}
		users = a.reassignCandidates(all, req)
	}
	trail, terr := a.mergedTrail(r, req.ID)
	if terr != nil {
		a.respondStoreError(w, r, terr)
		return
	}
	// The title names what this reader can actually do.
	title := "Release reservation"
	if !mayRelease {
		title = "Reassign reservation"
	}
	a.renderStatus(w, r, status, "reservation_form", PageData{
		Title:        title,
		Request2:     a.withHolderName(r, req),
		Users:        users,
		Audit:        reservationTrail(trail),
		ReserveMine:  mine,
		Error:        errMsg,
		DecisionText: reason,
	})
}

// mayHandOn reports whether u may hand req's reservation to someone else:
// reservation:reassign for any reservation, or reservation:assign for work
// the Accounts Manager assigned (CR-03/05); never whoever raised or approved
// it (ruling R5-1). The store checks it again.
func (a *App) mayHandOn(u store.User, req store.Request) bool {
	return mayHandOnWith(a.auth.Permissions(u), u.ID, req)
}

// mayHandOnWith is mayHandOn for the reader viewerID holding perms, for a
// template that has the reader's permissions rather than the user (the
// waiting line's advice, waitingOn). nil perms may not.
func mayHandOnWith(perms store.PermissionSet, viewerID int64, req store.Request) bool {
	return perms != nil && !req.RaisedOrApprovedBy(viewerID) &&
		(perms.Can("reservation", "reassign") || (req.AssignedBy != nil && perms.Can("reservation", "assign")))
}

// reassignCandidates lists who req's reservation may be handed to: active
// users, other than the current holder, who can work it from the Accounts
// queue. The store refuses inactive users and the current holder too. The
// reader is not excluded, so an administrator may take over someone else's
// reservation. Handing it to someone without payment:process, or who cannot
// see the request, would leave the request stuck, since it would never reach
// their queue. Whoever raised or approved it is left out as well (ruling
// R3-5): the store refuses to hand it to them.
func (a *App) reassignCandidates(users []store.User, req store.Request) []store.User {
	out := make([]store.User, 0, len(users))
	for _, u := range users {
		if u.ID == *req.ProcessingBy || !canWorkTheQueue(a.auth, u, req) {
			continue
		}
		out = append(out, u)
	}
	return out
}

// canWorkTheQueue reports whether u is active and may be given the payment of
// req (store.CanPayRequest, rulings R2-2 and R3-5): payment:process, the
// permission needed to open the Accounts queue, a request scope that reaches
// req, and not its requester or approver. The reassign picker and the
// Accounts review assignee list both ask it.
func canWorkTheQueue(am *auth.Manager, u store.User, req store.Request) bool {
	return u.Active && store.CanPayRequest(am.Permissions(u), u.ID, req)
}

// reservationTrail keeps only the reserve, release and reassign entries. It
// filters here, not in the template, so an empty result shows the template's
// "No reservation history yet." ({{range}}…{{else}} needs an empty slice).
func reservationTrail(entries []store.AuditEntry) []store.AuditEntry {
	out := make([]store.AuditEntry, 0, len(entries))
	for _, e := range entries {
		switch e.Action {
		case "process", "release", "reassign":
			out = append(out, e)
		}
	}
	return out
}

// requestRelease puts a reserved request back in the open queue, or work the
// Accounts Manager assigned back in Accounts review, and notifies the
// requester and approver, whose notice says which ({{after_release}}), and,
// when it went back to Accounts review, the Accounts Managers. The
// store requires a reason and the confirmation. Releasing someone else's
// reservation needs reservation:reassign.
//
// A verbal reservation goes back to awaiting approval instead (CR-01). The
// release notice has no words for that, so nothing is sent for it.
func (a *App) requestRelease(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	backToPending, err := a.st.ReleaseRequest(r.Context(), u, req.ID, r.FormValue("reason"),
		r.FormValue("confirm") == "on", a.auth.Can(u, "reservation", "reassign"))
	if errors.Is(err, store.ErrReleaseOwn) {
		// Whoever raised or approved it reads why on the request (R5-1).
		a.renderRequestRefusal(w, r, req.ID, err)
		return
	}
	if errors.Is(err, store.ErrValidation) {
		// A missing reason or confirmation redraws the form with what was
		// typed, rather than a bare error page (V-pay-21).
		a.renderReservationForm(w, r, req, http.StatusBadRequest, sentence(friendly(err)), r.FormValue("reason"))
		return
	}
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if !backToPending {
		// Work the Accounts Manager assigned goes back to Accounts review, so
		// the Accounts Managers are told it needs review again (r2b-L04), as
		// when it was approved into review.
		events := []string{notify.EventReservationReleased}
		if now, err := a.st.Request(r.Context(), req.ID); err == nil && now.Status == "accounts_review" {
			events = append(events, notify.EventAccountsReviewNeeded)
		}
		a.fireAction(r, req.ID, u.ID, events...) // never the releaser, about their own release
	} else {
		a.retireNotices(r, req.ID, false) // nothing is sent, but the holder's notices end
	}
	http.Redirect(w, r, "/accounts-queue", http.StatusSeeOther)
}

// requestReassign hands the reservation to another person who can work the
// Accounts queue, and notifies the new holder, the previous holder, the
// requester and the approver (fireReservationReassigned). It
// requires a target and the "no payment initiated" confirmation (checked here,
// as the store's ReassignReservation does not take it).
func (a *App) requestReassign(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	if req.RaisedOrApprovedBy(u.ID) {
		a.renderRequestRefusal(w, r, req.ID, store.ErrReassignOwn)
		return
	}
	if !a.mayHandOn(u, req) {
		a.respondError(w, r, http.StatusForbidden, "Reassigning this reservation needs the reassign permission.", nil)
		return
	}
	to := parseID(r.FormValue("to_user_id"))
	if to == 0 {
		a.respondError(w, r, http.StatusBadRequest, "Choose who should take this reservation.", nil)
		return
	}
	if r.FormValue("confirm") != "on" {
		a.respondError(w, r, http.StatusBadRequest, "Confirm that no payment has been initiated.", nil)
		return
	}
	target, terr := a.st.UserByID(r.Context(), to)
	if terr != nil {
		a.respondStoreError(w, r, terr)
		return
	}
	// Someone who cannot open the queue at all is refused here; someone who can
	// but cannot see this request is refused by the store, which says so.
	if !target.Active || !a.auth.Can(target, "payment", "process") {
		a.respondError(w, r, http.StatusBadRequest, "That person cannot work the Accounts queue.", nil)
		return
	}
	if err := a.st.ReassignReservation(r.Context(), u, req.ID, to, r.FormValue("reason"),
		a.auth.Can(u, "reservation", "reassign"), a.auth.Can(u, "reservation", "assign")); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.fireReservationReassigned(r, req.ID, req.ProcessingBy, u.ID)
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
}

// Holds and stale reservations. A hold pauses payment of a request until the
// requester answers Accounts' question (in the request's comments, or by
// adding a document). The status stays as it was (approved, in Accounts
// review, or assigned for payment); the on-hold flag is what keeps it from
// being taken, approved for payment or paid.

// mayHold reports whether the reader may put req on hold: payment:hold and
// store.MayHold (ruling R3-10). The request page's button and sheet follow it.
func (a *App) mayHold(r *http.Request, req store.Request) bool {
	u := auth.CurrentUser(r)
	ps := a.auth.Permissions(u)
	return ps.Can("payment", "hold") && store.MayHold(ps, u.ID, req, a.reviewEnabled(r))
}

// mayUnhold reports whether the reader may lift req's hold: payment:hold and
// store.MayUnhold, the same people as may place one. The "Release hold"
// button follows it.
func (a *App) mayUnhold(r *http.Request, req store.Request) bool {
	u := auth.CurrentUser(r)
	ps := a.auth.Permissions(u)
	return ps.Can("payment", "hold") && store.MayUnhold(ps, u.ID, req)
}

// mayCloseBalance reports whether the reader may close req's unpaid balance
// (ruling R3-3): it is closable and they are its approver or in Accounts, and
// they did not handle its money (R4-1, R5-1). A failed read withholds the
// control.
func (a *App) mayCloseBalance(r *http.Request, req store.Request) bool {
	u := auth.CurrentUser(r)
	if !req.BalanceClosable() {
		return false
	}
	handlers, err := a.st.PaymentHandlers(r.Context(), req)
	return err == nil && store.MayCloseBalance(a.auth.Permissions(u), u.ID, req, handlers[u.ID])
}

// requestHold puts a request on hold with a reason (the store requires one)
// and notifies the requester. Whoever raised or approved it is told why not
// on the request's page, as requestUnhold does (ruling R5-1).
func (a *App) requestHold(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if err := a.st.HoldRequest(r.Context(), auth.CurrentUser(r), req.ID, r.FormValue("reason")); err != nil {
		a.refuseHold(w, r, req.ID, err, true)
		return
	}
	a.fire(r, notify.EventRequestOnHold, req.ID)
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
}

// requestUnhold lifts a hold, putting the request back in the payable queue,
// and notifies the requester. No reason is needed. Whoever raised or
// approved it is told why not on the request's page (ruling R5-1).
func (a *App) requestUnhold(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if err := a.st.UnholdRequest(r.Context(), auth.CurrentUser(r), req.ID); err != nil {
		a.refuseHold(w, r, req.ID, err, false)
		return
	}
	a.fire(r, notify.EventRequestUnheld, req.ID)
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
}

// refuseHold answers a hold (placing) or an unhold the store refused, on the
// request's own page rather than a bare error page (br2-B04, br3-B01):
//   - a hold or unhold a holder of payment:hold sent from a stale tab, after
//     the request already went on (or off) hold, goes to the request with a
//     notice that nothing changed (holdNotice);
//   - a hold reason to correct reopens the hold sheet with what was typed and
//     the refusal under it;
//   - any other refusal is said as a sentence above the request as it stands,
//     with the store's status.
//
// An error that is not a refusal keeps its error page.
func (a *App) refuseHold(w http.ResponseWriter, r *http.Request, id int64, err error, placing bool) {
	if !errors.Is(err, store.ErrValidation) && !errors.Is(err, store.ErrForbidden) {
		a.respondStoreError(w, r, err)
		return
	}
	now, rerr := a.st.Request(r.Context(), id)
	if rerr != nil {
		a.respondStoreError(w, r, rerr)
		return
	}
	if errors.Is(err, store.ErrForbidden) && now.OnHold == placing && a.auth.Can(auth.CurrentUser(r), "payment", "hold") {
		state := "held"
		if !placing {
			state = "unheld"
		}
		http.Redirect(w, r, fmt.Sprintf("/requests/%d?already=%s", id, state), http.StatusSeeOther)
		return
	}
	data, derr := a.requestDetailData(r, now, now.Number)
	if derr != nil {
		a.respondStoreError(w, r, derr)
		return
	}
	if placing && errors.Is(err, store.ErrValidation) && data.MayHold {
		data.DecisionSheet, data.DecisionText, data.DecisionOpen = "hold-sheet", r.FormValue("reason"), true
		data.DecisionError = sentence(friendly(err))
	} else {
		data.Error = sentence(friendly(err))
	}
	a.renderStatus(w, r, storeErrorStatus(err), "request_detail", data)
}

// holdNotice is the request page's notice after refuseHold sent a stale hold
// or unhold there (?already=held or unheld). It is said only while the
// request is still in that state, so it never contradicts the page.
func holdNotice(already string, req store.Request) string {
	switch {
	case already == "held" && req.OnHold:
		return "This request is already on hold, so nothing was changed."
	case already == "unheld" && !req.OnHold:
		return "This request is already off hold, so nothing was changed."
	}
	return ""
}

// requestStale is the "reserved too long" screen for a reservation open past
// the configured threshold. It only explains the options; nothing is released
// automatically, since the payment may already be in progress at the bank.
// A request that is not reserved answers 409.
func (a *App) requestStale(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if req.Status != "processing" || req.ProcessingBy == nil {
		a.respondError(w, r, http.StatusConflict, "This request is not reserved by anyone.", nil)
		return
	}
	trail, terr := a.mergedTrail(r, req.ID)
	if terr != nil {
		a.respondStoreError(w, r, terr)
		return
	}
	// The banner quotes the configured staleness threshold.
	thresholds, therr := a.st.ReminderThresholds(r.Context())
	if therr != nil {
		a.respondStoreError(w, r, therr)
		return
	}
	a.render(w, r, "reservation_stale", PageData{
		Title:       "Reserved too long",
		Request2:    a.withHolderName(r, req),
		Audit:       trail,
		Reminders:   thresholds,
		ReserveMine: heldByCaller(req, auth.CurrentUser(r).ID),
	})
}

// mergedTrail returns the audit history of a request and of every payment
// recorded against it that the reader may open (canReadPayment, ruling R3-6),
// oldest first (ties broken by id).
func (a *App) mergedTrail(r *http.Request, requestID int64) ([]store.AuditEntry, error) {
	entries, err := a.st.RequestTrail(r.Context(), requestID, 200)
	if err != nil {
		return nil, err
	}
	payments, err := a.st.RequestPayments(r.Context(), requestID)
	if err != nil {
		return nil, err
	}
	for _, payment := range payments {
		if !a.canReadPayment(r, payment) {
			continue
		}
		pay, perr := a.st.Audit(r.Context(), "payment", payment.ID, 200)
		if perr != nil {
			return nil, perr
		}
		entries = append(entries, pay...)
	}

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].CreatedAt.Equal(entries[j].CreatedAt) {
			return entries[i].ID < entries[j].ID
		}
		return entries[i].CreatedAt.Before(entries[j].CreatedAt)
	})
	return entries, nil
}
