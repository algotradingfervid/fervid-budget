package store

import "database/sql"

// selfReviewNotificationSettings are the rules added by v80. Email is off by
// default, as for v9's rules.
//   - accounts_review_exception_used: an Accounts Manager completed the
//     Accounts review of a request they approved, under the
//     separation-of-duties exception (SettingSelfReviewException). Told to
//     the Accounts Managers and the administrators, never the one who used
//     it.
var selfReviewNotificationSettings = []NotificationSetting{
	{Event: "accounts_review_exception_used", Label: "Accounts review done under the separation-of-duties exception",
		Audience: "Accounts Managers + administrators", IncludeAccounts: true,
		SubjectTemplate: "{{number}}: {{actor}} reviewed a request they approved",
		BodyTemplate:    "{{actor}} approved {{number}} ({{amount}} to {{payee}}) and also completed its Accounts review, under the separation-of-duties exception switched on in Configuration. Their reason is in the request's history.\n\nOpen it: {{link}}"},
}

// upSelfReview is migration v80, safe to re-run. It adds the
// separation-of-duties exception for Accounts review:
//   - the accounts_review_self_exception setting, off ("0") unless already set;
//   - payment_requests.self_review_by, self_review_at and self_review_reason:
//     who completed the latest Accounts review of a request they approved,
//     when, and why; self_review_told is 0 until the administrators' notice
//     about it is queued;
//   - a trigger that clears those four columns whenever the request goes
//     back to be approved or reviewed again (draft, pending, returned or
//     accounts_review), so they always describe the latest review;
//   - the notification rule above, after v69's.
func upSelfReview(tx *sql.Tx) error {
	if _, err := tx.Exec(`INSERT INTO app_settings(key,value) VALUES('accounts_review_self_exception','0') ON CONFLICT(key) DO NOTHING`); err != nil {
		return err
	}
	for _, c := range [][2]string{
		{"self_review_by", "INTEGER REFERENCES users(id)"},
		{"self_review_at", "TIMESTAMP"},
		{"self_review_reason", "TEXT NOT NULL DEFAULT ''"},
		{"self_review_told", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := addColumnIfMissing(tx, "payment_requests", c[0], c[1]); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TRIGGER IF NOT EXISTS self_review_clear AFTER UPDATE OF status ON payment_requests
WHEN NEW.status IN ('draft','pending','returned','accounts_review') AND NEW.self_review_by IS NOT NULL
BEGIN
  UPDATE payment_requests SET self_review_by=NULL, self_review_at=NULL, self_review_reason='', self_review_told=0 WHERE id=NEW.id;
END`); err != nil {
		return err
	}
	return seedNotificationSettings(tx, selfReviewNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings)+
			len(balancePayableNotificationSettings)+len(paymentReversedNotificationSettings)+len(vendorBankChangedNotificationSettings)+
			len(verbalGiverNotificationSettings)+len(payuxNotificationSettings)+len(reqflowNotificationSettings)+
			len(verbalLapseNotificationSettings)+len(reversalReviewNotificationSettings)+len(noticesNotificationSettings))
}
