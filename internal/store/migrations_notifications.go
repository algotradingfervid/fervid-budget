// migrations_notifications.go holds the seeded notification rules (event,
// recipients, email wording) and the migrations that add or reword them.
//
// Notification rules are admin-editable, so after the first seed a migration
// only ever adds new rows, or rewrites a row that still holds exactly the old
// default text.

package store

import (
	"database/sql"
	"fmt"
)

// defaultNotificationSettings are the twelve rules v7 seeds, in the order the
// admin notifications screen lists them. Templates use the {{token}} vocabulary
// substituted by internal/notify — never Go template syntax, because these
// strings are admin-editable and must never reach the Go template engine.
var defaultNotificationSettings = []NotificationSetting{
	{Event: "request_submitted", Label: "Request submitted", Audience: "Approver", IncludeManager: true,
		SubjectTemplate: "{{number}} needs your approval — {{amount}} to {{payee}}",
		BodyTemplate:    "{{requester}} raised {{number}} for {{amount}} to {{payee}}.\n\nProject: {{project}} / {{head}}\nNeeded by: {{needed_by}}\n\nOpen it: {{link}}"},
	{Event: "request_edited", Label: "Request edited before approval", Audience: "Approver", IncludeManager: true,
		SubjectTemplate: "{{number}} was edited and re-sent for approval",
		BodyTemplate:    "{{requester}} edited {{number}} and sent it back for your approval. It is now {{amount}} to {{payee}}.\n\nOpen it: {{link}}"},
	{Event: "request_returned", Label: "Returned for correction", Audience: "Requester", IncludeRequester: true,
		SubjectTemplate: "{{number}} was returned for correction",
		BodyTemplate:    "{{approver}} returned {{number}} for correction.\n\nOpen it: {{link}}"},
	{Event: "request_rejected", Label: "Rejected", Audience: "Requester", IncludeRequester: true,
		SubjectTemplate: "{{number}} was rejected",
		BodyTemplate:    "{{approver}} rejected {{number}} for {{amount}}. This is final.\n\nOpen it: {{link}}"},
	{Event: "request_approved", Label: "Approved", Audience: "Requester + Accounts group", IncludeRequester: true, IncludeAccounts: true,
		SubjectTemplate: "{{number}} approved — {{approved_amount}} to {{payee}}",
		BodyTemplate:    "{{approver}} approved {{number}} for {{approved_amount}} to {{payee}}.\n\nProject: {{project}} / {{head}}\nNeeded by: {{needed_by}}\n\nOpen it: {{link}}"},
	{Event: "request_urgent", Label: "Urgent request raised", Audience: "Approver immediately, Accounts on approval",
		IncludeManager: true, IncludeAccounts: true,
		SubjectTemplate: "URGENT: {{number}} — {{amount}} to {{payee}}",
		BodyTemplate:    "{{number}} is marked urgent.\n\n{{purpose}}\nNeeded by: {{needed_by}}\n\nOpen it: {{link}}"},
	{Event: "request_on_hold", Label: "Put on hold", Audience: "Requester", IncludeRequester: true,
		SubjectTemplate: "{{number}} was put on hold",
		BodyTemplate:    "Accounts put {{number}} on hold and needs more information before paying.\n\nOpen it: {{link}}"},
	{Event: "request_cancellation_requested", Label: "Cancellation requested", Audience: "Approver + assigned accountant",
		IncludeManager: true, IncludeAccounts: true,
		SubjectTemplate: "{{requester}} asked to cancel {{number}}",
		BodyTemplate:    "{{requester}} asked to cancel {{number}} ({{approved_amount}} to {{payee}}). Its approver, {{approver}}, accepts or declines the cancellation, and the payment is frozen until then.\n\nOpen it: {{link}}"},
	{Event: "payment_settled", Label: "Payment recorded and settled", Audience: "Requester + approver",
		IncludeRequester: true, IncludeManager: true,
		SubjectTemplate: "{{number}} has been paid — {{paid_amount}} to {{payee}}",
		BodyTemplate:    "{{number}} was paid {{paid_amount}} to {{payee}} and Accounts confirmed it as fully settled ({{approved_amount}} was approved). The request is now complete.\n\nTransferred to the bank: {{bank_amount}}\nDeducted: {{deductions}}\n\nOpen it: {{link}}"},
	{Event: "payment_partial_review", Label: "Partial payment sent for review", Audience: "Approver", IncludeManager: true,
		SubjectTemplate: "{{number}} was partly paid — your review is needed",
		BodyTemplate:    "{{number}} was approved for {{approved_amount}} but only {{paid_amount}} was paid to {{payee}}. Accept the difference or raise a concern.\n\nOpen it: {{link}}"},
	{Event: "reminder_pending", Label: "Pending reminder", Audience: "Whoever it is waiting on", IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}} is still waiting on you",
		BodyTemplate:    "{{number}} for {{amount}} has been pending since {{submitted_on}}.\n\nOpen it: {{link}}"},
	{Event: "reminder_stale_reservation", Label: "Stale reservation", Audience: "Assigned accountant", IncludeAccounts: true,
		SubjectTemplate: "Reminder: {{number}} is still reserved and unpaid",
		BodyTemplate:    "{{number}} has been in processing since {{processing_on}} with no settlement recorded.\n\nOpen it: {{link}}"},
}

// auditNotificationSettings are the nine rules added by v9. They are a separate
// list, not appended to defaultNotificationSettings, because v7 has already
// seeded installed databases and only a new migration reaches them.
//
// Like the first twelve, email is off by default (in-app only until an
// administrator turns it on), and the management recipient list is not used:
// an organisation that wants management copied sets the rule's own Cc list.
var auditNotificationSettings = []NotificationSetting{
	{Event: "request_withdrawn", Label: "Withdrawn by the requester", Audience: "Approver", IncludeManager: true,
		SubjectTemplate: "{{requester}} withdrew {{number}} — no approval needed",
		BodyTemplate:    "{{requester}} withdrew {{number}} ({{amount}} to {{payee}}) before it was decided. It has left your queue and needs nothing further from you.\n\nOpen it: {{link}}"},
	{Event: "request_reraised", Label: "Raised again after a rejection", Audience: "Approver", IncludeManager: true,
		SubjectTemplate: "{{number}} needs your approval — raised again after a rejection",
		BodyTemplate:    "{{requester}} raised {{number}} again after an earlier rejection. It is {{amount}} to {{payee}}.\n\nProject: {{project}} / {{head}}\nNeeded by: {{needed_by}}\n\nOpen it: {{link}}"},
	{Event: "request_unheld", Label: "Hold lifted", Audience: "Requester", IncludeRequester: true,
		SubjectTemplate: "{{number}} is off hold and back in the Accounts queue",
		BodyTemplate:    "Accounts lifted the hold on {{number}}. It is queued to be paid again and nothing more is needed from you.\n\nOpen it: {{link}}"},
	{Event: "reservation_released", Label: "Reservation released", Audience: "Requester + approver",
		IncludeRequester: true, IncludeManager: true,
		SubjectTemplate: "{{number}} is unclaimed again — the reservation was released",
		BodyTemplate:    "The accountant who had taken {{number}} ({{amount}} to {{payee}}) for processing released it. It is approved and back in the open queue for someone to pick up.\n\nOpen it: {{link}}"},
	{Event: "reservation_reassigned", Label: "Reservation handed to someone else", Audience: "Requester + approver + the new assignee",
		IncludeRequester: true, IncludeManager: true, IncludeAccounts: true,
		SubjectTemplate: "{{number}} is now being processed by someone else",
		BodyTemplate:    "{{number}} ({{amount}} to {{payee}}) stayed reserved and changed hands, so it never went back to the open queue.\n\nOpen it: {{link}}"},
	{Event: "payment_partial_accepted", Label: "Partial payment accepted", Audience: "Requester + assigned accountant",
		IncludeRequester: true, IncludeAccounts: true,
		SubjectTemplate: "{{number}} is closed — the shortfall was accepted",
		BodyTemplate:    "{{approver}} accepted that {{number}} was paid {{paid_amount}} against {{approved_amount}} approved. The balance will not be paid and the request is closed.\n\nOpen it: {{link}}"},
	{Event: "payment_partial_concern", Label: "Concern raised about a partial payment", Audience: "Assigned accountant", IncludeAccounts: true,
		SubjectTemplate: "{{approver}} raised a concern about the partial payment on {{number}}",
		BodyTemplate:    "{{approver}} is not satisfied with the shortfall on {{number}}: {{paid_amount}} paid against {{approved_amount}} approved. The request stays in review until the concern is answered.\n\nOpen it: {{link}}"},
	{Event: "request_cancellation_accepted", Label: "Cancellation accepted", Audience: "Requester + assigned accountant",
		IncludeRequester: true, IncludeAccounts: true,
		SubjectTemplate: "{{number}} was cancelled — the payment will not be made",
		BodyTemplate:    "{{approver}} accepted the ask to cancel {{number}} ({{approved_amount}} to {{payee}}). Nothing further will be paid against it.\n\nOpen it: {{link}}"},
	{Event: "request_cancellation_declined", Label: "Cancellation declined", Audience: "Requester + assigned accountant",
		IncludeRequester: true, IncludeAccounts: true,
		SubjectTemplate: "{{number}} stands — the cancellation was declined",
		BodyTemplate:    "{{approver}} declined the ask to cancel {{number}}. It is approved again for {{approved_amount}} to {{payee}} and the payment is no longer frozen.\n\nOpen it: {{link}}"},
}

// templateText is a rule's email subject and body.
type templateText struct{ Subject, Body string }

// oldSettlementTemplates are the four settlement rules exactly as v7 and v9
// seeded them, when they used {{amount}} (the amount requested) for the amount
// paid. v14 rewrites a rule only while it still reads exactly like this.
var oldSettlementTemplates = map[string]templateText{
	"payment_settled": {
		Subject: "{{number}} has been paid — {{amount}} to {{payee}}",
		Body:    "{{number}} was paid in full: {{amount}} to {{payee}}. The request is now complete.\n\nOpen it: {{link}}"},
	"payment_partial_review": {
		Subject: "{{number}} was partly paid — your review is needed",
		Body:    "{{number}} was approved for {{approved_amount}} but only {{amount}} was paid to {{payee}}. Accept the difference or raise a concern.\n\nOpen it: {{link}}"},
	"payment_partial_accepted": {
		Subject: "{{number}} is closed — the shortfall was accepted",
		Body:    "{{approver}} accepted that {{number}} was paid {{amount}} against {{approved_amount}} approved. The balance will not be paid and the request is closed.\n\nOpen it: {{link}}"},
	"payment_partial_concern": {
		Subject: "{{approver}} raised a concern about the partial payment on {{number}}",
		Body:    "{{approver}} is not satisfied with the shortfall on {{number}}: {{amount}} paid against {{approved_amount}} approved. The request stays in review until the concern is answered.\n\nOpen it: {{link}}"},
}

// upPaidAmountTemplates is migration v14: the four settlement rules switch to
// {{paid_amount}}, on rows still holding the old seeded text.
func upPaidAmountTemplates(tx *sql.Tx) error {
	return replaceDefaultTemplates(tx, "migration v14", oldSettlementTemplates)
}

// replaceDefaultTemplates rewrites each event's subject and body to its current
// seeded text, but only where the row still reads exactly like old, so an
// administrator's own wording is never touched. A fresh database and a
// migrated one end up identical, and a re-run matches nothing. label prefixes
// the error when an event has no seeded default.
func replaceDefaultTemplates(tx *sql.Tx, label string, old map[string]templateText) error {
	current := map[string]NotificationSetting{}
	for _, list := range [][]NotificationSetting{defaultNotificationSettings, auditNotificationSettings, reassignmentNotificationSettings, verbalApprovalNotificationSettings} {
		for _, n := range list {
			current[n.Event] = n
		}
	}
	for event, o := range old {
		want, ok := current[event]
		if !ok {
			return fmt.Errorf("%s: %s has no seeded default", label, event)
		}
		if _, err := tx.Exec(`UPDATE notification_settings SET subject_template=?, body_template=?
			WHERE event=? AND subject_template=? AND body_template=?`,
			want.SubjectTemplate, want.BodyTemplate, event, o.Subject, o.Body); err != nil {
			return err
		}
	}
	return nil
}

// reassignmentNotificationSettings are the two rules added by v11: tell the new
// approver when a request is reassigned to them, and tell the requester when an
// approver cancels their request. Email is off by default, as for v9's rules.
var reassignmentNotificationSettings = []NotificationSetting{
	// Not "needs your approval": a request can be reassigned while pending,
	// returned, awaiting a cancellation decision or in partial review, so the
	// wording says only what is true in all four. v13 carries this text onto
	// databases v11 already seeded.
	{Event: "approval_reassigned", Label: "Sent to a different approver", Audience: "The new approver", IncludeManager: true,
		SubjectTemplate: "{{number}} was reassigned to you as its approver",
		BodyTemplate:    "{{number}} ({{amount}} to {{payee}}) was reassigned to you. You are its approver now: whatever it is waiting on from its approver — the approval itself, a cancellation request or a partial-settlement review — is yours to decide, and if it was returned for correction it comes to you once it is resubmitted.\n\nRequested by: {{requester}}\nProject: {{project}} / {{head}}\nNeeded by: {{needed_by}}\n\nOpen it: {{link}}"},
	// v62 adds the Accounts group (V-req-10) on databases v11 already seeded.
	{Event: "request_cancelled", Label: "Cancelled by the approver", Audience: "Requester + Accounts group", IncludeRequester: true, IncludeAccounts: true,
		SubjectTemplate: "{{number}} was cancelled by {{approver}}",
		BodyTemplate:    "{{approver}} cancelled {{number}} ({{amount}} to {{payee}}). Nothing will be paid against it, and it needs nothing further from you.\n\nOpen it: {{link}}"},
}

// The approval_reassigned wording v11 seeded, kept so v13 can recognise a row
// nobody has edited.
const (
	v11ReassignedSubject = "{{number}} needs your approval — it was reassigned to you"
	v11ReassignedBody    = "{{number}} ({{amount}} to {{payee}}) was moved to you for approval.\n\nRequested by: {{requester}}\nProject: {{project}} / {{head}}\nNeeded by: {{needed_by}}\n\nOpen it: {{link}}"
)

// v11ReassignedTemplates is the v11 wording in the form replaceDefaultTemplates
// takes.
var v11ReassignedTemplates = map[string]templateText{
	"approval_reassigned": {Subject: v11ReassignedSubject, Body: v11ReassignedBody},
}

// upReassignedNotificationWording is migration v13: the approval_reassigned
// notice stops saying "needs your approval", on rows still holding the v11
// text.
func upReassignedNotificationWording(tx *sql.Tx) error {
	return replaceDefaultTemplates(tx, "migration v13", v11ReassignedTemplates)
}

// upReassignmentNotificationEvents is migration v11. It only adds rows, and
// its sort order continues where v9 stopped.
func upReassignmentNotificationEvents(tx *sql.Tx) error {
	return seedNotificationSettings(tx, reassignmentNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings))
}

// verbalApprovalNotificationSettings are the two rules added by v21 (CR-01,
// paid on verbal approval). Email is off by default, as for v9's rules.
//
// request_verbal_approval goes to Accounts even while the request is pending:
// audienceFor's pending/approved split applies only to request_urgent.
var verbalApprovalNotificationSettings = []NotificationSetting{
	{Event: "request_verbal_approval", Label: "Verbal approval recorded", Audience: "Approver + Accounts group",
		IncludeManager: true, IncludeAccounts: true,
		SubjectTemplate: "URGENT: {{number}} can be paid on a verbal approval — {{amount}} to {{payee}}",
		BodyTemplate:    "{{requester}} marked {{number}} ({{amount}} to {{payee}}) urgent and recorded a verbal approval from {{approver}}. Accounts may pay it now, from the Urgent · verbal approval tab. {{approver}} records the approval in the app when they are back.\n\n{{purpose}}\nNeeded by: {{needed_by}}\n\nOpen it: {{link}}"},
	{Event: "approval_to_record", Label: "Paid on verbal approval — approval to record", Audience: "Approver + requester",
		IncludeRequester: true, IncludeManager: true,
		SubjectTemplate: "{{number}} is being paid on your verbal approval — record your approval",
		BodyTemplate:    "Accounts is paying {{number}} ({{amount}} to {{payee}}) on the verbal approval {{approver}} gave. {{approver}}: record your approval in the app when you are back.\n\nOpen it: {{link}}"},
}

// upVerbalApprovalNotificationEvents is v21's notification step. It only adds
// rows, and its sort order continues where v11 stopped.
func upVerbalApprovalNotificationEvents(tx *sql.Tx) error {
	return seedNotificationSettings(tx, verbalApprovalNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings))
}

// accountsManagerNotificationSettings are the three rules added by v22
// (CR-03/05, Accounts review). Email is off by default, as for v9's rules.
//
// "Accounts" on accounts_review_needed means the Accounts Managers (holders of
// accounts_review:approve), and on request_assigned the assignee (the request's
// processing_by); internal/notify resolves both.
var accountsManagerNotificationSettings = []NotificationSetting{
	{Event: "accounts_review_needed", Label: "Approved — Accounts review needed", Audience: "Accounts Managers",
		IncludeAccounts: true,
		SubjectTemplate: "{{number}} needs Accounts review — {{approved_amount}} to {{payee}}",
		BodyTemplate:    "{{approver}} approved {{number}} for {{approved_amount}} to {{payee}}. Record any deductions and assign it to a colleague to pay.\n\nProject: {{project}} / {{head}}\nNeeded by: {{needed_by}}\n\nOpen it: {{link}}"},
	{Event: "request_assigned", Label: "Assigned for payment", Audience: "Assigned accountant",
		IncludeAccounts: true,
		SubjectTemplate: "{{number}} is assigned to you to pay — {{payee}}",
		BodyTemplate:    "{{number}} ({{approved_amount}} to {{payee}}) has been reviewed and assigned to you to pay. The amount to transfer and any deductions are on the request.\n\nOpen it: {{link}}"},
	{Event: "request_sent_back", Label: "Sent back from Accounts review", Audience: "Approver + requester",
		IncludeRequester: true, IncludeManager: true,
		SubjectTemplate: "{{number}} was sent back from Accounts review",
		BodyTemplate:    "The Accounts Manager sent {{number}} ({{amount}} to {{payee}}) back to {{approver}} with a comment. It is waiting on {{approver}} again.\n\nOpen it: {{link}}"},
}

// upAccountsManagerNotificationEvents is v22's notification step. It only adds
// rows, and its sort order continues where v21 stopped.
func upAccountsManagerNotificationEvents(tx *sql.Tx) error {
	return seedNotificationSettings(tx, accountsManagerNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings))
}

// mailOutboxNotificationSettings is the rule added by v26 (bug-hunt ruling
// R1-1): a request waiting in Accounts review is reminded, on the
// pending-approval schedule, to the Accounts Managers. "Accounts" on this rule
// means the holders of accounts_review:approve; internal/notify resolves it.
var mailOutboxNotificationSettings = []NotificationSetting{
	{Event: "reminder_accounts_review", Label: "Accounts review reminder", Audience: "Accounts Managers",
		IncludeAccounts: true,
		SubjectTemplate: "Reminder: {{number}} is still waiting for Accounts review",
		BodyTemplate:    "{{approver}} approved {{number}} ({{approved_amount}} to {{payee}}) and it is still waiting for Accounts review. Record any deductions and assign it to a colleague to pay.\n\nOpen it: {{link}}"},
}

// v14PaymentSettledTemplate is the payment_settled wording v14 left, which
// quoted only the gross paid amount (USR-14). v30 rewrites a row still
// holding it.
var v14PaymentSettledTemplate = map[string]templateText{
	"payment_settled": {
		Subject: "{{number}} has been paid — {{paid_amount}} to {{payee}}",
		Body:    "{{number}} was paid {{paid_amount}} to {{payee}} and Accounts confirmed it as fully settled ({{approved_amount}} was approved). The request is now complete.\n\nOpen it: {{link}}"},
}

// upMailHousekeeping is migration v30. It adds partial indexes for the mail
// worker's per-pass housekeeping (requeue stale claims, prune old sent and
// failed emails) and the failed-email list (JOB-05), and makes the
// payment_settled email say what was transferred and what was deducted
// (R2-16), on a row still holding the v14 text.
func upMailHousekeeping(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE INDEX IF NOT EXISTS idx_mail_outbox_sending ON mail_outbox(claimed_at) WHERE status='sending';
CREATE INDEX IF NOT EXISTS idx_mail_outbox_sent ON mail_outbox(sent_at) WHERE status='sent';
CREATE INDEX IF NOT EXISTS idx_mail_outbox_failed ON mail_outbox(failed_at) WHERE status='failed';`); err != nil {
		return err
	}
	return replaceDefaultTemplates(tx, "migration v30", v14PaymentSettledTemplate)
}

// v7CancellationRequestedTemplate is the request_cancellation_requested
// wording v7 seeded. Its "until you accept or decline" was wrong for the
// accountant copied on it, who cannot decide (USR-09); v45 rewrites a row
// still holding it.
var v7CancellationRequestedTemplate = map[string]templateText{
	"request_cancellation_requested": {
		Subject: "{{requester}} asked to cancel {{number}}",
		Body:    "{{requester}} asked to cancel {{number}} ({{approved_amount}} to {{payee}}). The payment is frozen until you accept or decline.\n\nOpen it: {{link}}"},
}

// upNotificationTidy is migration v45 (R4-6, USR-09), safe to re-run.
//   - notification_replaced keeps a tombstone of each reminder a newer one
//     replaced, so its old link can say so (AddNotification).
//   - Two partial indexes let the daily cleanup delete in small batches
//     (PruneReadNotifications).
//   - Each person is left one unread reminder per request and event, the
//     newest, as new reminders now do, so the bell is not still carrying a
//     reminder a day from before.
//   - The cancellation-requested notice names the approver as the one who
//     decides, on a row still holding the v7 text.
func upNotificationTidy(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS notification_replaced (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL,
  replaced_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_notification_replaced_at ON notification_replaced(replaced_at);
CREATE INDEX IF NOT EXISTS idx_notifications_read_created ON notifications(created_at) WHERE read_at IS NOT NULL;`); err != nil {
		return err
	}
	const twins = ` FROM notifications
		WHERE kind='reminder' AND read_at IS NULL AND request_id IS NOT NULL
		  AND EXISTS(SELECT 1 FROM notifications n
		             WHERE n.user_id=notifications.user_id AND n.request_id=notifications.request_id
		               AND n.event=notifications.event AND n.read_at IS NULL AND n.id>notifications.id)`
	if _, err := tx.Exec(`INSERT OR IGNORE INTO notification_replaced(id,user_id) SELECT id,user_id` + twins); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE` + twins); err != nil {
		return err
	}
	return replaceDefaultTemplates(tx, "migration v45", v7CancellationRequestedTemplate)
}

// balanceClosedNotificationSettings is the rule added by v37 (round 3,
// ACCOUNTS-Q3): a partly paid request was closed with its balance unpaid
// (CloseBalance). It goes to the requester and the approver, but never to
// whichever of them closed it: internal/app leaves the closer out. Email is
// off by default, as for v9's rules.
var balanceClosedNotificationSettings = []NotificationSetting{
	{Event: "payment_balance_closed", Label: "Balance closed unpaid", Audience: "Requester + approver",
		IncludeRequester: true, IncludeManager: true,
		SubjectTemplate: "{{number}} is closed — the rest of the balance will not be paid",
		BodyTemplate:    "{{number}} was paid {{paid_amount}} against {{approved_amount}} approved, and it is now closed: the rest will not be paid. The reason is in the request's history.\n\nOpen it: {{link}}"},
}

// upBalanceClosedNotification is migration v37. It only adds the rule, after
// v34's. Safe to re-run.
func upBalanceClosedNotification(tx *sql.Tx) error {
	return seedNotificationSettings(tx, balanceClosedNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings))
}

// balancePayableNotificationSettings is the rule added by v48 (round 4,
// USR-10): the approver kept a partly paid request's balance payable
// (ContinuePartial), so it is back to be paid. The requester learns of the
// short payment and that the rest is still coming; Accounts that it is theirs
// to pay again. internal/app leaves out the approver who decided. Email is off
// by default, as for v9's rules.
var balancePayableNotificationSettings = []NotificationSetting{
	{Event: "payment_balance_payable", Label: "Balance kept payable", Audience: "Requester + Accounts group",
		IncludeRequester: true, IncludeAccounts: true,
		SubjectTemplate: "{{number}} is payable again — the rest of the balance is still to be paid",
		BodyTemplate:    "{{number}} was paid {{paid_amount}} against {{approved_amount}} approved. {{approver}} kept the rest still payable on the same approval, so it is back with Accounts to pay. The reason is in the request's history.\n\nOpen it: {{link}}"},
}

// upBalancePayableNotification is migration v48. It only adds the rule, after
// v40's. Safe to re-run.
func upBalancePayableNotification(tx *sql.Tx) error {
	return seedNotificationSettings(tx, balancePayableNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings))
}

// seedNotificationSettings inserts event rules without ever overwriting one.
//
// ON CONFLICT DO NOTHING, never DO UPDATE: an installed database has an
// administrator's edits in these columns — their own recipients, their own
// wording, email switched on — and a re-seed would silently reset every one of
// them. That makes the whole function safe to run twice, which is what lets a
// migration be re-applied after a user_version reset.
//
// startOrder is the sort_order already in use, so a later migration's events
// land after the earlier ones on the admin screen instead of interleaving.
func seedNotificationSettings(tx *sql.Tx, rows []NotificationSetting, startOrder int) error {
	for i, n := range rows {
		if _, err := tx.Exec(`INSERT INTO notification_settings
			(event,label,audience,email_enabled,to_recipients,cc_recipients,include_requester,include_manager,include_accounts,subject_template,body_template,sort_order)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(event) DO NOTHING`,
			n.Event, n.Label, n.Audience, boolInt(n.EmailEnabled), n.ToRecipients, n.CcRecipients,
			boolInt(n.IncludeRequester), boolInt(n.IncludeManager), boolInt(n.IncludeAccounts),
			n.SubjectTemplate, n.BodyTemplate, startOrder+i+1); err != nil {
			return err
		}
	}
	return nil
}

// upAuditNotificationEvents is migration v9. It only adds rows, after v7's
// twelve.
func upAuditNotificationEvents(tx *sql.Tx) error {
	return seedNotificationSettings(tx, auditNotificationSettings, len(defaultNotificationSettings))
}

// upNotifications is migration v7: it creates notification_settings and the
// in-app notifications table, and seeds the first twelve rules. app_settings
// already exists (v3).
func upNotifications(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS notification_settings (
  event             TEXT PRIMARY KEY,
  label             TEXT NOT NULL DEFAULT '',
  audience          TEXT NOT NULL DEFAULT '',
  email_enabled     INTEGER NOT NULL DEFAULT 0,
  to_recipients     TEXT NOT NULL DEFAULT '',
  cc_recipients     TEXT NOT NULL DEFAULT '',
  include_requester INTEGER NOT NULL DEFAULT 0,
  include_manager   INTEGER NOT NULL DEFAULT 0,
  include_accounts  INTEGER NOT NULL DEFAULT 0,
  subject_template  TEXT NOT NULL DEFAULT '',
  body_template     TEXT NOT NULL DEFAULT '',
  sort_order        INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS notifications (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id),
  event      TEXT NOT NULL,
  kind       TEXT NOT NULL DEFAULT 'activity',
  request_id INTEGER,
  title      TEXT NOT NULL,
  body       TEXT NOT NULL DEFAULT '',
  href       TEXT NOT NULL DEFAULT '',
  read_at    DATETIME,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_notifications_user_unread ON notifications(user_id, read_at, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_notifications_request ON notifications(request_id);`); err != nil {
		return err
	}
	return seedNotificationSettings(tx, defaultNotificationSettings, 0)
}

// v9UnheldTemplate is the request_unheld wording v9 seeded. The queue it
// names is headed "Accounts queue" everywhere now; v55 rewrites a row still
// holding the old text.
var v9UnheldTemplate = map[string]templateText{
	"request_unheld": {
		Subject: "{{number}} is off hold and back in the payment queue",
		Body:    "Accounts lifted the hold on {{number}}. It is queued to be paid again and nothing more is needed from you.\n\nOpen it: {{link}}"},
}

// upAccountsQueueWording is migration v55, safe to re-run: the hold-lifted
// subject names the Accounts queue, on a row nobody has edited.
func upAccountsQueueWording(tx *sql.Tx) error {
	return replaceDefaultTemplates(tx, "migration v55", v9UnheldTemplate)
}

// paymentReversedNotificationSettings is the rule added by v54: an Admin or
// Accounts Manager reversed a payment recorded against a request, so the
// request is back to be paid. The requester and the approver learn that what
// they were told was paid has been undone. Email is off by default, as for
// v9's rules.
var paymentReversedNotificationSettings = []NotificationSetting{
	{Event: "payment_reversed", Label: "Payment reversed", Audience: "Requester + approver",
		IncludeRequester: true, IncludeManager: true,
		SubjectTemplate: "{{number}}: a payment of {{reversed_amount}} was reversed and will be paid again",
		BodyTemplate:    "The payment of {{reversed_amount}} to {{payee}} recorded against {{number}} was reversed. The request is back with Accounts to be paid again. The reason is in the request's history.\n\nOpen it: {{link}}"},
}

// upPaymentReverse is migration v54. It gives payment:reverse to the system
// Admin role and to every Accounts Manager role, adding only, so an
// administrator's other changes survive; then adds the "payment reversed" rule
// after v48's. Safe to re-run.
//
// The Accounts Manager role is not a system role and may have been renamed,
// so it is found by what makes it one, accounts_review:approve (the grant
// the Accounts Manager notices are addressed by), not by its name.
func upPaymentReverse(tx *sql.Tx) error {
	if _, err := tx.Exec(`INSERT OR IGNORE INTO role_permissions(role_id,resource,action)
		SELECT id,'payment','reverse' FROM roles WHERE is_system=1 AND lower(name)='admin'
		UNION SELECT role_id,'payment','reverse' FROM role_permissions WHERE resource='accounts_review' AND action='approve'`); err != nil {
		return err
	}
	return seedNotificationSettings(tx, paymentReversedNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings)+
			len(balancePayableNotificationSettings))
}

// vendorBankChangedNotificationSettings is the rule added by v57: a vendor's
// payment destination (account name, account number, IFSC or UPI ID) was
// changed. The Accounts Managers and administrators are told (the Accounts
// switch; see notify.NotifyVendorBankChanged), so a change nobody asked for
// is caught before money goes to it. Email is off by default, as for v9's
// rules.
var vendorBankChangedNotificationSettings = []NotificationSetting{
	{Event: "vendor_bank_changed", Label: "Vendor bank details changed", Audience: "Accounts Managers and administrators",
		IncludeAccounts: true,
		SubjectTemplate: "{{payee}}: bank details changed",
		BodyTemplate:    "The bank account or UPI details of {{payee}} were changed. Check the new details with the vendor before the next payment; whoever pays them is asked to confirm they did.\n\nOpen the vendor: {{link}}"},
}

// upVendorBankChange is migration v57 (V-pay-01, V-adm-13), safe to re-run.
// Vendors get a bank revision and who last changed their payment destination
// and when; payments get the destination they were paid to, and whether the
// payer confirmed a recent change with the vendor. Existing rows keep the
// defaults: no recorded change, and no recorded destination (it was never
// stored, and today's vendor details may not be where the money went). Then
// the "vendor bank details changed" rule is added after v54's.
func upVendorBankChange(tx *sql.Tx) error {
	for _, c := range []struct{ table, col, def string }{
		{"vendors", "bank_revision", "INTEGER NOT NULL DEFAULT 0"},
		{"vendors", "bank_changed_at", "DATETIME"},
		{"vendors", "bank_changed_by", "INTEGER REFERENCES users(id)"},
		{"payments", "paid_to_account_name", "TEXT NOT NULL DEFAULT ''"},
		{"payments", "paid_to_account_number", "TEXT NOT NULL DEFAULT ''"},
		{"payments", "paid_to_ifsc", "TEXT NOT NULL DEFAULT ''"},
		{"payments", "paid_to_upi", "TEXT NOT NULL DEFAULT ''"},
		{"payments", "paid_to_confirmed_change", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := addColumnIfMissing(tx, c.table, c.col, c.def); err != nil {
			return err
		}
	}
	return seedNotificationSettings(tx, vendorBankChangedNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings)+
			len(balancePayableNotificationSettings)+len(paymentReversedNotificationSettings))
}
