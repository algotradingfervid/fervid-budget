package store

import "database/sql"

// v78OldBodies are the two notices v9 and v22 seeded whose words did not
// follow the request's state:
//   - request_cancellation_declined said "approved again … no longer frozen"
//     even when the decline put the request back on hold or with its holder
//     (r2a-L05);
//   - request_assigned said "has been reviewed" also when Accounts review is
//     off and the reservation was simply handed on (r2d-L05).
//
// v78 rewrites a row only while it still reads exactly like this, so an
// administrator's own wording stands.
var v78OldBodies = map[string]string{
	"request_cancellation_declined": "{{approver}} declined the ask to cancel {{number}}. It is approved again for {{approved_amount}} to {{payee}} and the payment is no longer frozen.\n\nOpen it: {{link}}",
	"request_assigned":              "{{number}} ({{approved_amount}} to {{payee}}) has been reviewed and assigned to you to pay. The amount to transfer and any deductions are on the request.\n\nOpen it: {{link}}",
}

// upNoticeWording is migration v78, safe to re-run. It adds no event, so the
// catalogue keeps its count.
func upNoticeWording(tx *sql.Tx) error {
	seeded := map[string]string{}
	for _, list := range [][]NotificationSetting{auditNotificationSettings, accountsManagerNotificationSettings} {
		for _, n := range list {
			seeded[n.Event] = n.BodyTemplate
		}
	}
	for event, old := range v78OldBodies {
		if _, err := tx.Exec(`UPDATE notification_settings SET body_template=? WHERE event=? AND body_template=?`,
			seeded[event], event, old); err != nil {
			return err
		}
	}
	return nil
}

// AfterDecline says where declining a cancellation sent a request, as it
// reads after "It is": back on hold when the hold it had was restored, back
// with the accountant holding it, back in Accounts review, or approved again.
// The cancellation_declined notice says it this way ({{after_decline}}).
func AfterDecline(status string, onHold bool, holder string) string {
	switch {
	case onHold:
		return "back on hold, waiting on the requester to answer Accounts' question before it can be paid"
	case status == "processing":
		if holder == "" {
			holder = "the accountant holding it"
		}
		return "back with " + holder + " to pay, and the payment is no longer frozen"
	case status == "accounts_review":
		return "back in Accounts review, and the payment is no longer frozen"
	}
	return "approved again, and the payment is no longer frozen"
}
