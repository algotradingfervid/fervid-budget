package app

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// The recoverables register: a dashboard of what is outstanding, the full list
// behind it, a CSV export and one detail screen per recoverable.
//
// A recoverable is money paid out that is expected back (a deposit, a
// guarantee, an employee advance). Every read is limited to the requests the
// reader's data scope covers. Ageing ("25 days overdue") is computed by the
// store from an explicit AsOf date; time.Now() is taken here, in the handlers,
// so tests can fix the clock.

// recoverablesDashboard shows totals and ageing of money still to come back,
// with roll-ups by category and by counterparty. The totals cover only the
// requests in the reader's scope.
func (a *App) recoverablesDashboard(w http.ResponseWriter, r *http.Request) {
	asOf := time.Now()
	viewer := a.recoverableViewer(r)
	sum, err := a.st.RecoverableDashboard(r.Context(), asOf, viewer)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	// Each category row links to the list filtered by ?category={id}. The
	// roll-up only carries the category name, so names are mapped to ids here;
	// "Uncategorised" matches no category and gets no link.
	cats, err := a.st.ListRecoverableCategories(r.Context(), false)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	ids := make(map[string]int64, len(cats))
	for _, c := range cats {
		ids[c.Name] = c.ID
	}
	a.render(w, r, "recoverables_dashboard", PageData{
		Title: "Recoverable payments", RecMetrics: sum.Metrics, ByCategory: sum.ByCategory, ByCounterparty: sum.ByCounterparty,
		CategoryIDs: ids,
	})
}

// recoverableAgeingLabels are the list's ageing filters, by the names its
// Ageing select shows. They are also the allow-list recoverableListOptions
// applies.
var recoverableAgeingLabels = map[string]string{
	"outstanding": "Outstanding", "overdue": "Overdue", "due30": "Due in 30 days",
	"later": "Due later", "unpaid": "Not yet paid", "recovered": "Reconciled",
}

// recoverableListOptions reads the list filters from the URL, for both the list
// screen and its CSV export, so the file always matches the screen. Unknown
// ageing or order values are ignored. With no from/to range the list shows
// every live recoverable, including approved ones not yet paid.
func (a *App) recoverableListOptions(r *http.Request) store.RecoverableReportOptions {
	q := r.URL.Query()
	ageing := q.Get("ageing")
	if _, ok := recoverableAgeingLabels[ageing]; !ok { // allow-list; anything else means "all"
		ageing = ""
	}
	order := q.Get("order")
	switch order {
	case "amount", "paid_on", "number":
	default:
		order = ""
	}
	return store.RecoverableReportOptions{
		From:         q.Get("from"),
		To:           q.Get("to"),
		CategoryID:   parseID(q.Get("category")),
		Counterparty: q.Get("counterparty"),
		Query:        q.Get("q"),
		Ageing:       ageing,
		Order:        order,
		AsOf:         time.Now(),
		Viewer:       a.recoverableViewer(r),
	}
}

// recoverableViewer returns who is reading, so every recoverables query only
// returns rows that person could also open on /requests/{id}. The scope is
// applied inside the SQL (store's recoverableScope), which keeps the summary
// totals correct and any LIMIT on the query accurate.
func (a *App) recoverableViewer(r *http.Request) store.RecoverableViewer {
	u := auth.CurrentUser(r)
	return store.RecoverableViewer{Scope: a.auth.Scope(u, "request"), ViewerID: u.ID}
}

// recoverablePageSize is how many rows one /recoverables/list page shows.
const recoverablePageSize = 100

// recoverablesList shows one page of the recoverables list with its filters,
// and the count and outstanding total of every row the filters match.
func (a *App) recoverablesList(w http.ResponseWriter, r *http.Request) {
	opts := a.recoverableListOptions(r)
	opts.Limit, opts.Offset = recoverablePageSize, int(parseID(r.URL.Query().Get("offset")))
	page, err := a.st.RecoverableReportPage(r.Context(), opts)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	cats, err := a.st.ListRecoverableCategories(r.Context(), false)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.render(w, r, "recoverables_list", PageData{
		Title: "All recoverables", Recoverables: page.Rows, RecoverablePage: page,
		Categories: cats, CategoryID: opts.CategoryID, Ageing: opts.Ageing,
		From: opts.From, To: opts.To, Query: opts.Query, RecoveryCounterparty: opts.Counterparty, RecoveryOrder: opts.Order,
	})
}

// exportRecoverable downloads the filtered recoverables list as
// recoverables.csv. The export is audited.
func (a *App) exportRecoverable(w http.ResponseWriter, r *http.Request) {
	opts := a.recoverableListOptions(r)
	rows, err := a.st.RecoverableReport(r.Context(), opts)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	u := auth.CurrentUser(r)
	scope, err := a.recoverableExportScope(r, opts)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "export",
		EntityType: "recoverable_report", Summary: "Exported recoverable payments · " + scope})
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{csvText(row.Number), csvText(row.Category), csvText(row.Counterparty), csvText(row.Project), csvAmount(row.Amount), csvAmount(row.PaidAmount), csvAmount(row.RecoveredAmount),
			row.PaidOn, row.ExpectedReturnDate, row.AgeingLabel, csvText(heldStatusText(row.Status, row.OnHold)), csvText(row.Requester), csvText(row.RepaymentNotes)})
	}
	a.sendCSV(w, r, "recoverables.csv",
		[]string{"Number", "Category", "Counterparty", "Project", "Outstanding", "Paid out", "Recovered or reconciled", "Paid On", "Expected Return", "Ageing", "Status", "Requester", "Repayment Notes"}, cells)
}

// recoverableExportScope names, for the export's audit row, every filter the
// store applied for opts, as it applied it (INT-06): the payment-month range
// after its validation and swap, the category, the trimmed counterparty, the
// allow-listed ageing and the trimmed search. Raw parameters the store ignored
// are left out. With no filter it is "all live recoverables".
func (a *App) recoverableExportScope(r *http.Request, opts store.RecoverableReportOptions) (string, error) {
	var parts []string
	if from, to, ok := opts.PaidMonthRange(); ok {
		parts = append(parts, from+" to "+to)
	}
	if opts.CategoryID > 0 {
		name := fmt.Sprintf("#%d", opts.CategoryID)
		cats, err := a.st.ListRecoverableCategories(r.Context(), false)
		if err != nil {
			return "", err
		}
		for _, c := range cats {
			if c.ID == opts.CategoryID {
				name = c.Name
			}
		}
		parts = append(parts, "category "+name)
	}
	if cp := strings.TrimSpace(opts.Counterparty); cp != "" {
		parts = append(parts, "counterparty "+cp)
	}
	if label, ok := recoverableAgeingLabels[opts.Ageing]; ok {
		parts = append(parts, "ageing "+label)
	}
	if q := strings.TrimSpace(opts.Query); q != "" {
		parts = append(parts, fmt.Sprintf("search %q", q))
	}
	if len(parts) == 0 {
		return "all live recoverables", nil
	}
	return strings.Join(parts, " · "), nil
}

// recoverableDetail shows one recoverable.
func (a *App) recoverableDetail(w http.ResponseWriter, r *http.Request) {
	a.renderRecoverableDetail(w, r, store.RecoveryInput{}, "", http.StatusOK)
}

// recordRecovery records money coming back (or otherwise reconciled) against a
// recoverable. The form carries the outstanding balance it showed, so a save
// after the balance changed is refused (ruling R5-2). A refused entry shows
// the detail page again with the message and status 422; success returns to
// the history section with a notice.
func (a *App) recordRecovery(w http.ResponseWriter, r *http.Request) {
	in := store.RecoveryInput{Kind: r.FormValue("kind"), AmountText: r.FormValue("amount"), OccurredOn: r.FormValue("occurred_on"), Reference: r.FormValue("reference"), Note: r.FormValue("note"), Token: r.FormValue("token")}
	id := pathID(r)
	amount, err := money.ParsePaise(in.AmountText)
	if err != nil {
		err = fmt.Errorf("%w: enter a positive recovery amount with up to two decimal places", store.ErrValidation)
	}
	if raw := r.FormValue("expected_outstanding"); raw != "" {
		value, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil && err == nil {
			err = fmt.Errorf("%w: the form has expired; reload and try again", store.ErrValidation)
		}
		in.ExpectedOutstanding = &value
	}
	if err == nil {
		in.Amount = amount
		_, err = a.st.RecordRecovery(r.Context(), auth.CurrentUser(r), id, in)
	}
	switch {
	case errors.Is(err, store.ErrValidation):
		message := strings.TrimPrefix(err.Error(), store.ErrValidation.Error()+": ")
		a.renderRecoverableDetail(w, r, in, message, http.StatusUnprocessableEntity)
	case err != nil:
		a.respondStoreError(w, r, err)
	default:
		http.Redirect(w, r, fmt.Sprintf("/recoverables/%d?saved=1#recovery-history", id), http.StatusSeeOther)
	}
}

// renderRecoverableDetail draws one recoverable: its register row, payment,
// history, recoveries so far and the "record a recovery" form (pre-filled with
// input and showing recoveryError, if any). Requests outside the reader's
// scope, and requests that are not recoverable, answer 404.
func (a *App) renderRecoverableDetail(w http.ResponseWriter, r *http.Request, input store.RecoveryInput, recoveryError string, status int) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	if req.Treatment != "recoverable" {
		a.respondError(w, r, http.StatusNotFound, "The requested record was not found.", nil)
		return
	}
	// The list's own query, for this one request, so the ageing here matches
	// the list.
	rows, err := a.st.RecoverableReport(r.Context(), store.RecoverableReportOptions{
		RequestID: req.ID, AsOf: time.Now(), Viewer: a.recoverableViewer(r)})
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	var row store.RecoverableRow
	if len(rows) == 1 {
		row = rows[0]
	}
	pay, payErr := a.st.PaymentForRequest(r.Context(), req.ID)
	if payErr != nil && !errors.Is(payErr, store.ErrNotFound) {
		a.respondStoreError(w, r, payErr)
		return
	}
	// The same history thread as the request page.
	thread, err := a.requestThread(r.Context(), req.ID)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	events, err := a.st.RecoveryEvents(r.Context(), u, req.ID)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if input.Token == "" {
		token, err := newFormToken()
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		input.Token = token
	}
	if input.OccurredOn == "" {
		input.OccurredOn = time.Now().Format(time.DateOnly)
	}
	canRecord := a.auth.Can(u, "payment", "create") && row.Amount > 0 && req.RequesterID != u.ID
	// Whoever handled the money may not adjust the balance (ruling R5-1).
	canAdjust := false
	if canRecord {
		handlers, err := a.st.PaymentHandlers(r.Context(), req)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		canAdjust = !handlers[u.ID]
	}
	notice := ""
	if r.URL.Query().Get("saved") == "1" {
		notice = "Recovery recorded. The outstanding balance and dated history have been updated."
	}
	a.renderStatus(w, r, status, "recoverable_detail", PageData{
		RecoveryEvents: events, RecoveryInput: input, RecoveryError: recoveryError, CanRecordRecovery: canRecord, CanAdjustRecovery: canAdjust, Notice: notice,
		Title: "Recoverable " + req.Number, Request2: req, Recoverable: row,
		RecPayment: pay, HasPayment: payErr == nil, PaymentAccess: a.readablePayments(r, req, pay), Thread: thread,
	})
}
