// admin_validation.go holds validation shared by the admin screens: a user's
// default approver and notification recipient lists.

package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/mail"
	"strings"
)

// requireDefaultApproverTx checks that approverID (0 means none) is a user
// other than userID who may approve requests, by the same rule ListApprovers
// uses (approverSQL). It runs inside the caller's transaction so the whole
// user save succeeds or fails together.
func requireDefaultApproverTx(ctx context.Context, tx *sql.Tx, userID, approverID int64) error {
	if approverID == 0 {
		return nil
	}
	if userID == approverID {
		return fmt.Errorf("%w: a user cannot be their own default approver", ErrValidation)
	}
	approves, eligible, err := approverStanding(ctx, tx, approverID)
	switch {
	case err != nil:
		return err
	case eligible:
		return nil
	case approves:
		return fmt.Errorf("%w: %s — choose a default approver who can see the requests sent to them", ErrValidation, msgApproverCannotSee)
	default:
		return fmt.Errorf("%w: choose an active default approver with permission to approve requests", ErrValidation)
	}
}

// validateRecipientList accepts an empty value or comma-separated bare email
// addresses on one line (name@example.com, no display names), the format
// notification delivery reads. label names the field in the error.
func validateRecipientList(label, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("%w: %s must contain comma-separated email addresses on one line", ErrValidation, label)
	}
	for _, part := range strings.Split(value, ",") {
		address := strings.TrimSpace(part)
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Name != "" || parsed.Address != address {
			return fmt.Errorf("%w: %s contains an invalid email address; enter addresses such as name@example.com separated by commas", ErrValidation, label)
		}
	}
	return nil
}
