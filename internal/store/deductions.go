// deductions.go carries a request's deductions (CR-03/05) onto its payment.
// payments.amount stays the settled (gross) amount and
// payments.deductions_total holds what was withheld, so every existing sum
// counts the gross once (spec C16). request_deductions holds only the lines
// the next payment will carry: that payment takes them over into
// payment_deductions, where they stay fixed (C14). After an installment the
// next review may set new lines on the balance (ruling R1-10).

package store

import (
	"context"
	"database/sql"
	"fervidbudget/internal/money"
	"strings"
)

// deductionsLockedTx reports whether money has gone out on the request: true
// once any payment that is not voided exists. The deductions that payment
// carried are fixed, and the request can no longer be sent back.
func deductionsLockedTx(ctx context.Context, tx *sql.Tx, requestID int64) (bool, error) {
	var locked bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payments WHERE request_id=? AND voided_at IS NULL)`, requestID).Scan(&locked)
	return locked, err
}

// nextPaymentDeductionsTx returns the deduction lines the next payment on the
// request carries: the lines Accounts review set that no payment has carried
// yet.
func nextPaymentDeductionsTx(ctx context.Context, tx *sql.Tx, requestID int64) ([]Deduction, error) {
	return queryDeductions(ctx, tx, `SELECT kind,section,rate,note,amount FROM request_deductions
		WHERE request_id=? ORDER BY sort_order,id`, requestID)
}

// copyDeductionsToPaymentTx moves the request's deduction lines onto the
// payment, so each payment's deductions stay fixed in history and a later
// payment never carries them again, and sets the payment's deductions_total.
// It returns that total.
func (s *Store) copyDeductionsToPaymentTx(ctx context.Context, tx *sql.Tx, requestID, paymentID int64) (int64, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO payment_deductions(payment_id,kind,section,rate,amount,note)
		SELECT ?,kind,section,rate,amount,note FROM request_deductions WHERE request_id=? ORDER BY sort_order,id`, paymentID, requestID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM request_deductions WHERE request_id=?`, requestID); err != nil {
		return 0, err
	}
	var total int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM payment_deductions WHERE payment_id=?`, paymentID).Scan(&total); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE payments SET deductions_total=? WHERE id=?`, total, paymentID)
	if err != nil {
		return 0, err
	}
	return total, affectedOne(res)
}

// deductionKindLabels name the deduction kinds on screen.
var deductionKindLabels = map[string]string{"tds": "TDS", "tcs": "TCS", "gst": "GST", "other": "Other"}

// DeductionKindLabel is the on-screen name of a deduction kind ("TDS").
func DeductionKindLabel(kind string) string {
	if l, ok := deductionKindLabels[kind]; ok {
		return l
	}
	return kind
}

// DeductionLabel names one deduction line the way every screen shows it:
// "TDS 194C at 2%"; with no section "GST"; with no rate no "at".
func DeductionLabel(d Deduction) string {
	out := DeductionKindLabel(d.Kind)
	if sec := strings.TrimSpace(d.Section); sec != "" {
		out += " " + sec
	}
	if rate := strings.TrimSpace(d.Rate); rate != "" {
		out += " at " + strings.TrimSuffix(rate, "%") + "%"
	}
	return out
}

// BankPlusDeductions spells out how a settled amount is made up:
// "₹98,000.00 bank + ₹2,000.00 TDS", one term per deduction line.
func BankPlusDeductions(bank int64, ds []Deduction) string {
	parts := []string{money.FormatPaise(bank) + " bank"}
	for _, d := range ds {
		parts = append(parts, money.FormatPaise(d.Amount)+" "+DeductionKindLabel(d.Kind))
	}
	return strings.Join(parts, " + ")
}

// installmentRemains ends an installment's history line with the balance and
// where it went: back to the Accounts Manager while Accounts review is on
// ("₹58,000.00 remains, back to Accounts review"), else still approved for
// any accountant to pay.
func installmentRemains(left int64, status string) string {
	if status == "accounts_review" {
		return money.FormatPaise(left) + " remains, back to Accounts review"
	}
	return money.FormatPaise(left) + " remains approved for payment"
}

// shortfallWrittenOff ends the history line of a payment settled short in
// full: what was written off and why, "; ₹5,000.00 short of the approved
// amount was written off: Discount agreed".
func shortfallWrittenOff(short int64, reason string) string {
	out := "; " + money.FormatPaise(short) + " short of the approved amount was written off"
	if reason = strings.TrimSpace(reason); reason != "" {
		out += ": " + reason
	}
	return out
}

// deductionsSettleSummary is the request's history line for a payment that
// carried deductions, in the mock-up's words, for example "Lakshmi Iyer
// recorded ₹98,000.00 paid to the bank and completed it at ₹1,00,000.00
// (₹98,000.00 bank + ₹2,000.00 TDS)". After an earlier installment the
// bracket also gives what this payment settled, "(₹29,000.00 settled:
// ₹28,500.00 bank + ₹500.00 TDS)", and an installment's always does (ruling
// R2-16). settled is the request's total paid
// after this payment, left what stays to pay after an installment and status
// the request's status after it.
func deductionsSettleSummary(actor User, settlement string, bank, settled, left int64, status string, ds []Deduction, partialReason string) string {
	head := actor.Name + " recorded " + money.FormatPaise(bank) + " paid to the bank"
	gross := bank + DeductionsTotal(ds)
	parts := " (" + money.FormatPaise(gross) + " settled: " + BankPlusDeductions(bank, ds) + ")"
	switch settlement {
	case "installment":
		return head + parts + "; " + installmentRemains(left, status)
	case "partial":
		return head + parts + " and recorded a partial settlement: " + partialReason
	}
	if gross == settled {
		// One payment settled it all: "completed it at" already gives the gross.
		parts = " (" + BankPlusDeductions(bank, ds) + ")"
	}
	return head + " and completed it at " + money.FormatPaise(settled) + parts
}
