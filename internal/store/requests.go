// requests.go holds the core of a payment request: numbering, reading a request
// row, raising a new request, editing it (with the optional resubmit and
// document upload in one transaction), comments and attachments.
//
// Related files: request_validation.go checks the form, request_transitions.go
// moves a request between statuses, request_list.go answers list and count
// queries, and request_thread.go builds the history shown on the request page.
// Every write runs in one write transaction and records an audit row.
package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"fervidbudget/internal/money"
)

// settingInTx reads a runtime setting on the caller's transaction, falling back
// to def when the key is absent. Numbering must see the format that is in force
// at the instant the number is reserved, so it reads inside the same tx.
func settingInTx(tx *sql.Tx, key, def string) (string, error) {
	var v string
	err := tx.QueryRow(`SELECT value FROM app_settings WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && strings.TrimSpace(v) == "") {
		return def, nil
	}
	return v, err
}

// requestNumberYear resolves the year segment of a request number from the
// number_year_mode setting (see yearSegment).
func requestNumberYear(tx *sql.Tx, now time.Time) (string, error) {
	mode, err := settingInTx(tx, "number_year_mode", "calendar")
	if err != nil {
		return "", err
	}
	return yearSegment(mode, now), nil
}

// yearSegment is the year segment for a number_year_mode at now: "calendar"
// (2026), "financial" (2025-26, April start) or "none" (empty segment). An
// unknown mode means calendar.
func yearSegment(mode string, now time.Time) string {
	switch mode {
	case "none":
		return ""
	case "financial":
		start := now.Year()
		if now.Month() < time.April {
			start--
		}
		return fmt.Sprintf("%d-%02d", start, (start+1)%100)
	default:
		return now.Format("2006")
	}
}

// requestNumberFormat is the configured shape of a request number: the
// prefix, then the year segment if there is one, then the running number
// zero-padded to width digits, joined by hyphens.
type requestNumberFormat struct {
	prefix string
	width  int
}

// numberFormat reads the number_prefix and number_width settings the way
// numbering uses them: a blank prefix means "PR", and a width that is not a
// whole number from 1 to 12 means 6.
func numberFormat(prefix, widthText string) requestNumberFormat {
	if strings.TrimSpace(prefix) == "" {
		prefix = "PR"
	}
	width, err := strconv.Atoi(strings.TrimSpace(widthText))
	if err != nil || width < 1 || width > 12 {
		width = 6
	}
	return requestNumberFormat{prefix: prefix, width: width}
}

// stem is everything before the running number: "PR-2026-", or "PR-" with no
// year segment.
func (f requestNumberFormat) stem(year string) string {
	if year == "" {
		return f.prefix + "-"
	}
	return f.prefix + "-" + year + "-"
}

// number is the request number with running number n.
func (f requestNumberFormat) number(year string, n int64) string {
	return fmt.Sprintf("%s%0*d", f.stem(year), f.width, n)
}

// NextRequestNumber reserves the next monotonic request number for a year
// inside the caller's transaction and returns it as <prefix>-<year>-NNNNNN.
// A number that is already taken (a format change can make an earlier
// format's numbers again) is skipped, so it is never handed out twice (R2-6).
func NextRequestNumber(tx *sql.Tx, year string) (string, error) {
	prefix, err := settingInTx(tx, "number_prefix", "PR")
	if err != nil {
		return "", err
	}
	widthText, err := settingInTx(tx, "number_width", "6")
	if err != nil {
		return "", err
	}
	f := numberFormat(prefix, widthText)
	if _, err := tx.Exec(`INSERT INTO request_number_seq(year,last) VALUES(?,0) ON CONFLICT(year) DO NOTHING`, year); err != nil {
		return "", err
	}
	// The loop ends: each pass moves the sequence up by one, and only a
	// finite number of issued numbers can be taken, so it passes them all
	// and stops at the first free one. The sequence keeps every skipped
	// number, so the skip happens once, not on every request.
	for {
		var last int64
		if err := tx.QueryRow(`UPDATE request_number_seq SET last=last+1 WHERE year=? RETURNING last`, year).Scan(&last); err != nil {
			return "", err
		}
		number := f.number(year, last)
		var taken bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM payment_requests WHERE number=?)`, number).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return number, nil
		}
	}
}

// holdAnsweredSQL is true when the requester of r has commented on it or added
// a document since Accounts last put it on hold (Request.HoldAnswered). Both
// write an audit row, so the audit ids order them against the hold.
const holdAnsweredSQL = `EXISTS (SELECT 1 FROM audit_log ha WHERE ha.entity_type='payment_request' AND ha.entity_id=r.id
 AND ha.action IN ('comment','attach') AND ha.actor_id=r.requester_id
 AND ha.id > (SELECT COALESCE(MAX(hh.id),0) FROM audit_log hh WHERE hh.entity_type='payment_request' AND hh.entity_id=r.id AND hh.action='hold'))`

// requestSelect reads one full Request, with the names of its project, head,
// vendor and people joined in, the total paid so far (voided payments
// excluded) and, for a request on hold, whether its requester has answered.
// Callers append a WHERE clause; scanRequest reads each row.
const requestSelect = `SELECT r.id,r.number,r.status,r.treatment,r.type,r.recoverable_category,r.recoverable_category_id,
 r.project_id,COALESCE(p.name,''),r.head_id,COALESCE(h.name,''),
 r.vendor_id,` + requestPayeeSQL + `,COALESCE(v.gstin,''),COALESCE(v.status='inactive',0),r.vendor_payee,r.short_title,
 r.amount,r.purpose,COALESCE(r.needed_by,''),
 r.invoice_no,COALESCE(r.invoice_date,''),COALESCE(r.expense_date,''),r.advance_reason,
 r.counterparty,COALESCE(r.expected_return_date,''),r.repayment_notes,
 r.urgent,r.urgency_reason,r.attachment_exception_reason,
 r.requester_id,COALESCE(ru.name,''),ru.active=0,r.manager_id,COALESCE(mu.name,''),mu.active=0,
 r.approved_amount,r.approved_by,COALESCE(au.name,''),r.approved_at,
 r.decision_reason,r.cancel_reason,r.pre_cancel_status,r.on_hold,r.hold_reason,r.processing_by,COALESCE(pu.name,''),r.processing_at,r.concern_open,
 r.verbal_how,COALESCE(r.verbal_on,''),r.verbal_note,r.verbal_recorded_by,COALESCE(vru.name,''),
 r.verbal_checked_by,COALESCE(vcu.name,''),r.paid_on_verbal,r.approval_recorded_at,
 r.verbal_approver_id,COALESCE(vau.name,''),COALESCE(vau.active=0,mu.active=0),r.verbal_disputed_at,r.verbal_dispute_note,
 r.verbal_bar_at,COALESCE(vbu.name,''),r.verbal_bar_note,r.verbal_lapsed_at,r.verbal_lapse_reason,EXISTS(SELECT 1 FROM app_settings us WHERE us.key='urgency_mode' AND us.value='disabled'),
 CASE WHEN r.paid_on_verbal=1 THEN EXISTS(SELECT 1 FROM payments pv WHERE pv.request_id=r.id AND pv.voided_at IS NOT NULL)
  AND NOT EXISTS(SELECT 1 FROM payments pl WHERE pl.request_id=r.id AND pl.voided_at IS NULL) ELSE 0 END,
 r.accounts_reviewed_by,COALESCE(aru.name,''),COALESCE(r.accounts_reviewed_at,''),r.assigned_by,COALESCE(asu.name,''),r.assign_note,
 r.self_review_by,COALESCE(sru.name,''),r.self_review_at,r.self_review_reason,r.self_review_told,
 r.statutory_category,r.statutory_period,r.challan_ref,r.penalty_amount,
 r.reminder_last_sent,r.submitted_at,r.created_at,r.updated_at,
 (SELECT COALESCE(SUM(py.amount),0) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL),
 CASE WHEN r.on_hold=1 THEN ` + holdAnsweredSQL + ` ELSE 0 END,
 ` + retiredChargeSQL + `,
 CASE WHEN ` + strandedApproverSQL + ` THEN 1 ELSE 0 END,
 CASE WHEN ` + strandedHolderSQL + ` THEN 1 ELSE 0 END,
 CASE WHEN ` + holderInactiveSQL + ` THEN 1 ELSE 0 END,
 CASE WHEN ` + strandedRequesterSQL + ` THEN 1 ELSE 0 END,
 CASE WHEN ` + verbalGiverCannotActSQL + ` THEN 1 ELSE 0 END
FROM payment_requests r
LEFT JOIN projects p ON p.id=r.project_id
LEFT JOIN heads h ON h.id=r.head_id
LEFT JOIN vendors v ON v.id=r.vendor_id
JOIN users ru ON ru.id=r.requester_id
JOIN users mu ON mu.id=r.manager_id
LEFT JOIN users au ON au.id=r.approved_by
LEFT JOIN users pu ON pu.id=r.processing_by
LEFT JOIN users vru ON vru.id=r.verbal_recorded_by
LEFT JOIN users vcu ON vcu.id=r.verbal_checked_by
LEFT JOIN users vau ON vau.id=r.verbal_approver_id
LEFT JOIN users vbu ON vbu.id=r.verbal_bar_by
LEFT JOIN users aru ON aru.id=r.accounts_reviewed_by
LEFT JOIN users asu ON asu.id=r.assigned_by
LEFT JOIN users sru ON sru.id=r.self_review_by`

// scanRequest reads one requestSelect row into a Request. Nullable columns
// become nil pointers, and a missing row becomes ErrNotFound.
func scanRequest(sc rowScanner) (Request, error) {
	var r Request
	var catID, projID, headID, vendorID, approvedAmt, approvedBy, processingBy, verbalRecordedBy, verbalCheckedBy, verbalApprover, reviewedBy, assignedBy, selfReviewBy sql.NullInt64
	var approvedAt, reminder, submitted, processingAt, approvalRecordedAt, verbalDisputedAt, verbalBarAt, verbalLapsedAt, selfReviewAt sql.NullTime
	var urgent, onHold, holdAnswered, chargesRetired, concernOpen, paidOnVerbal, requesterInactive, managerInactive, vendorInactive, verbalApproverInactive, verbalReversed, urgencyOff, approverCannotAct, holderInactive, holderAccountInactive, requesterCannotAct, verbalGiverCannotAct, selfReviewTold int
	err := sc.Scan(&r.ID, &r.Number, &r.Status, &r.Treatment, &r.Type, &r.RecoverableCategory, &catID,
		&projID, &r.Project, &headID, &r.Head,
		&vendorID, &r.Vendor, &r.VendorGSTIN, &vendorInactive, &r.VendorPayee, &r.ShortTitle,
		&r.Amount, &r.Purpose, &r.NeededBy,
		&r.InvoiceNo, &r.InvoiceDate, &r.ExpenseDate, &r.AdvanceReason,
		&r.Counterparty, &r.ExpectedReturnDate, &r.RepaymentNotes,
		&urgent, &r.UrgencyReason, &r.AttachmentExceptionReason,
		&r.RequesterID, &r.RequesterName, &requesterInactive, &r.ManagerID, &r.ManagerName, &managerInactive,
		&approvedAmt, &approvedBy, &r.ApprovedByName, &approvedAt,
		&r.DecisionReason, &r.CancelReason, &r.PreCancelStatus, &onHold, &r.HoldReason, &processingBy, &r.ProcessingByName, &processingAt, &concernOpen,
		&r.VerbalHow, &r.VerbalOn, &r.VerbalNote, &verbalRecordedBy, &r.VerbalRecordedByName,
		&verbalCheckedBy, &r.VerbalCheckedByName, &paidOnVerbal, &approvalRecordedAt,
		&verbalApprover, &r.VerbalApproverName, &verbalApproverInactive, &verbalDisputedAt, &r.VerbalDisputeNote,
		&verbalBarAt, &r.VerbalBarByName, &r.VerbalBarNote, &verbalLapsedAt, &r.VerbalLapseReason, &urgencyOff, &verbalReversed,
		&reviewedBy, &r.AccountsReviewedByName, &r.AccountsReviewedAt, &assignedBy, &r.AssignedByName, &r.AssignNote,
		&selfReviewBy, &r.SelfReviewByName, &selfReviewAt, &r.SelfReviewReason, &selfReviewTold,
		&r.StatutoryCategory, &r.StatutoryPeriod, &r.ChallanRef, &r.PenaltyAmount,
		&reminder, &submitted, &r.CreatedAt, &r.UpdatedAt, &r.PaidAmount, &holdAnswered, &chargesRetired, &approverCannotAct, &holderInactive, &holderAccountInactive, &requesterCannotAct, &verbalGiverCannotAct)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.Urgent = urgent == 1
	r.RequesterInactive = requesterInactive == 1
	r.ManagerInactive = managerInactive == 1
	r.ApproverCannotAct = approverCannotAct == 1
	r.HolderCannotAct = holderInactive == 1
	r.RequesterCannotAct = requesterCannotAct == 1
	r.VerbalGiverCannotAct = verbalGiverCannotAct == 1
	r.HolderAccountInactive = holderAccountInactive == 1
	r.VendorInactive = vendorInactive == 1
	r.OnHold = onHold == 1
	r.HoldAnswered = holdAnswered == 1
	r.ChargesRetired = chargesRetired == 1
	r.ConcernOpen = concernOpen == 1
	r.PaidOnVerbal = paidOnVerbal == 1
	r.VerbalApproverInactive = verbalApproverInactive == 1
	r.VerbalPaymentReversed = verbalReversed == 1
	r.UrgencyOff = urgencyOff == 1
	r.SelfReviewTold = selfReviewTold == 1
	for _, p := range []struct {
		src sql.NullInt64
		dst **int64
	}{{catID, &r.RecoverableCategoryID}, {projID, &r.ProjectID}, {headID, &r.HeadID},
		{vendorID, &r.VendorID}, {approvedAmt, &r.ApprovedAmount}, {approvedBy, &r.ApprovedBy},
		{processingBy, &r.ProcessingBy}, {verbalRecordedBy, &r.VerbalRecordedBy}, {verbalCheckedBy, &r.VerbalCheckedBy}, {verbalApprover, &r.VerbalApproverID},
		{reviewedBy, &r.AccountsReviewedBy}, {assignedBy, &r.AssignedBy}, {selfReviewBy, &r.SelfReviewBy}} {
		if p.src.Valid {
			v := p.src.Int64
			*p.dst = &v
		}
	}
	for _, p := range []struct {
		src sql.NullTime
		dst **time.Time
	}{{approvedAt, &r.ApprovedAt}, {processingAt, &r.ProcessingAt},
		{reminder, &r.ReminderLastSent}, {submitted, &r.SubmittedAt}, {approvalRecordedAt, &r.ApprovalRecordedAt},
		{verbalDisputedAt, &r.VerbalDisputedAt}, {verbalBarAt, &r.VerbalBarAt}, {verbalLapsedAt, &r.VerbalLapsedAt}, {selfReviewAt, &r.SelfReviewAt}} {
		if p.src.Valid {
			v := p.src.Time
			*p.dst = &v
		}
	}
	return r, nil
}

// Request loads one request by id, or ErrNotFound. It does not check who may
// see it; callers apply the request scope.
func (s *Store) Request(ctx context.Context, id int64) (Request, error) {
	r, err := oneRequestQ(ctx, s.db, id)
	if err == nil && r.Status == "completed_partial" {
		r.WrittenOffBy, r.WrittenOffHow, err = writtenOffByQ(ctx, s.db, id)
	}
	return r, err
}

// requestInTx loads one request inside tx, so the checks that follow see the
// row as it is under the transaction's write lock.
func requestInTx(ctx context.Context, tx *sql.Tx, id int64) (Request, error) {
	return oneRequestQ(ctx, tx, id)
}

// oneRequestQ reads request id through q with everyone who ever approved it
// (PastApprovers), for the checks that keep them away from its money.
func oneRequestQ(ctx context.Context, q querier, id int64) (Request, error) {
	r, err := scanRequest(q.QueryRowContext(ctx, requestSelect+` WHERE r.id=?`, id))
	if err != nil {
		return r, err
	}
	one := []Request{r}
	err = withPastApproversQ(ctx, q, one)
	return one[0], err
}

// RequestAttachments lists the documents stored against a request, oldest first.
func (s *Store) RequestAttachments(ctx context.Context, requestID int64) ([]RequestAttachment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,request_id,original_name,stored_path,COALESCE(mime_type,''),size_bytes,uploaded_by,created_at FROM request_attachments WHERE request_id=? ORDER BY created_at, id`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RequestAttachment
	for rows.Next() {
		var a RequestAttachment
		if err := rows.Scan(&a.ID, &a.RequestID, &a.OriginalName, &a.StoredPath, &a.MimeType, &a.SizeBytes, &a.UploadedBy, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// nullableID stores a missing (zero or negative) id as SQL NULL.
func nullableID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

// nullableText stores blank text as SQL NULL.
func nullableText(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// CreateRequest raises a new request, which is submitted ('pending') from the
// start: there are no drafts. The row, its number and any documents staged on
// the form are written in one transaction, and the new id is returned.
func (s *Store) CreateRequest(ctx context.Context, actor User, in RequestInput) (int64, error) {
	in, categoryID, err := prepareRequestInput(ctx, s.db, actor, in, false)
	if err != nil {
		return 0, err
	}
	if in.SubmissionKey != "" && !ValidSubmissionKey(in.SubmissionKey) {
		return 0, fmt.Errorf("%w: this form has expired; check it and submit it again", ErrValidation)
	}
	required, err := s.attachmentsRequired(ctx)
	if err != nil {
		return 0, err
	}
	if err := validateAttachmentPolicy(required, len(in.Attachments), in.AttachmentExceptionReason); err != nil {
		return 0, err
	}
	// A reason for having no document was given for a request without one
	// (DAT-02), so it is not stored beside a document.
	if len(in.Attachments) > 0 {
		in.AttachmentExceptionReason = ""
	}
	for _, att := range in.Attachments {
		if err := validateAttachment(att); err != nil {
			return 0, err
		}
	}
	// The numbering settings are read inside this write transaction, so two
	// submits in flight at once take their numbers one after the other.
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// The lookup runs under the write lock, so of two presses in flight the
	// second always sees the first.
	if _, err := requestBySubmission(ctx, tx, actor.ID, in.SubmissionKey); err == nil {
		return 0, ErrAlreadySubmitted
	} else if !errors.Is(err, ErrNotFound) {
		return 0, err
	}
	if err := requireApproverChoice(ctx, tx, actor.ID, in.ManagerID, 0); err != nil {
		return 0, err
	}
	if err := requireDuplicateReasonTx(ctx, tx, in, 0); err != nil {
		return 0, err
	}
	if err := checkStatutoryTx(ctx, tx, &in, 0); err != nil {
		return 0, err
	}
	if err := refuseRecentRepeatTx(ctx, tx, actor.ID, in); err != nil {
		return 0, err
	}
	if err := s.requireRequestCreateRate(ctx, tx, actor.ID); err != nil {
		return 0, err
	}
	year, err := localRequestNumberYear(tx, time.Now())
	if err != nil {
		return 0, err
	}
	number, err := NextRequestNumber(tx, year)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO payment_requests
 (number,status,treatment,type,recoverable_category,recoverable_category_id,project_id,head_id,
  vendor_id,vendor_payee,short_title,amount,purpose,needed_by,invoice_no,invoice_date,expense_date,
  advance_reason,counterparty,expected_return_date,repayment_notes,urgent,urgency_reason,
  attachment_exception_reason,requester_id,manager_id,submitted_at,
  statutory_category,statutory_period,challan_ref,penalty_amount,duplicate_override_reason,submission_key,invoice_key)
 VALUES(?,'pending',?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP,?,?,?,?,?,?,?)`,
		number, in.Treatment, in.Type, in.RecoverableCategory, categoryID,
		nullableID(in.ProjectID), nullableID(in.HeadID),
		nullableID(in.VendorID), in.VendorPayee, strings.TrimSpace(in.ShortTitle),
		in.Amount, in.Purpose, nullableText(in.NeededBy), in.InvoiceNo,
		nullableText(in.InvoiceDate), nullableText(in.ExpenseDate), in.AdvanceReason,
		in.Counterparty, nullableText(in.ExpectedReturnDate), in.RepaymentNotes,
		boolInt(in.Urgent), in.UrgencyReason, in.AttachmentExceptionReason,
		actor.ID, in.ManagerID,
		in.StatutoryCategory, in.StatutoryPeriod, strings.TrimSpace(in.ChallanRef), in.PenaltyAmount,
		strings.TrimSpace(in.DuplicateReason), nullableText(in.SubmissionKey), InvoiceKey(in.InvoiceNo))
	if err != nil {
		return 0, classify(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := replaceRequestSplitsTx(ctx, tx, id, in.Splits); err != nil {
		return 0, err
	}
	for _, att := range in.Attachments {
		if _, err := tx.ExecContext(ctx, `INSERT INTO request_attachments(request_id,original_name,stored_path,mime_type,size_bytes,uploaded_by) VALUES(?,?,?,?,?,?)`,
			id, att.OriginalName, att.StoredPath, att.MimeType, att.SizeBytes, actor.ID); err != nil {
			return 0, classify(err)
		}
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "submit", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " submitted request " + number + " for " + money.FormatPaise(in.Amount) + duplicateNote(in),
		After:   map[string]any{"number": number, "type": in.Type, "amount": in.Amount, "manager_id": in.ManagerID, "duplicate_override_reason": strings.TrimSpace(in.DuplicateReason)}}); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// ListApprovers returns the users who may approve a request (approverSQL),
// never including excludeUserID. The request form's approver control is built
// from exactly this list, so a requester's own name is never selectable.
func (s *Store) ListApprovers(ctx context.Context, excludeUserID int64) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id,u.email,u.name,u.password_hash,u.role,u.active,u.created_at,u.updated_at,u.default_approver_id,u.session_version
 FROM users u
 WHERE `+approverSQL+` AND u.id<>?
 ORDER BY u.name`, excludeUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// editableStatuses are the statuses in which the requester may still correct a
// request: while it is pending, or after the approver returned it.
var editableStatuses = map[string]bool{"returned": true, "pending": true}

// UpdateRequest saves the requester's corrections to a pending or returned
// request, validated exactly as a new request is.
func (s *Store) UpdateRequest(ctx context.Context, actor User, id int64, in RequestInput) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	in, categoryID, err := prepareEditInputTx(ctx, tx, actor, id, in)
	if err != nil {
		return err
	}
	if err := s.updateRequestTx(ctx, tx, actor, id, in, categoryID); err != nil {
		return err
	}
	if err := requirePendingAttachmentPolicyTx(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

// RequestEdit is everything one press of the correction form does: the edited
// fields, an optional document that arrived with them, and whether the press was
// "Save corrections" or "Save and resubmit".
type RequestEdit struct {
	Revision   string // optional for trusted store callers; required by the HTTP correction form
	Input      RequestInput
	Attachment *AttachmentInput // nil when the form carried no file
	Resubmit   bool
}

// RequestEditRevision fingerprints a request as a screen showed it, so a later
// form post can be refused if the request changed in between. The fingerprint
// is a hash of the row's decision fields plus the id of the request's newest
// audit row that records a decision; the audit id catches a change and revert
// inside the same second, which the row hash alone would miss.
//
// Talk about a request is not a change to it (ruling R2-17): a comment, a
// reminder, or the reply that closes a concern leaves the revision as it was,
// so nobody's open form is refused because someone else commented.
func (s *Store) RequestEditRevision(ctx context.Context, req Request) (string, error) {
	return requestEditRevision(ctx, s.db, req)
}

// talkAuditSQL picks the audit actions that record talk about a request
// rather than a change to it. Every other action, including any added later,
// moves the revision.
const talkAuditSQL = `action IN ('comment','remind','remind_undelivered')`

// requestEditRevision computes RequestEditRevision through q (the database or
// a transaction).
func requestEditRevision(ctx context.Context, q rowQuerier, req Request) (string, error) {
	var generation int64
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND NOT `+talkAuditSQL, req.ID).Scan(&generation); err != nil {
		return "", err
	}
	// The fields that only record talk or bookkeeping are left out: the last
	// edit time and the reminder stamp, the concern flag a reply clears, and
	// whether the requester has answered a hold.
	decision := req
	decision.UpdatedAt, decision.ReminderLastSent, decision.ConcernOpen, decision.HoldAnswered = time.Time{}, nil, false, false
	snapshot, err := json.Marshal(decision)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x-%d", sha256.Sum256(snapshot), generation), nil
}

// StaleRevisionError is requireRevision's refusal: the form was drawn from an
// older version of the request. It is an ErrValidation whose message says
// what was not saved; screens redraw the form at the current revision with
// what changed (RequestChangesSince).
type StaleRevisionError struct{ Msg string }

func (e StaleRevisionError) Error() string { return ErrValidation.Error() + ": " + e.Msg }

func (e StaleRevisionError) Unwrap() error { return ErrValidation }

// requireRevision refuses, with msg, a form whose revision no longer matches
// req as it is inside tx. A blank revision never matches.
func requireRevision(ctx context.Context, tx *sql.Tx, req Request, revision, msg string) error {
	current, err := requestEditRevision(ctx, tx, req)
	if err != nil {
		return err
	}
	if revision != current {
		return StaleRevisionError{Msg: msg}
	}
	return nil
}

// maxChangesShown caps the entries RequestChangesSince returns; a form that
// stale has missed more than anyone will read on a refusal. maxChangesRead
// caps the audit rows it reads for the changed fields.
const (
	maxChangesShown = 10
	maxChangesRead  = 200
)

// RequestChanges is what was done to a request after a screen showed it:
// Entries, oldest first and at most maxChangesShown, one per audit row with
// the fields an edit changed; and Fields, the Request field names (as the
// audit rows' JSON stores them, such as "ManagerID") that any of them changed,
// and "Splits" after any edit, whose project lines the JSON does not hold.
type RequestChanges struct {
	Entries []ThreadEntry
	Fields  map[string]bool
}

// RequestChangesSince reads what was done to a request after a screen showed
// it at revision: the audit rows that moved the revision. A revision this app
// did not write (blank, or without its audit id) names nothing; the refusal
// itself still says the request changed.
func (s *Store) RequestChangesSince(ctx context.Context, id int64, revision string) (RequestChanges, error) {
	out := RequestChanges{Fields: map[string]bool{}}
	_, after, found := strings.Cut(revision, "-")
	if !found {
		return out, nil
	}
	generation, err := strconv.ParseInt(after, 10, 64)
	if err != nil {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT action,COALESCE(summary,''),COALESCE(before_json,''),COALESCE(after_json,''),COALESCE(actor_name,''),created_at
 FROM audit_log WHERE entity_type='payment_request' AND entity_id=? AND id>? AND NOT `+talkAuditSQL+` ORDER BY id LIMIT ?`, id, generation, maxChangesRead)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var e ThreadEntry
		var action, before, afterJSON string
		if err := rows.Scan(&action, &e.Title, &before, &afterJSON, &e.ActorName, &e.CreatedAt); err != nil {
			return out, err
		}
		// A statutory request's project lines live in their own table, so
		// the row's JSON cannot show them: any edit may have changed them.
		if action == "update" {
			out.Fields["Splits"] = true
		}
		for _, f := range changedAuditFields(before, afterJSON) {
			out.Fields[f] = true
		}
		if len(out.Entries) < maxChangesShown {
			e.Kind, e.Changes = "event", diffRequestAudit(before, afterJSON)
			out.Entries = append(out.Entries, e)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	for i := range out.Entries {
		if out.Entries[i].Changes, err = s.nameUsersInChanges(ctx, out.Entries[i].Changes); err != nil {
			return out, err
		}
	}
	return out, nil
}

// changedAuditFields lists the keys whose values differ between one audit
// row's before and after JSON objects; none when either is not an object.
func changedAuditFields(beforeJSON, afterJSON string) []string {
	var before, after map[string]json.RawMessage
	if json.Unmarshal([]byte(beforeJSON), &before) != nil || json.Unmarshal([]byte(afterJSON), &after) != nil {
		return nil
	}
	var out []string
	for k, now := range after {
		if !bytes.Equal(before[k], now) {
			out = append(out, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}

// EditRequest applies one press of the correction form (edit, optional
// document, optional resubmit) as a single transaction, so either all of it
// and its audit rows are saved or none is. A resubmit that fails its checks
// therefore leaves no half-saved edit behind.
//
// The document is inserted before the resubmit is checked, because the
// attachment policy counts the request's documents: a request whose only
// document is the one being uploaded must pass.
func (s *Store) EditRequest(ctx context.Context, actor User, id int64, e RequestEdit) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	in, categoryID, err := prepareEditInputTx(ctx, tx, actor, id, e.Input)
	if err != nil {
		return err
	}
	if e.Attachment != nil {
		if err := validateAttachment(*e.Attachment); err != nil {
			return err
		}
	}
	if e.Revision != "" {
		current, err := requestInTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireRevision(ctx, tx, current, e.Revision, "this request changed since you opened it. Your corrections have not been saved. Open the latest request and review its changes before editing again"); err != nil {
			return err
		}
	}
	if err := s.updateRequestTx(ctx, tx, actor, id, in, categoryID); err != nil {
		return err
	}
	if e.Attachment != nil {
		if _, err := addRequestAttachmentTx(ctx, tx, actor, id, *e.Attachment); err != nil {
			return err
		}
	}
	if e.Resubmit {
		// Reads the edited row, so the transition and the attachment policy are
		// checked against what was just saved rather than what was there before.
		if err := s.submitRequestTx(ctx, tx, actor, id); err != nil {
			return err
		}
	}
	if err := requirePendingAttachmentPolicyTx(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

// prepareEditInputTx validates an edit of request id as prepareRequestInput
// validates a new request, with one difference. The urgency policy governs
// marking a request urgent, so an edit that keeps the urgency the request
// already has is not refused after the policy was switched to "disabled"
// (ruling R3-12): the edit form no longer shows the urgent box then, so the
// requester could neither see the urgency nor remove it.
func prepareEditInputTx(ctx context.Context, tx *sql.Tx, actor User, id int64, in RequestInput) (RequestInput, any, error) {
	stored, err := requestInTx(ctx, tx, id)
	if err != nil {
		return in, nil, err
	}
	// The urgency reason was given for the urgency, so an edit that turns
	// urgency off clears it before anything is checked: a stored reason the
	// text limits refuse must not block un-marking the request.
	if stored.Urgent && !in.Urgent {
		in.UrgencyReason = ""
	}
	keptUrgent := false
	if stored.Urgent && in.Urgent {
		mode, err := urgencyMode(ctx, tx)
		if err != nil {
			return in, nil, err
		}
		keptUrgent = mode == "disabled"
	}
	if keptUrgent {
		in.Urgent = false
	}
	// Keeping an approver who can no longer approve is refused by name
	// (d-L01); the edit form shows them marked rather than picking another.
	if err := requireKeptApproverTx(ctx, tx, stored, in.ManagerID); err != nil {
		return in, nil, err
	}
	in, categoryID, err := prepareRequestInput(ctx, tx, actor, in, false)
	in.Urgent = in.Urgent || keptUrgent
	return in, categoryID, err
}

// updateRequestTx writes already-validated corrections inside tx. Only the
// requester may edit, only while the request is pending or returned, and a
// changed vendor invoice is checked for duplicates again. The UPDATE repeats
// the status and requester it read, so a concurrent change refuses the edit.
func (s *Store) updateRequestTx(ctx context.Context, tx *sql.Tx, actor User, id int64, in RequestInput, categoryID any) error {
	before, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if before.RequesterID != actor.ID {
		return ErrForbidden
	}
	if !editableStatuses[before.Status] {
		return fmt.Errorf("%w: %s cannot be edited", ErrValidation, statusPhrase(before.Status))
	}
	if err := requireApproverChoice(ctx, tx, actor.ID, in.ManagerID, before.ManagerID); err != nil {
		return err
	}
	if before.VendorID == nil || *before.VendorID != in.VendorID || before.InvoiceNo != in.InvoiceNo || before.InvoiceDate != in.InvoiceDate {
		if err := requireDuplicateReasonTx(ctx, tx, in, id); err != nil {
			return err
		}
	}
	if err := checkStatutoryTx(ctx, tx, &in, id); err != nil {
		return err
	}
	// A verbal approval was given by this approver, for this amount, to this
	// payee, charged to this budget, for an urgent request; changing any of
	// those makes it stale (CR-01, ruling R2-5; decision 8 adds the project,
	// head, type and statutory project lines). A stored payee is compared as
	// CleanLine leaves it, so an edit that only cleans an old payee keeps the
	// approval.
	clear := ``
	beforeSplits, err := requestSplitsQ(ctx, tx, id)
	if err != nil {
		return err
	}
	if in.ManagerID != before.ManagerID || in.Amount != before.Amount || (before.Urgent && !in.Urgent) ||
		!sameVendor(before.VendorID, in.VendorID) || in.VendorPayee != CleanLine(before.VendorPayee) ||
		!sameVendor(before.ProjectID, in.ProjectID) || !sameVendor(before.HeadID, in.HeadID) ||
		in.Treatment != before.Treatment || in.Type != before.Type || in.RecoverableCategory != before.RecoverableCategory ||
		!sameSplitLines(beforeSplits, in.Splits) {
		clear = clearVerbalApprovalSQL
	}
	voided := ``
	if clear != `` && (before.VerbalOn != "" || before.PaidOnVerbal) {
		voided = ". The verbal approval from " + before.VerbalGiverName() + " no longer stands: it was given for the request as it was."
	}
	// A duplicate override reason covers one invoice or statutory period. An
	// edit that keeps it and gives no reason keeps the stored one; an edit that
	// moves the request stores exactly what it gave, which may be nothing.
	reasonSQL := `duplicate_override_reason=COALESCE(NULLIF(?,''),duplicate_override_reason),`
	if duplicateKeyChanged(before, in) {
		reasonSQL = `duplicate_override_reason=?,`
	}
	// Edits restart the reminder wait (JOB-01) and reroute to the chosen approver.
	res, err := tx.ExecContext(ctx, `UPDATE payment_requests SET `+reasonSQL+`
 treatment=?, type=?, recoverable_category=?, recoverable_category_id=?, project_id=?, head_id=?, vendor_id=?, vendor_payee=?,
 short_title=?, amount=?, purpose=?, needed_by=?, invoice_no=?, invoice_key=?, invoice_date=?, expense_date=?,
 advance_reason=?, counterparty=?, expected_return_date=?, repayment_notes=?, urgent=?,
 urgency_reason=?, attachment_exception_reason=`+noDocumentReasonSQL+`, manager_id=?, `+restartReminderSQL+clear+`
 statutory_category=?, statutory_period=?, challan_ref=?, penalty_amount=?,
 updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND status=? AND requester_id=?`,
		strings.TrimSpace(in.DuplicateReason),
		in.Treatment, in.Type, in.RecoverableCategory, categoryID, nullableID(in.ProjectID), nullableID(in.HeadID),
		nullableID(in.VendorID), in.VendorPayee, strings.TrimSpace(in.ShortTitle),
		in.Amount, in.Purpose, nullableText(in.NeededBy), in.InvoiceNo, InvoiceKey(in.InvoiceNo),
		nullableText(in.InvoiceDate), nullableText(in.ExpenseDate), in.AdvanceReason,
		in.Counterparty, nullableText(in.ExpectedReturnDate), in.RepaymentNotes,
		boolInt(in.Urgent), in.UrgencyReason, id, in.AttachmentExceptionReason, in.ManagerID,
		in.StatutoryCategory, in.StatutoryPeriod, strings.TrimSpace(in.ChallanRef), in.PenaltyAmount,
		id, before.Status, actor.ID)
	if err != nil {
		return classify(err)
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	if err := replaceRequestSplitsTx(ctx, tx, id, in.Splits); err != nil {
		return err
	}
	after, err := requestInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	return recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "update", EntityType: "payment_request", EntityID: &id,
		Summary: actor.Name + " edited request " + before.Number + duplicateNote(in) + voided,
		Before:  before, After: after})
}

// noDocumentReasonSQL sets attachment_exception_reason in an UPDATE from two
// arguments, the request id and the reason given: a reason for having no
// document is kept only while the request has none (DAT-02).
const noDocumentReasonSQL = `CASE WHEN EXISTS(SELECT 1 FROM request_attachments WHERE request_id=?) THEN '' ELSE ? END`

// The edit forms keep a stored value for a field they do not draw (ruling
// R3-12), so a stored value the request text rules refuse would block every
// save with nothing to correct. These report such a value, by the store's own
// rule (validateRequestText), so the forms draw the field: shown, then refused.

// CounterpartyRefused reports whether the stored counterparty would be refused.
func (r Request) CounterpartyRefused() bool {
	return validateRequestText(RequestInput{Counterparty: r.Counterparty}) != nil
}

// UrgencyReasonRefused reports whether the stored urgency reason would be refused.
func (r Request) UrgencyReasonRefused() bool {
	return validateRequestText(RequestInput{UrgencyReason: r.UrgencyReason}) != nil
}

// AttachmentReasonRefused reports whether the stored reason for having no
// document would be refused.
func (r Request) AttachmentReasonRefused() bool {
	return validateRequestText(RequestInput{AttachmentExceptionReason: r.AttachmentExceptionReason}) != nil
}

// sameVendor reports whether a stored vendor (nil for none) is the vendor id
// an edit gives (0 for none).
func sameVendor(stored *int64, id int64) bool {
	if stored == nil {
		return id == 0
	}
	return *stored == id
}

// sameSplitLines reports whether two lists of statutory project lines charge
// the same projects and heads the same amounts, in the same order.
func sameSplitLines(a, b []Split) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ProjectID != b[i].ProjectID || a[i].HeadID != b[i].HeadID || a[i].Amount != b[i].Amount {
			return false
		}
	}
	return true
}

// duplicateKeyChanged reports whether an edit changes anything the duplicate
// checks match on: the vendor, invoice number or invoice date
// (requireDuplicateReasonTx), or the statutory category or period
// (requireStatutoryDuplicateReasonTx).
func duplicateKeyChanged(before Request, in RequestInput) bool {
	var vendorID int64
	if before.VendorID != nil {
		vendorID = *before.VendorID
	}
	return vendorID != in.VendorID || before.InvoiceNo != in.InvoiceNo || before.InvoiceDate != in.InvoiceDate ||
		before.StatutoryCategory != in.StatutoryCategory || before.StatutoryPeriod != in.StatutoryPeriod
}

// duplicateNote is the audit-summary suffix recorded when the requester
// overrode the duplicate-invoice warning, or "" when there was no override.
func duplicateNote(in RequestInput) string {
	if r := strings.TrimSpace(in.DuplicateReason); r != "" {
		return " — duplicate override: " + r
	}
	return ""
}

// AddRequestComment adds a comment to a request's conversation and returns its
// id. When the accountant holding a partial review replies while a concern is
// open, the reply closes the concern.
func (s *Store) AddRequestComment(ctx context.Context, actor User, requestID int64, body string) (int64, error) {
	id, _, err := s.AddRequestCommentOnce(ctx, actor, requestID, body)
	return id, err
}

// commentRepeatWindow is how long the same comment from the same person on
// the same request counts as one press of Post comment (V-req-29).
const commentRepeatWindow = 2 * time.Minute

// AddRequestCommentOnce is AddRequestComment that also reports a repeat: the
// same author posting the same text on the same request within
// commentRepeatWindow (a double press, or a refresh that posts again) adds
// nothing and returns the first comment's id with repeated true, so the
// caller tells nobody a second time. The text is stored with bidi overrides,
// control and other invisible format characters removed (CleanMultiline),
// keeping its lines, ZWJ and ZWNJ.
func (s *Store) AddRequestCommentOnce(ctx context.Context, actor User, requestID int64, body string) (id int64, repeated bool, err error) {
	body = strings.TrimSpace(CleanMultiline(body))
	if IsBlank(body) {
		return 0, false, fmt.Errorf("%w: comment cannot be empty", ErrValidation)
	}
	if err := checkLength("comment", body, MaxCommentRunes); err != nil {
		return 0, false, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	before, err := requestInTx(ctx, tx, requestID)
	if err != nil {
		return 0, false, err
	}
	since := time.Now().UTC().Add(-commentRepeatWindow).Format(time.DateTime)
	err = tx.QueryRowContext(ctx, `SELECT id FROM request_comments
 WHERE request_id=? AND author_id=? AND body=? AND created_at>=? ORDER BY id DESC LIMIT 1`, requestID, actor.ID, body, since).Scan(&id)
	if err == nil {
		return id, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO request_comments(request_id,author_id,body) VALUES(?,?,?)`, requestID, actor.ID, body)
	if err != nil {
		return 0, false, classify(err)
	}
	id, err = res.LastInsertId()
	if err != nil {
		return 0, false, err
	}
	// A concern is a question put to the accountant who recorded the shortfall,
	// so their reply is what answers it — not the manager's follow-up and not the
	// requester's. Nothing but the display changes: the request stays in
	// partial_review and the manager still owes the decision.
	if before.Status == "partial_review" && before.ConcernOpen && before.ProcessingBy != nil && *before.ProcessingBy == actor.ID {
		if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET concern_open=0, updated_at=CURRENT_TIMESTAMP WHERE id=?`, requestID); err != nil {
			return 0, false, err
		}
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "comment", EntityType: "payment_request", EntityID: &requestID,
		Summary: "Commented on request", After: map[string]any{"comment_id": id}}); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return id, false, nil
}

// RequestComments lists a request's comments with their authors, oldest first.
func (s *Store) RequestComments(ctx context.Context, requestID int64) ([]RequestComment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id,c.request_id,c.author_id,COALESCE(u.name,''),c.body,c.created_at
 FROM request_comments c JOIN users u ON u.id=c.author_id WHERE c.request_id=? ORDER BY c.created_at, c.id`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RequestComment
	for rows.Next() {
		var c RequestComment
		if err := rows.Scan(&c.ID, &c.RequestID, &c.AuthorID, &c.AuthorName, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AddRequestAttachment records a document already saved to disk against a
// request and returns its id. Who may upload is the caller's check.
func (s *Store) AddRequestAttachment(ctx context.Context, actor User, requestID int64, in AttachmentInput) (int64, error) {
	if err := validateAttachment(in); err != nil {
		return 0, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id, err := addRequestAttachmentTx(ctx, tx, actor, requestID, in)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// AddHeldRequestAttachment lets the requester answer an Accounts hold ("Need
// GST receipt") with a document. It is the only way to add a document after the
// edit form has closed, so it is allowed only while the request is the actor's
// own and on hold, both checked on the row inside the write transaction
// (Accounts may have lifted the hold since the page was drawn). Nothing else on
// the request changes.
func (s *Store) AddHeldRequestAttachment(ctx context.Context, actor User, requestID int64, in AttachmentInput) (int64, error) {
	if err := validateAttachment(in); err != nil {
		return 0, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	req, err := requestInTx(ctx, tx, requestID)
	if err != nil {
		return 0, err
	}
	if req.RequesterID != actor.ID {
		return 0, fmt.Errorf("%w: only the person who raised a request may add documents to it", ErrForbidden)
	}
	if !req.OnHold {
		return 0, fmt.Errorf("%w: this request is not on hold, so no document can be added to it", ErrValidation)
	}
	id, err := addRequestAttachmentTx(ctx, tx, actor, requestID, in)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// addRequestAttachmentTx is the write half, so EditRequest can put the document in
// the same transaction as the corrections it arrived with.
func addRequestAttachmentTx(ctx context.Context, tx *sql.Tx, actor User, requestID int64, in AttachmentInput) (int64, error) {
	if _, err := requestInTx(ctx, tx, requestID); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO request_attachments(request_id,original_name,stored_path,mime_type,size_bytes,uploaded_by) VALUES(?,?,?,?,?,?)`, requestID, in.OriginalName, in.StoredPath, in.MimeType, in.SizeBytes, actor.ID)
	if err != nil {
		return 0, classify(err)
	}
	// The request has a document now, so its reason for having none goes (DAT-02).
	if _, err := tx.ExecContext(ctx, `UPDATE payment_requests SET attachment_exception_reason='' WHERE id=? AND attachment_exception_reason<>''`, requestID); err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name,
		Action: "attach", EntityType: "payment_request", EntityID: &requestID,
		Summary: "Uploaded attachment " + in.OriginalName, After: map[string]any{"id": id, "name": in.OriginalName}}); err != nil {
		return 0, err
	}
	return id, nil
}

// ValidSubmissionKey reports whether key could be a key the new-request form
// was given: 16 to 128 letters, digits, '-' or '_'.
func ValidSubmissionKey(key string) bool {
	if len(key) < 16 || len(key) > 128 {
		return false
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// ErrAlreadySubmitted refuses a new request whose form was already submitted
// (same requester, same submission key). The handler then shows the request
// the first press made.
var ErrAlreadySubmitted = fmt.Errorf("%w: this request form was already submitted", ErrValidation)

// RequestBySubmission returns the id of the request the requester raised with
// this submission key, or ErrNotFound (also for a blank key).
func (s *Store) RequestBySubmission(ctx context.Context, requesterID int64, key string) (int64, error) {
	return requestBySubmission(ctx, s.db, requesterID, key)
}

// requestBySubmission is RequestBySubmission through q, so CreateRequest can
// look inside its write transaction.
func requestBySubmission(ctx context.Context, q rowQuerier, requesterID int64, key string) (int64, error) {
	if key == "" {
		return 0, ErrNotFound
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM payment_requests WHERE requester_id=? AND submission_key=?`, requesterID, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// requirePendingAttachmentPolicyTx applies the attachment policy to request
// id as an edit left it inside tx. A pending request is live with its
// approver, so an edit may not leave it with neither a document nor a reason
// (DAT-03). A returned request is checked when it is resubmitted
// (submitRequestTx).
func requirePendingAttachmentPolicyTx(ctx context.Context, tx *sql.Tx, id int64) error {
	var status, reason string
	var documents int
	if err := tx.QueryRowContext(ctx, `SELECT status, attachment_exception_reason,
 (SELECT COUNT(*) FROM request_attachments a WHERE a.request_id=r.id) FROM payment_requests r WHERE id=?`, id).
		Scan(&status, &reason, &documents); err != nil {
		return err
	}
	if status != "pending" {
		return nil
	}
	required, err := appSetting(ctx, tx, "require_attachments")
	if err != nil {
		return err
	}
	return validateAttachmentPolicy(required == "1", documents, reason)
}
