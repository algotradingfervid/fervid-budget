package store

import "database/sql"

// verbalGiverNotificationSettings are the two rules added by v59: a verbal
// approval disputed by the person it names (decision 9), told to everyone
// in Accounts, the Accounts Managers and the administrators; and a request
// withdrawn after a verbal approval was recorded on it (V-req-09), told to
// those who were told it could be paid. Email is off by default, as for
// v9's rules. internal/notify resolves who "Accounts" is on each.
var verbalGiverNotificationSettings = []NotificationSetting{
	{Event: "verbal_approval_disputed", Label: "Verbal approval disputed", Audience: "Accounts group + Accounts Managers + administrators",
		IncludeAccounts: true,
		SubjectTemplate: "{{number}}: {{approver}} says they did not give the verbal approval it was paid on",
		BodyTemplate:    "{{approver}} disputed the verbal approval Accounts took {{number}} ({{amount}} to {{payee}}) on: they say they did not approve it. Their note is in the request's history. Check what was paid and whether it can be stopped or recovered.\n\nOpen it: {{link}}"},
	{Event: "request_withdrawn_verbal", Label: "Withdrawn after a verbal approval — do not pay", Audience: "Those who may pay on a verbal approval",
		IncludeAccounts: true,
		SubjectTemplate: "{{number}} was withdrawn — do not pay it on the verbal approval",
		BodyTemplate:    "{{requester}} withdrew {{number}} ({{amount}} to {{payee}}). It had a verbal approval from {{approver}}, so it could be paid from the Urgent · verbal approval tab. Do not pay it; if a transfer has started, stop it.\n\nOpen it: {{link}}"},
}

// upVerbalGiver is migration v59, safe to re-run. It stores who gave a verbal
// approval (payment_requests.verbal_approver_id) and whether they disputed
// it (verbal_disputed_at, verbal_dispute_note), and adds the two rules
// above after v57's.
//
// The giver of each stored verbal approval is back-filled from the history:
// for a verbal pay-out (reserve_verbal) the approver it was taken on, as
// that row recorded it (approved_by), unless the request was approved in the
// app after it; for money recorded as paid earlier on a verbal approval
// (paid_on_verbal set with no such row), who approved it in the app; for a
// verbal approval not yet paid on, the approver, since moving a pending
// request to another approver has always forgotten its verbal approval.
//
// A verbal pay-out still waiting to be recorded whose approval an earlier
// reassignment moved away from its giver (V-req-01) goes back to the giver
// while they are active, with a history line saying why: only they may
// record it now (decision 7).
func upVerbalGiver(tx *sql.Tx) error {
	for _, c := range []struct{ col, def string }{
		{"verbal_approver_id", "INTEGER REFERENCES users(id)"},
		{"verbal_disputed_at", "TIMESTAMP"},
		{"verbal_dispute_note", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumnIfMissing(tx, "payment_requests", c.col, c.def); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE payment_requests SET verbal_approver_id=COALESCE(
		CASE WHEN paid_on_verbal=1 THEN (SELECT json_extract(a.after_json,'$.approved_by') FROM audit_log a
			WHERE a.entity_type='payment_request' AND a.entity_id=payment_requests.id AND a.action='reserve_verbal'
			AND a.id > COALESCE((SELECT MAX(b.id) FROM audit_log b WHERE b.entity_type='payment_request'
				AND b.entity_id=payment_requests.id AND b.action='approve'),0)
			ORDER BY a.id DESC LIMIT 1) END,
		CASE WHEN paid_on_verbal=1 THEN approved_by END,
		manager_id)
		WHERE verbal_approver_id IS NULL AND (COALESCE(verbal_on,'')<>'' OR paid_on_verbal=1)`); err != nil {
		return err
	}
	if err := restoreVerbalGiverTx(tx); err != nil {
		return err
	}
	return seedNotificationSettings(tx, verbalGiverNotificationSettings,
		len(defaultNotificationSettings)+len(auditNotificationSettings)+len(reassignmentNotificationSettings)+
			len(verbalApprovalNotificationSettings)+len(accountsManagerNotificationSettings)+len(mailOutboxNotificationSettings)+
			len(holdAnsweredNotificationSettings)+len(balanceClosedNotificationSettings)+len(approvalToRecordReminderSettings)+
			len(balancePayableNotificationSettings)+len(paymentReversedNotificationSettings)+len(vendorBankChangedNotificationSettings))
}

// restoreVerbalGiverTx is v59's second step: each verbal pay-out still to be
// recorded that sits with someone other than its active giver goes back to
// the giver, with a history row (actor "System").
func restoreVerbalGiverTx(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT r.id, r.manager_id, COALESCE(mu.name,''), r.verbal_approver_id, COALESCE(gu.name,'')
		FROM payment_requests r JOIN users gu ON gu.id=r.verbal_approver_id LEFT JOIN users mu ON mu.id=r.manager_id
		WHERE r.paid_on_verbal=1 AND r.approval_recorded_at IS NULL AND r.verbal_disputed_at IS NULL AND r.status<>'cancelled'
		AND r.verbal_approver_id<>r.manager_id AND gu.active=1 AND r.verbal_approver_id<>r.requester_id
		ORDER BY r.id`)
	if err != nil {
		return err
	}
	type move struct {
		id, from, to   int64
		fromName, name string
	}
	var moves []move
	for rows.Next() {
		var m move
		if err := rows.Scan(&m.id, &m.from, &m.fromName, &m.to, &m.name); err != nil {
			rows.Close()
			return err
		}
		moves = append(moves, m)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, m := range moves {
		if _, err := tx.Exec(`UPDATE payment_requests SET manager_id=?, updated_at=CURRENT_TIMESTAMP WHERE id=? AND manager_id=?`, m.to, m.id, m.from); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO audit_log(actor_id,actor_name,action,entity_type,entity_id,summary,before_json,after_json)
			VALUES(NULL,'System','verbal_giver_restored','payment_request',?,?,json_object('ManagerID',?),json_object('ManagerID',?))`,
			m.id, "The approval to record went back to "+m.name+", who gave the verbal approval it was paid on; only they can record it. An earlier reassignment had moved it to "+m.fromName+".",
			m.from, m.to); err != nil {
			return err
		}
	}
	return nil
}
