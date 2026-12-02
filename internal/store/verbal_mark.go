// verbal_mark.go is the requester's "Mark as urgent" window (CR-01 B1): it
// makes a pending request urgent and can record the approver's verbal
// approval, so Accounts may pay before the approval is in the app.

package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// MarkUrgent makes a pending request urgent with reason and, when v is not
// nil, records the approver's verbal approval with the requester as the person
// who recorded it. It reports whether the request was already urgent, so the
// caller knows whether the urgent alert is news.
//
// Only the requester may, only while the request is pending, and only when the
// urgency policy is not "disabled"; under "reason" the reason is required. On a
// request that is already urgent, a call with no verbal approval and the same
// reason changes nothing and is refused. The verbal day must be a server-local
// day no later than today and no earlier than the local day the request was
// submitted. The window may be used again while the request is pending (to add
// or correct a verbal approval); each save writes its own mark_urgent audit row.
//
// authorized is the handler-resolved request:edit grant; the store fails
// closed without it.
func (s *Store) MarkUrgent(ctx context.Context, actor User, id int64, reason string, v *VerbalApproval, authorized bool) (wasUrgent bool, err error) {
	if !authorized {
		return false, fmt.Errorf("%w: marking a request urgent needs the edit-request permission", ErrForbidden)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if before.RequesterID != actor.ID {
		return false, ErrForbidden
	}
	if before.Status != "pending" {
		return false, fmt.Errorf("%w: only a request awaiting approval can be marked urgent; this is %s", ErrValidation, statusPhrase(before.Status))
	}
	reason = strings.TrimSpace(reason)
	if err := checkLength("reason it is urgent", reason, MaxReasonRunes); err != nil {
		return false, err
	}
	mode, err := urgencyMode(ctx, tx)
	if err != nil {
		return false, err
	}
	if err := validateUrgency(RequestInput{Urgent: true, UrgencyReason: reason}, mode); err != nil {
		return false, err
	}
	// Once a verbal approval on it was disputed or lapsed, no verbal
	// approval is recorded on it again (a-L02, user decisions 1 and 2), and
	// none is taken from an approver who may no longer approve it (F7); it
	// may still be marked urgent.
	if v != nil && (before.VerbalClosed() || before.ApproverCannotAct) {
		return false, fmt.Errorf("%w: %s", ErrValidation, before.VerbalPayBlock())
	}
	if v == nil && before.Urgent && reason == before.UrgencyReason {
		return false, fmt.Errorf("%w: this request is already urgent; change the reason or record a verbal approval", ErrValidation)
	}
	after := before
	after.Urgent, after.UrgencyReason = true, reason
	if v != nil {
		submittedDay := ""
		if before.SubmittedAt != nil {
			submittedDay = before.SubmittedAt.In(time.Local).Format("2006-01-02")
		}
		checked, err := validateVerbalApproval(*v, submittedDay, time.Now().Format("2006-01-02"))
		if err != nil {
			return false, err
		}
		v = &checked
		after.VerbalHow, after.VerbalOn, after.VerbalNote = checked.How, checked.On, checked.Note
		after.VerbalRecordedBy, after.VerbalRecordedByName = &actor.ID, actor.Name
		after.VerbalApproverID, after.VerbalApproverName = &before.ManagerID, before.ManagerName
	}
	var res sql.Result
	if v == nil {
		res, err = tx.ExecContext(ctx, `UPDATE payment_requests SET urgent=1, urgency_reason=?, updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status='pending' AND requester_id=?`, reason, id, actor.ID)
	} else {
		res, err = tx.ExecContext(ctx, `UPDATE payment_requests SET urgent=1, urgency_reason=?, verbal_how=?, verbal_on=?, verbal_note=?, verbal_recorded_by=?, verbal_approver_id=manager_id, updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status='pending' AND requester_id=? AND manager_id=?`, reason, v.How, v.On, v.Note, actor.ID, id, actor.ID, before.ManagerID)
	}
	if err != nil {
		return false, err
	}
	if err := affectedOne(res); err != nil {
		return false, err
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "mark_urgent", "payment_request", &id,
		markUrgentSummary(actor, before, reason, v)).withChange(before, after)); err != nil {
		return false, err
	}
	return before.Urgent, tx.Commit()
}

// markUrgentSummary is the audit line for MarkUrgent, for example "Arun Mehta
// marked PR-2026-000026 urgent (was normal): Generator down. Verbal approval
// from Kavita Rao by phone, 18 Nov 2026."
func markUrgentSummary(actor User, before Request, reason string, v *VerbalApproval) string {
	var b strings.Builder
	b.WriteString(actor.Name + " marked " + before.Number + " urgent")
	if before.Urgent {
		b.WriteString(" (already urgent)")
	} else {
		b.WriteString(" (was normal)")
	}
	if reason != "" {
		b.WriteString(": " + reason)
	}
	b.WriteString(".")
	if v != nil {
		fmt.Fprintf(&b, " Verbal approval from %s %s, %s.", before.ManagerName, VerbalHowPhrase(v.How), longDay(v.On))
	}
	return b.String()
}

// VerbalHowPhrase is how a verbal approval was given, as it reads after the
// approver's name: "by phone", "in person" or "by message". Audit summaries
// and screens (the "verbalHow" template function) both use it.
func VerbalHowPhrase(how string) string {
	switch how {
	case "phone":
		return "by phone"
	case "in_person":
		return "in person"
	case "message":
		return "by message"
	}
	return how
}

// verbalPayoutResetSQL is the SET fragment that forgets a pay-out on a
// verbal approval: the paid-on-verbal flag, who checked it and the
// approver's recording of it.
// A dispute of the approval paid on goes with it, but stays on record in
// the bar (keepDisputeBarSQL), which nothing clears.
const verbalPayoutResetSQL = keepDisputeBarSQL + `paid_on_verbal=0, verbal_checked_by=NULL, approval_recorded_at=NULL, verbal_disputed_at=NULL, verbal_dispute_note='', `

// clearVerbalApprovalSQL is the one SET fragment that forgets a verbal
// approval: every verbal column (migration v21). The dispute bar
// (verbal_bar_*, v66) is not a verbal-approval column: it is kept, so a
// request whose verbal approval was disputed is never paid on one again. A return, a send back from
// Accounts review, a reassignment while pending, or an edit that changes the
// approver, amount, vendor or payee, or turns urgency off makes the approval
// stale: it was given by somebody else, for a different sum or payee, or for
// an urgency that no longer holds (ruling R2-5). Whatever was paid or
// recorded on it goes with it, so a later pay-out asks the approver again.
const clearVerbalApprovalSQL = `verbal_how='', verbal_on=NULL, verbal_note='', verbal_recorded_by=NULL, verbal_approver_id=NULL, ` + verbalPayoutResetSQL

// clearVerbal is r with its verbal approval forgotten, as
// clearVerbalApprovalSQL leaves it, for an audit After snapshot.
func clearVerbal(r Request) Request {
	if r.VerbalBarAt == nil && r.VerbalDisputedAt != nil {
		r.VerbalBarAt, r.VerbalBarByName, r.VerbalBarNote = r.VerbalDisputedAt, r.VerbalGiverName(), r.VerbalDisputeNote
	}
	r.VerbalHow, r.VerbalOn, r.VerbalNote, r.VerbalRecordedBy, r.VerbalRecordedByName = "", "", "", nil, ""
	r.PaidOnVerbal, r.VerbalCheckedBy, r.VerbalCheckedByName, r.ApprovalRecordedAt = false, nil, "", nil
	r.VerbalApproverID, r.VerbalApproverName, r.VerbalApproverInactive = nil, "", false
	r.VerbalDisputedAt, r.VerbalDisputeNote, r.VerbalPaymentReversed = nil, "", false
	return r
}
