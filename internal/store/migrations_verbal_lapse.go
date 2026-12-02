package store

import "database/sql"

// upVerbalLapse is migration v74 (round 2 fix, verbal), safe to re-run.
//
// It adds the lapse stamp to payment_requests (verbal_lapsed_at and
// verbal_lapse_reason): once Accounts were told "do not pay it on that
// verbal approval" (verbal_approval_lapsed) because something outside the
// request ended it (urgency switched off, the approver deactivated or no
// longer able to approve it), the request is never paid on a verbal approval
// again (user decision 2), even when that cause is undone. Like the dispute
// bar, the stamp is not a verbal-approval column, so clearVerbalApprovalSQL
// never clears it.
func upVerbalLapse(tx *sql.Tx) error {
	for _, c := range []struct{ col, def string }{
		{"verbal_lapsed_at", "TIMESTAMP"},
		{"verbal_lapse_reason", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumnIfMissing(tx, "payment_requests", c.col, c.def); err != nil {
			return err
		}
	}
	return nil
}
