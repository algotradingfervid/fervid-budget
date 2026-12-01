package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A vendor's payment destination changing while its money is being paid
// (V-pay-01, V-adm-13). The owner chose to warn, not block:
//
//   - every change to where a vendor is paid (account name, account number,
//     IFSC or UPI ID) bumps vendors.bank_revision and stamps who changed it
//     and when (UpdateVendor);
//   - paying a request whose vendor's destination changed after the request
//     was approved, or within BankChangeConfirmWindow, needs the payer's tick
//     "I confirmed the new bank details with the vendor" (NeedsConfirm);
//   - a confirmation drawn before the destination changed is refused, so the
//     payer sees the new details before saving (bankChangedRefusal);
//   - every payment stores the destination it was paid to (the paid_to_*
//     columns), shown only to holders of vendor_bank:view (PaymentDestination).
//
// The revision and the time are not secrets: they say that the details
// changed, never what they are, so the pay form carries the revision to a
// payer who may not see the details themselves.

// BankChangeConfirmWindow is how long after a destination change every payment
// to the vendor still asks for the tick, even on a request approved after the
// change. The approver of such a request saw only a payee name, never the
// account, so their approval is no check on the new details; a month covers
// the next payment run or two, which is when a fraudulent change is used.
const BankChangeConfirmWindow = 30 * 24 * time.Hour

// BankChange is when a vendor's payment destination last changed. ChangedAt
// is nil for a vendor whose destination has not changed since it was created
// (or since the change was first recorded, v57).
type BankChange struct {
	Revision      int64
	ChangedAt     *time.Time
	ChangedByName string
}

// NeedsConfirm is the one rule for when paying the vendor needs the tick: the
// destination changed after the request was approved, or less than
// BankChangeConfirmWindow before now.
func (c BankChange) NeedsConfirm(approvedAt *time.Time, now time.Time) bool {
	if c.ChangedAt == nil {
		return false
	}
	if approvedAt != nil && c.ChangedAt.After(*approvedAt) {
		return true
	}
	return now.Sub(*c.ChangedAt) < BankChangeConfirmWindow
}

// AfterApproval reports whether the change came after the request was
// approved, which is how the warning words it.
func (c BankChange) AfterApproval(approvedAt *time.Time) bool {
	return c.ChangedAt != nil && approvedAt != nil && c.ChangedAt.After(*approvedAt)
}

// When is the change's local date and time as the warning prints it.
func (c BankChange) When() string {
	if c.ChangedAt == nil {
		return ""
	}
	return c.ChangedAt.In(time.Local).Format("2 Jan 2006 at 15:04")
}

// By is who changed it, for the warning.
func (c BankChange) By() string {
	if strings.TrimSpace(c.ChangedByName) == "" {
		return "someone"
	}
	return c.ChangedByName
}

const bankChangeSelect = `SELECT v.bank_revision, v.bank_changed_at, COALESCE(u.name,'')
	FROM vendors v LEFT JOIN users u ON u.id=v.bank_changed_by WHERE v.id=?`

func scanBankChange(row *sql.Row) (BankChange, error) {
	var c BankChange
	var at sql.NullTime
	if err := row.Scan(&c.Revision, &at, &c.ChangedByName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return BankChange{}, ErrNotFound
		}
		return BankChange{}, err
	}
	if at.Valid {
		t := at.Time
		c.ChangedAt = &t
	}
	return c, nil
}

// VendorBankChange reads when vendor id's payment destination last changed.
func (s *Store) VendorBankChange(ctx context.Context, id int64) (BankChange, error) {
	return scanBankChange(s.db.QueryRowContext(ctx, bankChangeSelect, id))
}

// bankDestination is the part of the bank block that decides where money
// goes. Bank name, branch, default mode and terms describe it but do not move
// it, so changing them alone asks nobody to confirm anything.
func bankDestination(b VendorBank) [4]string {
	b = normalizedVendorBank(b)
	return [4]string{b.AccountName, b.AccountNumber, b.IFSC, b.UPIID}
}

// bankChangedParts names, in form order, the bank fields that differ between
// two bank blocks. The audit records these names, never the values.
func bankChangedParts(before, after VendorBank) []string {
	b, a := normalizedVendorBank(before), normalizedVendorBank(after)
	var parts []string
	for _, f := range []struct {
		name     string
		old, new any
	}{
		{"account name", b.AccountName, a.AccountName},
		{"account number", b.AccountNumber, a.AccountNumber},
		{"IFSC", b.IFSC, a.IFSC},
		{"bank name", b.BankName, a.BankName},
		{"branch", b.Branch, a.Branch},
		{"UPI ID", b.UPIID, a.UPIID},
		{"default payment mode", b.DefaultPaymentMode, a.DefaultPaymentMode},
		{"payment terms", b.PaymentTermsDays, a.PaymentTermsDays},
	} {
		if f.old != f.new {
			parts = append(parts, f.name)
		}
	}
	return parts
}

// PaymentDestination is where a payment was sent, as the vendor's details
// stood when it was recorded. ConfirmedChange is true when the payer ticked
// that they had confirmed recently changed details with the vendor.
type PaymentDestination struct {
	AccountName, AccountNumber, IFSC, UPIID string
	ConfirmedChange                         bool
}

// Recorded reports whether any destination was stored. Payments recorded
// before v57, and payments to a payee with no vendor record, have none.
func (d PaymentDestination) Recorded() bool {
	return d.AccountNumber != "" || d.UPIID != "" || d.AccountName != "" || d.IFSC != ""
}

// PaymentDestination reads payment id's stored destination for a reader. It
// is nil, and nothing is read, when the reader does not hold vendor_bank:view:
// the same gate as the vendor's own bank block (see vendors.go).
func (s *Store) PaymentDestination(ctx context.Context, id int64, perms PermissionSet) (*PaymentDestination, error) {
	if !canSeeBank(perms) {
		return nil, nil
	}
	var d PaymentDestination
	var confirmed int
	err := s.db.QueryRowContext(ctx, `SELECT paid_to_account_name, paid_to_account_number, paid_to_ifsc, paid_to_upi, paid_to_confirmed_change
		FROM payments WHERE id=?`, id).Scan(&d.AccountName, &d.AccountNumber, &d.IFSC, &d.UPIID, &confirmed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.ConfirmedChange = confirmed == 1
	return &d, nil
}

// vendorDestinationTx reads a vendor's destination and its change, inside the
// payment's transaction, so what is checked is what is stored on the payment.
func vendorDestinationTx(ctx context.Context, tx *sql.Tx, vendorID int64) (string, PaymentDestination, BankChange, error) {
	var name string
	var d PaymentDestination
	if err := tx.QueryRowContext(ctx, `SELECT name, bank_account_name, bank_account_number, bank_ifsc, upi_id FROM vendors WHERE id=?`, vendorID).
		Scan(&name, &d.AccountName, &d.AccountNumber, &d.IFSC, &d.UPIID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", d, BankChange{}, ErrNotFound
		}
		return "", d, BankChange{}, err
	}
	c, err := scanBankChange(tx.QueryRowContext(ctx, bankChangeSelect, vendorID))
	return name, d, c, err
}

// bankChangedRefusal refuses a confirmation drawn before the vendor's
// destination changed. Nothing is saved; the sheet is drawn again with the
// new details and the tick.
func bankChangedRefusal(vendor string, c BankChange) error {
	return fmt.Errorf("%w: %s's bank details were changed by %s on %s, after this confirmation was drawn. Check the new details below with the vendor, tick the box and confirm again",
		ErrValidation, vendor, c.By(), c.When())
}

// ErrBankChangeUnconfirmed refuses a payment to recently changed details
// without the payer's tick.
var ErrBankChangeUnconfirmed = fmt.Errorf("%w: the vendor's bank details changed recently. Check them with the vendor and tick \"I confirmed the new bank details with the vendor\" before you save the payment", ErrValidation)

// checkPaymentDestinationTx applies the confirmation rules to a payment
// against a request with a vendor, and returns the destination to store.
func checkPaymentDestinationTx(ctx context.Context, tx *sql.Tx, vendorID int64, in PaymentInput, approvedAt *time.Time) (PaymentDestination, BankChange, error) {
	name, d, c, err := vendorDestinationTx(ctx, tx, vendorID)
	if err != nil {
		return d, c, err
	}
	if in.BankRevision != nil && *in.BankRevision != c.Revision {
		return d, c, bankChangedRefusal(name, c)
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	if c.NeedsConfirm(approvedAt, now) && !in.BankChangeConfirmed {
		return d, c, ErrBankChangeUnconfirmed
	}
	d.ConfirmedChange = in.BankChangeConfirmed && c.NeedsConfirm(approvedAt, now)
	return d, c, nil
}

// VendorBankWatchers are told when a vendor's payment destination changes:
// the Accounts Managers and the administrators, who between them hold
// accounts_review:approve.
func (s *Store) VendorBankWatchers(ctx context.Context) ([]User, error) {
	return s.UsersWithPermission(ctx, "accounts_review", "approve")
}
