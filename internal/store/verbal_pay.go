// verbal_pay.go is Accounts paying an urgent request on the approver's verbal
// approval (CR-01 B3): a stand-in approval plus the paid_on_verbal flag, after
// which the request follows the ordinary processing → payment path.

package store

import (
	"context"
	"database/sql"
	"fmt"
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
	if err := verbalPayRefusal(ps, on == "1" || d != nil); err != nil {
		return err
	}
	if err := refuseOwnPayment(actor.ID, req); err != nil {
		return err
	}
	if req.Status != "pending" {
		return fmt.Errorf("%w: only a request awaiting approval can be paid on a verbal approval", ErrForbidden)
	}
	if !req.Urgent {
		return fmt.Errorf("%w: only an urgent request can be paid on a verbal approval", ErrForbidden)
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
		WHERE id=? AND status='pending' AND urgent=1 AND processing_by IS NULL AND manager_id=?`,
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

// releaseVerbalReservationTx sends a processing request that was taken on a
// verbal approval, and has no payment (not even one since reversed) and no
// recorded approval, back to 'pending'. It clears the stand-in approval and the check; a verbal approval
// the requester recorded is kept; one Accounts entered, or one its giver
// disputed, is cleared with it.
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
		AND NOT EXISTS (SELECT 1 FROM payments p WHERE p.request_id=payment_requests.id)`, id)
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
