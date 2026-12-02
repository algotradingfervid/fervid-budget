// verbal_pay.go is Accounts paying an urgent request on the approver's verbal
// approval (CR-01 B3): a stand-in approval plus the paid_on_verbal flag, after
// which the request follows the ordinary processing → payment path.

package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// PayOnVerbalApproval reserves a pending urgent request for actor to pay on
// the approver's verbal approval. In one guarded UPDATE it moves the request
// to 'processing' held by actor, approves the requested amount on behalf of
// the assigned approver, and sets paid_on_verbal with actor as the person who
// checked the verbal approval. The approver records the real approval later.
//
// authorized is the handler-resolved payment:pay_verbal grant; the store fails
// closed without it. checked is the "I've checked this verbal approval" tick.
// revision is the request's revision as the confirm window showed it
// (RequestEditRevision); a blank or out-of-date one is refused.
// v is the verbal approval Accounts was given; it is required, and recorded
// with actor as its recorder, only when the requester recorded none, and
// ignored otherwise.
func (s *Store) PayOnVerbalApproval(ctx context.Context, actor User, id int64, checked bool, v *VerbalApproval, revision string, authorized bool) error {
	return s.payOnVerbal(ctx, actor, id, checked, v, revision, nil, authorized)
}

// MsgVerbalChanged refuses a verbal pay-out whose screen showed an older
// version of the request.
const MsgVerbalChanged = "This request changed after you opened it. Nothing was paid. Look at the amount, payee and verbal approval again before paying."

// verbalPayRefusal is the one rule for who may pay on a verbal approval
// (ruling R3-16), as the refusal, or nil when ps may: the
// payment:pay_verbal grant and, while Accounts review is on (CR-03/05, C11),
// the Accounts Manager's accounts_review:approve and reservation:assign,
// because under review the pay-out is taken and assigned in one step (spec
// §7.4). Paying one particular request also needs refuseOwnPayment to pass;
// MayPayVerbalOn checks both.
func verbalPayRefusal(ps PermissionSet, review bool) error {
	switch {
	case !ps.Can("payment", "pay_verbal"):
		return fmt.Errorf("%w: paying on a verbal approval needs the pay-on-verbal-approval permission", ErrForbidden)
	case review && !ps.Can("accounts_review", "approve"):
		return fmt.Errorf("%w: while Accounts review is on, only an Accounts Manager may pay on a verbal approval", ErrForbidden)
	case review && !ps.Can("reservation", "assign"):
		return errNoAssignGrant
	}
	return nil
}

// MayPayVerbal reports whether a person with permissions ps may pay on a
// verbal approval at all, with Accounts review on or off: the queue's
// "Urgent · verbal approval" tab is theirs.
func MayPayVerbal(ps PermissionSet, review bool) bool {
	return verbalPayRefusal(ps, review) == nil
}

// MayPayVerbalOn reports whether user uid, with permissions ps, may pay r on
// its verbal approval: MayPayVerbal, and r is not a request they raised or
// approve.
func MayPayVerbalOn(ps PermissionSet, uid int64, r Request, review bool) bool {
	return MayPayVerbal(ps, review) && refuseOwnPayment(uid, r) == nil
}

// VerbalPayerRefusal is why user uid, with permissions ps, may not pay r on
// its verbal approval for who they are, or nil when they may: the grants
// (verbalPayRefusal), a request they raised or approve (refuseOwnPayment),
// and having reversed a payment on it (reversed; ErrPayAfterReversing,
// ruling R5-1, br1-U1). payOnVerbal refuses with it, in this order, and the
// verbal tab and the confirm window show its sentence in place of the button
// (N6), so nothing is offered that the store then refuses. What r's state
// allows is VerbalPayable and VerbalPayBlock.
func VerbalPayerRefusal(ps PermissionSet, uid int64, r Request, review, reversed bool) error {
	if err := verbalPayRefusal(ps, review); err != nil {
		return err
	}
	if err := refuseOwnPayment(uid, r); err != nil {
		return err
	}
	if reversed {
		return ErrPayAfterReversing
	}
	return nil
}

// ReversedRequestsBy reports which of the requests ids uid reversed a
// payment on (reversedOnRequestQ for a page of rows in one query), for
// VerbalPayerRefusal on a list.
func (s *Store) ReversedRequestsBy(ctx context.Context, uid int64, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	args := []any{uid}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT request_id FROM payments WHERE voided_by=? AND request_id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// VerbalPayers lists the active users who may pay r on its verbal approval
// now (MayPayVerbalOn under the current Accounts review setting). Whether
// each may see r is the caller's check.
func (s *Store) VerbalPayers(ctx context.Context, r Request) ([]User, error) {
	review, err := s.AccountsReviewEnabled(ctx)
	if err != nil {
		return nil, err
	}
	users, err := s.UsersWithPermission(ctx, "payment", "pay_verbal")
	if err != nil {
		return nil, err
	}
	var out []User
	for _, u := range users {
		ps, err := s.EffectivePermissions(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		if MayPayVerbalOn(ps, u.ID, r, review) {
			out = append(out, u)
		}
	}
	return out, nil
}

// urgencyOnSQL is true unless the urgency policy is "disabled".
const urgencyOnSQL = `NOT EXISTS (SELECT 1 FROM app_settings us WHERE us.key='urgency_mode' AND us.value='disabled')`

// verbalPayableSQL is VerbalPayable in SQL for the request aliased r: the one
// test of the queue's "Urgent · verbal approval" tab, its count and badge,
// and the verbal half of the Accounts Manager's review list. The approver
// test is the stranded rule's (approverCanActSQL), last so the cheap column
// tests rule most rows out first.
const verbalPayableSQL = `(r.status='pending' AND r.urgent=1 AND ` + verbalOpenSQL + ` AND ` + urgencyOnSQL + ` AND ` + approverCanActSQL + `)`

// VerbalPayable reports whether r may be paid on a verbal approval at all,
// whoever pays: it is an urgent request awaiting approval, its verbal
// approval was never disputed (a-L02: once disputed, never again, by anyone),
// urgency is not switched off (d-L06: then an urgent request is an ordinary
// pending request), and its approver, whose verbal approval it is, may
// approve it now (F7: not deactivated, not stripped of the approval grant or
// scope; Request.ApproverCannotAct, the stranded rule). Who may pay it is
// MayPayVerbalOn. verbalPayableSQL is the same rule in SQL.
func (r Request) VerbalPayable() bool {
	return r.Status == "pending" && r.Urgent && !r.VerbalClosed() && !r.UrgencyOff && !r.ApproverCannotAct
}

// VerbalClosed reports whether r is never to be paid on a verbal approval
// again, whoever gave it: a verbal approval on it was disputed (the bar,
// a-L02, carried to a re-raised copy) or one lapsed for a cause outside the
// request (the lapse stamp, user decision 2). Nothing clears either.
// verbalOpenSQL is its negation in SQL.
func (r Request) VerbalClosed() bool {
	return r.VerbalBarAt != nil || r.VerbalLapsedAt != nil
}

// verbalOpenSQL is NOT VerbalClosed in SQL, for the request aliased r.
const verbalOpenSQL = `r.verbal_bar_at IS NULL AND r.verbal_lapsed_at IS NULL`

// DisputedNeedsReversal reports whether r still has money paid on a verbal
// approval whose giver disputed it and never recorded (r2b-L02): nothing more
// is paid on it, it cannot be approved for payment or sent back, and it waits
// for an administrator to reverse its payments, which sends it back to its
// approver. disputedNeedsReversalSQL is the same rule in SQL.
func (r Request) DisputedNeedsReversal() bool {
	return r.PaidOnVerbal && r.ApprovalRecordedAt == nil && r.VerbalDisputedAt != nil
}

// WaitsForReversal reports whether r waits for an administrator to reverse
// its payments: DisputedNeedsReversal, in a status a payment can be reversed
// from (reversibleStatuses), with Accounts review on or off. The waiting line,
// DisputedReversals (the Accounts review page's list and the Home area) all
// follow it; waitsForReversalSQL is the same rule in SQL.
func (r Request) WaitsForReversal() bool {
	return r.DisputedNeedsReversal() && reversibleStatuses[r.Status]
}

// disputedNeedsReversalSQL is DisputedNeedsReversal in SQL for the request
// aliased r.
const disputedNeedsReversalSQL = `(r.paid_on_verbal=1 AND r.approval_recorded_at IS NULL AND r.verbal_disputed_at IS NOT NULL)`

// MsgDisputedNeedsReversal is the sentence for an action a disputed verbal
// pay-out refuses (DisputedNeedsReversal): it names the way out.
func MsgDisputedNeedsReversal(r Request, action string) string {
	return r.VerbalGiverName() + " says they did not give the verbal approval this request was paid on, so it cannot be " + action +
		". An administrator reverses its payments, and it then goes back to " + r.ManagerName + " for an approval in the app."
}

// VerbalPayBlock is the sentence saying why r cannot be paid on a verbal
// approval although it is an urgent request awaiting approval, or "" when
// nothing but its status or urgency stops it.
func (r Request) VerbalPayBlock() string {
	switch {
	case r.VerbalBarAt != nil:
		who := r.VerbalBarByName
		if who == "" {
			who = "The approver"
		}
		return who + " disputed a verbal approval on this request on " + r.VerbalBarAt.In(time.Local).Format("2 Jan 2006") +
			", so it can never be paid on a verbal approval." + r.waitsForApproval()
	case r.Status == "pending" && r.ApproverCannotAct:
		return MsgVerbalApproverCannotAct(r.ManagerName)
	case r.UrgencyOff:
		return "Marking a request urgent is switched off in Configuration, so this request cannot be paid on a verbal approval." + r.waitsForApproval()
	case r.VerbalLapsedAt != nil:
		// Last: while the cause that ended it still holds, its own sentence
		// says more; once undone, this says why it stays unpayable.
		return MsgVerbalLapsed(r)
	}
	return ""
}

// MsgVerbalApproverCannotAct is VerbalPayBlock's sentence for a request whose
// approver may no longer approve it (deactivated, or without the approval
// grant or scope): a verbal approval from them does not count, and the
// request waits for an administrator to reassign it (the stranded rule).
func MsgVerbalApproverCannotAct(approver string) string {
	return approver + " can no longer approve requests, so a verbal approval from them does not count and this request cannot be paid on one. It waits for an administrator to reassign it to someone who can approve."
}

// MsgVerbalLapsed is VerbalPayBlock's sentence for a request whose verbal
// approval lapsed (VerbalLapsedAt): when, why, and that it is for good.
func MsgVerbalLapsed(r Request) string {
	msg := "The verbal approval on this request stopped counting on " + r.VerbalLapsedAt.In(time.Local).Format("2 Jan 2006")
	if r.VerbalLapseReason != "" {
		msg += " (" + strings.TrimSuffix(r.VerbalLapseReason, ".") + ")"
	}
	return msg + ", so it can never be paid on a verbal approval." + r.waitsForApproval()
}

// VerbalDispute is a dispute standing on a request: when, by whom and the
// giver's note. At is nil when there is none.
type VerbalDispute struct {
	At   *time.Time
	By   string
	Note string
}

// VerbalDispute is the one reader of r's standing dispute (F2), for the
// request page and the requests export alike: the dispute on the verbal
// approval still on the request (verbal_disputed_at, while money stays paid
// on it), else the bar a dispute left once that approval was forgotten
// (verbal_bar_*: sent back, reversed, then approved and paid in the app).
func (r Request) VerbalDispute() VerbalDispute {
	if r.VerbalDisputedAt != nil {
		return VerbalDispute{At: r.VerbalDisputedAt, By: r.VerbalGiverName(), Note: r.VerbalDisputeNote}
	}
	if r.VerbalBarAt != nil {
		by := r.VerbalBarByName
		if by == "" {
			by = "The approver"
		}
		return VerbalDispute{At: r.VerbalBarAt, By: by, Note: r.VerbalBarNote}
	}
	return VerbalDispute{}
}

// waitsForApproval is VerbalPayBlock's tail for a request awaiting approval.
func (r Request) waitsForApproval() string {
	if r.Status != "pending" {
		return ""
	}
	return " It waits for " + r.ManagerName + "'s approval in the app."
}

// VerbalStands reports whether the verbal approval Accounts were told they
// may pay r on ("Accounts may pay it now", request_verbal_approval) still
// stands: a verbal approval is recorded and either r may still be paid on it
// (VerbalPayable) or Accounts have taken it on it and its giver has not
// disputed it. A return, send-back, reassignment, edit or withdrawal forgets
// it (clearVerbalApprovalSQL); a rejection or cancellation ends the request;
// a dispute bars it; switching urgency off makes it an ordinary request.
func VerbalStands(r Request) bool {
	if r.VerbalOn == "" || r.VerbalDisputedAt != nil || r.VerbalClosed() {
		return false
	}
	if r.PaidOnVerbal {
		return r.Status != "cancelled"
	}
	switch r.Status {
	case "pending":
		return r.VerbalPayable()
	case "approved", "accounts_review", "processing", "partial_review", "completed", "completed_partial", "cancellation_requested":
		// Approved in the app since: the verbal approval was overtaken, not
		// withdrawn, and Accounts pay it on the approval.
		return true
	}
	return false
}

// payOnVerbal is PayOnVerbalApproval, and with d set PayOnVerbalAndAssign.
// Who may is verbalPayRefusal's rule.
func (s *Store) payOnVerbal(ctx context.Context, actor User, id int64, checked bool, v *VerbalApproval, revision string, d *AccountsDecision, authorized bool) error {
	if !authorized {
		return fmt.Errorf("%w: paying on a verbal approval needs the pay-on-verbal-approval permission", ErrForbidden)
	}
	if !checked {
		return fmt.Errorf("%w: tick \"I've checked this verbal approval\" before paying", ErrValidation)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The scope check and the read under the write lock in one step.
	req, ps, err := requestVisibleTx(ctx, tx, actor.ID, id)
	if err != nil {
		return err
	}
	// The grants again, as they are now: a role change since the handler
	// looked must not let the payment through. The review page's pay-out
	// (d set) is always taken under the review rule.
	on, err := appSetting(ctx, tx, SettingAccountsReview)
	if err != nil {
		return err
	}
	// Whoever reversed a payment on it may not pay it again (ruling R5-1):
	// refused here, before the request is taken, as Reserve refuses it
	// (br1-U1), so no reservation is left that its holder cannot pay.
	reversed, err := reversedOnRequestQ(ctx, tx, id, actor.ID)
	if err != nil {
		return err
	}
	if err := VerbalPayerRefusal(ps, actor.ID, req, on == "1" || d != nil, reversed); err != nil {
		return err
	}
	if req.Status != "pending" {
		return fmt.Errorf("%w: only a request awaiting approval can be paid on a verbal approval", ErrForbidden)
	}
	if !req.Urgent {
		return fmt.Errorf("%w: only an urgent request can be paid on a verbal approval", ErrForbidden)
	}
	if block := req.VerbalPayBlock(); block != "" {
		return fmt.Errorf("%w: %s", ErrValidation, block)
	}
	// The amount, payee and verbal approval paid on are the ones the screen
	// showed (ruling R2-5): an edit since then refuses the payment.
	if err := requireRevision(ctx, tx, req, revision, MsgVerbalChanged); err != nil {
		return err
	}
	how, on, note := req.VerbalHow, req.VerbalOn, req.VerbalNote
	var recordedBy any // NULL stays NULL
	if req.VerbalRecordedBy != nil {
		recordedBy = *req.VerbalRecordedBy
	}
	if req.VerbalOn == "" {
		if v == nil {
			return fmt.Errorf("%w: no verbal approval was recorded; enter how and when %s approved it", ErrValidation, req.ManagerName)
		}
		submitted := ""
		if req.SubmittedAt != nil {
			submitted = req.SubmittedAt.In(time.Local).Format("2006-01-02")
		}
		checkedV, err := validateVerbalApproval(*v, submitted, time.Now().Format("2006-01-02"))
		if err != nil {
			return err
		}
		how, on, note, recordedBy = checkedV.How, checkedV.On, checkedV.Note, actor.ID
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET
		status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP,
		approved_amount=amount, approved_by=manager_id, approved_at=CURRENT_TIMESTAMP,
		paid_on_verbal=1, verbal_checked_by=?, approval_recorded_at=NULL,
		verbal_how=?, verbal_on=?, verbal_note=?, verbal_recorded_by=?, verbal_approver_id=manager_id,
		updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status='pending' AND urgent=1 AND verbal_bar_at IS NULL AND verbal_lapsed_at IS NULL AND processing_by IS NULL AND manager_id=?`,
		actor.ID, actor.ID, how, on, note, recordedBy, id, req.ManagerID)
	if err != nil {
		return classify(err)
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	summary := actor.Name + " took the request to pay on " + req.ManagerName + "'s verbal approval"
	holder := actor.ID
	if d != nil {
		tail, err := verbalDecisionTx(ctx, tx, actor, req, ps, *d)
		if err != nil {
			return err
		}
		summary, holder = actor.Name+" approved the verbal pay-out"+tail, d.AssigneeID
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "reserve_verbal", "payment_request", &id, summary).withChange(
		map[string]any{"status": "pending"},
		map[string]any{"status": "processing", "processing_by": holder, "approved_amount": req.Amount, "approved_by": req.ManagerID,
			"paid_on_verbal": 1, "verbal_checked_by": actor.ID, "verbal_how": how, "verbal_on": on, "verbal_recorded_by": recordedBy,
			"verbal_approver_id": req.ManagerID})); err != nil {
		return err
	}
	return tx.Commit()
}

// paidEarlierRefusalTx is who may record a payment as made earlier on a
// verbal approval (B4): verbalPayRefusal, the one rule, with uid's grants and
// the Accounts review switch read on tx. authorized is the handler-resolved
// payment:pay_verbal grant; the store fails closed without it.
func paidEarlierRefusalTx(ctx context.Context, tx *sql.Tx, uid int64, authorized bool) error {
	if !authorized {
		return fmt.Errorf("%w: recording a payment made on a verbal approval needs the pay-on-verbal-approval permission", ErrForbidden)
	}
	ps, err := effectivePermissionsQ(ctx, tx, uid)
	if err != nil {
		return err
	}
	review, err := appSetting(ctx, tx, SettingAccountsReview)
	if err != nil {
		return err
	}
	return verbalPayRefusal(ps, review == "1")
}

// verbalApprovalForPayment validates the verbal approval given with a payment
// (B4) against the request's submission day, its approval day and the
// payment's clock (now, or time.Now when zero), all as server-local days. The
// money went out on the verbal approval before the approval in the app, so
// the verbal day is on or before the approval day (ruling R5-1).
func verbalApprovalForPayment(v VerbalApproval, submittedAt, approvedAt sql.NullTime, now time.Time) (VerbalApproval, error) {
	if now.IsZero() {
		now = time.Now()
	}
	submitted := ""
	if submittedAt.Valid {
		submitted = submittedAt.Time.In(time.Local).Format("2006-01-02")
	}
	v, err := validateVerbalApproval(v, submitted, now.Format("2006-01-02"))
	if err != nil {
		return v, err
	}
	if !approvedAt.Valid {
		return v, fmt.Errorf("%w: this request has no approval in the app, so it cannot be recorded as paid earlier on a verbal approval", ErrValidation)
	}
	if approved := approvedAt.Time.In(time.Local).Format("2006-01-02"); v.On > approved {
		return v, fmt.Errorf("%w: the verbal approval must be on or before the approval in the app, %s. A payment made after the approval is an ordinary payment", ErrValidation, longDay(approved))
	}
	return v, nil
}

// payVerbalLabel reads a validated verbal approval for an audit summary:
// "by phone, 18 Nov 2026".
func payVerbalLabel(v VerbalApproval) string {
	return VerbalHowPhrase(v.How) + ", " + longDay(v.On)
}

// ReleaseGoesBackToApproval reports whether releasing r's reservation sends
// it back to awaiting approval rather than to the open queue: it was taken
// on a verbal approval not yet recorded, and nothing is paid on it by
// payments not reversed (releaseVerbalReservationTx's condition). The
// reservation page says where the release sends it from this.
func (r Request) ReleaseGoesBackToApproval() bool {
	return r.Status == "processing" && r.PaidOnVerbal && r.ApprovalRecordedAt == nil && r.PaidAmount == 0
}

// releaseVerbalReservationTx sends a processing request that was taken on a
// verbal approval, and has no live payment (one since reversed does not
// count, b-L02) and no recorded approval, back to 'pending'. It clears the
// stand-in approval and the check; a verbal approval the requester recorded
// is kept; one Accounts entered, or one its giver disputed, is cleared with
// it. A dispute stays on record in the bar (verbal_bar_at), which is never
// cleared, so the request is not paid on a verbal approval again (a-L02).
// The deductions the pay-out set go too (ruling R1-9): no payment carried
// them, and the next approval is reviewed afresh. A hold goes as well: a
// pending request cannot be on hold. It reports false, changing nothing, for
// any other request.
func releaseVerbalReservationTx(ctx context.Context, tx *sql.Tx, id int64) (bool, error) {
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='pending', processing_by=NULL, processing_at=NULL,
		approved_amount=NULL, approved_by=NULL, approved_at=NULL, on_hold=0, hold_reason='', `+verbalPayoutResetSQL+`
		verbal_how=CASE WHEN verbal_recorded_by=requester_id AND verbal_disputed_at IS NULL THEN verbal_how ELSE '' END,
		verbal_on=CASE WHEN verbal_recorded_by=requester_id AND verbal_disputed_at IS NULL THEN verbal_on ELSE NULL END,
		verbal_note=CASE WHEN verbal_recorded_by=requester_id AND verbal_disputed_at IS NULL THEN verbal_note ELSE '' END,
		verbal_recorded_by=CASE WHEN verbal_recorded_by=requester_id AND verbal_disputed_at IS NULL THEN verbal_recorded_by ELSE NULL END,
		verbal_approver_id=CASE WHEN verbal_recorded_by=requester_id AND verbal_disputed_at IS NULL THEN verbal_approver_id ELSE NULL END,
		updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status='processing' AND paid_on_verbal=1 AND approval_recorded_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM payments p WHERE p.request_id=payment_requests.id AND p.voided_at IS NULL)`, id)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM request_deductions WHERE request_id=?`, id); err != nil {
		return false, err
	}
	return true, nil
}

// keepDisputeBarSQL is the SET fragment that puts a standing dispute
// (verbal_disputed_at) into the bar before the dispute columns are cleared,
// so the request is never paid on a verbal approval again. SQLite reads every
// right-hand side from the row as it was, so it may precede
// verbalPayoutResetSQL in one UPDATE.
const keepDisputeBarSQL = `verbal_bar_at=COALESCE(verbal_bar_at, verbal_disputed_at),
	verbal_bar_by=CASE WHEN verbal_bar_at IS NULL AND verbal_disputed_at IS NOT NULL THEN COALESCE(verbal_approver_id, manager_id) ELSE verbal_bar_by END,
	verbal_bar_note=CASE WHEN verbal_bar_at IS NULL AND verbal_disputed_at IS NOT NULL THEN verbal_dispute_note ELSE verbal_bar_note END, `

// copyDisputeBarSQL is the SELECT list (verbal_bar_at, verbal_bar_by,
// verbal_bar_note) that carries a source request's dispute to a copy made
// from it (ReraiseRequest, r2a-L01, user decision 1): its bar, or a dispute
// still standing on its verbal approval, as keepDisputeBarSQL would bar it.
// A copy of a disputed request is never paid on a verbal approval either.
const copyDisputeBarSQL = `COALESCE(verbal_bar_at, verbal_disputed_at),
  CASE WHEN verbal_bar_at IS NULL AND verbal_disputed_at IS NOT NULL THEN COALESCE(verbal_approver_id, manager_id) ELSE verbal_bar_by END,
  CASE WHEN verbal_bar_at IS NULL AND verbal_disputed_at IS NOT NULL THEN verbal_dispute_note ELSE verbal_bar_note END`

// carriedDisputeNote is the re-raise history's note that the copy carries
// src's dispute (copyDisputeBarSQL), or "" when src has none.
func carriedDisputeNote(src Request) string {
	d := src.VerbalDispute()
	if d.At == nil {
		return ""
	}
	return ". " + d.By + " disputed a verbal approval on " + src.Number + ", so the copy can never be paid on a verbal approval either"
}

// verbalBackToPendingSQL is the SET fragment that sends a request Accounts
// took or paid on a verbal approval, with nothing left paid on it, back to
// awaiting approval with its approver: nobody holds it, the stand-in
// approval, its assignment, a hold and a shortfall concern go, and the
// approval reminder starts again. The caller adds what happens to the verbal
// approval itself: verbalPayoutResetSQL keeps it (a reversed pay-out, b-L01)
// and clearVerbalApprovalSQL forgets it (a dispute, a-L02/b-L02). The
// deduction lines go separately (dropVerbalDeductionsTx).
const verbalBackToPendingSQL = `status='pending', processing_by=NULL, processing_at=NULL,
	approved_amount=NULL, approved_by=NULL, approved_at=NULL, assigned_by=NULL, assign_note='',
	on_hold=0, hold_reason='', concern_open=0, ` + restartReminderSQL

// dropVerbalDeductionsTx deletes the deduction lines of a request going back
// to awaiting approval (ruling R1-9): no live payment carried them, and the
// next approval is reviewed afresh.
func dropVerbalDeductionsTx(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM request_deductions WHERE request_id=?`, id)
	return err
}

// livePaidTx is what is paid on request id by payments not reversed.
func livePaidTx(ctx context.Context, tx *sql.Tx, id int64) (int64, error) {
	var paid int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM payments WHERE request_id=? AND voided_at IS NULL`, id).Scan(&paid)
	return paid, err
}

// verbalLapseReason is why r's verbal approval stopped counting, from what is
// true of r now, for the lapse stamp and its history row (r2a-L06): urgency
// switched off, or the approver whose verbal approval it is deactivated or no
// longer able to approve it.
func verbalLapseReason(r Request) string {
	switch {
	case r.UrgencyOff:
		return "marking a request urgent was switched off in Configuration"
	case r.ApproverCannotAct && r.ManagerInactive:
		return r.ManagerName + "'s account was deactivated"
	case r.ApproverCannotAct:
		return r.ManagerName + " can no longer approve this request: their role, permissions or scope changed"
	}
	return "it no longer meets the rule for paying on a verbal approval"
}

// LapseVerbalApproval makes the end of request id's verbal approval
// permanent, as the "do not pay it" follow-up (verbal_approval_lapsed) tells
// Accounts it is (user decision 2). The app's one lapse follow-up calls it as
// that notice goes out. In one transaction it forgets the verbal approval
// through clearVerbalApprovalSQL, stamps verbal_lapsed_at with the reason,
// and writes a verbal_lapsed history row naming that reason, with actor, whose
// change ended it, as its actor. The request then waits for an approval in
// the app; undoing the cause never makes it payable on a verbal approval
// again (VerbalClosed).
//
// Only a request awaiting approval whose verbal approval is still recorded
// but no longer stands is stamped: one ended by something outside the
// request, which could later be undone. A return, send-back, edit or
// reassignment forgets the approval itself and writes its own history, and a
// rejection, withdrawal or cancellation ends the request; those change
// nothing here. It reports whether it stamped the request.
func (s *Store) LapseVerbalApproval(ctx context.Context, actor User, id int64) (bool, error) {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if before.Status != "pending" || before.VerbalOn == "" || before.VerbalLapsedAt != nil || VerbalStands(before) {
		return false, nil
	}
	reason := verbalLapseReason(before)
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET verbal_lapsed_at=CURRENT_TIMESTAMP, verbal_lapse_reason=?, `+clearVerbalApprovalSQL+`updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status='pending' AND verbal_lapsed_at IS NULL`, reason, id)
	if err != nil {
		return false, classify(err)
	}
	if err := affectedOne(res); err != nil {
		return false, err
	}
	after, err := requestInTx(ctx, tx, id)
	if err != nil {
		return false, err
	}
	giver := before.VerbalGiverName()
	summary := "The verbal approval from " + giver + " stopped counting: " + reason + ". Accounts were told not to pay on it. " +
		"It can never be paid on a verbal approval now, even if that changes back, and waits for an approval in the app."
	if err := recordAuditTx(ctx, tx, auditBy(actor, "verbal_lapsed", "payment_request", &id, summary).withChange(before, after)); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
