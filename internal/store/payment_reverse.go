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
	"unicode"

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
	if err := reverseRefusalQ(ctx, tx, req, actor.ID); err != nil {
		return Payment{}, Request{}, err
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

// reverseRefusalQ is why uid, who holds payment:reverse, may not reverse or
// correct a payment on r for who they are: they raised it, approved it, or
// handled its money (paymentHandlersQ, ruling R5-1). nil when they may; any
// other error is a failed read. linkedPaymentChangeTx refuses with it, and
// the payment page tells its reader the same (ReverseRefusal).
func reverseRefusalQ(ctx context.Context, q querier, r Request, uid int64) error {
	switch {
	case r.RequesterID == uid:
		return ErrReverseOwnRaised
	case r.RaisedOrApprovedBy(uid):
		return ErrReverseOwnApproved
	}
	handlers, err := paymentHandlersQ(ctx, q, r)
	if err != nil {
		return err
	}
	if handlers[uid] {
		return ErrReverseOwnPayment
	}
	return nil
}

// ReverseRefusal is reverseRefusalQ on the store, for the payment page: one
// of ErrReverseOwnRaised, ErrReverseOwnApproved or ErrReverseOwnPayment, nil
// when uid may, or a failed read.
func (s *Store) ReverseRefusal(ctx context.Context, r Request, uid int64) error {
	return reverseRefusalQ(ctx, s.db, r, uid)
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
// was given, and only the payment is being undone. When nothing stays paid
// and its giver never recorded it, it goes back to awaiting approval: to
// Urgent · verbal approval, to be checked again, or, once disputed, to its
// approver without it (see ReversePaymentOutcome).
//
// A recoverable advance cannot be reversed below what has already been
// recovered on it, overall or on any recovery's date.
func (s *Store) ReversePayment(ctx context.Context, actor User, paymentID int64, reason string) (int64, error) {
	out, err := s.ReversePaymentOutcome(ctx, actor, paymentID, reason)
	return out.RequestID, err
}

// ReverseOutcome is what a reversal changed, for the notices it sends: the
// request, who recorded the reversed payment, who held the request until the
// reversal ended their reservation (0 when nobody did), and where the
// request went.
type ReverseOutcome struct {
	RequestID      int64
	Payer          int64
	PreviousHolder int64
	Status         string
}

// ReversePaymentOutcome is ReversePayment returning the whole outcome.
//
// A request whose balance was written off (completed_partial: a shortfall
// accepted, or a balance closed) goes back to its approver in partial review
// rather than straight back to be paid: the write-off was a decision about
// the payment now undone, so the approver decides again whether the balance
// is payable (decision 2 of the 2026-12-01 journeys).
func (s *Store) ReversePaymentOutcome(ctx context.Context, actor User, paymentID int64, reason string) (ReverseOutcome, error) {
	var out ReverseOutcome
	reason = CleanLine(reason)
	if IsBlank(reason) {
		return out, fmt.Errorf("%w: give a reason for reversing this payment, so the requester and approver know why", ErrValidation)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		return out, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	p, req, err := linkedPaymentChangeTx(ctx, tx, actor, paymentID)
	if err != nil {
		return out, err
	}
	requestID := req.ID
	if !reversibleStatuses[req.Status] {
		return out, fmt.Errorf("%w: this request is %s, so its payment cannot be reversed", ErrValidation, strings.ReplaceAll(req.Status, "_", " "))
	}
	var later sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(id) FROM payments WHERE request_id=? AND voided_at IS NULL AND id>?`, requestID, p.ID).Scan(&later); err != nil {
		return out, err
	}
	if later.Valid {
		return out, fmt.Errorf("%w: PAY-%d was recorded on this request after this payment. Reverse PAY-%d first.", ErrValidation, later.Int64, later.Int64)
	}
	var paid int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM payments WHERE request_id=? AND voided_at IS NULL`, requestID).Scan(&paid); err != nil {
		return out, err
	}
	if req.Treatment == "recoverable" {
		if err := reverseRecoverableCheckTx(ctx, tx, requestID, p, paid); err != nil {
			return out, err
		}
	}
	if err := reverseRepayableTx(ctx, tx, req); err != nil {
		return out, err
	}

	res, err := tx.ExecContext(ctx, `UPDATE payments SET voided_by=?, void_reason=?, voided_at=CURRENT_TIMESTAMP, updated_at=CURRENT_TIMESTAMP WHERE id=? AND voided_at IS NULL`, actor.ID, reason, p.ID)
	if err != nil {
		return out, err
	}
	if err := affectedOne(res); err != nil {
		return out, err
	}
	left := paid - p.Amount
	// Nothing stays paid on a verbal approval its giver never recorded: the
	// only approval it had was the verbal one, so it goes back to awaiting
	// approval. Undisputed, it keeps the verbal approval and is back in
	// Urgent · verbal approval, where paying on it needs the "I've checked
	// this verbal approval" tick again (b-L01). Disputed, it goes back to its
	// approver for an approval in the app, without the verbal approval, and
	// the bar keeps it from being paid on one again (a-L02, b-L02).
	toPending := req.reversalReopensVerbal(left)
	disputed := req.VerbalDisputedAt != nil || req.VerbalBarAt != nil
	var movedLines int64
	if toPending {
		if err := dropVerbalDeductionsTx(ctx, tx, requestID); err != nil {
			return out, err
		}
	} else {
		// The payment keeps its own deduction lines in history; copies of them go
		// back to the request, after any lines a later review already set there.
		moved, err := tx.ExecContext(ctx, `INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order)
		SELECT ?,kind,section,rate,amount,note,(SELECT COALESCE(MAX(sort_order),-1) FROM request_deductions WHERE request_id=?)+ROW_NUMBER() OVER (ORDER BY id)
		FROM payment_deductions WHERE payment_id=? ORDER BY id`, requestID, requestID, p.ID)
		if err != nil {
			return out, classify(err)
		}
		if movedLines, err = moved.RowsAffected(); err != nil {
			return out, err
		}
	}
	newStatus := "approved"
	if on, err := appSetting(ctx, tx, SettingAccountsReview); err != nil {
		return out, err
	} else if on == "1" {
		newStatus = "accounts_review"
	}
	if req.Status == "completed_partial" {
		newStatus = "partial_review"
	}
	if toPending {
		newStatus = "pending"
		verbal := verbalPayoutResetSQL
		if disputed {
			verbal = clearVerbalApprovalSQL
		}
		if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET `+verbalBackToPendingSQL+verbal+`updated_at=CURRENT_TIMESTAMP WHERE id=?`, requestID); err != nil {
			return out, err
		}
	} else if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status=?, processing_by=NULL, processing_at=NULL,
		assigned_by=NULL, assign_note='', concern_open=0, updated_at=CURRENT_TIMESTAMP WHERE id=?`, newStatus, requestID); err != nil {
		// Nobody holds it now, so the assignment and its note go with the holder,
		// and an open concern about a shortfall ends with the payment it was about.
		return out, err
	}

	after := p
	after.VoidedBy, after.VoidReason = &actor.ID, reason
	now := time.Now().UTC()
	after.VoidedAt = &now
	amount := money.FormatPaise(p.Amount)
	if err := recordAuditTx(ctx, tx, auditBy(actor, "reverse", "payment", &p.ID, "Reversed payment "+amount+": "+reason).withChange(p, after)); err != nil {
		return out, err
	}
	summary := fmt.Sprintf("%s reversed PAY-%d (%s); ", actor.Name, p.ID, amount)
	if left > 0 {
		summary += money.FormatPaise(left) + " stays paid by earlier payments, and "
	}
	switch {
	case newStatus == "pending" && disputed:
		summary += "its verbal approval was disputed, so the request is back with " + approverName(ctx, tx, req) + " for an approval in the app and cannot be paid on a verbal approval again"
	case newStatus == "pending" && req.UrgencyOff:
		summary += "it was paid on a verbal approval not yet recorded, so it is back awaiting approval; urgency is switched off, so it waits for " + approverName(ctx, tx, req) + "'s approval in the app"
	case newStatus == "pending":
		summary += "it was paid on " + req.VerbalGiverName() + "'s verbal approval, not yet recorded in the app, so it is back in Urgent · verbal approval, and the verbal approval must be checked again before it is paid"
	case newStatus == "partial_review":
		summary += "its balance had been written off, so the request is back with " + approverName(ctx, tx, req) + " to decide again whether the balance is paid"
	case newStatus == "accounts_review":
		summary += "the request is back in Accounts review to be paid again"
	default:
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
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	out = ReverseOutcome{RequestID: requestID, Payer: p.EnteredBy, Status: newStatus}
	if req.ProcessingBy != nil {
		out.PreviousHolder = *req.ProcessingBy
	}
	return out, nil
}

// AfterReversal says where a reversal sent a request, as it reads after
// "The request is" or "PR-… is": back with its approver (named) to decide
// again when its balance had been written off (partial_review), back in
// Accounts review, approved and back with Accounts, or, when it had been paid
// only on a verbal approval never recorded (pending), back awaiting approval:
// in Urgent · verbal approval when it is still verbalPayable
// (Request.VerbalPayable), otherwise with its approver for an approval in the
// app. The payment page's banner and reverse confirm and the reversal notices
// ({{after_reversal}}) all say it this way.
func AfterReversal(status, approver string, verbalPayable bool) string {
	if approver == "" {
		approver = "the approver"
	}
	switch status {
	case "pending":
		if verbalPayable {
			return "back awaiting approval, in Urgent · verbal approval: check the verbal approval again before paying it"
		}
		return "back awaiting approval with " + approver + ", for an approval in the app"
	case "partial_review":
		return "back with " + approver + " to decide again whether the balance is paid"
	case "accounts_review":
		return "back in Accounts review to be paid again"
	}
	return "approved and back with Accounts to be paid again"
}

// reversalReopensVerbal reports whether reversing a payment that leaves left
// paid on r sends r back to awaiting approval: nothing stays paid and its only
// approval was a verbal one its giver never recorded (b-L01).
func (r Request) reversalReopensVerbal(left int64) bool {
	return left == 0 && r.PaidOnVerbal && r.ApprovalRecordedAt == nil
}

// AfterReversingPayment is AfterReversal said before a payment of amount on r
// is reversed, for the reverse confirm: where ReversePaymentOutcome will send
// r, with Accounts review on or off.
func (r Request) AfterReversingPayment(amount int64, accountsReview bool) string {
	switch {
	case r.reversalReopensVerbal(r.PaidAmount - amount):
		// A dispute bars it (verbalPayoutResetSQL keeps the bar), and the
		// request is back awaiting approval.
		back := r
		back.Status = "pending"
		if back.VerbalDisputedAt != nil && back.VerbalBarAt == nil {
			back.VerbalBarAt = back.VerbalDisputedAt
		}
		return AfterReversal("pending", r.ManagerName, back.VerbalPayable())
	case r.Status == "completed_partial":
		return AfterReversal("partial_review", r.ManagerName, false)
	case accountsReview:
		return AfterReversal("accounts_review", r.ManagerName, false)
	}
	return AfterReversal("approved", r.ManagerName, false)
}

// approverName names r's approver for a history line, or "the approver" when
// the name cannot be read.
func approverName(ctx context.Context, q rowQuerier, r Request) string {
	var name string
	if err := q.QueryRowContext(ctx, `SELECT name FROM users WHERE id=?`, r.ManagerID).Scan(&name); err != nil || name == "" {
		return "the approver"
	}
	return name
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
	in.Remarks = CleanLine(in.Remarks)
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
		return ErrPaymentModeNotOffered
	}
	// Every payment against a request was recorded with a reference (the pay
	// form requires one whatever the mode), so a correction may fix it but
	// never blank it or swap it for a placeholder.
	if IsBlank(in.ReferenceNo) {
		return fmt.Errorf("%w: enter a transaction or payment reference; spaces alone are not a reference", ErrValidation)
	}
	if err := checkPlaceholderReference(in.ReferenceNo); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, req, err := linkedPaymentChangeTx(ctx, tx, actor, paymentID)
	if err != nil {
		return err
	}
	if err := checkCompanyPaymentModeTx(ctx, tx, in.PaymentMode, p.PaymentMode); err != nil {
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
	// The request's own history says so too, so whoever follows the request
	// sees that the payment was corrected and why (V-pay-17). It names what
	// changed but not the values: a reference is shown only to readers who
	// may open the payment (ruling R3-6), and the payment's own history above
	// keeps the before and after.
	if err := recordAuditTx(ctx, tx, auditBy(actor, "correct_payment", "payment_request", &req.ID,
		correctionSummary(actor, p, in))); err != nil {
		return err
	}
	return tx.Commit()
}

// correctionSummary is the request's history line for a corrected payment:
// "Suresh Menon corrected PAY-1's reference and mode. Reason: typo".
func correctionSummary(actor User, p Payment, in PaymentCorrection) string {
	var changes []string
	if p.ReferenceNo != in.ReferenceNo {
		changes = append(changes, "reference")
	}
	if CanonicalPaymentMode(p.PaymentMode) != in.PaymentMode {
		changes = append(changes, "mode")
	}
	if p.Remarks != in.Remarks {
		changes = append(changes, "remarks")
	}
	what := strings.Join(changes, " and ")
	if len(changes) == 3 {
		what = "reference, mode and remarks"
	}
	return fmt.Sprintf("%s corrected PAY-%d's %s. Reason: %s", actor.Name, p.ID, what, in.Reason)
}

// checkPlaceholderReference refuses a reference that is a stand-in (see
// placeholderReference). It is the one rule for recording a payment against a
// request and for correcting one (FIX3).
func checkPlaceholderReference(ref string) error {
	if placeholderReference(ref) {
		return fmt.Errorf("%w: %q is not a transaction reference. Enter the UTR, cheque number or other reference the bank gave", ErrValidation, ref)
	}
	return nil
}

// placeholderReference reports whether ref is a stand-in rather than a
// reference: "N/A", "NA", "nil", "none", "-", "0000", "TBD" and the like.
func placeholderReference(ref string) bool {
	key := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, ref)
	if strings.Trim(key, "0") == "" {
		return true
	}
	switch key {
	case "na", "nil", "none", "null", "nr", "notapplicable", "notavailable", "tbd", "tba", "pending", "unknown", "x", "xx", "xxx", "xxxx":
		return true
	}
	return false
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

// PartialReviewAfterReversal reports whether request id reached partial
// review because a payment was reversed after its balance had been written
// off (ReversePaymentOutcome), rather than because a shortfall was recorded:
// its latest mark_partial or reverse history row is the reversal. The
// partial-review screen then asks the approver to decide again instead of
// quoting a shortfall reason.
func (s *Store) PartialReviewAfterReversal(ctx context.Context, id int64) (bool, error) {
	var action string
	err := s.db.QueryRowContext(ctx, `SELECT action FROM audit_log
		WHERE entity_type='payment_request' AND entity_id=? AND action IN ('mark_partial','reverse')
		ORDER BY created_at DESC, id DESC LIMIT 1`, id).Scan(&action)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return action == "reverse", err
}
