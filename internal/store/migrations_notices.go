package store

import "database/sql"

// noticesNotificationSettings are the rules added by v69 (leak fix, group
// notices). Email is off by default, as for v9's rules.
//   - reservation_moved_away: a reservation was handed to someone else
//     (ReassignReservation). The accountant who held it is told it is no
//     longer theirs to pay and who holds it now (b-L07). internal/app
//     addresses it to the previous holder; the new holder hears
//     request_assigned.
var noticesNotificationSettings = []NotificationSetting{
	{Event: "reservation_moved_away", Label: "Reservation handed on — previous holder told", Audience: "The previous holder",
		IncludeAccounts: true,
		SubjectTemplate: "{{number}} was reassigned to {{holder}}",
		BodyTemplate:    "{{number}} ({{approved_amount}} to {{payee}}) is no longer yours to pay. It was reassigned to {{holder}}; the reason is in the request's history.\n\nOpen it: {{link}}"},
}

// upNotices is migration v69, safe to re-run. It adds
// notifications.superseded_at, set by RetireNotices when the action a notice
// asked of its reader no longer applies to them (a-L07, b-L07), and seeds the
// rule above after v68's (v66's and v68's rules included).
func upNotices(tx *sql.Tx) error {
	if err := addColumnIfMissing(tx, "notifications", "superseded_at", "TIMESTAMP"); err != nil {
		return err
	}
	return seedNotificationSettings(tx, noticesNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings)+
			len(balancePayableNotificationSettings)+len(paymentReversedNotificationSettings)+len(vendorBankChangedNotificationSettings)+
			len(verbalGiverNotificationSettings)+len(payuxNotificationSettings)+len(reqflowNotificationSettings)+
			len(verbalLapseNotificationSettings)+len(reversalReviewNotificationSettings))
}
