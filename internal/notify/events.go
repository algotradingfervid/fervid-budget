// Package notify turns things that happen in the request workflow into
// notifications: an in-app row for every recipient, always, plus an email when
// the admin has enabled that event. It also runs the hourly reminder job and
// holds the SMTP mailer.
//
// This file names the events. Each event is one row in the
// notification_settings table, where an admin chooses who is told (requester,
// approver, Accounts, extra addresses), whether an email goes out, and the
// subject and body text.
package notify

// Event names. The note after each says who is told by default, as seeded;
// an admin can change the recipients on the notification rules screen.
const (
	// Request lifecycle.

	EventRequestSubmitted = "request_submitted" // the approver: a request needs a decision
	EventRequestEdited    = "request_edited"    // the approver: a pending request was changed and re-sent
	EventRequestReturned  = "request_returned"  // the requester: sent back for correction
	EventRequestRejected  = "request_rejected"  // the requester
	EventRequestApproved  = "request_approved"  // the requester and the Accounts group; management is copied on the email
	// EventRequestUrgent goes to the approver while the request is pending and
	// to Accounts (with management copied) once it is approved.
	EventRequestUrgent = "request_urgent"
	EventRequestOnHold = "request_on_hold" // the requester: Accounts put the request on hold
	EventRequestUnheld = "request_unheld"  // the requester: Accounts lifted the hold
	// EventHoldAnswered: the requester commented or added a document on a
	// request on hold. Told to those in Accounts who may lift the hold
	// (store.HoldLifters), not the whole group.
	EventHoldAnswered = "request_hold_answered"
	// EventRequestWithdrawn: the requester withdrew a pending request, so the
	// item left the approver's queue without a decision. Told to the approver.
	EventRequestWithdrawn = "request_withdrawn"
	// EventRequestReraised: a rejected request was raised again. Re-raising
	// creates a new request with its own number, so this fires for the new
	// request and tells its approver.
	EventRequestReraised = "request_reraised"
	// EventApproverReassigned: a request was routed to a different approver.
	// By the time it fires the request already names the new approver, so the
	// "approver" recipient is the new one, not their predecessor.
	EventApproverReassigned = "approval_reassigned"
	// EventRequestCancelled: the approver cancelled a request outright (nobody
	// asked for it). Told to the requester, whose money is not coming, and
	// the Accounts group, who were told it is waiting to be paid (V-req-10).
	EventRequestCancelled = "request_cancelled"
	// EventApprovalMovedAway: a request left its approver for another one
	// (the requester changed the approver, or it was reassigned). Told to the
	// approver it left; internal/app addresses the request to them.
	EventApprovalMovedAway = "approval_moved_away"
	// EventApprovalReassignedRequester: the requester's own notice that a
	// request now waits on a different approver (V-adm-21).
	EventApprovalReassignedRequester = "approval_reassigned_requester"
	// EventRequestComment: someone commented on a request. Told to the
	// requester, the approver and the accountant holding it, never the
	// author (decision 13).
	EventRequestComment = "request_comment"

	// Paid on verbal approval (CR-01).

	// EventRequestVerbalApproval: the requester recorded the approver's verbal
	// approval on a pending urgent request. Told to the approver and the
	// Accounts group, which may now pay it; unlike EventRequestUrgent, Accounts
	// is told while the request is still pending.
	EventRequestVerbalApproval = "request_verbal_approval"
	// EventApprovalToRecord: Accounts is paying a request on a verbal approval.
	// Told to the approver, who must record the approval in the app, and
	// never the requester (V-req-27, store.ExcludedAudience).
	EventApprovalToRecord = "approval_to_record"
	// EventVerbalDisputed: the person a verbal pay-out names as its giver
	// says they did not give it (store.DisputeVerbalApproval, decision 9).
	// Told to the Accounts group, the Accounts Managers and the
	// administrators (holders of user:edit).
	EventVerbalDisputed = "verbal_approval_disputed"
	// EventVerbalWithdrawn: the requester withdrew a request that had a
	// verbal approval recorded (V-req-09). Told, on top of the approver's
	// request_withdrawn, to those who were told it could be paid
	// (request_verbal_approval) and may pay on a verbal approval: do not pay
	// it. It is the withdrawal's wording of EventVerbalLapsed.
	EventVerbalWithdrawn = "request_withdrawn_verbal"
	// EventVerbalLapsed: a verbal approval Accounts were told they may pay on
	// no longer stands (store.VerbalStands): an edit, a return, a send-back,
	// a reassignment, a rejection, a cancellation, a dispute, or urgency
	// switched off (a-L06, migration v66). Told to the same people as
	// EventVerbalWithdrawn; their "can be paid" notice is marked resolved.
	EventVerbalLapsed = "verbal_approval_lapsed"

	// Accounts review and assignment (CR-03/05).

	// EventAccountsReviewNeeded: a manager approved a request while Accounts
	// review is switched on. Told to the Accounts Managers (holders of
	// accounts_review:approve) in place of the whole Accounts group.
	EventAccountsReviewNeeded = "accounts_review_needed"
	// EventRequestAssigned: the Accounts Manager approved a request for
	// payment and assigned it. Told to the assignee personally.
	EventRequestAssigned = "request_assigned"
	// EventRequestSentBack: the Accounts Manager sent a request back to its
	// approver from Accounts review. Told to the approver and the requester.
	EventRequestSentBack = "request_sent_back"
	// EventAccountsReviewException: an Accounts Manager completed the
	// Accounts review of a request they approved, under the
	// separation-of-duties exception (store.SettingSelfReviewException).
	// Told to the Accounts Managers and the administrators (user:edit),
	// never the one who used it.
	EventAccountsReviewException = "accounts_review_exception_used"

	// Cancellation asked for by the requester.

	EventCancellationRequested = "request_cancellation_requested" // the approver and the accountant holding the payment
	// EventCancellationAccepted and EventCancellationDeclined are the two
	// answers to a cancellation request. They are separate events because they
	// say opposite things ("nothing will be paid" / "payment is unfrozen") and
	// each has its own editable text. Both go to the requester and the
	// accountant holding the payment.
	EventCancellationAccepted = "request_cancellation_accepted"
	EventCancellationDeclined = "request_cancellation_declined"

	// Payments.

	EventPaymentSettled       = "payment_settled"        // the requester and the approver
	EventPaymentPartialReview = "payment_partial_review" // the approver: less than approved was paid and needs a decision
	// EventPaymentPartialAccepted: the approver accepted a shortfall and the
	// request closed as completed-partial. The requester learns the balance is
	// not coming; the accountant holding it learns to stop chasing it.
	EventPaymentPartialAccepted = "payment_partial_accepted"
	// EventPaymentPartialConcern: the approver disputed the shortfall instead.
	// It is addressed to the accountant holding the payment and waits on their
	// answer, which is why the store files it under "mention" rather than
	// "activity".
	EventPaymentPartialConcern = "payment_partial_concern"
	// EventBalanceClosed: the approver or Accounts closed a partly paid
	// request whose balance will not be paid (store.CloseBalance). Told to
	// the requester and the approver, never to the person who closed it.
	EventBalanceClosed = "payment_balance_closed"
	// EventBalancePayable: the approver kept a partly paid request's balance
	// payable (store.ContinuePartial), so it is back to be paid. Told to the
	// requester and the Accounts group, never to the approver who decided.
	EventBalancePayable = "payment_balance_payable"
	// EventPaymentReversed: an Admin or Accounts Manager reversed a payment
	// recorded against the request (store.ReversePayment), so it is back to
	// be paid. Told to the requester and the approver, never to the person who
	// reversed it.
	EventPaymentReversed = "payment_reversed"
	// EventPaymentReversedAccounts: the same reversal, told on the Accounts
	// side to the person who recorded the payment and to whoever held the
	// request until the reversal ended their reservation (decision 3). The
	// reversal clears the holder, so internal/app sends it once per person,
	// naming each as the holder (routesToHolder); it never falls back to the
	// whole Accounts group.
	EventPaymentReversedAccounts = "payment_reversed_accounts"
	// EventPaymentReversedReview: the same reversal, told to the approver
	// when the request's balance had been written off, so it is back with
	// them to decide again (b-L04). It replaces payment_reversed and
	// payment_partial_review for them: one notice, saying what they must do.
	EventPaymentReversedReview = "payment_reversed_review"
	// EventInstallmentPaid: Accounts paid part of a request as an
	// installment. Told to the requester, whom vendors ask (decision 5).
	EventInstallmentPaid = "payment_installment_paid"
	// EventAccountsReviewBalance: a partly paid request's balance is back in
	// Accounts review, after an installment or a reversal. Told to the
	// Accounts Managers, as accounts_review_needed is, in words about the
	// balance rather than the approval.
	EventAccountsReviewBalance = "accounts_review_balance"

	// Reservations (an accountant claiming an approved request to pay it).

	EventReservationReleased = "reservation_released" // the requester and the approver: the request is back in the open queue
	// EventReservationReassigned: a reservation was handed to another
	// accountant without going back to the queue. The new holder is told
	// personally, along with the requester and the approver.
	EventReservationReassigned = "reservation_reassigned"
	// EventReservationMovedAway: the same reassignment, told to the
	// accountant who held the reservation: it is no longer theirs to pay, and
	// {{holder}} names who has it now (b-L07). internal/app addresses it to
	// the previous holder; the new holder hears request_assigned.
	EventReservationMovedAway = "reservation_moved_away"

	// Reminders, sent by the hourly reminder job.

	EventReminderPending          = "reminder_pending"           // whoever the request is waiting on (by default the approver)
	EventReminderStaleReservation = "reminder_stale_reservation" // the accountant holding a reservation that has sat too long
	// EventReminderAccountsReview: a request has waited in Accounts review
	// past the pending-approval wait (ruling R1-1). Told to the Accounts
	// Managers (holders of accounts_review:approve).
	EventReminderAccountsReview = "reminder_accounts_review"
	// EventReminderApprovalToRecord: a request Accounts paid on a verbal
	// approval is still waiting for the approver to record it (JOB-07). Told
	// to the approver, in its own words: the request may be complete.
	EventReminderApprovalToRecord = "reminder_approval_to_record"
)

// AllEvents lists every event in the order the admin rules screen shows them,
// which is the sort_order the database was seeded with. Keep new events at the
// end so the order stays the same.
var AllEvents = []string{
	EventRequestSubmitted, EventRequestEdited, EventRequestReturned, EventRequestRejected,
	EventRequestApproved, EventRequestUrgent, EventRequestOnHold, EventCancellationRequested,
	EventPaymentSettled, EventPaymentPartialReview, EventReminderPending, EventReminderStaleReservation,
	EventRequestWithdrawn, EventRequestReraised, EventRequestUnheld,
	EventReservationReleased, EventReservationReassigned,
	EventPaymentPartialAccepted, EventPaymentPartialConcern,
	EventCancellationAccepted, EventCancellationDeclined,
	EventApproverReassigned, EventRequestCancelled,
	EventRequestVerbalApproval, EventApprovalToRecord,
	EventAccountsReviewNeeded, EventRequestAssigned, EventRequestSentBack,
	EventReminderAccountsReview,
	EventHoldAnswered,
	EventBalanceClosed,
	EventReminderApprovalToRecord,
	EventBalancePayable,
	EventPaymentReversed,
	EventVendorBankChanged,
	EventVerbalDisputed, EventVerbalWithdrawn,
	EventInstallmentPaid, EventAccountsReviewBalance, EventPaymentReversedAccounts,
	EventRequestComment, EventApprovalMovedAway, EventApprovalReassignedRequester,
	EventVerbalLapsed,
	EventPaymentReversedReview,
	EventReservationMovedAway,
	EventAccountsReviewException,
}

// reminderLabel names which reminder went out, for the history row
// MarkReminderSent writes on the request. Several reminders can land on the
// same request's history, and rows all reading "Reminder sent" would not say
// which one it was.
func reminderLabel(event string) string {
	switch event {
	case EventReminderPending:
		return "Pending-approval reminder"
	case EventReminderStaleReservation:
		return "Stale-reservation reminder"
	case EventReminderAccountsReview:
		return "Accounts-review reminder"
	case EventReminderApprovalToRecord:
		return "Record-approval reminder"
	default:
		return "Reminder"
	}
}
