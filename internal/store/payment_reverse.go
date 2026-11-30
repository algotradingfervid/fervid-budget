// payment_reverse.go puts right a payment recorded against a request. The
// payment itself stays in history: reversing voids it (with its reason) and
// puts the request back to be paid again, and a typo in its reference, mode or
// remarks is corrected in place with the change audited. Its amount, date and
// payee change only by reversing it and paying again. Neither is a refund:
// no money is recorded as coming back (X3).

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"fervidbudget/internal/money"
)

// The refusals of someone reversing or correcting a payment on a request
// they raised or approved. The same people may not pay it (ruling R3-5), and
// for the same reason may not undo or rewrite what was paid.
var (
	ErrReverseOwnRaised   = fmt.Errorf("%w: you raised this request, so someone else must reverse or correct its payment", ErrForbidden)
	ErrReverseOwnApproved = fmt.Errorf("%w: you approved this request, so someone else must reverse or correct its payment", ErrForbidden)
	// ErrReverseOwnPayment: whoever handled the request's money (recorded,
	// holds or checked a payment on it, paymentHandlersQ) does not undo or
	// rewrite it either, as they may not close its balance (ruling R4-1).
	ErrReverseOwnPayment = fmt.Errorf("%w: you recorded, reserved or checked a payment on this request, so someone else must reverse or correct it", ErrForbidden)
)

// ErrPaymentReversedMeanwhile refuses a payment whose form opened before a
// payment on the same request was reversed: the reversal ended the
// reservation and changed the balance, so the payer starts again.
var ErrPaymentReversedMeanwhile = fmt.Errorf("%w: a payment on this request was reversed after this form opened, and the request went back to be paid again. Nothing was recorded. Take it from the queue again to pay the current balance.", ErrValidation)

// reversibleStatuses are the request statuses a payment can be reversed
// from: money has gone out on the request and it is still live. A request
// waiting on a cancellation decision, or cancelled, is refused.
var reversibleStatuses = map[string]bool{
	"approved": true, "accounts_review": true, "processing": true,
	"partial_review": true, "completed": true, "completed_partial": true,
}

// linkedPaymentChangeTx is what reversing and correcting check first, on tx:
// the payment exists, settles a request, is not voided, sits in an open month,
// and actor holds payment:reverse, may see the request, neither raised nor
// approved it (RaisedOrApprovedBy, which counts every past approver) and
// never handled its money (paymentHandlersQ). It returns the payment and its
// request.
func linkedPaymentChangeTx(ctx context.Context, tx *sql.Tx, actor User, paymentID int64) (Payment, Request, error) {
	p, err := paymentInTx(ctx, tx, paymentID)
	if err != nil {
		return Payment{}, Request{}, err
	}
	if p.RequestID == nil {
		return Payment{}, Request{}, fmt.Errorf("%w: only a payment recorded against a request is reversed or corrected here. Edit or remove this one from its own page.", ErrValidation)
	}
	req, ps, err := requestVisibleTx(ctx, tx, actor.ID, *p.RequestID)
	if err != nil {
		return Payment{}, Request{}, err
	}
	if !ps.Can("payment", "reverse") {
		return Payment{}, Request{}, fmt.Errorf("%w: reversing or correcting a payment needs the reverse-payment permission", ErrForbidden)
	}
	switch {
	case req.RequesterID == actor.ID:
		return Payment{}, Request{}, ErrReverseOwnRaised
	case req.RaisedOrApprovedBy(actor.ID):
		return Payment{}, Request{}, ErrReverseOwnApproved
	}
	if handlers, err := paymentHandlersQ(ctx, tx, req); err != nil {
		return Payment{}, Request{}, err
	} else if handlers[actor.ID] {
		return Payment{}, Request{}, ErrReverseOwnPayment
	}
	if p.VoidedAt != nil {
		return Payment{}, Request{}, fmt.Errorf("%w: this payment was already reversed", ErrValidation)
	}
	locked, err := isLocked(ctx, tx, p.PaidOn[:7])
	if err != nil {
		return Payment{}, Request{}, err
	}
	if locked {
		return Payment{}, Request{}, ErrLockedMonth
	}
	return p, req, nil
}

// ReversePayment reverses a payment recorded against a request, in one
// transaction: the payment is voided with the reason, the request goes back
// to be paid (approved, or Accounts review while that is on) with nobody
// holding it, and the deduction lines the payment carried go back onto the
// request so the next payment carries them again. Accounts then takes and
// pays it as usual. It returns the request's id.
//
// Only the request's latest live payment can be reversed, so an earlier
// installment is reversed by reversing the later ones first. That keeps each
// payment's split shares and deductions exactly as they were allocated. With
// earlier installments still live the request is left part paid, exactly as
// after an installment: the balance is payable on the same approval.
//
// A request paid on a verbal approval keeps its verbal record: the approval
// was given, and only the payment is being undone.
//
// A recoverable advance cannot be reversed below what has already been
// recovered on it, overall or on any recovery's date.
func (s *Store) ReversePayment(ctx context.Context, actor User, paymentID int64, reason string) (int64, error) {
	reason = CleanLine(reason)
	if IsBlank(reason) {
		return 0, fmt.Errorf("%w: give a reason for reversing this payment, so the requester and approver know why", ErrValidation)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		return 0, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	p, req, err := linkedPaymentChangeTx(ctx, tx, actor, paymentID)
	if err != nil {
		return 0, err
	}
	requestID := req.ID
	if !reversibleStatuses[req.Status] {
		return 0, fmt.Errorf("%w: this request is %s, so its payment cannot be reversed", ErrValidation, strings.ReplaceAll(req.Status, "_", " "))
	}
	var later sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(id) FROM payments WHERE request_id=? AND voided_at IS NULL AND id>?`, requestID, p.ID).Scan(&later); err != nil {
		return 0, err
	}
	if later.Valid {
		return 0, fmt.Errorf("%w: PAY-%d was recorded on this request after this payment. Reverse PAY-%d first.", ErrValidation, later.Int64, later.Int64)
	}
	var paid int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM payments WHERE request_id=? AND voided_at IS NULL`, requestID).Scan(&paid); err != nil {
		return 0, err
	}
	if req.Treatment == "recoverable" {
		if err := reverseRecoverableCheckTx(ctx, tx, requestID, p, paid); err != nil {
			return 0, err
		}
	}
	if err := reverseRepayableTx(ctx, tx, req); err != nil {
		return 0, err
	}

	res, err := tx.ExecContext(ctx, `UPDATE payments SET voided_by=?, void_reason=?, voided_at=CURRENT_TIMESTAMP, updated_at=CURRENT_TIMESTAMP WHERE id=? AND voided_at IS NULL`, actor.ID, reason, p.ID)
	if err != nil {
		return 0, err
	}
	if err := affectedOne(res); err != nil {
		return 0, err
	}
	// The payment keeps its own deduction lines in history; copies of them go
	// back to the request, after any lines a later review already set there.
	moved, err := tx.ExecContext(ctx, `INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order)
		SELECT ?,kind,section,rate,amount,note,(SELECT COALESCE(MAX(sort_order),-1) FROM request_deductions WHERE request_id=?)+ROW_NUMBER() OVER (ORDER BY id)
		FROM payment_deductions WHERE payment_id=? ORDER BY id`, requestID, requestID, p.ID)
	if err != nil {
		return 0, classify(err)
	}
	movedLines, err := moved.RowsAffected()
	if err != nil {
		return 0, err
	}
	newStatus := "approved"
	if on, err := appSetting(ctx, tx, SettingAccountsReview); err != nil {
		return 0, err
	} else if on == "1" {
		newStatus = "accounts_review"
	}
	// Nobody holds it now, so the assignment and its note go with the holder,
	// and an open concern about a shortfall ends with the payment it was about.
	if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status=?, processing_by=NULL, processing_at=NULL,
		assigned_by=NULL, assign_note='', concern_open=0, updated_at=CURRENT_TIMESTAMP WHERE id=?`, newStatus, requestID); err != nil {
		return 0, err
	}

	after := p
	after.VoidedBy, after.VoidReason = &actor.ID, reason
	now := time.Now().UTC()
	after.VoidedAt = &now
	amount := money.FormatPaise(p.Amount)
	if err := recordAuditTx(ctx, tx, auditBy(actor, "reverse", "payment", &p.ID, "Reversed payment "+amount+": "+reason).withChange(p, after)); err != nil {
		return 0, err
	}
	left := paid - p.Amount
	summary := fmt.Sprintf("%s reversed PAY-%d (%s); ", actor.Name, p.ID, amount)
	if left > 0 {
		summary += money.FormatPaise(left) + " stays paid by earlier payments, and "
	}
	if newStatus == "accounts_review" {
		summary += "the request is back in Accounts review to be paid again"
	} else {
		summary += "the request is approved and back in the queue to be paid again"
	}
	summary += ". Reason: " + reason
	before := map[string]any{"status": req.Status, "payment_id": p.ID, "paid": paid}
	if req.ProcessingBy != nil {
		before["processing_by"] = *req.ProcessingBy
	}
	afterReq := map[string]any{"status": newStatus, "paid": left}
	if movedLines > 0 {
		afterReq["deduction_lines_restored"] = movedLines
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "reverse", "payment_request", &requestID, summary).withChange(before, afterReq)); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return requestID, nil
}

// reverseRepayableTx refuses reversing a payment on req when the request
// could not then be paid again: the head it is charged to, or a head on one of
// its split lines, has been retired (or its project has) since it was paid.
// RecordPaymentForRequest refuses those, so the request would be stuck
// waiting for a payment nobody can record.
func reverseRepayableTx(ctx context.Context, tx *sql.Tx, req Request) error {
	optional, err := requestHeadOptionalTx(ctx, tx, req.ID, req.Treatment)
	if err != nil || optional {
		return err
	}
	var project, head string
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(p.name,''),COALESCE(h.name,'') FROM (
			SELECT rs.head_id FROM request_splits rs WHERE rs.request_id=?
			UNION ALL SELECT r.head_id FROM payment_requests r WHERE r.id=? AND NOT EXISTS (SELECT 1 FROM request_splits x WHERE x.request_id=r.id)
		) c LEFT JOIN heads h ON h.id=c.head_id LEFT JOIN projects p ON p.id=h.project_id
		WHERE NOT COALESCE(h.active=1 AND p.active=1,0) LIMIT 1`, req.ID, req.ID).Scan(&project, &head)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: %s / %s has been retired since this payment was made, so the request could not be paid again. Reactivate it first, then reverse the payment.", ErrValidation, project, head)
}

// reverseRecoverableCheckTx refuses reversing payment p of a recoverable
// request when what has been recovered would then be more than was paid out:
// in total (paid is the request's live total, p included), or on the date of
// any recorded recovery, the same running-balance rule checkRecoveryBalanceTx
// applies when a recovery is recorded.
func reverseRecoverableCheckTx(ctx context.Context, tx *sql.Tx, requestID int64, p Payment, paid int64) error {
	var recovered int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM recovery_events WHERE request_id=?`, requestID).Scan(&recovered); err != nil {
		return err
	}
	if left := paid - p.Amount; recovered > left {
		return fmt.Errorf("%w: %s has already been recovered on this advance, more than the %s that would stay paid after reversing this payment", ErrValidation, money.FormatPaise(recovered), money.FormatPaise(left))
	}
	var invalid int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_events e WHERE e.request_id=? AND
 (SELECT COALESCE(SUM(py.amount),0) FROM payments py WHERE py.request_id=e.request_id AND py.voided_at IS NULL AND py.id<>? AND py.paid_on<=e.occurred_on) <
 (SELECT COALESCE(SUM(r.amount),0) FROM recovery_events r WHERE r.request_id=e.request_id AND r.occurred_on<=e.occurred_on)`, requestID, p.ID).Scan(&invalid); err != nil {
		return err
	}
	if invalid > 0 {
		return fmt.Errorf("%w: a recovery recorded on this advance would then be more than was paid out by its date", ErrValidation)
	}
	return nil
}

// PaymentCorrection is a typo fix on a payment recorded against a request:
// the only fields that may change without reversing it, and why.
type PaymentCorrection struct {
	ReferenceNo string
	PaymentMode string
	Remarks     string
	Reason      string
}

// CorrectLinkedPayment fixes the reference (UTR), mode or remarks of a
// payment recorded against a request, with a required reason, and audits the
// before and after. The amount, date and payee are not touched: they change
// only by reversing the payment. The same people may correct as may reverse
// (linkedPaymentChangeTx).
func (s *Store) CorrectLinkedPayment(ctx context.Context, actor User, paymentID int64, in PaymentCorrection) error {
	in.ReferenceNo = CleanToken(in.ReferenceNo)
	in.PaymentMode = CanonicalPaymentMode(in.PaymentMode)
	in.Reason = CleanLine(in.Reason)
	if IsBlank(in.Reason) {
		return fmt.Errorf("%w: give a reason for the correction", ErrValidation)
	}
	if err := checkLength("reason", in.Reason, MaxReasonRunes); err != nil {
		return err
	}
	if err := CheckPaymentText(PaymentInput{ReferenceNo: in.ReferenceNo, Remarks: in.Remarks}); err != nil {
		return err
	}
	if !IsPaymentMode(in.PaymentMode) {
		return fmt.Errorf("%w: choose a payment mode from the list", ErrValidation)
	}
	if in.PaymentMode != "other" && IsBlank(in.ReferenceNo) {
		return fmt.Errorf("%w: enter a transaction or payment reference; spaces alone are not a reference", ErrValidation)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, _, err := linkedPaymentChangeTx(ctx, tx, actor, paymentID)
	if err != nil {
		return err
	}
	if p.ReferenceNo == in.ReferenceNo && CanonicalPaymentMode(p.PaymentMode) == in.PaymentMode && p.Remarks == in.Remarks {
		return fmt.Errorf("%w: nothing was changed. Change the reference, mode or remarks, or cancel", ErrValidation)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE payments SET reference_no=?, payment_mode=?, remarks=?, updated_by=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		in.ReferenceNo, in.PaymentMode, in.Remarks, actor.ID, p.ID); err != nil {
		return classify(err)
	}
	before := map[string]any{"reference_no": p.ReferenceNo, "payment_mode": p.PaymentMode, "remarks": p.Remarks}
	after := map[string]any{"reference_no": in.ReferenceNo, "payment_mode": in.PaymentMode, "remarks": in.Remarks}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "update", "payment", &p.ID, "Corrected the reference, mode or remarks: "+in.Reason).withChange(before, after)); err != nil {
		return err
	}
	return tx.Commit()
}

// LastReversedAmount is the amount of the request's most recently reversed
// payment, or 0 when none was. The "payment reversed" notice says it.
// The unary + keeps the planner on idx_payments_request (one request's few
// rows) rather than idx_payments_voided.
func (s *Store) LastReversedAmount(ctx context.Context, requestID int64) (int64, error) {
	var amount int64
	err := s.db.QueryRowContext(ctx, `SELECT amount FROM payments WHERE request_id=? AND +voided_at IS NOT NULL ORDER BY +voided_at DESC, id DESC LIMIT 1`, requestID).Scan(&amount)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return amount, err
}
