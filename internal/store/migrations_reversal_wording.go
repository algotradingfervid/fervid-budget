package store

import "database/sql"

// reversalReviewNotificationSettings is the rule added by v68 (leak fix
// b-L04): a payment was reversed on a request whose balance had been written
// off, so the request is back with its approver to decide again. The
// approver is told in these words instead of payment_reversed and
// payment_partial_review, so they get one notice that says what to do. Email
// is off by default, as for v9's rules.
var reversalReviewNotificationSettings = []NotificationSetting{
	{Event: "payment_reversed_review", Label: "Payment reversed — back to the approver to decide again", Audience: "Approver",
		IncludeManager:  true,
		SubjectTemplate: "{{number}}: a payment of {{reversed_amount}} was reversed — decide again whether the balance is paid",
		BodyTemplate:    "The payment of {{reversed_amount}} to {{payee}} recorded against {{number}} was reversed. Its balance had been written off, so the request is back with you to decide again: keep the balance payable on this approval, or, if something stays paid, accept it and close. The reason is in the request's history.\n\nStays paid: {{paid_amount}} of {{approved_amount}}\n\nOpen it: {{link}}"},
}

// v68OldReversalTemplates are the reversal notices as v54 and v61 seeded
// them. They said "back with Accounts" even when the reversal sent the
// request to its approver; v68 rewrites a row only while it still reads
// exactly like this, so an administrator's own wording stands.
var v68OldReversalTemplates = map[string]templateText{
	"payment_reversed": {
		Subject: "{{number}}: a payment of {{reversed_amount}} was reversed and will be paid again",
		Body:    "The payment of {{reversed_amount}} to {{payee}} recorded against {{number}} was reversed. The request is back with Accounts to be paid again. The reason is in the request's history.\n\nOpen it: {{link}}"},
	"payment_reversed_accounts": {
		Subject: "{{number}}: a payment of {{reversed_amount}} was reversed",
		Body:    "A payment of {{reversed_amount}} to {{payee}} recorded against {{number}} was reversed, so the request is back to be paid again and any reservation on it has ended. A payment form you still have open on it will not save. The reason is in the request's history.\n\nOpen it: {{link}}"},
}

// upReversalWording is migration v68, safe to re-run. It rewrites the two
// reversal notices, on rows nobody has edited, to name where the reversal
// sent the request ({{after_reversal}}), and adds payment_reversed_review
// after every rule seeded before it, v66's verbal_approval_lapsed included.
func upReversalWording(tx *sql.Tx) error {
	current := map[string]NotificationSetting{}
	for _, n := range append(append([]NotificationSetting{}, paymentReversedNotificationSettings...), payuxNotificationSettings...) {
		current[n.Event] = n
	}
	for event, old := range v68OldReversalTemplates {
		want := current[event]
		if _, err := tx.Exec(`UPDATE notification_settings SET subject_template=?, body_template=?
			WHERE event=? AND subject_template=? AND body_template=?`,
			want.SubjectTemplate, want.BodyTemplate, event, old.Subject, old.Body); err != nil {
			return err
		}
	}
	return seedNotificationSettings(tx, reversalReviewNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings)+
			len(balancePayableNotificationSettings)+len(paymentReversedNotificationSettings)+len(vendorBankChangedNotificationSettings)+
			len(verbalGiverNotificationSettings)+len(payuxNotificationSettings)+len(reqflowNotificationSettings)+
			len(verbalLapseNotificationSettings))
}
