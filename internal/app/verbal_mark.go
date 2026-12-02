package app

// The requester's "Mark as urgent" window (CR-01 B1): it makes a pending
// request urgent and can record the approver's verbal approval, so Accounts
// may pay before the approval is in the app. The store enforces every rule;
// this file only offers the window and reflects the store's answer.

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// markUrgentSheet is what the Mark as urgent window shows: the values in its
// fields, the day bounds for the date, and a refusal to show on reopening.
type markUrgentSheet struct {
	Open           bool   // render already open (GET /mark-urgent, or a refused POST)
	Error          string // the store's refusal, in plain words
	ReasonError    bool   // the refusal is the missing reason
	ReasonRequired bool   // the urgency policy is "reason"
	AlreadyUrgent  bool
	Since          string // the day the request was submitted, "17 Nov"
	Reason         string
	Verbal         bool
	How, On, Note  string
	Today, MinDay  string // YYYY-MM-DD bounds for the date field
	Hows           []markUrgentHow
	// Barred is the sentence saying no verbal approval may be recorded on
	// this request: one was disputed, or its approver may no longer approve
	// it (store.Request.VerbalPayBlock); the window then only marks it urgent.
	Barred string
}

// markUrgentHow is one option of the "How" select.
type markUrgentHow struct{ Value, Label string }

// markUrgentSheetFor returns the window for req as the reader may use it, or
// nil when they may not: they must have raised it, hold request:edit, the
// request must be pending and the urgency policy not "disabled". The store
// checks the same rules again.
func (a *App) markUrgentSheetFor(r *http.Request, req store.Request) (*markUrgentSheet, error) {
	u := auth.CurrentUser(r)
	if req.RequesterID != u.ID || req.Status != "pending" || !a.auth.Can(u, "request", "edit") {
		return nil, nil
	}
	mode, err := a.st.UrgencyMode(r.Context())
	if err != nil {
		return nil, err
	}
	if mode == "disabled" {
		return nil, nil
	}
	// After a dispute or a lapse only the urgency itself is left to set
	// (a-L02, user decision 2).
	if req.VerbalClosed() && req.Urgent {
		return nil, nil
	}
	sheet := &markUrgentSheet{
		ReasonRequired: mode != "free",
		AlreadyUrgent:  req.Urgent,
		Reason:         req.UrgencyReason,
		How:            req.VerbalHow,
		On:             req.VerbalOn,
		Note:           req.VerbalNote,
		Today:          time.Now().Format("2006-01-02"),
	}
	if req.VerbalClosed() || req.ApproverCannotAct {
		sheet.Barred = req.VerbalPayBlock()
	}
	if req.SubmittedAt != nil {
		local := req.SubmittedAt.In(time.Local)
		sheet.Since, sheet.MinDay = local.Format("2 Jan"), local.Format("2006-01-02")
	}
	if sheet.On == "" {
		sheet.On = sheet.Today
	}
	for _, how := range store.VerbalHows {
		sheet.Hows = append(sheet.Hows, markUrgentHow{Value: how, Label: verbalHowTexts[how]})
	}
	return sheet, nil
}

// requestMarkUrgentForm is GET /requests/{id}/mark-urgent: the request page
// with the window open, for a link followed without JavaScript.
func (a *App) requestMarkUrgentForm(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadMarkUrgentRequest(w, r)
	if !ok {
		return
	}
	a.renderMarkUrgent(w, r, req, http.StatusOK, func(*markUrgentSheet) {})
}

// requestMarkUrgent is POST /requests/{id}/mark-urgent. On success it tells
// the approver and Accounts about a verbal approval, or, without one, tells
// the approver the request has just become urgent. A refusal reopens the
// window with the message and what was typed.
func (a *App) requestMarkUrgent(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadMarkUrgentRequest(w, r)
	if !ok {
		return
	}
	reason := r.FormValue("urgency_reason")
	var v *store.VerbalApproval
	if r.FormValue("verbal") == "on" {
		v = &store.VerbalApproval{How: r.FormValue("verbal_how"), On: r.FormValue("verbal_on"), Note: r.FormValue("verbal_note")}
	}
	wasUrgent, err := a.st.MarkUrgent(r.Context(), auth.CurrentUser(r), req.ID, reason, v, a.auth.Can(auth.CurrentUser(r), "request", "edit"))
	if err != nil {
		if !errors.Is(err, store.ErrValidation) {
			a.respondStoreError(w, r, err)
			return
		}
		// Re-read, so a request that left pending meanwhile is not offered again.
		if req, ok = a.loadMarkUrgentRequest(w, r); !ok {
			return
		}
		a.renderMarkUrgent(w, r, req, http.StatusBadRequest, func(sheet *markUrgentSheet) {
			sheet.Error = sentence(friendly(err)) // V-req-28
			sheet.ReasonError = errors.Is(err, store.ErrUrgencyReasonRequired)
			sheet.Reason, sheet.Verbal = reason, v != nil
			sheet.How, sheet.On, sheet.Note = r.FormValue("verbal_how"), r.FormValue("verbal_on"), r.FormValue("verbal_note")
		})
		return
	}
	switch {
	case v != nil:
		a.fire(r, notify.EventRequestVerbalApproval, req.ID)
	case !wasUrgent:
		a.fire(r, notify.EventRequestUrgent, req.ID)
	}
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
}

// loadMarkUrgentRequest loads the request in the URL for the window: 404 when
// the reader cannot see it, 403 unless they raised it, 400 unless it is still
// awaiting approval.
func (a *App) loadMarkUrgentRequest(w http.ResponseWriter, r *http.Request) (store.Request, bool) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return store.Request{}, false
	}
	if req.RequesterID != auth.CurrentUser(r).ID {
		a.respondError(w, r, http.StatusForbidden, "Only the person who raised a request may mark it urgent.", nil)
		return store.Request{}, false
	}
	if req.Status != "pending" {
		a.respondError(w, r, http.StatusBadRequest,
			"Only a request awaiting approval can be marked urgent. "+reqStatusExplain(req.Status), nil)
		return store.Request{}, false
	}
	return req, true
}

// renderMarkUrgent renders the request page with the window open, after fill
// has adjusted it. A switched-off urgency policy has no window to open.
func (a *App) renderMarkUrgent(w http.ResponseWriter, r *http.Request, req store.Request, status int, fill func(*markUrgentSheet)) {
	data, err := a.requestDetailData(r, req, req.Number)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if data.MarkUrgent == nil {
		msg := "Urgent requests are switched off."
		// Already urgent after a dispute or a lapse: there is no window,
		// and the sentence says why no verbal approval can be recorded.
		if block := req.VerbalPayBlock(); req.VerbalClosed() && req.Urgent && block != "" && !req.UrgencyOff {
			msg = block
		}
		a.respondError(w, r, http.StatusBadRequest, msg, nil)
		return
	}
	data.MarkUrgent.Open = true
	fill(data.MarkUrgent)
	a.renderStatus(w, r, status, "request_detail", data)
}

// Selected reports whether how is the chosen option of the "How" select;
// with none chosen yet it is the first, a phone call.
func (s *markUrgentSheet) Selected(how string) bool {
	if s.How == "" {
		return how == store.VerbalHows[0]
	}
	return s.How == how
}
