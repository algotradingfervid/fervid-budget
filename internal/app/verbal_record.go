package app

// The approver recording an approval Accounts already paid on (CR-01, B5).

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// requestRecordApproval records the approver's own approval of a request paid
// on their verbal approval. The route needs approval:approve; the store allows
// only the person who gave the verbal approval (or, once they can no longer
// act, the approver it was reassigned to), never its requester, and refuses when nothing is
// waiting to be recorded. No notification goes out: the settlement
// emails already have, and the history shows the recording.
func (a *App) requestRecordApproval(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	if err := a.st.RecordApproval(r.Context(), auth.CurrentUser(r), req.ID, r.FormValue("note"), r.FormValue("revision"), a.auth.Can(auth.CurrentUser(r), "approval", "approve")); err != nil {
		status, ok := userError(err)
		if !ok || errors.Is(err, store.ErrForbidden) {
			a.respondStoreError(w, r, err)
			return
		}
		// Shown on the request page as it is now, with its revision and the
		// typed note, so the approver sees what changed before recording.
		fresh, ferr := a.st.Request(r.Context(), req.ID)
		if ferr != nil {
			a.respondStoreError(w, r, ferr)
			return
		}
		data, derr := a.requestDetailData(r, fresh, fresh.Number)
		if derr != nil {
			a.respondStoreError(w, r, derr)
			return
		}
		data.Error, data.ApprovalNote = friendly(err), r.FormValue("note")
		a.renderStatus(w, r, status, "request_detail", data)
		return
	}
	// No notice goes out, but "record your approval" no longer asks anything
	// (r2a-L04).
	a.retireNotices(r, req.ID, false)
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
}

// requestDisputeVerbal records that the person a verbal pay-out names as its
// giver did not give it (decision 9): "I did not approve this", with a
// required note. The route needs approval:approve; the store allows only the
// giver. Accounts, the Accounts Managers and the administrators are told. A
// refusal draws the page again with the sheet open and the note kept.
func (a *App) requestDisputeVerbal(w http.ResponseWriter, r *http.Request) {
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	u := auth.CurrentUser(r)
	if err := a.st.DisputeVerbalApproval(r.Context(), u, req.ID, r.FormValue("note"), a.auth.Can(u, "approval", "approve")); err != nil {
		if !a.refuseDecision(w, r, err, decisionSheet{"dispute-verbal-sheet", "note", "request_detail"}) {
			a.respondStoreError(w, r, err)
		}
		return
	}
	a.fireExcept(r, notify.EventVerbalDisputed, req.ID, u.ID)
	// With nothing paid on it the dispute sent it back to its approver to
	// decide (F1). Their first ask was retired when Accounts took it, and a
	// retired notice is never brought back, so they are asked afresh, with
	// the ordinary "needs your approval" notice. It is their own action, but
	// the ask is the work it leaves them, so they are not left out.
	if fresh, err := a.st.Request(r.Context(), req.ID); err == nil && fresh.Status == "pending" {
		a.fire(r, notify.EventRequestSubmitted, req.ID)
	}
	http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
}

// verbalPaidOn maps each request in list whose approval is still to be
// recorded to the day it was first paid, for the approvals card. Requests not
// yet paid are absent.
func (a *App) verbalPaidOn(ctx context.Context, list []store.Request) (map[int64]string, error) {
	var ids []int64
	for _, r := range list {
		if r.ApprovalToRecord() {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return a.st.FirstPaidOn(ctx, ids)
}

// firstPaidOn is the earliest day among the payments that are not voided, or
// "" when there are none.
func firstPaidOn(payments []store.Payment) string {
	first := ""
	for _, p := range payments {
		if p.VoidedAt == nil && (first == "" || p.PaidOn < first) {
			first = p.PaidOn
		}
	}
	return first
}
