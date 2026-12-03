// accounts_review.go is the Accounts Manager's review of a manager-approved
// request (CR-03/05): approving it for payment with its deductions and
// assigning it to one Accounts colleague, or sending it back to its approver.
// It also lists the review queue and the people a request can be assigned to.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"fervidbudget/internal/money"
)

// AccountsDecision is what the Accounts Manager decides in review: who pays
// the request, the deductions withheld from it, an optional note to the
// assignee, and the revision of the request their screen showed.
type AccountsDecision struct {
	AssigneeID int64
	Deductions []Deduction
	Note       string
	Revision   string
	// SelfReviewReason is why the reviewer, who approved the request,
	// reviews it themselves under the separation-of-duties exception
	// (SettingSelfReviewException). It is read only when the exception
	// applies.
	SelfReviewReason string
}

// AssigneeLoad is one person a request can be assigned to, with how many
// requests they hold in processing now and how many of those are stale.
type AssigneeLoad struct {
	User  User
	Open  int
	Stale int
}

// ErrOwnReview refuses a review by the person who raised or approved the
// request.
var ErrOwnReview = fmt.Errorf("%w: You raised or approved this request, so another Accounts Manager or an admin must review it.", ErrForbidden)

// MsgSelfReviewReason refuses a review under the separation-of-duties
// exception without a reason long enough to mean something.
const MsgSelfReviewReason = "Write why you are reviewing a request you approved, in at least 10 characters."

// MsgNetNotPositive is the refusal for deductions that leave nothing to
// transfer. The handler shows it as the banner's title.
const MsgNetNotPositive = "Net to transfer must be more than ₹0."

// MsgBadDeductionRate refuses a deduction rate that is not a percentage
// (INP-08). The review form marks the line it belongs to.
const MsgBadDeductionRate = "Write each deduction's rate as a percentage from 0 to 100, such as 2 or 1.5."

// CleanDeductions trims the lines, lower-cases their kinds, cleans their
// section and note to one line within the name and reason limits, and checks
// them against the gross amount: a rate, if given, from 0 to 100 (stored without
// its "%"), no negative amount, no line above the entry cap, something left
// to transfer, and ValidateDeductions' rules. It returns the cleaned lines.
func CleanDeductions(gross int64, ds []Deduction) ([]Deduction, error) {
	out := make([]Deduction, 0, len(ds))
	var total int64
	for _, d := range ds {
		d.Kind = strings.ToLower(strings.TrimSpace(d.Kind))
		d.Section = CleanLine(d.Section)
		d.Rate = strings.TrimSpace(d.Rate)
		d.Note = CleanLine(d.Note)
		if err := checkLengths(
			lengthRule{"deduction section", d.Section, MaxNameLength},
			lengthRule{"deduction note", d.Note, MaxReasonRunes},
		); err != nil {
			return nil, err
		}
		if d.Rate != "" {
			if !validTDSRate(d.Rate) {
				return nil, fmt.Errorf("%w: %s", ErrValidation, MsgBadDeductionRate)
			}
			d.Rate = strings.TrimSpace(strings.TrimSuffix(d.Rate, "%"))
		}
		if d.Amount < 0 {
			return nil, fmt.Errorf("%w: A deduction can't be negative.", ErrValidation)
		}
		var err error
		if total, err = addLine(total, d.Amount); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if len(out) > 0 && total >= gross {
		return nil, fmt.Errorf("%w: %s", ErrValidation, MsgNetNotPositive)
	}
	if err := ValidateDeductions(gross, out); err != nil {
		return nil, err
	}
	return out, nil
}

// deductionPhrase reads the lines for a history entry: "TDS ₹2,000.00 (194C)
// and GST ₹1,800.00".
func deductionPhrase(ds []Deduction) string {
	parts := make([]string, len(ds))
	for i, d := range ds {
		parts[i] = DeductionKindLabel(d.Kind) + " " + money.FormatPaise(d.Amount)
		if d.Section != "" {
			parts[i] += " (" + d.Section + ")"
		}
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// alreadyDecided names who decided a request that has left Accounts review,
// for the loser of two reviews at once.
func alreadyDecided(req Request) error {
	if req.Status == "processing" && req.AccountsReviewedByName != "" {
		return fmt.Errorf("%w: Already decided by %s. Nothing was saved.", ErrValidation, req.AccountsReviewedByName)
	}
	return fmt.Errorf("%w: %s is not waiting for Accounts review. Nothing was saved.", ErrValidation, upperFirst(statusPhrase(req.Status)))
}

// upperFirst capitalises the first character of s. It decodes the first rune,
// so a phrase that opens with a multi-byte character is never cut in half;
// one without an upper case, such as ₹, is left as it is.
func upperFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 || r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// requireReviewerTx loads the request inside tx and checks the actor may
// review it now: they can see it, hold accounts_review:<action>, and neither
// raised nor approved it. A statutory request the actor raised is the
// exception, management having approved it, but only while no other
// Accounts Manager can review it (decision 14, OtherStatutoryReviewers).
//
// One who only approved it (ApproverOnlyReview) may review it while the
// separation-of-duties exception is on (SettingSelfReviewException), giving
// selfReason, which is cleaned (CleanLine) and must have at least 10 visible
// characters; exception is then the cleaned reason, else "". The person who
// raised a request is never let through this way.
//
// It returns the actor's permissions as read inside tx.
func requireReviewerTx(ctx context.Context, tx *sql.Tx, actor User, id int64, action, selfReason string) (req Request, ps PermissionSet, exception string, err error) {
	req, ps, err = requestVisibleTx(ctx, tx, actor.ID, id)
	if err != nil {
		return req, nil, "", err
	}
	if !ps.Can("accounts_review", action) {
		return req, nil, "", fmt.Errorf("%w: reviewing requests needs the Accounts review permission", ErrForbidden)
	}
	if req.Status != "accounts_review" {
		return req, nil, "", alreadyDecided(req)
	}
	if OwnReview(actor.ID, req) {
		if !ApproverOnlyReview(actor.ID, req) {
			return req, nil, "", ErrOwnReview
		}
		on, err := appSetting(ctx, tx, SettingSelfReviewException)
		if err != nil {
			return req, nil, "", err
		}
		if on != "1" {
			return req, nil, "", ErrOwnReview
		}
		if exception, err = cleanSelfReviewReason(selfReason); err != nil {
			return req, nil, "", err
		}
	}
	others, err := otherStatutoryReviewersQ(ctx, tx, actor.ID, req)
	if err != nil {
		return req, nil, "", err
	}
	if len(others) > 0 {
		return req, nil, "", OwnStatutoryReviewError{Others: others}
	}
	return req, ps, exception, nil
}

// ApproverOnlyReview reports whether OwnReview refuses uid only because they
// approved req (at any point, PastApprovers included), never because they
// raised it: the one case the separation-of-duties exception for Accounts
// review may let through.
func ApproverOnlyReview(uid int64, req Request) bool {
	return OwnReview(uid, req) && req.RequesterID != uid
}

// cleanSelfReviewReason cleans the reason for a review under the
// separation-of-duties exception and checks it: at least 10 visible
// characters (blank counts as missing) and within MaxReasonRunes.
func cleanSelfReviewReason(reason string) (string, error) {
	reason = CleanLine(reason)
	if visibleRunes(reason) < 10 {
		return "", fmt.Errorf("%w: %s", ErrValidation, MsgSelfReviewReason)
	}
	if err := checkLength("reason for reviewing a request you approved", reason, MaxReasonRunes); err != nil {
		return "", err
	}
	return reason, nil
}

// exceptionPhrase ends the history line of a review done under the
// separation-of-duties exception, with its reason, or is "" for any other.
func exceptionPhrase(reason string) string {
	if reason == "" {
		return ""
	}
	return ". Reviewed under the separation-of-duties exception by the person who approved it. Reason: " + reason
}

// MarkSelfReviewTold records that the administrators' notice about the
// separation-of-duties exception used on request id has been queued. It
// changes nothing once the request has left that review.
func (s *Store) MarkSelfReviewTold(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE payment_requests SET self_review_told=1 WHERE id=? AND self_review_by IS NOT NULL`, id)
	return err
}

// OwnReview reports whether uid may never review req because they approved
// it at any point, an approval moved on since included (PastApprovers, ruling
// R5-1), or raised it; a statutory request they raised is decided by
// OtherStatutoryReviewers instead (decision 14). ErrOwnReview is its refusal.
// PastApprovers is only known on a single-request read; on a list row the
// columns alone are asked.
func OwnReview(uid int64, req Request) bool {
	approver := req.ManagerID == uid || (req.ApprovedBy != nil && *req.ApprovedBy == uid) || slices.Contains(req.PastApprovers, uid)
	return approver || (req.RequesterID == uid && req.Type != "statutory")
}

// OwnStatutoryReviewError refuses an Accounts Manager's review of a statutory
// request they raised while another Accounts Manager can review it (decision
// 14). It is an ErrForbidden and names who reviews it instead.
type OwnStatutoryReviewError struct{ Others []string }

func (e OwnStatutoryReviewError) Error() string {
	return ErrForbidden.Error() + ": You raised this statutory request, so " + OthersPhrase(e.Others) + " reviews it. Nothing was saved."
}

// Is makes errors.Is(err, ErrForbidden) true for an OwnStatutoryReviewError.
func (e OwnStatutoryReviewError) Is(target error) bool { return target == ErrForbidden }

// OthersPhrase names the other reviewers: "Lakshmi Iyer", "Lakshmi Iyer or
// Arjun Rao", "Lakshmi Iyer, Arjun Rao or another Accounts Manager".
func OthersPhrase(names []string) string {
	switch len(names) {
	case 0:
		return "another Accounts Manager"
	case 1:
		return names[0]
	case 2:
		return names[0] + " or " + names[1]
	}
	return names[0] + ", " + names[1] + " or another Accounts Manager"
}

// otherStatutoryReviewersQ names the other Accounts Managers
// (accountsManagerSQL) who may review req when uid raised it and it is
// statutory: active, not uid, and not anyone who approved it at any point.
// For any other request, or one uid did not raise, it is nil: the rule is
// only about raising your own statutory payment and checking it.
func otherStatutoryReviewersQ(ctx context.Context, q querier, uid int64, req Request) ([]string, error) {
	if req.Type != "statutory" || req.RequesterID != uid {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT u.id, u.name FROM users u WHERE u.id<>? AND `+accountsManagerSQL+` ORDER BY u.name, u.id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		if !req.RaisedOrApprovedBy(id) {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}

// OtherStatutoryReviewers is otherStatutoryReviewersQ for the review screens:
// whom the review of req goes to instead of uid, or nil when uid may review
// it themselves. req must carry PastApprovers (Request loads them).
func (s *Store) OtherStatutoryReviewers(ctx context.Context, uid int64, req Request) ([]string, error) {
	return otherStatutoryReviewersQ(ctx, s.db, uid, req)
}

// errNoAssignGrant refuses an approval that would assign the request without
// reservation:assign, the grant for handing out payment work.
var errNoAssignGrant = fmt.Errorf("%w: assigning a request for payment needs the Reservations: assign permission", ErrForbidden)

// assigneeTx checks, inside tx, that the person request req is assigned to is
// active and may be given its payment (payerTx), and returns their name.
func assigneeTx(ctx context.Context, tx *sql.Tx, assigneeID int64, req Request) (string, error) {
	if assigneeID <= 0 {
		return "", fmt.Errorf("%w: Choose who will pay it.", ErrValidation)
	}
	var name string
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT name, active FROM users WHERE id=?`, assigneeID).Scan(&name, &active); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: Choose who will pay it.", ErrValidation)
		}
		return "", err
	}
	if active == 0 {
		return "", fmt.Errorf("%w: %s is deactivated. Choose someone else to pay it.", ErrValidation, name)
	}
	if err := payerTx(ctx, tx, assigneeID, name, req); err != nil {
		return "", err
	}
	return name, nil
}

// payerTx refuses, inside tx, to give the payment of req to the user
// payerID (named name) unless CanPayRequest allows it (rulings R2-2, R3-5).
func payerTx(ctx context.Context, tx *sql.Tx, payerID int64, name string, req Request) error {
	if req.RaisedOrApprovedBy(payerID) {
		return fmt.Errorf("%w: %s raised or approved this request. Choose someone else to pay it.", ErrValidation, name)
	}
	ps, err := effectivePermissionsQ(ctx, tx, payerID)
	if err != nil {
		return err
	}
	if !ps.Can("payment", "process") {
		return fmt.Errorf("%w: %s cannot record payments. Choose someone else to pay it.", ErrValidation, name)
	}
	if !CanPayRequest(ps, payerID, req) {
		return fmt.Errorf("%w: %s cannot see this request. Choose someone else to pay it.", ErrValidation, name)
	}
	if reversed, err := reversedOnRequestQ(ctx, tx, req.ID, payerID); err != nil {
		return err
	} else if reversed {
		return fmt.Errorf("%w: %s reversed a payment on this request, so someone else must pay it again. Choose someone else to pay it.", ErrValidation, name)
	}
	return nil
}

// saveDeductionsTx makes ds the deduction lines the request's next payment
// carries. Lines an earlier payment carried are that payment's and stay as
// they were (C14, ruling R1-10).
func saveDeductionsTx(ctx context.Context, tx *sql.Tx, requestID int64, ds []Deduction) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM request_deductions WHERE request_id=?`, requestID); err != nil {
		return err
	}
	for i, d := range ds {
		if _, err := tx.ExecContext(ctx, `INSERT INTO request_deductions(request_id,kind,section,rate,amount,note,sort_order) VALUES(?,?,?,?,?,?,?)`,
			requestID, d.Kind, d.Section, d.Rate, d.Amount, d.Note, i); err != nil {
			return classify(err)
		}
	}
	return nil
}

// decisionPhrase is the middle of an approval's history line: " with TDS
// ₹2,000.00 (194C) and assigned it to Lakshmi Iyer".
func decisionPhrase(actor User, assigneeID int64, assigneeName string, ds []Deduction) string {
	s := ""
	if len(ds) > 0 {
		s = " with " + deductionPhrase(ds)
	}
	if assigneeID == actor.ID {
		return s + " and assigned it to themselves"
	}
	return s + " and assigned it to " + assigneeName
}

// selfReviewPhrase ends the history line of a review by the person who
// raised the request (decision 14), so the request says so.
func selfReviewPhrase(actor User, req Request) string {
	if req.RequesterID != actor.ID {
		return ""
	}
	return ". Raised and reviewed by the same person: no other Accounts Manager could review it."
}

// AccountsApprove is the Accounts Manager approving a request in Accounts
// review for payment: it saves the deductions the next payment carries and
// assigns the request to one person, who then records the payment. authorized is the handler-resolved
// accounts_review:approve and reservation:assign grants together; both are
// checked again inside the transaction.
func (s *Store) AccountsApprove(ctx context.Context, actor User, id int64, d AccountsDecision, authorized bool) error {
	if !authorized {
		return fmt.Errorf("%w: approving for payment needs the Accounts review and Reservations: assign permissions", ErrForbidden)
	}
	if err := checkLength("note to the assignee", d.Note, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, ps, exception, err := requireReviewerTx(ctx, tx, actor, id, "approve", d.SelfReviewReason)
	if err != nil {
		return err
	}
	if !ps.Can("reservation", "assign") {
		return errNoAssignGrant
	}
	if before.OnHold {
		return fmt.Errorf("%w: This request is on hold. Release the hold before approving it for payment.", ErrValidation)
	}
	// Its only approval is a verbal one its giver disputed (b-L02): nothing
	// more is paid on it, so it is not handed to a payer.
	if before.DisputedNeedsReversal() {
		return fmt.Errorf("%w: %s", ErrValidation, MsgDisputedNeedsReversal(before, "approved for payment"))
	}
	// Approving for payment hands it to a payer, which is taking it for
	// processing: a retired head or project refuses that (decision 15).
	if err := refuseRetiredCharge(ctx, tx, id); err != nil {
		return err
	}
	if err := requireRevision(ctx, tx, before, d.Revision, "this request changed while you were reviewing it. Nothing was saved. Look at it again before approving"); err != nil {
		return err
	}
	assigneeName, err := assigneeTx(ctx, tx, d.AssigneeID, before)
	if err != nil {
		return err
	}
	// After an installment the deductions come off the unpaid balance (R1-10).
	ds, err := CleanDeductions(approvedOf(before)-before.PaidAmount, d.Deductions)
	if err != nil {
		return err
	}
	if err := saveDeductionsTx(ctx, tx, id, ds); err != nil {
		return err
	}
	note := strings.TrimSpace(d.Note)
	// The exception columns describe this review: set when it was used, and
	// told=0 until the administrators' notice is queued (MarkSelfReviewTold).
	var selfBy any
	if exception != "" {
		selfBy = actor.ID
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='processing', processing_by=?, processing_at=CURRENT_TIMESTAMP,
		assigned_by=?, assign_note=?, accounts_reviewed_by=?, accounts_reviewed_at=CURRENT_TIMESTAMP, on_hold=0,
		self_review_by=?, self_review_at=CASE WHEN ? IS NULL THEN NULL ELSE CURRENT_TIMESTAMP END, self_review_reason=?, self_review_told=0,
		updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status='accounts_review'`, d.AssigneeID, actor.ID, note, actor.ID, selfBy, selfBy, exception, id)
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
		Action: "accounts_approve", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " approved it for payment" + decisionPhrase(actor, d.AssigneeID, assigneeName, ds) + selfReviewPhrase(actor, before) + exceptionPhrase(exception),
		// The request's fields stay at the top level, as on every other
		// request audit row, so the history compares like with like and
		// shows no field changes; the deductions ride alongside.
		Before: before, After: struct {
			Request
			Deductions []Deduction
		}{after, ds}}); err != nil {
		return err
	}
	return tx.Commit()
}

// AccountsSendBack is the Accounts Manager sending a request in Accounts
// review back to its approver with a comment of at least 10 characters. It
// returns to 'pending' with the same approver and without its approval, and
// its deduction lines are dropped: whatever the approver changes, the next
// review starts again from the vendor suggestion. Once money has gone out it
// is refused, because a request with a payment cannot go back to awaiting
// approval; it is released or reassigned instead. authorized is the
// handler-resolved accounts_review:return grant.
//
// When the approver can no longer approve (approverSQL), the send-back is
// refused unless newApproverID names someone who can (ruling R3-13); it then
// goes to them. Nobody else is chosen while the approver still can, so
// newApproverID is then ignored.
func (s *Store) AccountsSendBack(ctx context.Context, actor User, id int64, comment, revision string, newApproverID int64, authorized bool) error {
	_, err := s.AccountsSendBackAs(ctx, actor, id, comment, revision, newApproverID, "", authorized)
	return err
}

// AccountsSendBackAs is AccountsSendBack with selfReason, the reason an
// actor who approved the request gives for reviewing it under the
// separation-of-duties exception (requireReviewerTx). exception reports
// whether the exception was used; its history line then carries the reason.
func (s *Store) AccountsSendBackAs(ctx context.Context, actor User, id int64, comment, revision string, newApproverID int64, selfReason string, authorized bool) (exception bool, err error) {
	err = s.accountsSendBack(ctx, actor, id, comment, revision, newApproverID, selfReason, authorized, &exception)
	return exception && err == nil, err
}

func (s *Store) accountsSendBack(ctx context.Context, actor User, id int64, comment, revision string, newApproverID int64, selfReason string, authorized bool, used *bool) error {
	if !authorized {
		return fmt.Errorf("%w: sending a request back needs the Accounts review permission", ErrForbidden)
	}
	comment = strings.TrimSpace(comment)
	if visibleRunes(comment) < 10 {
		return fmt.Errorf("%w: Write what needs fixing, in at least 10 characters.", ErrValidation)
	}
	if err := checkLength("comment", comment, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, _, exception, err := requireReviewerTx(ctx, tx, actor, id, "return", selfReason)
	if err != nil {
		return err
	}
	*used = exception != ""
	// A send-back clears the hold, so whoever may not lift it may not send it
	// back while it is held (ruling R5-1): a statutory request its Accounts
	// Manager raised, say.
	if before.OnHold && before.RaisedOrApprovedBy(actor.ID) {
		return ErrSendBackHeldOwn
	}
	// Disputed with money out (r2b-L02): the refusal names the one way out,
	// ahead of the stale-page check, since the dispute is what changed.
	if before.DisputedNeedsReversal() {
		return fmt.Errorf("%w: %s", ErrValidation, MsgDisputedNeedsReversal(before, "sent back"))
	}
	if err := requireRevision(ctx, tx, before, revision, "this request changed while you were reviewing it. Nothing was saved. Look at it again before sending it back"); err != nil {
		return err
	}
	if paid, err := deductionsLockedTx(ctx, tx, id); err != nil {
		return err
	} else if paid {
		return fmt.Errorf("%w: Money has already gone out on this request. Release or reassign it instead of sending it back.", ErrValidation)
	}
	approverID, err := sendBackApproverTx(ctx, tx, actor, before, newApproverID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM request_deductions WHERE request_id=?`, id); err != nil {
		return err
	}
	// The approver decides again, so a verbal approval of the old version no
	// longer stands (ruling R2-5), as on a return.
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET status='pending', manager_id=?, approved_amount=NULL, approved_by=NULL, approved_at=NULL,
		decision_reason=?, on_hold=0, hold_reason='', `+restartReminderSQL+clearVerbalApprovalSQL+`updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status='accounts_review' AND manager_id=?`, approverID, comment, id, before.ManagerID)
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
		Action: "accounts_return", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " sent it back to " + after.ManagerName + ": " + comment + exceptionPhrase(exception),
		Before:  before, After: after}); err != nil {
		return err
	}
	return tx.Commit()
}

// sendBackApproverTx is who a send-back of req goes to: its approver while
// they may still approve it, else newApproverID, who must be able to approve
// (requireApprover) and be neither the requester nor the actor, as on a
// reassignment.
func sendBackApproverTx(ctx context.Context, tx *sql.Tx, actor User, req Request, newApproverID int64) (int64, error) {
	_, eligible, err := approverStanding(ctx, tx, req.ManagerID)
	if err != nil || eligible {
		return req.ManagerID, err
	}
	if newApproverID <= 0 {
		return 0, fmt.Errorf("%w: %s can no longer approve requests. Choose who approves it now.", ErrValidation, req.ManagerName)
	}
	if newApproverID == req.RequesterID || newApproverID == actor.ID {
		return 0, fmt.Errorf("%w: Choose an approver other than the requester and yourself.", ErrValidation)
	}
	if err := requireApprover(ctx, tx, newApproverID); err != nil {
		return 0, err
	}
	return newApproverID, nil
}

// PayOnVerbalAndAssign is PayOnVerbalApproval for the Accounts Manager (C11,
// spec §7.4): in one step they take the urgent request on its verbal
// approval, save its deductions and assign it to d.AssigneeID.
func (s *Store) PayOnVerbalAndAssign(ctx context.Context, actor User, id int64, checked bool, v *VerbalApproval, d AccountsDecision, authorized bool) error {
	return s.payOnVerbal(ctx, actor, id, checked, v, d.Revision, &d, authorized)
}

// verbalDecisionTx applies an Accounts Manager's decision to a request just
// taken on a verbal approval: it checks the reviewer rights and the assignee,
// saves the deductions and moves the reservation to the assignee. It returns
// the history line's tail.
func verbalDecisionTx(ctx context.Context, tx *sql.Tx, actor User, req Request, ps PermissionSet, d AccountsDecision) (string, error) {
	if err := verbalPayRefusal(ps, true); err != nil {
		return "", err
	}
	if err := checkLength("note to the assignee", d.Note, MaxReasonRunes); err != nil {
		return "", err
	}
	name, err := assigneeTx(ctx, tx, d.AssigneeID, req)
	if err != nil {
		return "", err
	}
	ds, err := CleanDeductions(req.Amount, d.Deductions)
	if err != nil {
		return "", err
	}
	if err := saveDeductionsTx(ctx, tx, req.ID, ds); err != nil {
		return "", err
	}
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET processing_by=?, assigned_by=?, assign_note=?,
		accounts_reviewed_by=?, accounts_reviewed_at=CURRENT_TIMESTAMP WHERE id=? AND status='processing'`,
		d.AssigneeID, actor.ID, strings.TrimSpace(d.Note), actor.ID, req.ID)
	if err != nil {
		return "", classify(err)
	}
	if err := affectedOne(res); err != nil {
		return "", err
	}
	return decisionPhrase(actor, d.AssigneeID, name, ds), nil
}

// AccountsReviewOptions selects a page of the Accounts review list: the
// reader and their request data scope, an optional search (number,
// requester, approver, payee, project, head or title), and the page. A Limit
// of 0 reads every row.
type AccountsReviewOptions struct {
	ViewerID      int64
	Scope, Query  string
	Limit, Offset int
}

// AccountsReviewPage is one page of the Accounts review list with the
// figures for the whole filter, all taken in SQL: how many wait (Total, which
// AccountsReviewBadge equals without a search), what they leave to pay
// (Unpaid; PartPaid when some are partly paid), how many wait on a verbal
// approval, and the longest wait.
type AccountsReviewPage struct {
	Requests      []Request
	Total, Verbal int
	Unpaid        int64
	PartPaid      bool
	OldestNumber  string
	OldestAt      *time.Time
	Offset, Limit int
	Truncated     bool
	// Disputed are requests in review that wait for an administrator to
	// reverse a payment made on a disputed verbal approval
	// (waitsForReversalSQL, r2b-L02), within the reader's scope, at
	// most DisputedMax of them; DisputedTotal counts them all. They are not
	// in Total.
	Disputed      []Request
	DisputedTotal int
}

// DisputedMax caps the Accounts review page's list of disputed requests.
const DisputedMax = 20

// accountsReviewOrder is the Accounts review list's order: verbal ones first,
// then urgent ones, then the longest wait.
const accountsReviewOrder = ` ORDER BY (r.status='pending') DESC, r.urgent DESC, COALESCE(r.approved_at, r.submitted_at), r.id`

// AccountsReviewList lists what waits for the Accounts Manager (see
// accountsReviewWaitingSQL) within the reader's request scope, a page at a
// time, in accountsReviewOrder.
func (s *Store) AccountsReviewList(ctx context.Context, opts AccountsReviewOptions) (AccountsReviewPage, error) {
	out := AccountsReviewPage{Offset: max(opts.Offset, 0), Limit: max(opts.Limit, 0)}
	review, err := s.AccountsReviewEnabled(ctx)
	if err != nil {
		return out, err
	}
	scopeSQL, args := requestScopeSQL("r", opts.Scope, opts.ViewerID)
	from := ` FROM payment_requests r`
	where := ` WHERE ` + accountsReviewWaitingFor(review) + ` AND ` + scopeSQL
	if n := newLikeNeedle(opts.Query); n.text != "" {
		// Plain LIKE ignores ASCII case without calling lower() on every row
		// (R2-25). The payee and the project and head are matched as the
		// Accounts queue matches them: the payee's current name
		// (requestPayeeMatchSQL, r2b-L05) and every split line's project and
		// head (requestChargeMatchSQL, r2e-L03). Joiners are ignored when
		// matching (decision 7).
		where += ` AND (` + n.like("r.number") + `
 OR r.requester_id IN (SELECT id FROM users WHERE ` + n.like("name") + `)
 OR r.manager_id IN (SELECT id FROM users WHERE ` + n.like("name") + `)
 OR ` + requestPayeeMatchSQL("r", n) + `
 OR ` + requestChargeMatchSQL("r", n) + `
 OR ` + n.like("r.short_title") + `)`
		for range 11 {
			args = append(args, n.pattern)
		}
	}
	var partPaid int
	// The paid amount is read once per waiting request, the few rows the
	// filter leaves, as requestSelect reads it.
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(w.status='pending'),0),
 COALESCE(SUM(w.approved-w.paid),0), COALESCE(MAX(w.paid>0),0)
 FROM (SELECT r.status, COALESCE(r.approved_amount,r.amount) AS approved,
 (SELECT COALESCE(SUM(py.amount),0) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL) AS paid`+from+where+`) w`,
		args...).Scan(&out.Total, &out.Verbal, &out.Unpaid, &partPaid); err != nil {
		return out, err
	}
	out.PartPaid = partPaid == 1
	out.Offset = PageOffset(out.Offset, out.Total, out.Limit) // past the end: the last page (R5-7)
	// The wait runs from the approval, or from submission for a verbal one.
	var approvedAt, submittedAt sql.NullTime
	err = s.db.QueryRowContext(ctx, `SELECT r.number, r.approved_at, r.submitted_at`+from+where+
		` ORDER BY COALESCE(r.approved_at, r.submitted_at), r.id LIMIT 1`, args...).Scan(&out.OldestNumber, &approvedAt, &submittedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	switch {
	case approvedAt.Valid:
		out.OldestAt = &approvedAt.Time
	case submittedAt.Valid:
		out.OldestAt = &submittedAt.Time
	}
	limit := out.Limit
	if limit == 0 {
		limit = -1 // SQLite: no limit
	}
	rows, err := s.db.QueryContext(ctx, requestSelect+` WHERE r.id IN (SELECT r.id`+from+where+accountsReviewOrder+` LIMIT ? OFFSET ?)`+accountsReviewOrder,
		append(args, limit, out.Offset)...)
	if err != nil {
		return out, err
	}
	if out.Requests, err = collectRequests(rows); err != nil {
		return out, err
	}
	if err := withSplitHeadsQ(ctx, s.db, out.Requests); err != nil {
		return out, err
	}
	out.Truncated = out.Offset+len(out.Requests) < out.Total
	out.Disputed, out.DisputedTotal, err = s.DisputedReversals(ctx, opts.ViewerID, opts.Scope, DisputedMax)
	return out, err
}

// DisputedReversals lists the requests that wait for an administrator to
// reverse a payment made on a disputed verbal approval, whatever their status
// and whether Accounts review is on or off
// (waitsForReversalSQL, r2b-L02) within the reader's request scope,
// longest disputed first, at most limit of them, and counts them all. The
// Accounts review page and the Home area for whoever may reverse payments
// both read it, so the two always agree (N1).
func (s *Store) DisputedReversals(ctx context.Context, viewerID int64, scope string, limit int) ([]Request, int, error) {
	dscope, dargs := requestScopeSQL("r", scope, viewerID)
	dwhere := ` WHERE ` + waitsForReversalSQL + ` AND ` + dscope
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_requests r`+dwhere, dargs...).Scan(&total); err != nil || total == 0 {
		return nil, total, err
	}
	drows, err := s.db.QueryContext(ctx, requestSelect+dwhere+` ORDER BY r.verbal_disputed_at, r.id LIMIT ?`, append(dargs, limit)...)
	if err != nil {
		return nil, total, err
	}
	list, err := collectRequests(drows)
	return list, total, err
}

// AssigneeCandidates lists the active people who may record payments, each
// with the requests they hold in processing now (Open) and how many of those
// are stale by the configured rule (Stale, StaleBefore). Fewest open first,
// then by name.
func (s *Store) AssigneeCandidates(ctx context.Context) ([]AssigneeLoad, error) {
	th, err := s.ReminderThresholds(ctx)
	if err != nil {
		return nil, err
	}
	cutoff := th.StaleBefore(time.Now()).Format("2006-01-02 15:04:05")
	rows, err := s.db.QueryContext(ctx, `SELECT u.id,
		(SELECT COUNT(*) FROM payment_requests r WHERE r.status='processing' AND r.processing_by=u.id),
		(SELECT COUNT(*) FROM payment_requests r WHERE r.status='processing' AND r.processing_by=u.id AND r.processing_at IS NOT NULL AND r.processing_at<=?)
		FROM users u WHERE u.active=1 AND EXISTS(SELECT 1 FROM user_roles ur JOIN role_permissions rp ON rp.role_id=ur.role_id
			WHERE ur.user_id=u.id AND rp.resource='payment' AND rp.action='process')`, cutoff)
	if err != nil {
		return nil, err
	}
	type load struct {
		id          int64
		open, stale int
	}
	var loads []load
	for rows.Next() {
		var l load
		if err := rows.Scan(&l.id, &l.open, &l.stale); err != nil {
			rows.Close()
			return nil, err
		}
		loads = append(loads, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]AssigneeLoad, 0, len(loads))
	for _, l := range loads {
		u, err := s.UserByID(ctx, l.id)
		if err != nil {
			return nil, err
		}
		out = append(out, AssigneeLoad{User: u, Open: l.open, Stale: l.stale})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Open != out[j].Open {
			return out[i].Open < out[j].Open
		}
		return out[i].User.Name < out[j].User.Name
	})
	return out, nil
}

// RequestDeductionsFor reads the deduction lines of every request in ids in
// one query, each request's lines in their saved order. A request with no
// lines is absent from the map.
func (s *Store) RequestDeductionsFor(ctx context.Context, ids []int64) (map[int64][]Deduction, error) {
	out := map[int64][]Deduction{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT request_id,kind,section,rate,note,amount FROM request_deductions
		WHERE request_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`) ORDER BY request_id,sort_order,id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var d Deduction
		if err := rows.Scan(&id, &d.Kind, &d.Section, &d.Rate, &d.Note, &d.Amount); err != nil {
			return nil, err
		}
		out[id] = append(out[id], d)
	}
	return out, rows.Err()
}

// approvedOf is the amount a request may be paid: the approved amount, or
// the amount asked for when none was recorded.
func approvedOf(r Request) int64 {
	if r.ApprovedAmount != nil {
		return *r.ApprovedAmount
	}
	return r.Amount
}

// AssignedToTransfer is the "to transfer" total on the Assigned to me tab:
// over every request viewerID holds for payment that their request scope
// reaches (the set Counts.ReservedByMe counts), the approved amount less the
// payments already made and the deduction lines the next payment carries. It
// is summed in SQL over the whole set, never from the rows one page shows.
func (s *Store) AssignedToTransfer(ctx context.Context, scope string, viewerID int64) (int64, error) {
	inScope, args := requestScopeSQL("r", scope, viewerID)
	var total int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(COALESCE(r.approved_amount,r.amount)
		- (SELECT COALESCE(SUM(py.amount),0) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL)
		- (SELECT COALESCE(SUM(d.amount),0) FROM request_deductions d WHERE d.request_id=r.id)),0)
		FROM payment_requests r WHERE `+mineToPaySQL+` AND `+inScope,
		append([]any{viewerID}, args...)...).Scan(&total)
	return total, err
}
