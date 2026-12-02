// accounts_queue.go is the Accounts side of a request: taking an approved
// request for processing (a reservation), releasing or reassigning it,
// recording its payment, accepting or questioning a partial settlement, holds,
// and the queue that lists all of this.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fervidbudget/internal/money"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ReserveRequest's three refusal causes, distinguished so the conflict screen
// can tell the accountant what actually happened instead of "Someone else took
// this request" for all three. Each wraps ErrForbidden, so every
// existing errors.Is(err, ErrForbidden) branch — including the handler that
// routes reservation refusals to the conflict screen — keeps working; a caller
// that wants the real cause branches with errors.Is on the specific sentinel.
var (
	// ErrAlreadyReserved: the request is in 'processing', held by somebody.
	ErrAlreadyReserved = fmt.Errorf("%w: someone else is already processing this request", ErrForbidden)
	// ErrRequestOnHold: the request is approved but paused; the hold reason is
	// on the request and only Accounts lifts it.
	ErrRequestOnHold = fmt.Errorf("%w: this request is on hold", ErrForbidden)
	// ErrRequestNotApproved: the request is in some other state — pending,
	// completed, cancelled — that offers nothing to reserve.
	ErrRequestNotApproved = fmt.Errorf("%w: only an approved request can be taken for processing", ErrForbidden)
)

// The refusals of someone paying a request they raised or approved (ruling
// R3-5), named so a handler can show them on the request's page instead of
// the reservation conflict screen.
var (
	ErrPayOwnRaised   = fmt.Errorf("%w: you cannot pay a request you raised yourself", ErrForbidden)
	ErrPayOwnApproved = fmt.Errorf("%w: you approved this request, so someone else must pay it", ErrForbidden)
	// ErrPayDisputedVerbal: the verbal approval it was taken on is disputed.
	ErrPayDisputedVerbal = fmt.Errorf("%w: the approver says they did not give the verbal approval this request was taken on, so nothing more can be paid on it. Reverse its payments and it goes back to the approver for an approval in the app", ErrValidation)
	// ErrPayNeedsProcess refuses recording a request's payment to someone
	// without payment:process, even one still holding its reservation.
	ErrPayNeedsProcess = fmt.Errorf("%w: paying a request needs the Payments · Process permission, which your role no longer holds. Ask an administrator, or ask a colleague to pay it", ErrForbidden)
)

// RaisedOrApprovedBy reports whether uid raised r, is the approver it is
// routed to, or approved it at any point (PastApprovers: an approval, a
// recorded approval, or the verbal approval a pay-out was taken on, ruling
// R5-1), so moving the approval on does not clear them. Such a person may not
// take, be given or record its payment (ruling R3-5): the person paid, or the
// person who said yes, would be the only one to confirm the money went out.
// Nor may they keep Accounts' controls on it: holds and reservations (R5-1).
//
// The past approvers are only known when PastApprovers was loaded: the
// single-request reads (Request, requestInTx) and LinkablePaymentRequests
// load it. A row from any other list must be loaded with withPastApproversQ
// before it is asked; raisedOrApprovedBySQL is the SQL form for queries.
func (r Request) RaisedOrApprovedBy(uid int64) bool {
	return r.RequesterID == uid || r.ManagerID == uid || (r.ApprovedBy != nil && *r.ApprovedBy == uid) || slices.Contains(r.PastApprovers, uid)
}

// approvalRowsSQL are the history rows that record someone approving a
// request (approvalOfSQL for request r), read through
// idx_audit_entity_id_created; approvalActorSQL is who each one says
// approved it: the actor of an approval or a recorded approval, and for a
// verbal pay-out the approver it was taken on.
const (
	approvalActionsSQL = `'approve','record_approval','reserve_verbal'`
	approvalRowsSQL    = `FROM audit_log a WHERE a.entity_type='payment_request'
	AND a.action IN (` + approvalActionsSQL + `)`
	approvalOfSQL    = approvalRowsSQL + ` AND a.entity_id=r.id`
	approvalActorSQL = `CASE WHEN a.action='reserve_verbal' THEN json_extract(a.after_json,'$.approved_by') ELSE a.actor_id END`
)

// decidedBySQL is the requests (aliased r) the viewer decided as approver:
// approved by them (approvalActorSQL, as PastApprovers counts it), or
// rejected, returned or cancelled by them (only a request's approver can,
// so the actor is the approver). It takes the viewer's id once. The rows are
// found through idx_audit_decider (migration v56), which holds exactly these
// actions keyed by approvalActorSQL, so the audit_log columns are written
// unaliased there and must stay the same expression here.
const decidedBySQL = `r.id IN (SELECT a.entity_id FROM audit_log a WHERE a.entity_type='payment_request'
	AND a.action IN (` + approvalActionsSQL + `,'reject','return','cancel') AND ` + approvalActorSQL + `=?)`

// pastApproversSQL lists, for the request ids it is given (one ? each, in
// place of %s), each request id and one person who approved it.
const pastApproversSQL = `SELECT a.entity_id, ` + approvalActorSQL + ` ` + approvalRowsSQL + ` AND a.entity_id IN (%s)`

// withPastApproversQ fills PastApprovers on reqs in one query for them all.
// Only the single-request reads and the checks that decide separation of
// duties load it; lists use raisedOrApprovedBySQL or batch the page.
func withPastApproversQ(ctx context.Context, q querier, reqs []Request) error {
	if len(reqs) == 0 {
		return nil
	}
	at := make(map[int64][]int, len(reqs))
	args := make([]any, 0, len(reqs))
	for i, r := range reqs {
		reqs[i].PastApprovers = nil
		if _, seen := at[r.ID]; !seen {
			args = append(args, r.ID)
		}
		at[r.ID] = append(at[r.ID], i)
	}
	rows, err := q.QueryContext(ctx, fmt.Sprintf(pastApproversSQL, strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var who sql.NullInt64
		if err := rows.Scan(&id, &who); err != nil {
			return err
		}
		if !who.Valid {
			continue
		}
		for _, i := range at[id] {
			reqs[i].PastApprovers = append(reqs[i].PastApprovers, who.Int64)
		}
	}
	return rows.Err()
}

// raisedOrApprovedBySQL is RaisedOrApprovedBy in SQL, for a request aliased
// r. It takes the viewer's id four times: raisedOrApprovedByArgs.
const raisedOrApprovedBySQL = `(r.requester_id=? OR r.manager_id=? OR COALESCE(r.approved_by,0)=?
	OR EXISTS (SELECT 1 ` + approvalOfSQL + ` AND ` + approvalActorSQL + `=?))`

// raisedOrApprovedByArgs are raisedOrApprovedBySQL's arguments for uid.
func raisedOrApprovedByArgs(uid int64) []any { return []any{uid, uid, uid, uid} }

// refuseOwnPayment is RaisedOrApprovedBy as the refusal the actor uid reads
// when they try to pay r themselves, or nil.
func refuseOwnPayment(uid int64, r Request) error {
	switch {
	case r.RequesterID == uid:
		return ErrPayOwnRaised
	case r.RaisedOrApprovedBy(uid):
		return ErrPayOwnApproved
	}
	return nil
}

// ReserveRequest atomically moves an approved, unclaimed, not-on-hold request to
// 'processing' reserved by actor. The single conditional UPDATE is the
// concurrency guarantee: only the first committer matches, so a losing caller
// sees RowsAffected()==0. Only then — the race is already lost — is the row
// re-read to name which of the three causes refused it.
func (s *Store) ReserveRequest(ctx context.Context, actor User, id int64) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := paymentRequestScopeTx(ctx, tx, actor.ID, id); err != nil {
		return err
	}
	req, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := refuseOwnPayment(actor.ID, req); err != nil {
		return err
	}
	if err := refuseReverserPayQ(ctx, tx, id, actor.ID); err != nil {
		return err
	}
	if req.Status == "approved" {
		if err := refuseRetiredCharge(ctx, tx, id); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests
		SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP, updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status='approved' AND processing_by IS NULL AND on_hold=0`, actor.ID, id)
	if err != nil {
		return classify(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var status string
		var processingBy sql.NullInt64
		var onHold int
		if err := tx.QueryRowContext(ctx, `SELECT status, processing_by, on_hold FROM payment_requests WHERE id=?`, id).Scan(&status, &processingBy, &onHold); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		switch {
		// A held request says so first: whether or not someone holds it, the
		// hold is what keeps it from being taken.
		case onHold == 1:
			return ErrRequestOnHold
		case status == "processing" || processingBy.Valid:
			return ErrAlreadyReserved
		default:
			return ErrRequestNotApproved
		}
	}
	// Every payment_request summary written on this side starts with the actor,
	// as the request-module ones do: the detail thread shows the summary as the
	// line's whole title, so a summary that leaves the name out is a line that
	// says what happened and not who did it.
	if err := recordAuditTx(ctx, tx, auditBy(actor, "process", "payment_request", &id, actor.Name+" reserved the request for processing").withChange(nil, map[string]any{"processing_by": actor.ID})); err != nil {
		return err
	}
	return tx.Commit()
}

// AfterRelease says where releasing a reservation sent a request, as it
// reads after "It is": back in Accounts review when the Accounts Manager had
// assigned it (ReleaseRequest), otherwise approved and back in the open
// queue. The reservation_released notice says it this way ({{after_release}},
// F5). A verbal reservation goes back to awaiting approval and is not
// announced.
func AfterRelease(status string) string {
	if status == "accounts_review" {
		return "back in Accounts review for the Accounts Manager to assign again"
	}
	return "approved and back in the open queue for someone to pick up"
}

// ReleaseRequest returns a 'processing' request to 'approved'. confirmed must be
// true (the accountant confirms no payment was initiated) and a reason is
// required: the release is visible to the requester and the approver in the
// request's history. Only the holder of the reservation, or a caller the
// handler has authorized to release other people's reservations, may release.
// Nothing releases a reservation automatically; this is the only path back to
// approved.
//
// backToPending reports that the request was a verbal reservation that went
// back to awaiting approval instead (CR-01), so the caller does not announce
// it as approved and back in the open queue.
func (s *Store) ReleaseRequest(ctx context.Context, actor User, id int64, reason string, confirmed, authorized bool) (backToPending bool, err error) {
	if !confirmed {
		return false, fmt.Errorf("%w: confirm that no payment was initiated before releasing", ErrValidation)
	}
	reason = strings.TrimSpace(reason)
	if IsBlank(reason) {
		return false, fmt.Errorf("%w: a reason is required so the requester and approver know why", ErrValidation)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		return false, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var status string
	var processingBy, assignedBy sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT status, processing_by, assigned_by FROM payment_requests WHERE id=?`, id).Scan(&status, &processingBy, &assignedBy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	if status != "processing" {
		return false, fmt.Errorf("%w: only a processing request can be released", ErrForbidden)
	}
	if !authorized && (!processingBy.Valid || processingBy.Int64 != actor.ID) {
		return false, fmt.Errorf("%w: only the assignee may release this request", ErrForbidden)
	}
	// Releasing someone else's reservation is choosing who pays it next, so
	// whoever raised or approved the request may not (ruling R5-1).
	if !processingBy.Valid || processingBy.Int64 != actor.ID {
		req, err := requestInTx(ctx, tx, id)
		if err != nil {
			return false, err
		}
		if req.RaisedOrApprovedBy(actor.ID) {
			return false, ErrReleaseOwn
		}
	}
	// CR-01: a reservation taken on a verbal approval that nobody has paid or
	// recorded yet goes back to awaiting approval, without its stand-in approval.
	back, err := releaseVerbalReservationTx(ctx, tx, id)
	if err != nil {
		return false, err
	}
	before, after := map[string]any{"processing_by": processingBy.Int64}, map[string]any(nil)
	// One whose approval has since been recorded keeps it, but nothing was
	// paid on the verbal approval, so the pay-out is forgotten: every verbal
	// column, as on a return (DAT-07). A later ordinary payment is then not
	// reported as paid on a verbal approval. A payment that was made on it
	// and later reversed (ReversePayment) still counts as paid on it, so
	// the verbal record stays.
	if !back {
		res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET `+clearVerbalApprovalSQL+`updated_at=CURRENT_TIMESTAMP
			WHERE id=? AND paid_on_verbal=1
			AND NOT EXISTS (SELECT 1 FROM payments p WHERE p.request_id=payment_requests.id)`, id)
		if err != nil {
			return false, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return false, err
		} else if n == 1 {
			before["paid_on_verbal"], after = 1, map[string]any{"paid_on_verbal": 0}
		}
	}
	// Every path below leaves the request with nobody holding it, so the
	// Accounts Manager's assignment and note to the holder go too: the next
	// assignment writes its own.
	summary := actor.Name + " released the reservation: "
	switch {
	case back:
		reason = "back to awaiting approval: " + reason
		if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET assigned_by=NULL, assign_note='' WHERE id=?`, id); err != nil {
			return false, err
		}
	case assignedBy.Valid:
		// Assigned by the Accounts Manager (CR-03/05): it goes back to them in
		// Accounts review, with its deductions, never to an open pool.
		if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='accounts_review', processing_by=NULL, processing_at=NULL, assigned_by=NULL, assign_note='', updated_at=CURRENT_TIMESTAMP WHERE id=? AND status='processing'`, id); err != nil {
			return false, err
		}
		summary = actor.Name + " released it back to Accounts review: "
	default:
		if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='approved', processing_by=NULL, processing_at=NULL, assigned_by=NULL, assign_note='', updated_at=CURRENT_TIMESTAMP WHERE id=? AND status='processing'`, id); err != nil {
			return false, err
		}
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "release", "payment_request", &id, summary+reason).withChange(before, after)); err != nil {
		return false, err
	}
	return back, tx.Commit()
}

// ReassignReservation hands a reservation to another user without ever returning
// the request to the open queue: status stays 'processing' and only
// processing_by moves, so no third party can slip in between. mayReassign and
// mayAssign are the handler-resolved reservation:reassign and
// reservation:assign grants; the store reads them again inside the
// transaction and fails closed without the one it needs.
// reason is required and is shown in the request's history.
//
// Work the Accounts Manager assigned (assigned_by set, CR-03/05) is handing
// out work, so either grant will do, the new holder must pass the same rules
// as an assignee in review (assigneeTx), and the actor becomes its assigner.
// A request someone took for themselves needs reservation:reassign.
func (s *Store) ReassignReservation(ctx context.Context, actor User, id, toUserID int64, reason string, mayReassign, mayAssign bool) error {
	if !mayReassign && !mayAssign {
		return fmt.Errorf("%w: reassigning someone else's reservation needs the reassign permission", ErrForbidden)
	}
	reason = strings.TrimSpace(reason)
	if IsBlank(reason) {
		return fmt.Errorf("%w: a reason is required when a reservation changes hands", ErrValidation)
	}
	if err := checkLength("reason", reason, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	req, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if req.Status != "processing" || req.ProcessingBy == nil {
		return fmt.Errorf("%w: only a reserved request can be reassigned", ErrForbidden)
	}
	holderID, assigned := *req.ProcessingBy, req.AssignedBy != nil
	// The handler's flags may be stale (a grant removed after the form
	// loaded), so the grants are read again on this transaction and both must
	// agree, as AccountsApprove does.
	ps, err := effectivePermissionsQ(ctx, tx, actor.ID)
	if err != nil {
		return err
	}
	mayReassign = mayReassign && ps.Can("reservation", "reassign")
	mayAssign = mayAssign && ps.Can("reservation", "assign")
	if !mayReassign && (!assigned || !mayAssign) {
		return fmt.Errorf("%w: reassigning someone else's reservation needs the reassign permission", ErrForbidden)
	}
	// Nor may whoever raised or approved it choose who pays it (ruling R5-1).
	if req.RaisedOrApprovedBy(actor.ID) {
		return ErrReassignOwn
	}
	if holderID == toUserID {
		return fmt.Errorf("%w: that person already holds this reservation", ErrValidation)
	}
	var toName string
	if assigned {
		if toName, err = assigneeTx(ctx, tx, toUserID, req); err != nil {
			return err
		}
	} else {
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT name, active FROM users WHERE id=?`, toUserID).Scan(&toName, &active); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if active == 0 {
			return fmt.Errorf("%w: that user is deactivated", ErrValidation)
		}
		if err := payerTx(ctx, tx, toUserID, toName, req); err != nil {
			return err
		}
	}
	// assigned_by moves to the actor only on assigned work; a self-reserved
	// request keeps its NULL. The Accounts Manager's note stays for the new
	// holder; the reason goes to the history.
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests
		SET processing_by=?, processing_at=CURRENT_TIMESTAMP, assigned_by=CASE WHEN assigned_by IS NULL THEN NULL ELSE ? END,
		updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status='processing' AND processing_by=?`, toUserID, actor.ID, id, holderID)
	if err != nil {
		return classify(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return fmt.Errorf("%w: the reservation changed while you were deciding", ErrForbidden)
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "reassign", "payment_request", &id,
		actor.Name+" reassigned the reservation to "+toName+": "+reason).withChange(
		map[string]any{"processing_by": holderID},
		map[string]any{"processing_by": toUserID})); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordPaymentForRequest atomically appends a payment to the request the actor
// holds. Installments return to approved (to Accounts review while it is on)
// with the remaining balance payable;
// settled closes, while partial asks the manager to decide a proposed shortfall.
// The cumulative amount cannot exceed approval. Confirmation keys and balance
// snapshots reject replays and stale forms, including after a fresh reservation.
// Payments and their attachments commit together and remain immutable.
//
// The head, the payee and the invoice number are facts of the request — a
// manager approved an amount against a project and head, and the entry screen
// offers no control to change them — so all three come from the request row
// and whatever the form sent in those fields is ignored. A recoverable request
// has no head: its payment is written with head_id NULL, which the grid and the
// report never match because they join payments on head_id.
func (s *Store) RecordPaymentForRequest(ctx context.Context, actor User, requestID int64, in PaymentInput, settlement, partialReason string, attachment *AttachmentInput) (int64, error) {
	// Every payment mode in the vocabulary except "other", in any spelling
	// CanonicalPaymentMode accepts, needs a transaction or cheque reference (an
	// unset mode from older callers does not). The HTTP handler also requires a
	// reference for every payment against a request.
	if mode := CanonicalPaymentMode(in.PaymentMode); IsPaymentMode(mode) && mode != "other" && strings.TrimSpace(in.ReferenceNo) == "" {
		return 0, fmt.Errorf("%w: enter a transaction or payment reference; spaces alone are not a reference", ErrValidation)
	}
	// A reference that is given must be a real one, as on a correction:
	// "N/A", "-" or "0000" is refused (FIX3). Blank is the rule above's.
	if !IsBlank(in.ReferenceNo) {
		if err := checkPlaceholderReference(in.ReferenceNo); err != nil {
			return 0, err
		}
	}
	// Remarks are one line of free text (R3-15): no NUL, bidi override or
	// other invisible format character is stored, but ZWJ and ZWNJ are kept.
	in.Remarks = CleanLine(in.Remarks)

	settlement = strings.TrimSpace(settlement)
	partialReason = strings.TrimSpace(partialReason)
	if settlement != "settled" && settlement != "partial" && settlement != "installment" {
		return 0, fmt.Errorf("%w: choose how the remaining balance should be handled", ErrValidation)
	}
	if settlement == "partial" && IsBlank(partialReason) {
		return 0, fmt.Errorf("%w: a reason is required for a partial settlement", ErrValidation)
	}
	if err := checkLength("reason", partialReason, MaxReasonRunes); err != nil {
		return 0, err
	}
	if attachment != nil {
		if err := validateAttachment(*attachment); err != nil {
			return 0, err
		}
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var status, treatment, displayPayee, invoiceNo string
	var processingBy, headID, vendorID sql.NullInt64
	var approvedAt, submittedAt sql.NullTime
	var requested int64
	var approved sql.NullInt64
	var paidOnVerbal, urgent, onHold, disputed int // CR-01: paying on a verbal approval
	var verbalOn string
	var owner Request // who raised and approved it (ruling R3-5)
	// The display payee, exactly as Request() resolves it: a vendor_invoice
	// names its payee with vendor_id and leaves the snapshot empty.
	//
	// r.vendor_id is also a fact of the request, and is written onto the
	// payment so the vendor master totals spend by vendor rather than by
	// matching the payee text.
	if err := tx.QueryRowContext(ctx, `SELECT r.status, r.processing_by, r.amount, r.approved_amount,
		r.treatment, r.head_id, r.vendor_id, `+requestPayeeSQL+`, COALESCE(r.invoice_no,''),
		r.approved_at, r.paid_on_verbal, COALESCE(r.verbal_on,''), r.urgent, r.submitted_at, r.requester_id, r.manager_id, r.approved_by, r.on_hold,
		r.paid_on_verbal=1 AND r.approval_recorded_at IS NULL AND r.verbal_disputed_at IS NOT NULL
		FROM payment_requests r LEFT JOIN vendors v ON v.id=r.vendor_id JOIN users ru ON ru.id=r.requester_id
		WHERE r.id=?`, requestID).Scan(&status, &processingBy, &requested, &approved, &treatment, &headID, &vendorID, &displayPayee, &invoiceNo, &approvedAt,
		&paidOnVerbal, &verbalOn, &urgent, &submittedAt, &owner.RequesterID, &owner.ManagerID, &owner.ApprovedBy, &onHold, &disputed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	if err := paymentRequestScopeTx(ctx, tx, actor.ID, requestID); err != nil {
		return 0, err
	}
	// Everyone who ever approved it counts as its approver (ruling R5-1).
	owner.ID = requestID
	owners := []Request{owner}
	if err := withPastApproversQ(ctx, tx, owners); err != nil {
		return 0, err
	}
	owner = owners[0]
	if in.SubmissionKey != "" {
		var priorID int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM payments WHERE request_id=? AND submission_key=? AND entered_by=?`, requestID, in.SubmissionKey, actor.ID).Scan(&priorID)
		if err == nil {
			return 0, fmt.Errorf("%w: this payment confirmation was already recorded", ErrValidation)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
	}
	if status != "processing" || !processingBy.Valid || processingBy.Int64 != actor.ID {
		// Less paid now than the form showed: a payment was reversed
		// (ReversePayment), which also ended this reservation.
		if in.ExpectedPaid != nil {
			var live int64
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM payments WHERE request_id=? AND voided_at IS NULL`, requestID).Scan(&live); err != nil {
				return 0, err
			}
			if live < *in.ExpectedPaid {
				return 0, ErrPaymentReversedMeanwhile
			}
		}
		return 0, fmt.Errorf("%w: reserve this request before recording its payment", ErrForbidden)
	}
	if err := refuseOwnPayment(actor.ID, owner); err != nil {
		return 0, err
	}
	if err := refuseReverserPayQ(ctx, tx, requestID, actor.ID); err != nil {
		return 0, err
	}
	// Paying needs payment:process, the grant the stranded-work warning and
	// CanPayRequest count: removing it from a holder stops them paying, as
	// that warning says (V-adm-16).
	if ps, err := effectivePermissionsQ(ctx, tx, actor.ID); err != nil {
		return 0, err
	} else if !ps.Can("payment", "process") {
		return 0, ErrPayNeedsProcess
	}
	if onHold == 1 {
		return 0, ErrPayHeld
	}
	// The only approval it has is a verbal one its giver says they never
	// gave (decision 9): nothing more is paid on it.
	if disputed == 1 {
		return 0, ErrPayDisputedVerbal
	}
	// An unset mode from older callers stays allowed, as validatePaymentTx
	// allows it; a mode that is given must be one the company offers.
	if strings.TrimSpace(in.PaymentMode) != "" {
		if err := checkCompanyPaymentModeTx(ctx, tx, in.PaymentMode, ""); err != nil {
			return 0, err
		}
	}
	// Overwrite, never compare: the form's copies of these fields are display
	// values from the entry screen, not input.
	in.HeadID = headID.Int64 // 0 when the request has no head
	in.VendorPayee = displayPayee
	in.InvoiceNo = invoiceNo
	// Validated on this transaction, not the pool (see rowQuerier).
	if err := validateRequestPaymentTx(ctx, tx, in, requestID, treatment); err != nil {
		return 0, err
	}
	// B4 (CR-01): an urgent request approved in the app whose money went out
	// earlier on a verbal approval becomes paid_on_verbal here, in this
	// transaction, with its approval already recorded.
	verbalNote := ""
	var auditBefore any
	auditAfter := map[string]any{}
	if in.Verbal != nil && paidOnVerbal == 0 {
		if err := paidEarlierRefusalTx(ctx, tx, actor.ID, in.VerbalAuthorized); err != nil {
			return 0, err
		}
		if urgent != 1 {
			return 0, fmt.Errorf("%w: only an urgent request can be paid on a verbal approval", ErrForbidden)
		}
		// The verbal rule's own block (VerbalPayBlock): a request whose
		// verbal approval was disputed or lapsed is never paid on one again
		// (a-L02), not even as paid earlier, and none is paid on while
		// urgency is switched off (br1-B02).
		if r, err := requestInTx(ctx, tx, requestID); err != nil {
			return 0, err
		} else if block := r.VerbalPayBlock(); block != "" {
			return 0, fmt.Errorf("%w: %s", ErrValidation, block)
		}
		v, err := verbalApprovalForPayment(*in.Verbal, submittedAt, approvedAt, in.Now)
		if err != nil {
			return 0, err
		}
		res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET verbal_how=?, verbal_on=?, verbal_note=?, verbal_recorded_by=?, verbal_checked_by=?,
			verbal_approver_id=COALESCE(approved_by, manager_id),
			paid_on_verbal=1, approval_recorded_at=approved_at WHERE id=? AND paid_on_verbal=0`, v.How, v.On, v.Note, actor.ID, actor.ID, requestID)
		if err != nil {
			return 0, err
		}
		if err := affectedOne(res); err != nil {
			return 0, err
		}
		paidOnVerbal, verbalOn, verbalNote = 1, v.On, " (paid earlier on a verbal approval "+payVerbalLabel(v)+")"
		auditBefore = map[string]any{"paid_on_verbal": 0}
		auditAfter = map[string]any{"paid_on_verbal": 1, "verbal_how": v.How, "verbal_on": v.On, "verbal_note": v.Note,
			"verbal_recorded_by": actor.ID, "verbal_checked_by": actor.ID, "approval_recorded_at": approvedAt.Time}
	}
	// approved_at is stored in UTC, but paid_on is a local calendar day (see
	// validatePaymentTx), so the approval is converted to the server's local
	// day before the two are compared. A request paid on a verbal approval is
	// compared with the day of that verbal approval instead.
	if paidOnVerbal == 1 && verbalOn != "" {
		if in.PaidOn < verbalOn {
			return 0, fmt.Errorf("%w: payment date cannot precede the verbal approval", ErrValidation)
		}
	} else if !approvedAt.Valid || in.PaidOn < approvedAt.Time.In(time.Local).Format("2006-01-02") {
		return 0, fmt.Errorf("%w: payment date cannot precede approval", ErrValidation)
	}
	// The approved amount is a hard ceiling. Paying more is not a settlement
	// decision, it is a different obligation — cancel and raise a new request.
	ceiling := requested
	if approved.Valid {
		ceiling = approved.Int64
	}
	var previouslyPaid int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM payments WHERE request_id=? AND voided_at IS NULL`, requestID).Scan(&previouslyPaid); err != nil {
		return 0, err
	}
	if in.ExpectedPaid != nil && *in.ExpectedPaid != previouslyPaid {
		return 0, fmt.Errorf("%w: another payment was recorded after this form opened; reopen the payment form to use the current balance", ErrValidation)
	}
	remaining := ceiling - previouslyPaid
	// CR-03/05: the form's amount is what went to the bank. The payment also
	// carries the deduction lines Accounts review set for it, if any, and
	// settles at bank plus deductions (C16). Recording it moves those lines
	// onto the payment, so a later installment carries only lines set at a
	// later review (C14, ruling R1-10).
	bank := in.Amount
	deductions, err := nextPaymentDeductionsTx(ctx, tx, requestID)
	if err != nil {
		return 0, err
	}
	if dedTotal := DeductionsTotal(deductions); dedTotal > 0 {
		if net := remaining - dedTotal; bank > net {
			return 0, fmt.Errorf("%w: %s is more than the net to transfer of %s.", ErrValidation, money.FormatPaise(bank), money.FormatPaise(net))
		}
		in.Amount = bank + dedTotal
	}
	if in.Amount < remaining && settlement == "settled" && IsBlank(partialReason) {
		return 0, fmt.Errorf("%w: explain the deduction or agreed adjustment before closing a short payment", ErrValidation)
	}
	if in.Amount > remaining {
		if previouslyPaid > 0 {
			return 0, fmt.Errorf("%w: %s exceeds the remaining approved balance of %s; additional spending needs a separately approved request", ErrValidation, money.FormatPaise(in.Amount), money.FormatPaise(remaining))
		}
		return 0, fmt.Errorf("%w: %s is more than the approved %s — to pay more, cancel this request and raise a new one",
			ErrValidation, money.FormatPaise(in.Amount), money.FormatPaise(remaining))
	}
	if in.Amount == remaining && settlement == "partial" {
		return 0, fmt.Errorf("%w: this payment clears the remaining balance; choose fully settled instead of shortfall review", ErrValidation)
	}
	// An installment leaves a balance by definition. One that pays it all
	// would complete the request while its history said "₹0.00 remains" and
	// no paid notification went out (DAT-06, ruling R2-21).
	if in.Amount == remaining && settlement == "installment" {
		return 0, fmt.Errorf("%w: Pay the balance as a full settlement.", ErrValidation)
	}
	// A zero head is stored as NULL, never 0: heads(id) has no row 0 and the
	// foreign key would refuse it.
	var headArg any
	if in.HeadID != 0 {
		headArg = in.HeadID
	}
	// Same treatment for the vendor: NULL, never 0. A reimbursement or an
	// employee advance names no vendor row at all, and vendors(id) has no row 0.
	var vendorArg any
	if vendorID.Valid && vendorID.Int64 != 0 {
		vendorArg = vendorID.Int64
	}
	// Where the money went, as the vendor's details stand in this
	// transaction: a confirmation drawn before they changed is refused, a
	// recent change needs the payer's tick, and the payment keeps the
	// destination (V-pay-01).
	var dest PaymentDestination
	var bankChange BankChange
	if vendorArg != nil {
		var approvedAtPtr *time.Time
		if approvedAt.Valid {
			approvedAtPtr = &approvedAt.Time
		}
		if dest, bankChange, err = checkPaymentDestinationTx(ctx, tx, vendorID.Int64, in, approvedAtPtr); err != nil {
			return 0, err
		}
	}
	storedSettlement := settlement
	if settlement == "installment" {
		storedSettlement = "partial"
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,payment_mode,invoice_no,reference_no,remarks,entered_by,request_id,settlement,partial_reason,submission_key,
		paid_to_account_name,paid_to_account_number,paid_to_ifsc,paid_to_upi,paid_to_confirmed_change)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		headArg, vendorArg, in.PaidOn, in.Amount, in.VendorPayee, in.PaymentMode, in.InvoiceNo, in.ReferenceNo, in.Remarks, actor.ID, requestID, storedSettlement, partialReason, nullableText(in.SubmissionKey),
		dest.AccountName, dest.AccountNumber, dest.IFSC, dest.UPIID, boolInt(dest.ConfirmedChange))
	if err != nil {
		return 0, classify(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := writePaymentSplitsTx(ctx, tx, requestID, id, in.Amount); err != nil {
		return 0, err
	}
	if len(deductions) > 0 {
		if _, err := s.copyDeductionsToPaymentTx(ctx, tx, requestID, id); err != nil {
			return 0, err
		}
	}
	newStatus := "completed"
	if settlement == "partial" {
		newStatus = "partial_review"
	}
	// An installment leaves a balance to pay, so the request leaves
	// processing: back to the Accounts Manager while Accounts review is on
	// (never to an open pool any accountant could take), else to 'approved'.
	// Either way nobody holds it, so the assignment goes with the holder.
	releaseHolder := false
	if settlement == "installment" {
		releaseHolder = true
		newStatus = "approved"
		if on, err := appSetting(ctx, tx, SettingAccountsReview); err != nil {
			return 0, err
		} else if on == "1" {
			newStatus = "accounts_review"
		}
	}
	upd, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status=?,
		processing_by=CASE WHEN ? THEN NULL ELSE processing_by END, processing_at=CASE WHEN ? THEN NULL ELSE processing_at END,
		assigned_by=CASE WHEN ? THEN NULL ELSE assigned_by END, assign_note=CASE WHEN ? THEN '' ELSE assign_note END,
		updated_at=CURRENT_TIMESTAMP WHERE id=? AND status='processing' AND processing_by=?`,
		newStatus, releaseHolder, releaseHolder, releaseHolder, releaseHolder, requestID, actor.ID)
	if err != nil {
		return 0, err
	}
	if n, err := upd.RowsAffected(); err != nil {
		return 0, err
	} else if n == 0 {
		return 0, fmt.Errorf("%w: reservation was lost before settlement", ErrForbidden)
	}
	after := paymentFromInput(id, actor, in)
	after.RequestID = &requestID
	after.Settlement = storedSettlement
	after.PartialReason = partialReason
	after.DeductionsTotal = DeductionsTotal(deductions)
	// The audit says a destination was recorded and whether a changed one
	// was confirmed, never the details themselves (audit:view is not
	// vendor_bank:view; see vendorAuditPayload).
	paySummary := "Recorded payment " + money.FormatPaise(in.Amount)
	if vendorArg != nil {
		auditAfter["destination_recorded"], auditAfter["bank_revision"] = dest.Recorded(), bankChange.Revision
		auditAfter["bank_change_confirmed"] = dest.ConfirmedChange
		if dest.ConfirmedChange {
			paySummary += "; the payer confirmed the vendor's changed bank details with the vendor"
			verbalNote += " (the vendor's changed bank details were confirmed with the vendor)"
		}
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "create", "payment", &id, paySummary).withChange(nil, after)); err != nil {
		return 0, err
	}
	reqAction, reqSummary := "settle", actor.Name+" settled the request as completed"
	if settlement == "settled" && in.Amount < remaining {
		reqSummary += shortfallWrittenOff(remaining-in.Amount, partialReason)
	}
	if settlement == "partial" {
		reqAction, reqSummary = "mark_partial", actor.Name+" recorded a partial settlement: "+partialReason
	}
	if settlement == "installment" {
		reqAction, reqSummary = "installment", actor.Name+" recorded an installment; "+installmentRemains(remaining-in.Amount, newStatus)
	}
	if len(deductions) > 0 {
		reqSummary = deductionsSettleSummary(actor, settlement, bank, previouslyPaid+in.Amount, remaining-in.Amount, newStatus, deductions, partialReason)
		if settlement == "settled" && in.Amount < remaining {
			reqSummary += shortfallWrittenOff(remaining-in.Amount, partialReason)
		}
	}
	auditAfter["status"], auditAfter["payment_id"] = newStatus, id
	if err := recordAuditTx(ctx, tx, auditBy(actor, reqAction, "payment_request", &requestID, reqSummary+verbalNote).withChange(auditBefore, auditAfter)); err != nil {
		return 0, err
	}
	if attachment != nil {
		if _, err := addAttachmentTx(ctx, tx, actor, id, *attachment); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// AcceptPartial closes a 'partial_review' request as 'completed_partial' — a
// terminal state distinct from a clean 'completed'. The difference is
// permanent and visible: the ledger renders .pill.completed-partial, and anyone
// reading the request later can see that a balance was written off rather than
// paid. note is optional and joins the trail the requester reads.
// ErrNothingPaidToAccept refuses accepting a shortfall on a request with
// nothing paid.
var ErrNothingPaidToAccept = fmt.Errorf("%w: Nothing has been paid on this request yet, so there is no shortfall to accept. Choose Keep balance payable to send it back to Accounts.", ErrValidation)

func (s *Store) AcceptPartial(ctx context.Context, actor User, id int64, note string) error {
	note = strings.TrimSpace(note)
	if err := checkLength("note", note, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Whose decision this is, asked here and not only by the template. Holding
	// approval:accept_partial says a person may accept a shortfall; it never
	// says whose. ApproveRequest and decideRequest both refuse an actor who is
	// not the request's own manager, and writing a balance off for good is the
	// last place to relax that.
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.ManagerID != actor.ID {
		return ErrForbidden
	}
	// Nor may whoever paid it short write the balance off (ruling R4-1).
	if err := refuseDecideOwnPaymentTx(ctx, tx, before, actor.ID); err != nil {
		return err
	}
	// A shortfall is a part payment. With nothing left paid (every payment
	// reversed) there is none to accept, and closing would drop the whole
	// approved amount from every queue (b-L05).
	if before.Status == "partial_review" && before.PaidAmount <= 0 {
		return ErrNothingPaidToAccept
	}
	// concern_open goes with it: the discussion ends with the decision.
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='completed_partial', concern_open=0, updated_at=CURRENT_TIMESTAMP WHERE id=? AND status='partial_review'`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return fmt.Errorf("%w: only a partial-review request can be accepted", ErrForbidden)
	}
	summary := actor.Name + " accepted the partial settlement — completed, partial accepted"
	if note != "" {
		summary += ": " + note
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "accept_partial", "payment_request", &id, summary).withChange(nil, map[string]any{"status": "completed_partial"})); err != nil {
		return err
	}
	return tx.Commit()
}

// RaiseConcern keeps a 'partial_review' request in review and appends a
// conversation comment. comment is required, and only the request's approver
// may raise one.
func (s *Store) RaiseConcern(ctx context.Context, actor User, id int64, comment string) error {
	comment = strings.TrimSpace(comment)
	if IsBlank(comment) {
		return fmt.Errorf("%w: a concern comment is required", ErrValidation)
	}
	if err := checkLength("concern", comment, MaxReasonRunes); err != nil {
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
	// Disputing a shortfall is the other half of accepting it, so it answers to
	// the same owner: the manager the request was routed to, not everybody who
	// happens to hold the verb.
	if before.ManagerID != actor.ID {
		return ErrForbidden
	}
	if before.Status != "partial_review" {
		return fmt.Errorf("%w: only a partial-review request can receive a concern", ErrForbidden)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO request_comments(request_id,author_id,body) VALUES(?,?,?)`, id, actor.ID, comment); err != nil {
		return classify(err)
	}
	// The concern is now open until the holder answers (AddRequestComment
	// clears it). The status is untouched: "under discussion" is how the
	// request is displayed, not a state it moves to.
	if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET concern_open=1, updated_at=CURRENT_TIMESTAMP WHERE id=?`, id); err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "concern", "payment_request", &id, "Raised concern: "+comment)); err != nil {
		return err
	}
	return tx.Commit()
}

// HoldStatuses are the statuses a hold applies to (ruling R3-10): an
// approved request with Accounts review off, and with it on, one in Accounts
// review or assigned for payment. A held request in any of them is paused:
// nobody reserves, approves for payment or pays it until the hold is lifted.
var HoldStatuses = []string{"approved", "accounts_review", "processing"}

// ErrPayHeld refuses the payment of a request on hold.
var ErrPayHeld = fmt.Errorf("%w: this request is on hold. Release the hold before recording its payment", ErrValidation)

// heldSQL is the SQL test for a request r in effect on hold.
const heldSQL = `r.on_hold=1 AND r.status IN ('approved','accounts_review','processing')`

// mineToPaySQL is the "Assigned to me" tab's filter: what the viewer (its
// one ?) holds to pay now. A held reservation is paused and waits under On
// hold instead, so its row, its count, its "to transfer" total and the
// Accounts queue badge all leave it out (b-L06).
const mineToPaySQL = `r.status='processing' AND r.processing_by=? AND r.on_hold=0`

// MayHold reports whether a person holding payment:hold, with perms ps,
// may put r on hold themselves (ruling R3-10): any approved request; one in
// Accounts review if they are an Accounts Manager (accounts_review:approve);
// one in processing if it is assigned to them. reviewOn is whether Accounts
// review is switched on; the last two need it. Money paid on a verbal
// approval its giver disputed (DisputedNeedsReversal) is never held: only
// an administrator's reversal moves it, so a question to the requester
// would change nothing (N1).
func MayHold(ps PermissionSet, uid int64, r Request, reviewOn bool) bool {
	return !r.OnHold && !r.DisputedNeedsReversal() && (r.Status == "approved" || reviewOn) && holdKeeper(ps, uid, r)
}

// MayUnhold reports whether that person may lift r's hold: the same people
// as may place it (MayHold), whether or not review is still on, so a hold
// placed while it was on can always be lifted by whoever placed it.
func MayUnhold(ps PermissionSet, uid int64, r Request) bool {
	return r.OnHold && holdKeeper(ps, uid, r)
}

// holdKeeper is who keeps holds on r in its status: anyone for an approved
// request, an Accounts Manager for one in review, its assignee for one in
// processing; never whoever raised or approved it (ruling R5-1), whom a hold
// asks a question.
func holdKeeper(ps PermissionSet, uid int64, r Request) bool {
	if r.RaisedOrApprovedBy(uid) {
		return false
	}
	switch r.Status {
	case "approved":
		return true
	case "accounts_review":
		return ps.Can("accounts_review", "approve")
	case "processing":
		return r.ProcessingBy != nil && *r.ProcessingBy == uid
	}
	return false
}

// HoldRequest pauses a request so it cannot be reserved, approved for
// payment or paid, and asks the requester a question. reason is required.
// Who may hold what is MayHold, checked on this transaction.
func (s *Store) HoldRequest(ctx context.Context, actor User, id int64, reason string) error {
	reason = strings.TrimSpace(reason)
	if IsBlank(reason) {
		return fmt.Errorf("%w: a hold reason is required", ErrValidation)
	}
	if err := checkLength("hold reason", reason, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	req, ps, err := requestVisibleTx(ctx, tx, actor.ID, id)
	if err != nil {
		return err
	}
	if !ps.Can("payment", "hold") {
		return fmt.Errorf("%w: putting a request on hold needs the payment hold permission", ErrForbidden)
	}
	if req.RaisedOrApprovedBy(actor.ID) {
		return ErrHoldOwn
	}
	reviewOn, err := appSetting(ctx, tx, SettingAccountsReview)
	if err != nil {
		return err
	}
	if req.DisputedNeedsReversal() {
		return fmt.Errorf("%w: %s", ErrValidation, MsgDisputedNeedsReversal(req, "put on hold"))
	}
	if !MayHold(ps, actor.ID, req, reviewOn == "1") {
		return fmt.Errorf("%w: only an approved, not-already-held request can be held; with Accounts review on, the Accounts Manager can hold one in review and the assignee one assigned to them", ErrForbidden)
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET on_hold=1, hold_reason=?, updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status=? AND on_hold=0 AND processing_by IS ?`, reason, id, req.Status, req.ProcessingBy)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "hold", "payment_request", &id, actor.Name+" put the request on hold: "+reason)); err != nil {
		return err
	}
	return tx.Commit()
}

// UnholdRequest lifts a hold, for whoever MayUnhold allows, checked on this
// transaction. The route also needs payment:hold, as placing one does.
func (s *Store) UnholdRequest(ctx context.Context, actor User, id int64) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	req, ps, err := requestVisibleTx(ctx, tx, actor.ID, id)
	if err != nil {
		return err
	}
	if !req.OnHold {
		return fmt.Errorf("%w: request is not on hold", ErrForbidden)
	}
	if req.RaisedOrApprovedBy(actor.ID) {
		return ErrHoldOwn
	}
	if !ps.Can("payment", "hold") || !MayUnhold(ps, actor.ID, req) {
		return fmt.Errorf("%w: only whoever may hold this request can lift its hold: the Accounts Manager while it is in review, the assignee while it is being paid", ErrForbidden)
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET on_hold=0, hold_reason='', updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND on_hold=1 AND status=? AND processing_by IS ?`, id, req.Status, req.ProcessingBy)
	if err != nil {
		return err
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "unhold", "payment_request", &id, actor.Name+" lifted the hold")); err != nil {
		return err
	}
	return tx.Commit()
}

// accountsQueueCountsSQL counts the queue's tabs over the caller's whole
// scope (PERF-06). The work tabs are read through idx_requests_status, which
// narrows them to the few open statuses; the Paid count, most of the table, is
// answered from that index alone. Neither part reads every request row. The
// columns are Approved, ApprovedAmount, Processing, Hold, HoldReplied, PartialReview,
// ReservedByMe, ReservedByOthers, StaleReservations, Verbal and Paid.
func accountsQueueCountsSQL(scope string, viewerID int64, staleCutoff string) (string, []any) {
	scopeSQL, scopeArgs := requestScopeSQL("r", scope, viewerID)
	q := `SELECT
		COALESCE(SUM(CASE WHEN r.status='approved' AND r.processing_by IS NULL AND r.on_hold=0 THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN r.status='approved' AND r.processing_by IS NULL AND r.on_hold=0 THEN MAX(0,COALESCE(r.approved_amount, r.amount)-(SELECT COALESCE(SUM(ip.amount),0) FROM payments ip WHERE ip.request_id=r.id AND ip.voided_at IS NULL)) ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN r.status='processing' AND r.on_hold=0 THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN ` + heldSQL + ` THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN ` + heldSQL + ` AND ` + holdAnsweredSQL + ` THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN r.status='partial_review' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN ` + mineToPaySQL + ` THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN r.status='processing' AND r.processing_by IS NOT NULL AND r.processing_by<>? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN r.status='processing' AND r.processing_by=? AND r.on_hold=0 AND r.processing_at IS NOT NULL AND r.processing_at<=? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN ` + verbalPayableSQL + ` THEN 1 ELSE 0 END),0),
		(SELECT COUNT(*) FROM payment_requests r WHERE r.status IN ('completed','completed_partial') AND ` + scopeSQL + `)
		FROM payment_requests r WHERE r.status IN ('approved','accounts_review','processing','partial_review','pending') AND ` + scopeSQL
	args := []any{viewerID, viewerID, viewerID, staleCutoff}
	args = append(args, scopeArgs...)
	args = append(args, scopeArgs...)
	return q, args
}

// LinkablePaymentRequests powers the Accounts queue and the request picker.
// Available holds the approved, unclaimed, not-on-hold requests — the only rows
// that may be reserved. Unavailable is everything else the tab asked for that
// the caller may see but not take. Both are searchable by number, requester,
// payee, project, head and amount. Counts always span the caller's whole scope.
func (s *Store) LinkablePaymentRequests(ctx context.Context, opts LinkableOptions) (LinkableSet, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	var out LinkableSet

	// The queue shows the caller exactly the requests their request data scope
	// lets them open, and nothing else. An empty or unrecognised scope reads
	// nothing.
	scopePredicate, scopeArgs := requestScopeSQL("r", opts.Scope, opts.ViewerID)
	scopeSQL := ` AND ` + scopePredicate

	// Counts first, independent of the tab, the search and the limit. Stale
	// reservations are counted here too, because the banner is rendered on
	// tabs whose rows do not include them. A caller that does not draw the
	// counts skips them.
	if !opts.NoCounts {
		// Staleness is the configured rule (StaleBefore, JOB-06), measured
		// against an injected clock, never julianday('now'): a test must be
		// able to decide what "26 hours ago" means. CURRENT_TIMESTAMP writes
		// UTC in this format, so the cutoff compares as plain text.
		th, err := s.ReminderThresholds(ctx)
		if err != nil {
			return out, err
		}
		out.Reminders = th
		staleCutoff := th.StaleBefore(now).Format("2006-01-02 15:04:05")
		countQ, countArgs := accountsQueueCountsSQL(opts.Scope, opts.ViewerID, staleCutoff)
		if err := s.db.QueryRowContext(ctx, countQ, countArgs...).Scan(
			&out.Counts.Approved, &out.Counts.ApprovedAmount, &out.Counts.Processing,
			&out.Counts.Hold, &out.Counts.HoldReplied, &out.Counts.PartialReview,
			&out.Counts.ReservedByMe, &out.Counts.ReservedByOthers, &out.Counts.StaleReservations, &out.Counts.Verbal,
			&out.Counts.Paid); err != nil {
			return out, err
		}
	}

	// The tab, scope and search filter, shared by the total and the page. The
	// tables the search reads are joined only for a search: joining them over
	// the whole Paid tab costs more than the rest of the page.
	from := ` FROM payment_requests r`
	q := ` WHERE `
	var args []any
	switch opts.Status {
	case "":
		// The approved pool: what may be taken, plus what has been taken out of
		// it. The picker needs the second half to render .co.is-taken rows rather
		// than silently hiding a request someone is already paying.
		q += `r.status IN ('approved','processing')`
	case "approved":
		// The queue tab promises the same unclaimed, actionable set as its
		// Approved count. The payment picker uses the broader default above.
		q += `r.status='approved' AND r.processing_by IS NULL AND r.on_hold=0`
	case "processing":
		// A held request is paused: it is listed and counted under On hold
		// only (r2e-L04), as its holder's "Assigned to me" leaves it out.
		q += `r.status='processing' AND r.on_hold=0`
	case "mine":
		// "Assigned to me" (CR-03/05): what the reader holds and must pay.
		q += mineToPaySQL
		args = append(args, opts.ViewerID)
	case "hold":
		// A hold pauses a request in one of HoldStatuses, and every writer
		// that moves a request out of them clears it, so the status test is
		// belt and braces: it stops a row written before that rule existed
		// from sitting in this tab for ever, being offered a reply that can
		// change nothing.
		q += heldSQL
		if opts.HoldReplied {
			q += ` AND ` + holdAnsweredSQL
		}
	case "partial_review":
		q += `r.status='partial_review'`
		if opts.ConcernsMine {
			q += ` AND r.processing_by=? AND r.concern_open=1`
			args = append(args, opts.ViewerID)
			out.ConcernsMine = true
		}
	case "paid":
		q += `r.status IN ('completed','completed_partial')`
	case "verbal":
		// CR-01: urgent requests awaiting approval, which Accounts may pay on
		// a verbal approval (verbalPayableSQL: not barred by a dispute, and
		// urgency not switched off). Never "Take for processing": see below.
		q += verbalPayableSQL
	default:
		return out, fmt.Errorf("%w: unknown queue tab %q", ErrValidation, opts.Status)
	}
	q += scopeSQL
	args = append(args, scopeArgs...)
	if n := newLikeNeedle(opts.Query); n.text != "" {
		// The payee is searched as it is displayed (requestPayeeMatchSQL):
		// typing a vendor's or person's current name finds the row that
		// shows it, and a name from before a rename finds nothing (r2b-L05).
		// The project and head are every one the request charges, a split's
		// lines included, as the request list matches them (r2e-L03).
		// Joiners are ignored when matching (decision 7).
		//
		// LIKE alone ignores ASCII case, as lowering the column did. No SQL
		// string function is called on the columns: lower and substr allocate
		// for every row, and the SQLite allocator's lock is shared by the
		// whole process (R2-25).
		//
		// The amount is searched as it is displayed too (QUA-04): the figure
		// the row shows, which is what is left of the approved amount while
		// the request can still be paid and the approved amount after.
		// "7,431.00" or "₹7,431" matches it exactly (money.ParsePaise
		// normalises it), and a substring of the paise integer (743100) still
		// matches as text.
		const shown = `(CASE WHEN r.status IN ('approved','processing')
			THEN COALESCE(r.approved_amount,r.amount) - (SELECT COALESCE(SUM(py.amount),0) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL)
			ELSE COALESCE(r.approved_amount,r.amount) END)`
		amountClause := ` OR CAST(` + shown + ` AS TEXT) LIKE ? ESCAPE '\'`
		extra := make([]any, 0, 10)
		for range 10 {
			extra = append(extra, n.pattern)
		}
		if paise, err := money.ParsePaise(n.text); err == nil {
			amountClause += ` OR ` + shown + ` = ?`
			extra = append(extra, paise)
		}
		q += ` AND (` + n.like("r.number") + `
 OR r.requester_id IN (SELECT id FROM users WHERE ` + n.like("name") + `)
 OR ` + requestPayeeMatchSQL("r", n) + `
 OR ` + requestChargeMatchSQL("r", n) + amountClause + `)`
		args = append(args, extra...)
	}
	q = from + q
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*)`+q, args...).Scan(&out.Total); err != nil {
		return out, err
	}

	// CURRENT_TIMESTAMP is second-resolution, so a burst of approvals shares one
	// timestamp; id breaks the tie and keeps the order stable.
	//
	// Urgent first, as every other request list sorts: the dashboard's
	// Accounts area shows only the first few of these rows, and an urgent
	// request must not hide behind older ordinary ones. The Paid tab is
	// history, not work: newest approval first, so its first page is the
	// recent past.
	order := ` ORDER BY r.urgent DESC, r.approved_at, r.id`
	var orderArgs []any
	if opts.Status == "" {
		// The picker's pool lists what may be taken first, then what the
		// reader already holds, then what someone else holds (ruling R4-9,
		// QUA-05), so a capped page never hides the reader's work behind
		// older rows they can only look at. "Takeable" is the test the rows
		// are split on below, less what the reader raised or approved
		// (RaisedOrApprovedBy, ruling R3-5).
		order = ` ORDER BY CASE
			WHEN r.status='approved' AND r.processing_by IS NULL AND r.on_hold=0 AND NOT ` + raisedOrApprovedBySQL + ` THEN 0
			WHEN r.status='processing' AND r.processing_by=? THEN 1
			ELSE 2 END, r.urgent DESC, r.approved_at, r.id`
		orderArgs = append(raisedOrApprovedByArgs(opts.ViewerID), opts.ViewerID)
	} else if opts.Status == "paid" {
		order = ` ORDER BY r.approved_at DESC, r.id DESC`
	} else if opts.Status == "verbal" {
		order = ` ORDER BY r.submitted_at, r.id`
	}
	out.Offset = max(opts.Offset, 0)
	out.Limit = max(opts.Limit, 0)
	// An offset past the end (a stale link after rows left the tab) shows the
	// last page rather than an empty one.
	if out.Limit > 0 {
		out.Offset = PageOffset(out.Offset, out.Total, out.Limit)
	}
	limit := out.Limit
	if limit == 0 {
		limit = -1 // SQLite: no limit
	}
	// The page is chosen on ids first, then read as full requests, exactly as
	// Request() reads them, so the queue shows the same display payee, short
	// title and paid amount as the request's own screen. Choosing first keeps
	// the sort small: sorting the full rows of a long tab (the Paid tab holds
	// most of the database) costs seconds.
	//
	// The Paid tab with the whole company in scope reads its page in order
	// from idx_requests_paid_order and stops after one page; left to itself
	// SQLite picks idx_requests_status and sorts every paid request (PERF-08).
	// A narrower scope sorts only the reader's own rows, which is cheaper than
	// walking everyone's.
	page := q
	if opts.Status == "paid" && opts.Scope == ScopeAll {
		page = strings.Replace(q, ` FROM payment_requests r`, ` FROM payment_requests r INDEXED BY idx_requests_paid_order`, 1)
	}
	q = requestSelect + ` WHERE r.id IN (SELECT r.id` + page + order + ` LIMIT ? OFFSET ?)` + order
	args = append(append(append(args, orderArgs...), limit, out.Offset), orderArgs...)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return out, err
		}
		// Availability is re-derived from the row, never from the tab, so no tab
		// can ever hand the UI a "Take for processing" button it must not have.
		if r.Status == "approved" && r.ProcessingBy == nil && !r.OnHold {
			out.Available = append(out.Available, r)
		} else {
			out.Unavailable = append(out.Unavailable, r)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	// The rows' "you raised or approved it" (RaisedOrApprovedBy) needs who
	// ever approved them: one query for the page, not one per row.
	if err := withPastApproversQ(ctx, s.db, out.Available); err != nil {
		return out, err
	}
	if err := withPastApproversQ(ctx, s.db, out.Unavailable); err != nil {
		return out, err
	}
	if err := withSplitHeadsQ(ctx, s.db, out.Available); err != nil {
		return out, err
	}
	if err := withSplitHeadsQ(ctx, s.db, out.Unavailable); err != nil {
		return out, err
	}
	out.Truncated = out.Offset+len(out.Available)+len(out.Unavailable) < out.Total
	return out, nil
}
