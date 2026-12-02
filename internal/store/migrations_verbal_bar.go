package store

import "database/sql"

// verbalLapseNotificationSettings is the rule added by v66: a verbal
// approval Accounts were told they may pay on no longer stands (an edit, a
// return, a reassignment, a send-back, a rejection, a cancellation, a
// dispute, or urgency switched off). It goes to those told "Accounts may pay
// it now" (request_verbal_approval) who may pay on a verbal approval; a
// withdrawal keeps its own wording (request_withdrawn_verbal). Email is off
// by default, as for v9's rules.
var verbalLapseNotificationSettings = []NotificationSetting{
	{Event: "verbal_approval_lapsed", Label: "Verbal approval no longer stands — do not pay on it", Audience: "Those told it could be paid on a verbal approval",
		IncludeAccounts: true,
		SubjectTemplate: "{{number}} can no longer be paid on the verbal approval",
		BodyTemplate:    "You were told {{number}} ({{amount}} to {{payee}}) could be paid on a verbal approval. That verbal approval no longer stands: the request was changed, sent back, moved, disputed, or urgency was switched off. It is now {{status}}. Do not pay it on that verbal approval; if a transfer has started, stop it. The reason is in the request's history.\n\nOpen it: {{link}}"},
}

// upVerbalBar is migration v66, safe to re-run.
//
// It adds the dispute bar to payment_requests (verbal_bar_at, verbal_bar_by,
// verbal_bar_note): once the giver of a verbal approval disputes it, the
// request is never paid on a verbal approval again (a-L02). The bar is not a
// verbal-approval column, so clearVerbalApprovalSQL leaves it. Every request
// whose history has a dispute_verbal row is barred from that row, with the
// note it recorded, so a dispute an earlier release forgot is on record again.
//
// It adds notifications.resolved_at, set when the verbal approval a
// request_verbal_approval notice announced no longer stands (a-L06), and the
// rule above after v62's.
func upVerbalBar(tx *sql.Tx) error {
	for _, c := range []struct{ table, col, def string }{
		{"payment_requests", "verbal_bar_at", "TIMESTAMP"},
		{"payment_requests", "verbal_bar_by", "INTEGER REFERENCES users(id)"},
		{"payment_requests", "verbal_bar_note", "TEXT NOT NULL DEFAULT ''"},
		{"notifications", "resolved_at", "TIMESTAMP"},
	} {
		if err := addColumnIfMissing(tx, c.table, c.col, c.def); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE payment_requests SET
		verbal_bar_at=(SELECT a.created_at FROM audit_log a WHERE a.entity_type='payment_request' AND a.entity_id=payment_requests.id AND a.action='dispute_verbal' ORDER BY a.id LIMIT 1),
		verbal_bar_by=(SELECT a.actor_id FROM audit_log a WHERE a.entity_type='payment_request' AND a.entity_id=payment_requests.id AND a.action='dispute_verbal' ORDER BY a.id LIMIT 1),
		verbal_bar_note=COALESCE((SELECT json_extract(a.after_json,'$.VerbalDisputeNote') FROM audit_log a WHERE a.entity_type='payment_request' AND a.entity_id=payment_requests.id AND a.action='dispute_verbal' ORDER BY a.id LIMIT 1), verbal_dispute_note, '')
		WHERE verbal_bar_at IS NULL AND id IN (SELECT entity_id FROM audit_log WHERE entity_type='payment_request' AND action='dispute_verbal')`); err != nil {
		return err
	}
	// A dispute with no history row (made by hand, or older than the audit
	// row) still bars.
	if _, err := tx.Exec(`UPDATE payment_requests SET verbal_bar_at=verbal_disputed_at, verbal_bar_by=verbal_approver_id, verbal_bar_note=verbal_dispute_note
		WHERE verbal_bar_at IS NULL AND verbal_disputed_at IS NOT NULL`); err != nil {
		return err
	}
	return seedNotificationSettings(tx, verbalLapseNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings)+
			len(balancePayableNotificationSettings)+len(paymentReversedNotificationSettings)+len(vendorBankChangedNotificationSettings)+
			len(verbalGiverNotificationSettings)+len(payuxNotificationSettings)+len(reqflowNotificationSettings))
}
