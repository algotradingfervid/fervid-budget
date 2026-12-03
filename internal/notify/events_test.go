package notify

import "testing"

// AllEvents is the order the admin rules screen renders and the seeded
// sort_order it must agree with. The literals are the contract: these exact
// strings are the primary keys in notification_settings, the `ev-{{.Event}}`
// sheet ids on /admin/notifications, and the `event` column store.AddNotification
// derives a notification's kind from. A rename must break a test here, not
// silently stop delivering.
// AllEvents lists every seeded event, in seeded order.
func TestAllEventsIsTheFullCatalogueInSeededOrder(t *testing.T) {
	want := []string{
		// v7 — the original twelve.
		"request_submitted", "request_edited", "request_returned", "request_rejected",
		"request_approved", "request_urgent", "request_on_hold", "request_cancellation_requested",
		"payment_settled", "payment_partial_review", "reminder_pending", "reminder_stale_reservation",
		// v9 — nine more workflow events.
		"request_withdrawn", "request_reraised", "request_unheld",
		"reservation_released", "reservation_reassigned",
		"payment_partial_accepted", "payment_partial_concern",
		"request_cancellation_accepted", "request_cancellation_declined",
		// v11 — the two the repair's own documentation pass found still firing
		// nothing, one of them behind a screen that promised otherwise.
		"approval_reassigned", "request_cancelled",
		// v21 — CR-01, paid on verbal approval.
		"request_verbal_approval", "approval_to_record",
		// v22 — CR-03/05, Accounts review and assignment.
		"accounts_review_needed", "request_assigned", "request_sent_back",
		// v26 — bug-hunt ruling R1-1, the Accounts review reminder.
		"reminder_accounts_review",
		// v34 — R2 USR-06, the requester answered a hold.
		"request_hold_answered",
		// v37 — R3 ACCOUNTS-Q3, a partly paid balance closed unpaid.
		"payment_balance_closed",
		// v40 — R3 JOB-07, the reminder to record a verbal approval.
		"reminder_approval_to_record",
		// v48 — R4 USR-10, a partly paid balance kept payable.
		"payment_balance_payable",
		// v54 — a payment recorded against a request was reversed.
		"payment_reversed",
		// v57 — V-pay-01 / V-adm-13, a vendor's payment destination changed.
		"vendor_bank_changed",
		// v59 — a verbal approval disputed by its giver, and a request
		// withdrawn after a verbal approval.
		"verbal_approval_disputed", "request_withdrawn_verbal",
		// v61 — journeys round 2: an installment paid, a balance back for
		// Accounts review, and a reversal told to Accounts.
		"payment_installment_paid", "accounts_review_balance", "payment_reversed_accounts",
		// v62 — journey fixes: comments (decision 13), the approver a request
		// left (V-req-17) and the requester told of a new approver (V-adm-21).
		"request_comment", "approval_moved_away", "approval_reassigned_requester",
		// v66 — leak fixes: a verbal approval Accounts were told they may pay
		// on no longer stands (a-L06).
		"verbal_approval_lapsed",
		// v68 — leak fix b-L04: a reversal sent back to the approver.
		"payment_reversed_review",
		// v69 — leak fix: the previous holder of a reassigned reservation (b-L07).
		"reservation_moved_away",
		// v80 — AM self-review: Accounts review done under the
		// separation-of-duties exception.
		"accounts_review_exception_used",
	}
	if len(AllEvents) != len(want) {
		t.Fatalf("AllEvents = %d events, want %d", len(AllEvents), len(want))
	}
	for i, event := range want {
		if AllEvents[i] != event {
			t.Fatalf("AllEvents[%d] = %q, want %q", i, AllEvents[i], event)
		}
	}
	seen := map[string]bool{}
	for _, event := range AllEvents {
		if seen[event] {
			t.Fatalf("AllEvents lists %q twice; the admin screen would render two sheets with one id", event)
		}
		seen[event] = true
	}
	// The constants and the strings are one thing, checked in both directions.
	for _, pair := range [][2]string{
		{EventRequestWithdrawn, "request_withdrawn"},
		{EventRequestReraised, "request_reraised"},
		{EventRequestUnheld, "request_unheld"},
		{EventReservationReleased, "reservation_released"},
		{EventReservationReassigned, "reservation_reassigned"},
		{EventPaymentPartialAccepted, "payment_partial_accepted"},
		{EventPaymentPartialConcern, "payment_partial_concern"},
		{EventCancellationAccepted, "request_cancellation_accepted"},
		{EventCancellationDeclined, "request_cancellation_declined"},
		{EventRequestVerbalApproval, "request_verbal_approval"},
		{EventApprovalToRecord, "approval_to_record"},
		{EventAccountsReviewNeeded, "accounts_review_needed"},
		{EventRequestAssigned, "request_assigned"},
		{EventRequestSentBack, "request_sent_back"},
		{EventReminderAccountsReview, "reminder_accounts_review"},
		{EventHoldAnswered, "request_hold_answered"},
		{EventBalanceClosed, "payment_balance_closed"},
		{EventBalancePayable, "payment_balance_payable"},
		{EventPaymentReversed, "payment_reversed"},
		{EventVendorBankChanged, "vendor_bank_changed"},
		{EventReservationMovedAway, "reservation_moved_away"},
		{EventAccountsReviewException, "accounts_review_exception_used"},
	} {
		if pair[0] != pair[1] {
			t.Fatalf("event constant = %q, want %q", pair[0], pair[1])
		}
	}
}

// Both reminders land on the same request's audit trail, so the row each writes
// has to say which one it was — the stale-reservation screen's banner is
// specifically about the stale one.
func TestReminderLabelDistinguishesTheTwoReminders(t *testing.T) {
	pending := reminderLabel(EventReminderPending)
	stale := reminderLabel(EventReminderStaleReservation)
	if pending == stale {
		t.Fatalf("both reminders label themselves %q", pending)
	}
	for _, label := range []string{pending, stale, reminderLabel("something_else")} {
		if label == "" {
			t.Fatal("a reminder label is blank; the audit summary would read \" sent\"")
		}
	}
}
