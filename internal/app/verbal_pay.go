package app

// Paying an urgent request on the approver's verbal approval (CR-01 B3, B4):
// the confirm window opened from the queue's "Urgent · verbal approval" tab,
// and the "Paid earlier on verbal approval" fields of the payment entry.

import (
	"errors"
	"fmt"
	"net/http"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// payVerbalForm shows the confirm window (GET /requests/{id}/pay-verbal):
// the recorded verbal approval and the required tick, or the how/date/note
// fields when the requester recorded none.
func (a *App) payVerbalForm(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok || a.verbalIsReviewed(w, r, req) {
		return
	}
	a.renderPayVerbal(w, r, http.StatusOK, req, store.VerbalApproval{}, "")
}

// payVerbal takes the request to pay on the verbal approval (POST
// /requests/{id}/pay-verbal) and opens the payment entry for it, as taking an
// approved request from the queue does. The approver is told the approval
// still has to be recorded in the app.
func (a *App) payVerbal(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok || a.verbalIsReviewed(w, r, req) {
		return
	}
	u := auth.CurrentUser(r)
	typed := store.VerbalApproval{How: r.FormValue("verbal_how"), On: r.FormValue("verbal_on"), Note: r.FormValue("verbal_note")}
	var v *store.VerbalApproval
	if typed != (store.VerbalApproval{}) {
		v = &typed
	}
	err := a.st.PayOnVerbalApproval(r.Context(), u, req.ID, r.FormValue("checked") == "on", v, r.FormValue("revision"), a.auth.Can(u, "payment", "pay_verbal"))
	if err != nil {
		status, ok := userError(err)
		if !ok {
			a.respondStoreError(w, r, err)
			return
		}
		// Shown again as the request is now, with that revision: after a
		// refused stale confirm the window shows the new amount and payee.
		fresh, ferr := a.st.Request(r.Context(), req.ID)
		if ferr != nil {
			a.respondStoreError(w, r, ferr)
			return
		}
		a.renderPayVerbal(w, r, status, fresh, typed, friendly(err))
		return
	}
	a.fire(r, notify.EventApprovalToRecord, req.ID)
	http.Redirect(w, r, fmt.Sprintf("/payments/new?request=%d", req.ID), http.StatusSeeOther)
}

// verbalIsReviewed sends the reader on while Accounts review is on, and
// reports whether it did. An Accounts Manager goes to the request's Accounts
// review page: there they take the verbal pay-out together with its
// deductions and assignee (spec §7.4), so this window would skip both. That
// page needs a recorded verbal approval, so without one they go back to the
// verbal tab with the reason; anyone else, who may not pay on a verbal
// approval while review is on, goes to a queue tab they can use (R3-16).
func (a *App) verbalIsReviewed(w http.ResponseWriter, r *http.Request, req store.Request) bool {
	// A dispute or urgency switched off stops everyone: the window says
	// why, and the store refuses a confirm (a-L02, d-L06).
	if !a.reviewEnabled(r) || req.VerbalPayBlock() != "" {
		return false
	}
	to := fmt.Sprintf("/requests/%d/accounts-review", req.ID)
	switch {
	case !a.mayPayVerbal(r):
		to = "/accounts-queue?verbal=unavailable"
	case req.Status == "pending" && req.Urgent && req.VerbalOn == "":
		to = fmt.Sprintf("/accounts-queue?tab=verbal&verbal=unrecorded&request=%d", req.ID)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
	return true
}

// mayPayVerbal reports whether the reader may pay on a verbal approval now
// (store.MayPayVerbal, the one rule). The store checks it again when they
// pay.
func (a *App) mayPayVerbal(r *http.Request) bool {
	return store.MayPayVerbal(a.auth.Permissions(auth.CurrentUser(r)), a.reviewEnabled(r))
}

// verbalRefusal is the sentence the payment queue shows a reader sent there
// from the verbal tab or the pay-verbal window (see verbalIsReviewed), or ""
// when the reason no longer holds: a stale or hand-typed address shows no
// banner.
func (a *App) verbalRefusal(r *http.Request) string {
	switch r.URL.Query().Get("verbal") {
	case "unavailable":
		if a.mayPayVerbal(r) {
			return ""
		}
		if !a.auth.Can(auth.CurrentUser(r), "payment", "pay_verbal") {
			return "You do not have permission to pay on a verbal approval, so the queue opened on another tab."
		}
		return "While Accounts review is on, only an Accounts Manager pays on a verbal approval, so the queue opened on another tab."
	case "unrecorded":
		req, err := a.st.Request(r.Context(), parseID(r.URL.Query().Get("request")))
		if err != nil || !a.canSeeRequest(r, req) || !a.reviewEnabled(r) ||
			req.Status != "pending" || !req.Urgent || req.VerbalOn != "" {
			return ""
		}
		return req.Number + " has no verbal approval recorded yet. " + req.RequesterName + " must record it before it can be paid while Accounts review is on."
	}
	return ""
}

// verbalPayerRefusalText is store.VerbalPayerRefusal's refusal as the verbal
// tab and the confirm window show it in place of "Pay on verbal approval",
// or "" when there is none. On a request the reader raised or approves the
// tab keeps its short note.
func verbalPayerRefusalText(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, store.ErrPayOwnRaised):
		return "You raised this request"
	case errors.Is(err, store.ErrPayOwnApproved):
		return "You approve this request"
	}
	return sentence(friendly(err))
}

// renderPayVerbal draws the confirm window for req with the revision it
// shows, which the confirm posts back (ruling R2-5). A reader the store
// would refuse for who they are (store.VerbalPayerRefusal) reads why in place
// of the button (N6).
func (a *App) renderPayVerbal(w http.ResponseWriter, r *http.Request, status int, req store.Request, typed store.VerbalApproval, errMsg string) {
	revision, err := a.st.RequestEditRevision(r.Context(), req)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	u := auth.CurrentUser(r)
	reversed, err := a.st.ReversedOnRequest(r.Context(), req.ID, u.ID)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	refusal := ""
	if perr := store.VerbalPayerRefusal(a.auth.Permissions(u), u.ID, req, a.reviewEnabled(r), reversed); perr != nil {
		refusal = sentence(friendly(perr))
		if friendly(perr) == errMsg {
			errMsg = "" // the refusal is said once, in place of the button
		}
	}
	// A redraw for another reason still says when the request moved since
	// the window was opened; a stale refusal already says so itself.
	posted := r.FormValue("revision")
	changed := r.Method == http.MethodPost && posted != revision && errMsg != store.MsgVerbalChanged
	// What it is charged to (decision 8): a verbal approval is for this budget too.
	lines, err := a.splitLines(r, req)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	a.renderStatus(w, r, status, "verbal_pay", PageData{
		Title: "Pay on verbal approval · " + req.Number, Request2: req, PayVerbal: typed, Error: errMsg, RequestRevision: revision,
		PayVerbalChanged: changed, SplitLines: lines, PayVerbalRefusal: refusal,
	})
}

// paidEarlierOnVerbal reads the payment entry's "Paid earlier on verbal
// approval" fields (B4) into in. The store refuses them on a request that is
// not urgent, without the grant passed here, and from anyone the verbal-pay
// rule (store.MayPayVerbal, read again on its transaction) refuses.
func (a *App) paidEarlierOnVerbal(r *http.Request, in *store.PaymentInput) {
	if r.FormValue("verbal_paid_earlier") != "on" {
		return
	}
	in.Verbal = &store.VerbalApproval{How: r.FormValue("verbal_how"), On: r.FormValue("verbal_on"), Note: r.FormValue("verbal_note")}
	in.VerbalAuthorized = a.auth.Can(auth.CurrentUser(r), "payment", "pay_verbal")
}
