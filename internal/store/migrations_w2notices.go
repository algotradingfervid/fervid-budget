package store

import "database/sql"

// v79OldRejectedBody is the rejected notice exactly as v7 seeded it. It named
// the approver as the one who rejected, also when an administrator rejected a
// returned request (N2); v79 rewrites a row only while it still reads like
// this, so an administrator's own wording stands.
const v79OldRejectedBody = "{{approver}} rejected {{number}} for {{amount}}. This is final.\n\nOpen it: {{link}}"

// upW2Notices is migration v79, safe to re-run. It adds no event, so the
// catalogue keeps its count.
//   - The rejected notice, on a row nobody has edited, names who rejected
//     ({{actor}}).
//   - notifications.retired_for_reader is 1 on a notice retired while its
//     request still wanted the action of it, only because its reader could
//     not act (RetireNotices); such a notice comes back once they can (N3).
//     Notices retired before v79 keep 0 and stay retired.
func upW2Notices(tx *sql.Tx) error {
	if err := addColumnIfMissing(tx, "notifications", "retired_for_reader", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	var seeded string
	for _, n := range defaultNotificationSettings {
		if n.Event == "request_rejected" {
			seeded = n.BodyTemplate
		}
	}
	_, err := tx.Exec(`UPDATE notification_settings SET body_template=? WHERE event='request_rejected' AND body_template=?`,
		seeded, v79OldRejectedBody)
	return err
}
