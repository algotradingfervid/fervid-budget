package store

import "database/sql"

// The dispute notice's wording (F1, migration v72). As v59 seeded it, the
// notice to Accounts, the Accounts Managers and the administrators said the
// request "was paid on" the verbal approval and asked them to "check what was
// paid", also when Accounts had only reserved it and nothing was paid. It now
// says what the dispute left through {{dispute_outcome}} (store
// DisputeOutcome): money paid to chase, or nothing paid and the request back
// with its approver.
const (
	v72DisputeSubject = "{{number}}: {{approver}} says they did not give the verbal approval Accounts took it on"
	v72DisputeBody    = "{{approver}} disputed the verbal approval Accounts took {{number}} ({{amount}} to {{payee}}) on: they say they did not approve it. Their note is in the request's history. {{dispute_outcome}}\n\nOpen it: {{link}}"
)

// v72OldDisputeTemplate is the dispute notice exactly as v59 seeded it; v72
// rewrites a row only while it still reads like this, so an administrator's
// own wording stands.
var v72OldDisputeTemplate = templateText{
	Subject: "{{number}}: {{approver}} says they did not give the verbal approval it was paid on",
	Body:    "{{approver}} disputed the verbal approval Accounts took {{number}} ({{amount}} to {{payee}}) on: they say they did not approve it. Their note is in the request's history. Check what was paid and whether it can be stopped or recovered.\n\nOpen it: {{link}}",
}

// upDisputeWording is migration v72, safe to re-run: the dispute notice, on
// a row nobody has edited, takes the wording above.
func upDisputeWording(tx *sql.Tx) error {
	_, err := tx.Exec(`UPDATE notification_settings SET subject_template=?, body_template=?
		WHERE event='verbal_approval_disputed' AND subject_template=? AND body_template=?`,
		v72DisputeSubject, v72DisputeBody, v72OldDisputeTemplate.Subject, v72OldDisputeTemplate.Body)
	return err
}
