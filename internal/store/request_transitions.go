// request_transitions.go moves a payment request between statuses: resubmit,
// withdraw, approve, return, reject, reassign, re-raise, the cancellation
// paths, and continuing a partly paid request.
//
// Every transition follows the same pattern. It opens a write transaction
// (which holds SQLite's write lock from BEGIN, see tx.go), re-reads the request,
// checks who is acting and whether the move is allowed from the current status,
// then runs an UPDATE whose WHERE repeats the status (and owner) it just read
// and checks that exactly one row changed (affectedOne). The lock decides who
// goes first; the repeated condition decides whether going second still makes
// sense. Each transition writes an audit row in the same transaction.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"fervidbudget/internal/money"
)

// ErrRequestRaced is the refusal for losing a write race: the row changed
// between the read that authorised this call and the conditional UPDATE. It is
// a validation error, so the person is told to reload instead of seeing an
// internal-error page.
var ErrRequestRaced = fmt.Errorf("%w: somebody else changed this request a moment ago — reload it and look again", ErrValidation)

// affectedOne turns a conditional UPDATE that changed no row into
// ErrRequestRaced.
func affectedOne(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrRequestRaced
	}
	return nil
}

// requestStatuses lists every value payment_requests.status can hold, in
// workflow order. There is no 'draft': a request exists only once submitted,
// and the table's CHECK constraint forbids the value. 'On hold' is not a status
// either: it is the on_hold flag on a request in one of HoldStatuses.
var requestStatuses = map[string]bool{
	"pending": true, "returned": true, "approved": true, "accounts_review": true, "rejected": true,
	"withdrawn": true, "cancellation_requested": true, "cancelled": true,
	"processing": true, "partial_review": true,
	"completed": true, "completed_partial": true,
}

// legalTransitions says which status changes canTransition allows. Final
// states (rejected, withdrawn, cancelled, completed, completed_partial) have
// no entry. 'processing' has only the requester's ask to cancel (decision
// 12): Accounts' reservation and settlement code moves requests in and out of
// it with its own guarded UPDATEs rather than through this table.
var legalTransitions = map[string]map[string]bool{
	// A returned request goes back to its approver when resubmitted. The
	// requester may withdraw it instead, and its approver or an administrator
	// may reject it with a reason (decision 10), so a returned request nobody
	// needs any more can be closed.
	"returned": {"pending": true, "withdrawn": true, "rejected": true},
	// pending -> accounts_review is a manager's approval while Accounts review
	// is switched on (CR-03/05); pending -> approved is the same approval
	// while it is off.
	"pending": {"approved": true, "accounts_review": true, "returned": true, "rejected": true, "withdrawn": true},
	// After approval the requester may ask for cancellation (freezing payment),
	// or the approver may cancel outright. A partly paid one whose balance
	// will not be paid closes as completed_partial (CloseBalance, ruling R3-3).
	"approved": {"cancellation_requested": true, "cancelled": true, "completed_partial": true},
	// In Accounts review the Accounts Manager may send the request back to its
	// approver (-> pending), the requester may ask for cancellation and the
	// approver may cancel, as on an approved request. Approve-and-assign moves
	// it to 'processing' with its own guarded UPDATE, like a reservation.
	"accounts_review": {"pending": true, "cancellation_requested": true, "cancelled": true, "completed_partial": true},
	// cancellation_requested -> approved (or -> accounts_review, whichever it
	// left) is used only when the approver declines the cancellation
	// (DecideCancellation), never by ApproveRequest.
	//
	// A request Accounts has started paying (processing) may be asked to be
	// cancelled too (decision 12): the holder is told at once, and a decline
	// returns it to them, still reserved.
	"processing":             {"cancellation_requested": true},
	"cancellation_requested": {"cancelled": true, "approved": true, "accounts_review": true, "processing": true},
	// A shortfall the approver accepts closes as completed_partial, so the
	// record keeps "paid in full" and "balance written off" apart.
	"partial_review": {"completed_partial": true},
}

// canTransition reports whether legalTransitions allows moving from one status
// to another.
func canTransition(from, to string) bool {
	return legalTransitions[from][to]
}

// statusPhrase names a request in a status the way a refusal reads it, with
// the right article and plain words ("an approved request", "a request with
// Accounts") instead of the raw status code.
func statusPhrase(status string) string {
	switch status {
	case "approved":
		return "an approved request"
	case "accounts_review":
		return "a request in Accounts review"
	case "cancellation_requested":
		return "a request awaiting a cancellation decision"
	case "processing":
		return "a request with Accounts"
	case "partial_review":
		return "a request in partial review"
	case "completed_partial":
		return "a completed (partly paid) request"
	}
	return "a " + strings.ReplaceAll(status, "_", " ") + " request"
}

// refuseIfPaid stops a cancellation once any money has been paid. After an
// installment a request can be back in 'approved', and cancelling it would hide
// the paid amount and any balance still to recover.
func refuseIfPaid(r Request) error {
	if r.PaidAmount > 0 {
		return fmt.Errorf("%w: a payment has already been recorded; continue the remaining balance or resolve it through partial review instead of cancelling", ErrValidation)
	}
	return nil
}

// checkDecisionRevision binds an approver's decision to the request as their
// screen showed it. When a revision is passed, a blank or out-of-date one is
// refused. Passing none skips the check; only trusted callers (seed data and
// tests) do that. HTTP handlers use the ...AtRevision methods below, whose
// revision argument cannot be left out.
func checkDecisionRevision(ctx context.Context, tx *sql.Tx, req Request, revisions []string) error {
	if len(revisions) == 0 {
		return nil
	}
	return requireRevision(ctx, tx, req, revisions[0], "this request changed; reload and review it before deciding")
}

// The approver's decisions as the HTTP handlers make them. Each one takes the
// revision the approver's screen showed as a required argument and always
// checks it, so a handler cannot drop it by accident: a blank or out-of-date
// revision is refused with ErrValidation.

// ApproveRequestAtRevision is ApproveRequest bound to the reviewed revision.
func (s *Store) ApproveRequestAtRevision(ctx context.Context, actor User, id, approvedAmount int64, note, revision string) error {
	return s.ApproveRequest(ctx, actor, id, approvedAmount, note, revision)
}

// ReturnRequestAtRevision is ReturnRequest bound to the reviewed revision.
func (s *Store) ReturnRequestAtRevision(ctx context.Context, actor User, id int64, comment, revision string) error {
	return s.ReturnRequest(ctx, actor, id, comment, revision)
}

// RejectRequestAtRevision is RejectRequest bound to the reviewed revision.
func (s *Store) RejectRequestAtRevision(ctx context.Context, actor User, id int64, reason, revision string) error {
	return s.RejectRequest(ctx, actor, id, reason, revision)
}

// DecideCancellationAtRevision is DecideCancellation bound to the reviewed
// revision.
func (s *Store) DecideCancellationAtRevision(ctx context.Context, actor User, id int64, accept bool, note, revision string) error {
	return s.DecideCancellation(ctx, actor, id, accept, note, revision)
}

// CancelRequestAtRevision is CancelRequest bound to the reviewed revision.
func (s *Store) CancelRequestAtRevision(ctx context.Context, actor User, id int64, reason, revision string) error {
	return s.CancelRequest(ctx, actor, id, reason, revision)
}

// SubmitRequest resubmits a request the approver returned for correction. It
// is the only way back into 'pending' after a request is raised.
func (s *Store) SubmitRequest(ctx context.Context, actor User, id int64) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.submitRequestTx(ctx, tx, actor, id); err != nil {
		return err
	}
	return tx.Commit()
}

// submitRequestTx is SubmitRequest inside the caller's transaction, so
// EditRequest can save corrections and resubmit as one unit. It re-reads the
// row through tx, so after an edit it checks the edited row. Only the requester
// may resubmit, and the attachment policy is checked against the documents the
// request has now.
func (s *Store) submitRequestTx(ctx context.Context, tx *sql.Tx, actor User, id int64) error {
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.RequesterID != actor.ID {
		return ErrForbidden
	}
	if !canTransition(before.Status, "pending") {
		return fmt.Errorf("%w: %s cannot be submitted", ErrValidation, statusPhrase(before.Status))
	}
	required, err := s.attachmentsRequired(ctx)
	if err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_attachments WHERE request_id=?`, id).Scan(&n); err != nil {
		return err
	}
	if err := validateAttachmentPolicy(required, n, before.AttachmentExceptionReason); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='pending', submitted_at=CURRENT_TIMESTAMP, reminder_last_sent=NULL, updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status=? AND requester_id=?`, id, before.Status, actor.ID)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after := before
	after.Status = "pending"
	return recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "submit", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " resubmitted request " + before.Number, Before: before, After: after})
}

// WithdrawRequest lets the requester take back a request that is still
// pending. A withdrawn request is final, so its verbal approval is forgotten
// with the one helper (clearVerbalApprovalSQL), as on a return or rejection
// (a-L08); the history keeps it, and those told they may pay on it are told
// not to (internal/app's verbal follow-up).
func (s *Store) WithdrawRequest(ctx context.Context, actor User, id int64) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.RequesterID != actor.ID {
		return ErrForbidden
	}
	if !canTransition(before.Status, "withdrawn") {
		return fmt.Errorf("%w: %s cannot be withdrawn", ErrValidation, statusPhrase(before.Status))
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='withdrawn', `+clearVerbalApprovalSQL+`updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status=? AND requester_id=?`, id, before.Status, actor.ID)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after := clearVerbal(before)
	after.Status = "withdrawn"
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "withdraw", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " withdrew request " + before.Number, Before: before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// ApproveRequest records the approver's approval and the amount approved.
// Only the request's approver may approve, never the requester, and only from
// 'pending'. The approved amount is the most Accounts may pay, so it may be
// lower than the amount asked for but never higher. The lock of the
// required-by month is not checked (R3-4): approving writes nothing into that
// month, and the payment is judged by its own paid_on. revisions binds the
// decision to the request as the approver saw it (see checkDecisionRevision).
func (s *Store) ApproveRequest(ctx context.Context, actor User, id, approvedAmount int64, note string, revisions ...string) error {
	if approvedAmount <= 0 {
		return fmt.Errorf("%w: approved amount must be positive", ErrValidation)
	}
	if err := checkLength("approval note", note, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.ManagerID != actor.ID {
		return ErrForbidden
	}
	// Last line of defence against self-approval: the form never offers it and
	// validateRequestInput refuses it, but a row could still reach this state.
	if before.RequesterID == actor.ID {
		return ErrForbidden
	}
	// Not canTransition: the table also allows cancellation_requested ->
	// approved, but that move belongs to DecideCancellation, which needs its own
	// grant, a written reason and its own audit entry.
	if before.Status == "cancellation_requested" {
		return fmt.Errorf("%w: this request is waiting on your cancellation decision — decide that first, and declining it is what returns it to approved", ErrValidation)
	}
	if before.Status != "pending" {
		return fmt.Errorf("%w: %s cannot be approved", ErrValidation, statusPhrase(before.Status))
	}
	// A screen older than the request is refused first: an amount the
	// requester lowered since would otherwise read as the approver asking
	// too much, not as the request having changed (reqj-F20).
	if err := checkDecisionRevision(ctx, tx, before, revisions); err != nil {
		return err
	}
	// The approved amount can be lowered but never raised: approving more than
	// was asked for would need a new request.
	if approvedAmount > before.Amount {
		return fmt.Errorf("%w: you cannot approve more than the %s that was requested — approve up to that amount, or return or reject it so a new request is raised for more", ErrValidation, money.FormatPaise(before.Amount))
	}
	// While Accounts review is switched on (CR-03/05), every approval goes to
	// the Accounts Manager first instead of straight to Accounts.
	to, then := "approved", ""
	if on, err := appSetting(ctx, tx, SettingAccountsReview); err != nil {
		return err
	} else if on == "1" {
		to, then = "accounts_review", ". Now waiting for Accounts review."
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status=?, approved_amount=?, approved_by=?, approved_at=CURRENT_TIMESTAMP, decision_reason=?, updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status='pending' AND manager_id=?`, to, approvedAmount, actor.ID, strings.TrimSpace(note), id, actor.ID)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "approve", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " approved request " + before.Number + " for " + money.FormatPaise(approvedAmount) + then,
		Before:  before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// decideRequest applies an approver's return or reject decision (to is
// "returned" or "rejected"). A written reason is required; missingMsg is the
// refusal when it is blank. Only the request's approver may decide.
func (s *Store) decideRequest(ctx context.Context, actor User, id int64, to, action, reason, missingMsg string, revisions ...string) error {
	reason = strings.TrimSpace(reason)
	if IsBlank(reason) {
		return fmt.Errorf("%w: %s", ErrValidation, missingMsg)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		// A return's field is "What needs correcting" (br3-U).
		if to == "returned" {
			return fmt.Errorf("%w: keep what needs correcting within %d characters", ErrValidation, MaxReasonRunes)
		}
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.ManagerID != actor.ID {
		return ErrForbidden
	}
	if !canTransition(before.Status, to) {
		return fmt.Errorf("%w: %s cannot be %s", ErrValidation, statusPhrase(before.Status), to)
	}
	if err := checkDecisionRevision(ctx, tx, before, revisions); err != nil {
		return err
	}
	// A returned request goes back to the requester to correct, so a verbal
	// approval of the old version no longer stands (CR-01).
	clear := ``
	if to == "returned" {
		clear = clearVerbalApprovalSQL
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status=?, decision_reason=?, `+clear+`updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status=? AND manager_id=?`, to, reason, id, before.Status, actor.ID)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after := before
	if to == "returned" {
		after = clearVerbal(before)
	}
	after.Status, after.DecisionReason = to, reason
	summary := map[string]string{
		"returned": " returned request ",
		"rejected": " rejected request ",
	}[to]
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: action, EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + summary + before.Number + ": " + reason, Before: before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// ReturnRequest sends a pending request back to the requester for correction,
// with a comment saying what to fix.
func (s *Store) ReturnRequest(ctx context.Context, actor User, id int64, comment string, revisions ...string) error {
	return s.decideRequest(ctx, actor, id, "returned", "return", comment, "a comment is required to return a request", revisions...)
}

// RejectRequest closes a pending request as rejected, with a reason. The
// requester can re-raise it as a new request (ReraiseRequest).
func (s *Store) RejectRequest(ctx context.Context, actor User, id int64, reason string, revisions ...string) error {
	return s.decideRequest(ctx, actor, id, "rejected", "reject", reason, "a reason is required to reject a request", revisions...)
}

// RejectReturnedRequest closes a returned request as rejected, with a reason
// (decision 10): its approver may, and so may an administrator rescuing a
// request whose requester will not correct it, for instance one who has left
// (asAdministrator, decided by the caller as for ReassignRequest). The
// requester withdraws instead, so is never the one rejecting. The request is
// re-read inside the transaction, so a resubmit that got there first wins
// and this is refused.
func (s *Store) RejectReturnedRequest(ctx context.Context, actor User, id int64, reason, revision string, asAdministrator bool) error {
	reason = strings.TrimSpace(reason)
	if IsBlank(reason) {
		return fmt.Errorf("%w: a reason is required to reject a request", ErrValidation)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.RequesterID == actor.ID || (!asAdministrator && before.ManagerID != actor.ID) {
		return ErrForbidden
	}
	if before.Status != "returned" || !canTransition(before.Status, "rejected") {
		return fmt.Errorf("%w: %s cannot be rejected", ErrValidation, statusPhrase(before.Status))
	}
	if err := checkDecisionRevision(ctx, tx, before, []string{revision}); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='rejected', decision_reason=?, updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status='returned'`, reason, id)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after := before
	after.Status, after.DecisionReason = "rejected", reason
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "reject", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " rejected returned request " + before.Number + ": " + reason, Before: before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// reassignableStatuses are the states in which a request is waiting on its
// approver, and so can be handed to another. They match the states the
// deactivate-user warning lists (approverOpenStatuses), so every request that
// warning tells the administrator to reassign can in fact be reassigned. The
// one exception is accounts_review: the warning lists it, but its approver is
// replaced when it is sent back (AccountsSendBack), not reassigned.
var reassignableStatuses = map[string]bool{
	"pending": true, "returned": true, "cancellation_requested": true, "partial_review": true,
}

// ReassignRequest hands a request to a different approver, with a reason.
//
// Whether the actor may do so is decided by the caller and passed as
// asAdministrator: false means the actor is the request's own approver handing
// it on, true means an administrator, who may move any request waiting on
// its approver, whether or not that approver can still act (decision 4). For the first case the store checks again, on the row inside the
// transaction, that the actor is still the approver, because an administrator
// may have moved the request since the caller looked. Whoever the actor is,
// nobody may reassign a request to themselves, to its requester, or to anyone
// who recorded, reserved or checked a payment on it (ruling R4-1), and the new
// approver must be able to approve.
func (s *Store) ReassignRequest(ctx context.Context, actor User, id, newManagerID int64, reason string, asAdministrator bool) error {
	reason = strings.TrimSpace(reason)
	if IsBlank(reason) {
		return fmt.Errorf("%w: a reason is required to reassign", ErrValidation)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		return err
	}
	if newManagerID <= 0 {
		return fmt.Errorf("%w: choose an approver to reassign to", ErrValidation)
	}
	if newManagerID == actor.ID {
		return fmt.Errorf("%w: you cannot reassign a request to yourself", ErrValidation)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Read on the transaction, so a role change cannot slip in between.
	if err := requireApprover(ctx, tx, newManagerID); err != nil {
		return err
	}
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	// Only the giver of a verbal approval still to be recorded may record it
	// (decision 7).
	if err := VerbalReassignRefusal(before); err != nil {
		return err
	}
	if !ReassignableRequest(before) {
		return fmt.Errorf("%w: %s cannot be reassigned", ErrValidation, statusPhrase(before.Status))
	}
	if !asAdministrator && before.ManagerID != actor.ID {
		return fmt.Errorf("%w: this request is with %s now, so it is not yours to reassign", ErrForbidden, before.ManagerName)
	}
	// Handing it to the approver it is already with would write a history
	// line, send a notice and restart the reminders for nothing (V-req-26).
	if newManagerID == before.ManagerID {
		return fmt.Errorf("%w: this request is already with %s; choose a different approver", ErrValidation, before.ManagerName)
	}
	if newManagerID == before.RequesterID {
		return fmt.Errorf("%w: a request cannot be reassigned to its own requester", ErrValidation)
	}
	// Nor to anyone who handled its money (ruling R4-1).
	if handlers, err := paymentHandlersQ(ctx, tx, before); err != nil {
		return err
	} else if handlers[newManagerID] {
		return ErrReassignToPayer
	}
	// The reason is written to decision_reason only while the request is
	// pending. On a returned request that column holds the correction the
	// requester is reading, and on a frozen or partial one the approval note;
	// the reason is in the audit row either way.
	// While pending, the verbal approval was the old approver's, so it goes
	// (CR-01). Later, the approval to record keeps its paid-on-verbal facts.
	reasonSQL := `decision_reason=?, ` + clearVerbalApprovalSQL
	args := []any{newManagerID, reason, id, before.Status, before.ManagerID}
	if before.Status != "pending" {
		reasonSQL = ``
		args = []any{newManagerID, id, before.Status, before.ManagerID}
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET manager_id=?, `+reasonSQL+restartReminderSQL+`updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status=? AND manager_id=?`, args...)
	if err != nil {
		return classify(err)
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		// Not "reassign": that action name means handing over an Accounts
		// reservation on the same entity type.
		Action: "approval_reassign", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " reassigned request " + before.Number + " to " + after.ManagerName + ": " + reason,
		Before:  before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// ApprovalReassignedTo is the approver uid handed request id to in uid's
// latest approval reassignment (ReassignRequest), or 0 when uid never
// reassigned it. The Approvals notice after a reassignment uses it: an
// approver whose request scope is "assigned" no longer sees the request they
// handed on, but may still be told where it went.
func (s *Store) ApprovalReassignedTo(ctx context.Context, id, uid int64) (int64, error) {
	var to sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT json_extract(after_json,'$.ManagerID') FROM audit_log
 WHERE entity_type='payment_request' AND entity_id=? AND action='approval_reassign' AND actor_id=?
 ORDER BY id DESC LIMIT 1`, id, uid).Scan(&to)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return to.Int64, err
}

// reraiseApproverTx picks the approver of a re-raised copy: chosen, when the
// requester chose one; else the original approver while they may still
// approve it (approverSQL); else the requester's default approver if they
// may. With neither it refuses with ErrReraiseNeedsApprover, or with
// ErrReraiseNoDefaultApprover while approver choice is off. Whoever it
// picks is checked again with the rest of the copy (prepareRequestInput and
// the approver-choice rule).
func reraiseApproverTx(ctx context.Context, tx *sql.Tx, requesterID, original, chosen int64) (int64, error) {
	if chosen > 0 {
		return chosen, nil
	}
	_, eligible, err := approverStanding(ctx, tx, original)
	if err != nil || eligible {
		return original, err
	}
	var def sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT default_approver_id FROM users WHERE id=?`, requesterID).Scan(&def); err != nil {
		return 0, err
	}
	if def.Valid && def.Int64 != requesterID {
		if _, eligible, err = approverStanding(ctx, tx, def.Int64); err != nil {
			return 0, err
		}
		if eligible {
			return def.Int64, nil
		}
	}
	choice, err := appSetting(ctx, tx, "allow_approver_choice")
	if err != nil {
		return 0, err
	}
	if choice == "0" {
		return 0, ErrReraiseNoDefaultApprover
	}
	return 0, ErrReraiseNeedsApprover
}

// ReraisedSourceID is the id of the rejected request that request id was
// re-raised from, or 0 if it is not a re-raised copy.
func (s *Store) ReraisedSourceID(ctx context.Context, id int64) (int64, error) {
	var source sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT reraised_from_id FROM payment_requests WHERE id=?`, id).Scan(&source); err != nil {
		return 0, err
	}
	return source.Int64, nil
}

// ReraisedCopyID is the id of the request re-raised from request id, or 0 if
// it has not been re-raised.
func (s *Store) ReraisedCopyID(ctx context.Context, id int64) (int64, error) {
	var copyID int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM payment_requests WHERE reraised_from_id=?`, id).Scan(&copyID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return copyID, err
}

// ErrReraiseNeedsApprover refuses a re-raise whose original approver may no
// longer decide it when the requester has no default approver who may either.
// The request page then offers an approver choice on its re-raise form.
var ErrReraiseNeedsApprover = fmt.Errorf("%w: The approver of this request can no longer approve it, and you have no default approver who can. Choose an approver below to raise it again.", ErrValidation)

// ErrReraiseNoDefaultApprover is that refusal while approver choice is off
// (allow_approver_choice '0'): requests must go to the default approver, so
// choosing another is no way forward and only an administrator can help.
var ErrReraiseNoDefaultApprover = fmt.Errorf("%w: The approver of this request can no longer approve it, and your default approver cannot take it either. Ask an administrator to change your default approver, then raise it again.", ErrValidation)

// ReraiseRequest copies the requester's own rejected request into a new
// request, which is pending from the start with its own number, and carries its
// attachments (the copies point at the same stored files; attachment files are
// never deleted once a request holds them). It returns the new request's id and
// true.
//
// A request is re-raised once (R1-7): if it already has been, the request that
// re-raise made is returned with false and nothing is written. The new request records its
// source in reraised_from_id, which is unique, and the check runs inside the
// write transaction, so a double-click or two tabs still make one request.
//
// The copy is a new request, so inside the transaction it is validated exactly
// as CreateRequest validates one (prepareRequestInput, the attachment rule, the
// approver-choice rule, then the duplicate and statutory checks): a retired
// project or head, an inactive vendor, an urgency flag the policy now forbids,
// a missing document or an invoice or statutory period now live on another
// request is refused with the message a new request would get.
//
// The approver is managerID when the requester chose one (it is checked like
// any approver). Otherwise the copy keeps the original's approver while they
// may still approve it (approverSQL), or goes to the requester's default
// approver if that person may; with neither, it is refused with
// ErrReraiseNeedsApprover so the requester can choose one.
//
// The copy keeps the original's duplicate override reason unless the
// requester gives one (duplicateReason, blank for none): a duplicate refusal
// asks for it, as it would on a new request (USR-06).
func (s *Store) ReraiseRequest(ctx context.Context, actor User, id, managerID int64, duplicateReason string) (int64, bool, error) {
	required, err := s.attachmentsRequired(ctx)
	if err != nil {
		return 0, false, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	src, err := requestInTx(ctx, tx, id)
	if err != nil {
		return 0, false, err
	}
	if src.RequesterID != actor.ID {
		return 0, false, ErrForbidden
	}
	if src.Status != "rejected" {
		return 0, false, fmt.Errorf("%w: only a rejected request can be re-raised", ErrValidation)
	}
	var existing int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM payment_requests WHERE reraised_from_id=?`, id).Scan(&existing)
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	if why, err := reraiseBlockerQ(ctx, tx, src); err != nil {
		return 0, false, err
	} else if why != "" {
		return 0, false, ReraiseBlockedError{Msg: why}
	}
	srcIn := requestInputOf(src)
	if srcIn.ManagerID, err = reraiseApproverTx(ctx, tx, actor.ID, src.ManagerID, managerID); err != nil {
		return 0, false, err
	}
	if srcIn.Splits, err = requestSplitsQ(ctx, tx, id); err != nil {
		return 0, false, err
	}
	// The override reason the original was accepted with lets the copy past
	// the same duplicate checks, unless the requester gave a new one.
	if err := tx.QueryRowContext(ctx, `SELECT duplicate_override_reason FROM payment_requests WHERE id=?`, id).Scan(&srcIn.DuplicateReason); err != nil {
		return 0, false, err
	}
	if strings.TrimSpace(duplicateReason) != "" {
		srcIn.DuplicateReason = duplicateReason
	}
	// With urgent requests switched off since, the copy is raised as a
	// normal request rather than refused for a flag the requester cannot
	// untick here (V-req-19); the confirmation page says so.
	if mode, err := urgencyMode(ctx, tx); err != nil {
		return 0, false, err
	} else if mode == "disabled" {
		srcIn.Urgent, srcIn.UrgencyReason = false, ""
	}
	// The requester cannot correct the copy before it is raised, so a
	// required-by date that has passed since is not held against it (R2-8);
	// editing the copy later applies the full rule.
	in, _, err := prepareRequestInput(ctx, tx, actor, srcIn, true)
	if err != nil {
		return 0, false, err
	}
	var attachments int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_attachments WHERE request_id=?`, id).Scan(&attachments); err != nil {
		return 0, false, err
	}
	if err := validateAttachmentPolicy(required, attachments, in.AttachmentExceptionReason); err != nil {
		return 0, false, err
	}
	if err := requireApproverChoice(ctx, tx, actor.ID, in.ManagerID, 0); err != nil {
		return 0, false, err
	}
	if err := requireDuplicateReasonTx(ctx, tx, in, 0); err != nil {
		return 0, false, err
	}
	if err := checkStatutoryTx(ctx, tx, &in, 0); err != nil {
		return 0, false, err
	}
	if err := s.requireRequestCreateRate(ctx, tx, actor.ID); err != nil {
		return 0, false, err
	}
	year, err := localRequestNumberYear(tx, time.Now())
	if err != nil {
		return 0, false, err
	}
	number, err := NextRequestNumber(tx, year)
	if err != nil {
		return 0, false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO payment_requests
 (number,status,treatment,type,recoverable_category,recoverable_category_id,project_id,head_id,
  vendor_id,vendor_payee,short_title,amount,purpose,needed_by,invoice_no,invoice_date,expense_date,
  advance_reason,counterparty,expected_return_date,repayment_notes,urgent,urgency_reason,
  attachment_exception_reason,requester_id,manager_id,submitted_at,
  statutory_category,statutory_period,challan_ref,penalty_amount,duplicate_override_reason,reraised_from_id,invoice_key,
  verbal_bar_at,verbal_bar_by,verbal_bar_note)
 SELECT ?, 'pending', treatment, type, recoverable_category, recoverable_category_id, project_id, head_id,
  vendor_id, vendor_payee, short_title, amount, ?, needed_by, invoice_no, invoice_date, expense_date,
  ?, counterparty, expected_return_date, ?, ?, ?,
  attachment_exception_reason, requester_id, ?, CURRENT_TIMESTAMP,
  statutory_category, statutory_period, challan_ref, penalty_amount, ?, id, invoice_key,
  `+copyDisputeBarSQL+`
 FROM payment_requests WHERE id=? AND status='rejected' AND requester_id=?`, number, in.Purpose, in.AdvanceReason, in.RepaymentNotes,
		boolInt(in.Urgent), in.UrgencyReason, in.ManagerID, strings.TrimSpace(in.DuplicateReason), id, actor.ID)
	// The unique index on reraised_from_id is only a backstop: _txlock=immediate
	// serialises writers, so the lookup above always sees an earlier copy; if it
	// ever fired, classify would report it as ErrDuplicate.
	if err != nil {
		return 0, false, classify(err)
	}
	if err := affectedOne(res); err != nil {
		return 0, false, err
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return 0, false, err
	}
	if err := replaceRequestSplitsTx(ctx, tx, newID, in.Splits); err != nil {
		return 0, false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO request_attachments(request_id,original_name,stored_path,mime_type,size_bytes,uploaded_by)
 SELECT ?, original_name, stored_path, mime_type, size_bytes, uploaded_by FROM request_attachments WHERE request_id=? ORDER BY created_at, id`, newID, id); err != nil {
		return 0, false, classify(err)
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "reraise", EntityType: "payment_request", EntityID: &newID,
		Summary: actor.Name + " re-raised " + src.Number + " as " + number + duplicateNote(in) + carriedDisputeNote(src),
		After:   map[string]any{"source": src.Number, "number": number}}); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return newID, true, nil
}

// requestInputOf is a stored request as the form would post it, so a re-raise
// can be validated by the same code as a new request.
func requestInputOf(r Request) RequestInput {
	id := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	return RequestInput{
		Treatment: r.Treatment, Type: r.Type, RecoverableCategory: r.RecoverableCategory,
		ProjectID: id(r.ProjectID), HeadID: id(r.HeadID), VendorID: id(r.VendorID),
		VendorPayee: r.VendorPayee, ShortTitle: r.ShortTitle, Amount: r.Amount, Purpose: r.Purpose,
		NeededBy: r.NeededBy, InvoiceNo: r.InvoiceNo, InvoiceDate: r.InvoiceDate, ExpenseDate: r.ExpenseDate,
		AdvanceReason: r.AdvanceReason, Counterparty: r.Counterparty, ExpectedReturnDate: r.ExpectedReturnDate,
		RepaymentNotes: r.RepaymentNotes, Urgent: r.Urgent, UrgencyReason: r.UrgencyReason,
		AttachmentExceptionReason: r.AttachmentExceptionReason, ManagerID: r.ManagerID,
		StatutoryCategory: r.StatutoryCategory, StatutoryPeriod: r.StatutoryPeriod,
		ChallanRef: r.ChallanRef, PenaltyAmount: r.PenaltyAmount,
	}
}

// CancellationAskable reports whether a request is in a state its requester
// may ask to have cancelled: approved and waiting (AwaitingPayment), or with
// Accounts, who have started paying it (decision 12). Whether money has been
// paid is checked separately (refuseIfPaid).
func CancellationAskable(r Request) bool {
	return r.AwaitingPayment() || r.Status == "processing"
}

// RequestCancellation lets the requester ask for an approved request to be
// cancelled, with a reason. Payment freezes at once: Accounts only reserve
// requests that are 'approved', and only pay one that is 'processing'. A
// request Accounts has already reserved keeps its holder (processing_by), who
// is told at once and gets it back if the approver declines. The approver
// then accepts or declines (DecideCancellation). A request with money already
// paid cannot be cancelled.
func (s *Store) RequestCancellation(ctx context.Context, actor User, id int64, reason string) error {
	reason = strings.TrimSpace(reason)
	if IsBlank(reason) {
		return fmt.Errorf("%w: say why it should be cancelled", ErrValidation)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.RequesterID != actor.ID {
		return ErrForbidden
	}
	if !CancellationAskable(before) || !canTransition(before.Status, "cancellation_requested") {
		return fmt.Errorf("%w: %s cannot be sent for cancellation", ErrValidation, statusPhrase(before.Status))
	}
	if err := refuseIfPaid(before); err != nil {
		return err
	}
	// An Accounts hold is suspended, not removed. on_hold=1 must imply one of
	// HoldStatuses (the hold tab, the hold pill and ReserveRequest rely on
	// it), so the flag is cleared. hold_reason is kept: it is the accountant's
	// unanswered question, and DecideCancellation restores the hold from it if
	// the cancellation is declined. Screens show a hold only when on_hold=1, so
	// the kept reason is not displayed meanwhile.
	// pre_cancel_status remembers whether it was approved or in Accounts
	// review (CR-03/05), so a declined cancellation returns it there.
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='cancellation_requested', pre_cancel_status=status, cancel_reason=?, on_hold=0, updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status IN ('approved','accounts_review','processing') AND status=? AND requester_id=?`, reason, id, before.Status, actor.ID)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "cancel_request", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " asked for cancellation of " + before.Number + ": " + closedSentence(reason) + " Payment frozen.",
		Before:  before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// DecideCancellation is the approver's answer to a cancellation request.
// Accepting cancels the request for good (and is refused once money has been
// paid). Declining returns it to 'approved' and needs a written reason, because
// Accounts and the requester both read it. The decision is bound to the
// revision the approver saw, like approve, return and reject.
func (s *Store) DecideCancellation(ctx context.Context, actor User, id int64, accept bool, note string, revisions ...string) error {
	note = strings.TrimSpace(note)
	if !accept && IsBlank(note) {
		return fmt.Errorf("%w: say why it should still be paid", ErrValidation)
	}
	if err := checkLength("note", note, MaxReasonRunes); err != nil {
		return err
	}
	// Accepting a cancellation is cancelling the request, so it is recorded
	// under the same "cancel" action as an outright cancel; the summary says
	// who asked for it.
	to, action := "cancelled", "cancel"
	if !accept {
		to, action = "approved", "cancel_decline"
	}
	// Accepting clears any suspended Accounts hold, since a cancelled request
	// cannot be on hold, and the reservation, which ends with it (br1-U6;
	// the handler still tells the accountant who held it). Declining restores
	// the hold that RequestCancellation suspended, if there was one: only
	// Accounts lifts a hold. Either way pre_cancel_status has done its job
	// once the decision is made, so it is cleared (r2b-U4).
	holdSQL := `, on_hold=0, hold_reason='', processing_by=NULL, processing_at=NULL, pre_cancel_status=''`
	if !accept {
		holdSQL = `, on_hold=CASE WHEN COALESCE(hold_reason,'') <> '' THEN 1 ELSE 0 END, pre_cancel_status=''`
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.ManagerID != actor.ID {
		return ErrForbidden
	}
	if before.Status != "cancellation_requested" || !canTransition(before.Status, to) {
		return fmt.Errorf("%w: there is no cancellation to decide on %s", ErrValidation, statusPhrase(before.Status))
	}
	// A declined cancellation returns the request to where it was asked from:
	// approved, Accounts review (CR-03/05), or the accountant holding it
	// (decision 12), with its hold, if it had one (ruling R3-10).
	if !accept {
		var prev string
		if err := tx.QueryRowContext(ctx, `SELECT pre_cancel_status FROM payment_requests WHERE id=?`, id).Scan(&prev); err != nil {
			return err
		}
		if prev == "accounts_review" || prev == "processing" {
			to = prev
		}
	}
	if accept {
		// Accepting writes off whatever is unpaid, so whoever recorded a
		// payment on it never does (ruling R4-1). Declining stays theirs.
		if err := refuseDecideOwnPaymentTx(ctx, tx, before, actor.ID); err != nil {
			return err
		}
		if err := refuseIfPaid(before); err != nil {
			return err
		}
	}
	if err := checkDecisionRevision(ctx, tx, before, revisions); err != nil {
		return err
	}

	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status=?, decision_reason=?`+holdSQL+`, updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status='cancellation_requested' AND manager_id=?`, to, note, id, actor.ID)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	summary := actor.Name + " cancelled " + before.Number + " at the requester's asking"
	if !accept {
		summary = actor.Name + " declined the cancellation of " + before.Number + ": " + closedSentence(note) + " Payment unfrozen."
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: action, EntityType: "payment_request", EntityID: &id,
		Summary: summary, Before: before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// CancelRequest lets the approver cancel an approved request outright, without
// the requester asking. A reason is required, a request with money already paid
// cannot be cancelled, and the decision is bound to the revision the approver
// saw. Any Accounts hold is cleared, since a cancelled request cannot be on hold.
func (s *Store) CancelRequest(ctx context.Context, actor User, id int64, reason string, revisions ...string) error {
	reason = strings.TrimSpace(reason)
	if IsBlank(reason) {
		return fmt.Errorf("%w: a reason is required to cancel a request", ErrValidation)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.ManagerID != actor.ID {
		return ErrForbidden
	}
	if !canTransition(before.Status, "cancelled") {
		return fmt.Errorf("%w: %s cannot be cancelled", ErrValidation, statusPhrase(before.Status))
	}
	if err := refuseIfPaid(before); err != nil {
		return err
	}
	if err := checkDecisionRevision(ctx, tx, before, revisions); err != nil {
		return err
	}

	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='cancelled', cancel_reason=?, on_hold=0, hold_reason='', updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status=? AND manager_id=?`, reason, id, before.Status, actor.ID)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	after, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "cancel", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " cancelled request " + before.Number + ": " + reason,
		Before:  before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// ContinuePartial is the approver's answer to a partial review when the rest
// of the approved amount should still be paid: the request goes back to
// 'approved' and Accounts can pay the balance. It never raises the approved
// amount or changes a recorded payment. The actor must still be able to see the
// request, be its approver, and there must be a balance left to pay.
func (s *Store) ContinuePartial(ctx context.Context, actor User, id int64, note string) error {
	if IsBlank(note) {
		return fmt.Errorf("%w: explain when the remaining balance should be paid", ErrValidation)
	}
	if err := checkLength("note", note, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := paymentRequestScopeTx(ctx, tx, actor.ID, id); err != nil {
		return err
	}
	if before.ManagerID != actor.ID {
		return ErrForbidden
	}
	if before.Status != "partial_review" {
		return fmt.Errorf("%w: only a partial review can return to payment", ErrValidation)
	}
	ceiling := before.Amount
	if before.ApprovedAmount != nil {
		ceiling = *before.ApprovedAmount
	}
	if before.PaidAmount >= ceiling {
		return fmt.Errorf("%w: there is no approved balance left to pay", ErrValidation)
	}
	// While Accounts review is on (CR-03/05) the balance goes back to the
	// Accounts Manager to assign, not to an open pool.
	to := "approved"
	if on, err := appSetting(ctx, tx, SettingAccountsReview); err != nil {
		return err
	} else if on == "1" {
		to = "accounts_review"
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status=?,processing_by=NULL,processing_at=NULL,assigned_by=NULL,assign_note='',concern_open=0,updated_at=CURRENT_TIMESTAMP WHERE id=? AND status='partial_review'`, to, id)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name, Action: "continue_payment", EntityType: "payment_request", EntityID: &id, Summary: actor.Name + " kept the approved balance payable: " + strings.TrimSpace(note)}); err != nil {
		return err
	}
	return tx.Commit()
}

// MinCloseReasonRunes is the shortest reason CloseBalance accepts.
const MinCloseReasonRunes = 10

// BalanceClosable reports whether r is a partly paid request with a balance
// still to pay and nobody paying it: approved, or in Accounts review while
// that is on. CloseBalance can close it (ruling R3-3).
func (r Request) BalanceClosable() bool {
	return r.AwaitingPayment() && r.PaidAmount > 0 && r.PaidAmount < approvedOf(r)
}

// MayCloseBalance reports whether a person with permissions ps may close
// r's balance: its approver holding approval:accept_partial, as for
// accepting a shortfall, or anyone holding payment:settle; never someone who
// handled its money (handledMoney, paymentHandlersQ, rulings R4-1 and R5-1).
func MayCloseBalance(ps PermissionSet, uid int64, r Request, handledMoney bool) bool {
	return !handledMoney && ((r.ManagerID == uid && ps.Can("approval", "accept_partial")) || ps.Can("payment", "settle"))
}

// CloseBalance closes a partly paid request whose balance will not be paid
// (ruling R3-3), say because the vendor cancelled the rest of the order. It
// becomes completed_partial, as an accepted shortfall does, with no new
// payment: the payments already recorded stand and the balance is written
// off. The request leaves every payable queue and total, and any hold and any
// deduction lines set for its next payment go with it. The reason, of at
// least MinCloseReasonRunes characters, is recorded in its history.
func (s *Store) CloseBalance(ctx context.Context, actor User, id int64, reason string) error {
	reason = strings.TrimSpace(reason)
	if visibleRunes(reason) < MinCloseReasonRunes {
		return fmt.Errorf("%w: Write why the balance will not be paid, in at least %d characters.", ErrValidation, MinCloseReasonRunes)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, ps, err := requestVisibleTx(ctx, tx, actor.ID, id)
	if err != nil {
		return err
	}
	// Whoever paid part of it never writes the rest off (ruling R4-1).
	if err := refuseDecideOwnPaymentTx(ctx, tx, before, actor.ID); err != nil {
		return err
	}
	if !MayCloseBalance(ps, actor.ID, before, false) {
		return fmt.Errorf("%w: only the approver, or Accounts with the settle permission, can close the balance", ErrForbidden)
	}
	if !canTransition(before.Status, "completed_partial") || !before.BalanceClosable() {
		return fmt.Errorf("%w: only an approved request that is partly paid, with a balance left and nobody paying it, can be closed this way", ErrValidation)
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='completed_partial', on_hold=0, hold_reason='',
		assigned_by=NULL, assign_note='', updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status=? AND processing_by IS NULL
		AND EXISTS (SELECT 1 FROM payments p WHERE p.request_id=payment_requests.id AND p.voided_at IS NULL)`, id, before.Status)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM request_deductions WHERE request_id=?`, id); err != nil {
		return err
	}
	after, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "close_balance", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " closed the request with " + money.FormatPaise(approvedOf(before)-before.PaidAmount) + " not paid: " + reason,
		Before:  before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// closedSentence ends a reason someone typed with a full stop, unless it
// already ends with . ! ? or … (also inside a closing quote or bracket), so a
// history line never reads "shipped.. Payment unfrozen." (USR-08).
func closedSentence(s string) string {
	s = strings.TrimSpace(s)
	end := strings.TrimRight(s, `"'”’)]`)
	if r, _ := utf8.DecodeLastRuneInString(end); r != utf8.RuneError && strings.ContainsRune(".!?…", r) {
		return s
	}
	return s + "."
}
