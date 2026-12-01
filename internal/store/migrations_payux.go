package store

import "database/sql"

// payuxNotificationSettings are the three rules added by v61 (journeys round
// 2, payments). Email is off by default, as for v9's rules.
//
//   - payment_installment_paid: part of a request was paid as an installment,
//     so the requester, whom vendors ask, learns what has gone out so far
//     (decision 5).
//   - accounts_review_balance: a partly paid request's balance is back in
//     Accounts review, after an installment or a reversal, told in its own
//     words rather than the approval's (V-pay-20). "Accounts" means the
//     Accounts Managers, as on accounts_review_needed.
//   - payment_reversed_accounts: a payment was reversed, told to the person
//     who recorded it and to whoever held the request until the reversal ended
//     their reservation (decision 3). "Accounts" means those two people,
//     which internal/app names one at a time as the holder.
var payuxNotificationSettings = []NotificationSetting{
	{Event: "payment_installment_paid", Label: "Installment paid", Audience: "Requester",
		IncludeRequester: true,
		SubjectTemplate:  "{{number}}: part of it was paid — {{paid_amount}} of {{approved_amount}} so far",
		BodyTemplate:     "Accounts paid part of {{number}} to {{payee}}. {{paid_amount}} of the approved {{approved_amount}} has been paid so far, and the balance will be paid later on the same approval.\n\nOpen it: {{link}}"},
	{Event: "accounts_review_balance", Label: "Balance back for Accounts review", Audience: "Accounts Managers",
		IncludeAccounts: true,
		SubjectTemplate: "{{number}}'s balance is back for Accounts review — {{paid_amount}} of {{approved_amount}} paid",
		BodyTemplate:    "{{number}} ({{payee}}) is back in Accounts review with a balance to pay: {{paid_amount}} of the approved {{approved_amount}} has been paid so far. Check its deductions and assign it to a colleague to pay the balance. Why it came back is in the request's history.\n\nOpen it: {{link}}"},
	{Event: "payment_reversed_accounts", Label: "Payment reversed — told to Accounts", Audience: "Payer + accountant who held it",
		IncludeAccounts: true,
		SubjectTemplate: "{{number}}: a payment of {{reversed_amount}} was reversed",
		BodyTemplate:    "A payment of {{reversed_amount}} to {{payee}} recorded against {{number}} was reversed, so the request is back to be paid again and any reservation on it has ended. A payment form you still have open on it will not save. The reason is in the request's history.\n\nOpen it: {{link}}"},
}

// upPayuxNotifications is migration v61. It only adds the three rules, after
// v59's. Safe to re-run.
func upPayuxNotifications(tx *sql.Tx) error {
	return seedNotificationSettings(tx, payuxNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings)+
			len(balancePayableNotificationSettings)+len(paymentReversedNotificationSettings)+len(vendorBankChangedNotificationSettings)+
			len(verbalGiverNotificationSettings))
}
