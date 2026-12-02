package app

// Handing a pending request's approval on to a different approver.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// requestReassignApprover hands a pending request to a different approver,
// with a reason, recorded in the request's history as "Approval reassigned".
//
// The route needs approval:reassign and the request must be in the caller's
// request scope. mayReassignApprover then allows only the request's own
// approver, or a holder of user:edit (an administrator), who may move any
// pending approval, also one whose approver can still act, for example an
// approver on leave (decision 4); otherwise any manager could take another
// manager's request and approve it themselves. Every reassignment is in the
// request's history (approval_reassign) and both approvers are told
// (fireApproverChanged). A verbal approval still to record moves only once
// its giver can no longer act (store.VerbalReassignRefusal). A target and a reason are required, and the store refuses
// reassigning a request to yourself, to its own requester, or to anyone who
// handled its payment (ruling R4-1); each refusal draws the page again with the
// sheet open and the reason kept. The new approver is notified.
//
// The caller then lands on Approvals with a notice saying where the request
// went, since an approver whose request scope is "assigned" can no longer
// open it. Without approval:approve, Approvals is closed to them, so they go
// back to the request.
func (a *App) requestReassignApprover(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	req, ok := a.loadViewableRequest(w, r)
	if !ok {
		return
	}
	// A verbal approval still to be recorded stays with the person who gave
	// it while they can act on it (decision 7): said as a sentence on the
	// request page.
	if err := store.VerbalReassignRefusal(req); err != nil {
		data, derr := a.requestDetailData(r, req, req.Number)
		if derr != nil {
			a.respondStoreError(w, r, derr)
			return
		}
		data.Error = sentence(friendly(err))
		a.renderStatus(w, r, http.StatusBadRequest, "request_detail", data)
		return
	}
	// A request that has moved on is refused for what happened to it, not
	// for who the reader is (V-req-25).
	if !store.ReassignableRequest(req) && a.auth.Can(u, "approval", "reassign") &&
		(req.ManagerID == u.ID || a.auth.Can(u, "user", "edit")) {
		a.renderMovedOn(w, r, req, "a request that is "+strings.ToLower(requestStatusText(req.Status))+" cannot be reassigned")
		return
	}
	if !a.mayReassignApprover(u, req) {
		a.respondError(w, r, http.StatusForbidden,
			"Only the approver this request was sent to, or an administrator, can reassign it.", nil)
		return
	}
	to := parseID(r.FormValue("manager_id"))
	var err error
	switch {
	case to == 0:
		err = fmt.Errorf("%w: choose the approver this request should go to", store.ErrValidation)
	case strings.TrimSpace(r.FormValue("reason")) == "":
		err = fmt.Errorf("%w: give a reason for the reassignment", store.ErrValidation)
	default:
		// The store checks again, inside its write transaction, that the caller
		// is still the request's approver, unless the caller holds user:edit.
		err = a.st.ReassignRequest(r.Context(), u, req.ID, to, r.FormValue("reason"), a.auth.Can(u, "user", "edit"))
	}
	if err != nil {
		if !a.refuseMovedOn(w, r, err, store.ReassignableRequest) &&
			!a.refuseDecision(w, r, err, decisionSheet{"reassign-approver-sheet", "reason", "request_detail"}) {
			a.respondStoreError(w, r, err)
		}
		return
	}
	// Notify after the write, so the message goes to the new approver; the
	// requester and the approver it left are told too, never the reader.
	a.fireApproverChanged(r, req.ID, req.ManagerID, u.ID)
	if !a.auth.Can(u, "approval", "approve") {
		http.Redirect(w, r, fmt.Sprintf("/requests/%d", req.ID), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/approvals?reassigned=%d", req.ID), http.StatusSeeOther)
}

// reassignedNotice is the Approvals notice after the reader reassigned a
// request (?reassigned=id): which approver has it now. It is shown only to a
// reader who reassigned it, and only while it is still with the approver they
// chose, so the parameter tells nobody else anything and never names someone
// it moved to later (say, by an Accounts send-back).
func (a *App) reassignedNotice(r *http.Request) (string, error) {
	id := parseID(r.URL.Query().Get("reassigned"))
	if id <= 0 {
		return "", nil
	}
	req, err := a.st.Request(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	to, err := a.st.ApprovalReassignedTo(r.Context(), id, auth.CurrentUser(r).ID)
	if err != nil || to == 0 || to != req.ManagerID {
		return "", err
	}
	return req.Number + " is now with " + req.ManagerName + " for approval.", nil
}

// reassignApproverChoices is who req's approval may be handed to: everyone
// who may approve it (ListApprovers, which leaves out its requester) except
// anyone who handled its payment (ruling R4-1), the same rules
// store.ReassignRequest enforces.
func (a *App) reassignApproverChoices(ctx context.Context, req store.Request) ([]store.User, error) {
	approvers, err := a.st.ListApprovers(ctx, req.RequesterID)
	if err != nil {
		return nil, err
	}
	handlers, err := a.st.PaymentHandlers(ctx, req)
	if err != nil {
		return nil, err
	}
	choices := approvers[:0]
	for _, p := range approvers {
		if !handlers[p.ID] {
			choices = append(choices, p)
		}
	}
	return choices, nil
}
