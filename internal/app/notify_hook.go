package app

// The hook workflow handlers call after a request changes, to send the
// matching in-app and email notifications.

import (
	"context"
	"net/http"
	"slices"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// fire sends the notifications for event on a request that has already been
// saved. Failures are logged, never returned: the workflow action itself
// succeeded, and a notification problem must not make it look as if it failed.
// It writes the in-app rows and queues any email (see notify.Service.Notify);
// it never waits on the mail server. It runs on a context the client cannot
// cancel, so a user who closes the tab straight after saving still has their
// notifications written and their email queued (PERF-09). An urgent request
// also raises the urgent event when it is submitted, re-raised or approved.
func (a *App) fire(r *http.Request, event string, reqID int64) {
	a.fireExcept(r, event, reqID, 0)
}

// fireExcept is fire that does not tell the user except, whose own action
// the event reports (0 leaves out nobody).
func (a *App) fireExcept(r *http.Request, event string, reqID, except int64) {
	a.fireAction(r, reqID, except, event)
}

// fireAction sends the notices of one action on the request reqID: events in
// order, the most specific first, each person told at most once
// (notify.NotifyAction). except, whose own action it is, is told nothing.
func (a *App) fireAction(r *http.Request, reqID, except int64, events ...string) {
	a.fireActionHeldBy(r, reqID, except, nil, events...)
}

// fireActionHeldBy is fireAction for an action that ended the request's
// reservation (an accepted cancellation, br1-U6): holder, who held it until
// then, is addressed as its holder, so the events that go to the holder
// (notify's routesToHolder) still reach them rather than the whole Accounts
// group. A nil holder is fireAction.
func (a *App) fireActionHeldBy(r *http.Request, reqID, except int64, holder *int64, events ...string) {
	// Every action that tells anyone about a request first retires the
	// notices it left without a purpose, so the new ones are the live ones.
	a.retireNotices(r, reqID, false)
	if a.notify == nil || reqID == 0 {
		return
	}
	// The workflow transaction has already committed; the email is queued in
	// a separate one below. A crash between the two loses that one email (the
	// in-app row may be lost too). Ruling R1-2 accepts this rather than
	// threading the outbox write through every workflow transaction.
	ctx := notifyContext(r)
	req, err := a.st.Request(ctx, reqID)
	if err != nil {
		a.log.WarnContext(ctx, "notification skipped: request unreadable",
			"request_id", requestID(r), "events", events, "payment_request_id", reqID, "error", err)
		return
	}
	if holder != nil && req.ProcessingBy == nil {
		req.ProcessingBy = holder
	}
	// Every action passes here, so a verbal approval it ended is followed
	// up here, whatever the action was (a-L06).
	if lapse := a.verbalLapse(r, req); lapse != "" {
		// The "do not pay" follow-up makes the lapse permanent first (user
		// decision 2): the verbal approval is forgotten, the reason goes into
		// the request's history, and undoing the cause never brings it back.
		if lapse == notify.EventVerbalLapsed {
			if _, err := a.st.LapseVerbalApproval(ctx, auth.CurrentUser(r), reqID); err != nil {
				a.log.WarnContext(ctx, "verbal lapse not recorded",
					"request_id", requestID(r), "payment_request_id", reqID, "error", err)
			}
		}
		if slices.Contains(events, notify.EventVerbalDisputed) {
			// The dispute notice is the more specific news for those it reaches.
			events = append(events, lapse)
		} else {
			events = append([]string{lapse}, events...)
		}
		defer a.resolveVerbalNotices(r, reqID)
	}
	if len(events) == 0 {
		return
	}
	if err := a.notify.NotifyAction(ctx, req, except, events...); err != nil {
		a.log.WarnContext(ctx, "notification not delivered",
			"request_id", requestID(r), "events", events, "payment_request", req.Number, "error", err)
	}
	// An urgent request raises its own event on top of the ordinary one, at
	// each send point (a re-raise is a new submission); notify resolves the
	// recipients from the request's status. With Accounts review on, the
	// approval tells the Accounts Managers; the assignee's own assignment
	// notice says it is urgent (ruling R3-16). It is a flag on the request,
	// not another wording of the same news, so it is sent on its own.
	urgentSendPoint := func(e string) bool {
		return e == notify.EventRequestSubmitted || e == notify.EventRequestReraised || e == notify.EventRequestApproved
	}
	if req.Urgent && slices.ContainsFunc(events, urgentSendPoint) {
		if err := a.notify.Notify(ctx, notify.EventRequestUrgent, req); err != nil {
			a.log.WarnContext(ctx, "urgent notification not delivered",
				"request_id", requestID(r), "payment_request", req.Number, "error", err)
		}
	}
}

// notifyContext is the context the notices of r's action are sent on: it
// outlives the request, and names the signed-in user as the one who acted
// ({{actor}}, notify.WithActor), so an administrator rejecting a returned
// request is named rather than its approver (N2).
func notifyContext(r *http.Request) context.Context {
	return notify.WithActor(context.WithoutCancel(r.Context()), auth.CurrentUser(r).Name)
}

// retireNotices retires request reqID's notices whose action no longer
// applies to their reader (store.RetireNotices, the one rule). quoteChanged
// says an edit changed the amount or payee the approval asks quote. Like
// fire, it runs after the change has committed and a failure is logged, never
// shown: the action itself succeeded.
func (a *App) retireNotices(r *http.Request, reqID int64, quoteChanged bool) {
	ctx := context.WithoutCancel(r.Context())
	if err := a.st.RetireNotices(ctx, reqID, quoteChanged, time.Now()); err != nil {
		a.log.WarnContext(ctx, "stale notices not retired",
			"request_id", requestID(r), "payment_request_id", reqID, "error", err)
	}
}

// retireUserNotices retires the notices userIDs hold whose action they can
// no longer take (store.RetireNoticesForUsers, the same rule), after a
// change to who can act that touches no request. Logged, never shown.
func (a *App) retireUserNotices(r *http.Request, userIDs []int64) {
	ctx := context.WithoutCancel(r.Context())
	if err := a.st.RetireNoticesForUsers(ctx, userIDs, time.Now()); err != nil {
		a.log.WarnContext(ctx, "stale notices not retired", "request_id", requestID(r), "error", err)
	}
}

// fireReservationReassigned tells the people a reservation's change of hands
// concerns (b-L07): the new holder that it is assigned to them to pay
// (request_assigned), the requester and approver that it changed hands
// (reservation_reassigned), and the accountant who held it, previousID, that
// it was reassigned and to whom (reservation_moved_away), addressed by
// handing notify the request with them as its holder while {{holder}} still
// names the new one. except, the person who reassigned it, is told none of
// these about their own action (taking it over themselves included).
func (a *App) fireReservationReassigned(r *http.Request, reqID int64, previousID *int64, except int64) {
	a.fireAction(r, reqID, except, notify.EventRequestAssigned, notify.EventReservationReassigned)
	if a.notify == nil || previousID == nil || *previousID == 0 || *previousID == except {
		return
	}
	ctx := notifyContext(r)
	req, err := a.st.Request(ctx, reqID)
	if err != nil || req.ProcessingBy == nil || *req.ProcessingBy == *previousID {
		return
	}
	prev := *previousID
	req.ProcessingBy = &prev
	if err := a.notify.NotifyExcept(ctx, notify.EventReservationMovedAway, req, except); err != nil {
		a.log.WarnContext(ctx, "notification not delivered",
			"request_id", requestID(r), "event", notify.EventReservationMovedAway, "payment_request", req.Number, "error", err)
	}
}

// fireVendorBankChanged tells the Accounts Managers and administrators that
// vendor id's payment destination was changed by the current user
// (notify.NotifyVendorBankChanged). Like fire, it runs after the change has
// committed and a failure is logged, never shown.
func (a *App) fireVendorBankChanged(r *http.Request, id int64) {
	if a.notify == nil {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	v, err := a.st.Vendor(ctx, id, nil)
	if err == nil {
		err = a.notify.NotifyVendorBankChanged(ctx, v, auth.CurrentUser(r))
	}
	if err != nil {
		a.log.WarnContext(ctx, "notification not delivered",
			"request_id", requestID(r), "event", notify.EventVendorBankChanged, "vendor_id", id, "error", err)
	}
}

// fireApproverChanged tells the people a change of approver concerns, after
// the request in reqID moved from approver previousID to its current one. The
// new approver gets approval_reassigned; the approver it left gets
// approval_moved_away (V-req-17), addressed by handing notify the request with
// them as its approver; the requester gets their own wording of the change
// (V-adm-21). except, the person who made the change, is told nothing.
// first are the action's more specific notices, sent ahead of those: an edit
// that moved the approver passes request_edited, so the new approver hears
// "edited and re-sent", and only that (one action, one notice per person).
func (a *App) fireApproverChanged(r *http.Request, reqID, previousID, except int64, first ...string) {
	if a.notify == nil || reqID == 0 {
		return
	}
	a.fireAction(r, reqID, except, slices.Concat(first,
		[]string{notify.EventApproverReassigned, notify.EventApprovalReassignedRequester})...)
	if previousID == 0 || previousID == except {
		return
	}
	ctx := notifyContext(r)
	req, err := a.st.Request(ctx, reqID)
	if err != nil || req.ManagerID == previousID {
		return
	}
	prev, err := a.st.UserByID(ctx, previousID)
	if err != nil {
		a.log.WarnContext(ctx, "notification skipped: previous approver unreadable",
			"request_id", requestID(r), "payment_request", req.Number, "error", err)
		return
	}
	req.ManagerID, req.ManagerName = prev.ID, prev.Name
	if err := a.notify.NotifyExcept(ctx, notify.EventApprovalMovedAway, req, except); err != nil {
		a.log.WarnContext(ctx, "notification not delivered",
			"request_id", requestID(r), "event", notify.EventApprovalMovedAway, "payment_request", req.Number, "error", err)
	}
}

// verbalLapse is the one follow-up to "can be paid on a verbal approval"
// (a-L06, user decision 4): when the verbal approval a request's open
// request_verbal_approval notices announced no longer stands
// (store.VerbalStands), it names the event that tells those notices'
// holders not to pay on it: request_withdrawn_verbal for a withdrawal
// (V-req-09), verbal_approval_lapsed for anything else. It is "" while the
// approval stands or nobody holds an open notice. That notice is the more
// specific one, so whoever it reaches is not also told of the plain action.
// The caller resolves the open notices once it has sent it.
func (a *App) verbalLapse(r *http.Request, req store.Request) string {
	if store.VerbalStands(req) {
		return ""
	}
	ctx := context.WithoutCancel(r.Context())
	open, err := a.st.HasOpenVerbalNotice(ctx, req.ID)
	if err != nil {
		a.log.WarnContext(ctx, "verbal follow-up skipped", "request_id", requestID(r), "payment_request_id", req.ID, "error", err)
		return ""
	}
	if !open {
		return ""
	}
	if req.Status == "withdrawn" {
		return notify.EventVerbalWithdrawn
	}
	return notify.EventVerbalLapsed
}

// resolveVerbalNotices retires reqID's open "can be paid on a verbal
// approval" notices once their follow-up went (store.ResolveVerbalNotices).
func (a *App) resolveVerbalNotices(r *http.Request, reqID int64) {
	ctx := context.WithoutCancel(r.Context())
	if err := a.st.ResolveVerbalNotices(ctx, reqID); err != nil {
		a.log.WarnContext(ctx, "verbal notices not resolved", "request_id", requestID(r), "payment_request_id", reqID, "error", err)
	}
}

// followUpVerbalLapses sends the verbal follow-up for every pending urgent
// request still holding an open "can be paid" notice, after a change that
// touches no request itself: switching urgency off (d-L06).
func (a *App) followUpVerbalLapses(r *http.Request, except int64) {
	if a.notify == nil {
		return
	}
	ids, err := a.st.ListVerbalLapseCandidates(context.WithoutCancel(r.Context()), 1000)
	if err != nil {
		a.log.WarnContext(r.Context(), "verbal follow-ups skipped", "request_id", requestID(r), "error", err)
		return
	}
	for _, id := range ids {
		a.fireAction(r, id, except)
	}
}
