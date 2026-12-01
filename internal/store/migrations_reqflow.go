package store

import "database/sql"

// reqflowNotificationSettings are the rules added by v62 (journey fixes,
// decisions 13 and V-req-17, V-adm-21). Email is off by default, as for
// v9's rules.
//   - request_comment: someone commented on a request. The requester, the
//     approver and the accountant holding it are told, never the author
//     (decision 13); nobody else in Accounts.
//   - approval_moved_away: the requester moved a request to a different
//     approver, or it was reassigned. The approver it left is told it needs
//     nothing more from them (V-req-17). internal/app addresses it to the
//     previous approver.
//   - approval_reassigned_requester: the requester is told, in their own
//     words, who the request now waits on (V-adm-21). The new approver keeps
//     approval_reassigned.
var reqflowNotificationSettings = []NotificationSetting{
	{Event: "request_comment", Label: "Comment added", Audience: "Requester + approver + assigned accountant",
		IncludeRequester: true, IncludeManager: true, IncludeAccounts: true,
		SubjectTemplate: "New comment on {{number}}",
		BodyTemplate:    "There is a new comment on {{number}} ({{amount}} to {{payee}}). Read it in the request's history and conversation.\n\nOpen it: {{link}}"},
	{Event: "approval_moved_away", Label: "Moved to a different approver — previous approver told", Audience: "The previous approver",
		IncludeManager:  true,
		SubjectTemplate: "{{number}} is no longer waiting on you",
		BodyTemplate:    "{{number}} ({{amount}} to {{payee}}) was moved to a different approver. It has left your queue and needs nothing further from you; the change is in the request's history.\n\nOpen it: {{link}}"},
	{Event: "approval_reassigned_requester", Label: "Sent to a different approver — requester told", Audience: "Requester",
		IncludeRequester: true,
		SubjectTemplate:  "{{number}} now waits on {{approver}}",
		BodyTemplate:     "The approval of {{number}} ({{amount}} to {{payee}}) was moved to {{approver}}. It now waits on them; the reason is in the request's history.\n\nOpen it: {{link}}"},
}

// upReqflowNotifications is migration v62, safe to re-run. It adds the three
// rules above after v61's, and makes request_cancelled tell the Accounts
// group too (V-req-10): an approver cancels only an approved request, which
// Accounts were told is waiting to be paid. The switch is flipped only on a
// row still holding its seeded recipients, so an administrator's own choice
// stands.
func upReqflowNotifications(tx *sql.Tx) error {
	if _, err := tx.Exec(`UPDATE notification_settings SET include_accounts=1, audience='Requester + Accounts group'
		WHERE event='request_cancelled' AND audience='Requester' AND include_requester=1 AND include_manager=0 AND include_accounts=0`); err != nil {
		return err
	}
	return seedNotificationSettings(tx, reqflowNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings)+
			len(balancePayableNotificationSettings)+len(paymentReversedNotificationSettings)+len(vendorBankChangedNotificationSettings)+
			len(verbalGiverNotificationSettings)+len(payuxNotificationSettings))
}
