package store

import "database/sql"

// v73OldReleaseBody is the reservation_released notice as v9 seeded it. It
// said "approved and back in the open queue" even when the release sent an
// assigned request back to Accounts review (final walk F5); v73 rewrites the
// row only while it still reads exactly like this, so an administrator's own
// wording stands.
const v73OldReleaseBody = "The accountant who had taken {{number}} ({{amount}} to {{payee}}) for processing released it. It is approved and back in the open queue for someone to pick up.\n\nOpen it: {{link}}"

// upReleaseWording is migration v73, safe to re-run. It rewrites the
// reservation_released body, on a row nobody has edited, to say where the
// release sent the request ({{after_release}}, store.AfterRelease). It adds
// no event, so the catalogue keeps its count.
func upReleaseWording(tx *sql.Tx) error {
	var want string
	for _, n := range auditNotificationSettings {
		if n.Event == "reservation_released" {
			want = n.BodyTemplate
		}
	}
	_, err := tx.Exec(`UPDATE notification_settings SET body_template=? WHERE event='reservation_released' AND body_template=?`,
		want, v73OldReleaseBody)
	return err
}
