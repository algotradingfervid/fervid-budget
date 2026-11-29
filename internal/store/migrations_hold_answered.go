package store

import "database/sql"

// holdAnsweredNotificationSettings is the rule added by v34 (USR-06): the
// requester answered a hold, by a comment or a document, and the Accounts
// group is told so someone reads the reply and lifts the hold.
var holdAnsweredNotificationSettings = []NotificationSetting{
	{Event: "request_hold_answered", Label: "Hold answered", Audience: "Accounts group", IncludeAccounts: true,
		SubjectTemplate: "{{requester}} answered the hold on {{number}}",
		BodyTemplate:    "{{requester}} replied to the hold Accounts put on {{number}} ({{approved_amount}} to {{payee}}). Read the reply, and lift the hold if it answers the question.\n\nOpen it: {{link}}"},
}

// upHoldAnsweredNotification is migration v34. It only adds the rule, after
// v26's. Safe to re-run.
func upHoldAnsweredNotification(tx *sql.Tx) error {
	return seedNotificationSettings(tx, holdAnsweredNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings))
}
