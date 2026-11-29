package store

import "database/sql"

// approvalToRecordReminderSettings is the rule added by v40 (JOB-07): a
// request Accounts paid on a verbal approval that the approver has not yet
// recorded is reminded in its own words. The pending-approval reminder said
// such a request "has been pending", even once it was paid and complete. The
// wording is neutral, not "you gave": when the approver can no longer see the
// request, the other approvers get it in their place.
var approvalToRecordReminderSettings = []NotificationSetting{
	{Event: "reminder_approval_to_record", Label: "Approval to record reminder", Audience: "Approver", IncludeManager: true,
		SubjectTemplate: "Reminder: the verbal approval for {{number}} has not been recorded yet",
		BodyTemplate:    "Accounts paid {{number}} ({{amount}} to {{payee}}) on a verbal approval, and the verbal approval for {{number}} has not been recorded yet. Record it in the app.\n\nOpen it: {{link}}"},
}

// upReminderWait is migration v40.
//   - payment_requests.reminder_wait_from: when the current reminder wait
//     began, if later than the request's submission or approval. An edit, a
//     reassignment or a send-back stamps it, so the next reminder comes only
//     after the full first wait (JOB-01). A pending request an older build
//     edited, reassigned or sent back since it was submitted, and has not
//     reminded since, gets the latest of those audit rows' times, so the
//     upgrade does not make it due at once. Only empty stamps are filled, so
//     a re-run changes nothing.
//   - the record-approval reminder rule. These reminders went out under the
//     pending-approval rule until now, so the new rule starts with that rule's
//     delivery settings (email, recipients) and its own wording. A rule that
//     is already there is left alone, so a re-run keeps an admin's edits.
func upReminderWait(tx *sql.Tx) error {
	if err := addColumnIfMissing(tx, "payment_requests", "reminder_wait_from", "DATETIME"); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE payment_requests AS r SET reminder_wait_from=(
		  SELECT MAX(a.created_at) FROM audit_log a
		  WHERE a.entity_type='payment_request' AND a.entity_id=r.id
		    AND a.action IN ('update','approval_reassign','accounts_return') AND a.created_at > r.submitted_at)
		WHERE r.status='pending' AND r.reminder_last_sent IS NULL AND r.reminder_wait_from IS NULL
		  AND EXISTS(SELECT 1 FROM audit_log a WHERE a.entity_type='payment_request' AND a.entity_id=r.id
		    AND a.action IN ('update','approval_reassign','accounts_return') AND a.created_at > r.submitted_at)`); err != nil {
		return err
	}
	n := approvalToRecordReminderSettings[0]
	order := len(defaultNotificationSettings) + len(auditNotificationSettings) + len(reassignmentNotificationSettings) +
		len(verbalApprovalNotificationSettings) + len(accountsManagerNotificationSettings) + len(mailOutboxNotificationSettings) +
		len(holdAnsweredNotificationSettings) + len(balanceClosedNotificationSettings)
	if _, err := tx.Exec(`INSERT INTO notification_settings
		(event,label,audience,email_enabled,to_recipients,cc_recipients,include_requester,include_manager,include_accounts,subject_template,body_template,sort_order)
		SELECT ?,?,?,email_enabled,to_recipients,cc_recipients,include_requester,include_manager,include_accounts,?,?,?
		FROM notification_settings WHERE event='reminder_pending'
		ON CONFLICT(event) DO NOTHING`, n.Event, n.Label, n.Audience, n.SubjectTemplate, n.BodyTemplate, order+1); err != nil {
		return err
	}
	return seedNotificationSettings(tx, approvalToRecordReminderSettings, order)
}
