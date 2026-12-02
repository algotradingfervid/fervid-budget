// payments.go is the payment ledger: payments entered directly (not through a
// request), their edits and voids, their attachments, the payment-mode list and
// the checks every payment passes. Payments that settle a request are written
// by RecordPaymentForRequest in accounts_queue.go.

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

// CreatePayment records a ledger payment with no attachment; see
// CreatePaymentWithAttachment.
func (s *Store) CreatePayment(ctx context.Context, actor User, in PaymentInput) (int64, error) {
	return s.createPayment(ctx, actor, in, nil)
}

// CreatePaymentWithAttachment records a ledger payment and, when given, its
// attachment in one transaction. The payment needs an active head, a date that
// is not in the future, a positive amount and an unlocked month. The caller
// removes the uploaded file if this returns an error.
func (s *Store) CreatePaymentWithAttachment(ctx context.Context, actor User, in PaymentInput, attachment *AttachmentInput) (int64, error) {
	return s.createPayment(ctx, actor, in, attachment)
}

// createPayment validates and inserts the payment, its audit row and the
// optional attachment together.
func (s *Store) createPayment(ctx context.Context, actor User, in PaymentInput, attachment *AttachmentInput) (int64, error) {
	if err := s.validatePayment(ctx, in, false); err != nil {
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
	// The vendor link is stored now, from the payee as typed (payeeVendorSQL),
	// so a vendor created or renamed later never takes the payment over.
	res, err := tx.ExecContext(ctx, `INSERT INTO payments(head_id,vendor_id,paid_on,amount,vendor_payee,payment_mode,invoice_no,reference_no,remarks,entered_by) VALUES(?,`+payeeVendorSQL+`,?,?,?,?,?,?,?,?)`, in.HeadID, in.VendorPayee, in.VendorPayee, in.PaidOn, in.Amount, in.VendorPayee, in.PaymentMode, in.InvoiceNo, in.ReferenceNo, in.Remarks, actor.ID)
	if err != nil {
		return 0, classify(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	after := paymentFromInput(id, actor, in)
	if err := recordAuditTx(ctx, tx, auditBy(actor, "create", "payment", &id, "Recorded payment "+money.FormatPaise(in.Amount)).withChange(nil, after)); err != nil {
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

// UpdatePayment edits a ledger payment; see UpdatePaymentWithAttachment.
func (s *Store) UpdatePayment(ctx context.Context, actor User, id int64, in PaymentInput) error {
	return s.UpdatePaymentWithAttachment(ctx, actor, id, in, nil)
}

// UpdatePaymentWithAttachment updates payment fields, optionally adds a file,
// and records both audit events in one transaction. actor must be allowed to
// write this payment, and it must not be voided, linked to a request, or in a
// locked month.
func (s *Store) UpdatePaymentWithAttachment(ctx context.Context, actor User, id int64, in PaymentInput, attachment *AttachmentInput) error {
	if attachment != nil {
		if err := validateAttachment(*attachment); err != nil {
			return err
		}
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := validatePaymentTx(ctx, tx, in, false); err != nil {
		return err
	}
	before, err := paymentInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := paymentWriteAccess(ctx, tx, actor.ID, before); err != nil {
		return err
	}
	// A payment that settles a request is the request's outcome. Editing it
	// would silently rewrite what the requester and approver were told was paid.
	if before.RequestID != nil {
		return fmt.Errorf("%w: a payment linked to a request cannot be edited", ErrValidation)
	}
	if before.VoidedAt != nil {
		return fmt.Errorf("%w: cannot edit voided payment", ErrValidation)
	}
	// Read the lock on this transaction, not the pool (see rowQuerier).
	locked, err := isLocked(ctx, tx, before.PaidOn[:7])
	if err != nil {
		return err
	}
	if locked {
		return ErrLockedMonth
	}
	// The vendor link belongs to the payee text it was made for: kept while
	// the payee is unchanged, made again from the new payee when it changes.
	_, err = tx.ExecContext(ctx, `UPDATE payments SET head_id=?, paid_on=?, amount=?,
		vendor_id=CASE WHEN COALESCE(vendor_payee,'')=? THEN vendor_id ELSE `+payeeVendorSQL+` END,
		vendor_payee=?, payment_mode=?, invoice_no=?, reference_no=?, remarks=?, updated_by=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		in.HeadID, in.PaidOn, in.Amount, in.VendorPayee, in.VendorPayee, in.VendorPayee, in.VendorPayee, in.PaymentMode, in.InvoiceNo, in.ReferenceNo, in.Remarks, actor.ID, id)
	if err != nil {
		return classify(err)
	}
	after := paymentFromInput(id, actor, in)
	after.EnteredBy, after.EnteredByName = before.EnteredBy, before.EnteredByName
	after.UpdatedBy = &actor.ID
	if err := recordAuditTx(ctx, tx, auditBy(actor, "update", "payment", &id, "Edited payment "+money.FormatPaise(in.Amount)).withChange(before, after)); err != nil {
		return err
	}
	if attachment != nil {
		if _, err := addAttachmentTx(ctx, tx, actor, id, *attachment); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// VoidPayment marks a ledger payment void with a required reason, so it no
// longer counts anywhere. Voiding an already-voided payment does nothing. A
// payment linked to a request, or in a locked month, cannot be voided.
func (s *Store) VoidPayment(ctx context.Context, actor User, id int64, reason string) error {
	reason = CleanLine(reason)
	if err := checkLength("void reason", reason, MaxReasonRunes); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := paymentInTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := paymentWriteAccess(ctx, tx, actor.ID, before); err != nil {
		return err
	}
	// Voiding would leave the request 'completed' with nothing paid.
	if before.RequestID != nil {
		return fmt.Errorf("%w: a payment linked to a request cannot be voided", ErrValidation)
	}
	if before.VoidedAt != nil {
		return nil
	}
	if reason == "" {
		return fmt.Errorf("%w: void reason is required", ErrValidation)
	}
	locked, err := isLocked(ctx, tx, before.PaidOn[:7])
	if err != nil {
		return err
	}
	if locked {
		return ErrLockedMonth
	}
	_, err = tx.ExecContext(ctx, `UPDATE payments SET voided_by=?, void_reason=?, voided_at=CURRENT_TIMESTAMP, updated_at=CURRENT_TIMESTAMP WHERE id=?`, actor.ID, reason, id)
	if err != nil {
		return err
	}
	after := before
	after.VoidedBy, after.VoidReason = &actor.ID, reason
	now := time.Now().UTC()
	after.VoidedAt = &now
	if err := recordAuditTx(ctx, tx, auditBy(actor, "void", "payment", &id, "Voided payment "+money.FormatPaise(before.Amount)).withChange(before, after)); err != nil {
		return err
	}
	return tx.Commit()
}

// paymentSelect reads ledger rows with everything a payment screen shows: the
// project and head names, the name of the person who entered it, and the
// linked request's treatment. The heads and projects joins are LEFT joins with
// COALESCE because a payment settling a recoverable request has no head; its
// screens must still resolve, with an empty project and head. Callers append
// their own WHERE / ORDER BY. Read the rows with scanPayment.
var paymentSelect = `SELECT py.id,COALESCE(py.head_id,0),COALESCE(h.project_id,0),COALESCE(p.name,''),COALESCE(h.name,''),py.paid_on,py.amount,
		COALESCE(py.vendor_payee,''),COALESCE(py.payment_mode,''),COALESCE(py.invoice_no,''),COALESCE(py.reference_no,''),COALESCE(py.remarks,''),
		py.entered_by,u.name,py.updated_by,py.voided_by,COALESCE(py.void_reason,''),py.voided_at,py.created_at,py.updated_at,
		py.request_id,COALESCE(py.settlement,''),COALESCE(py.partial_reason,''),COALESCE(pr.treatment,''),
		COALESCE(pr.paid_on_verbal,0),pr.approval_recorded_at,pr.verbal_disputed_at,
		COALESCE((SELECT MIN(fp.paid_on) FROM payments fp WHERE fp.request_id=py.request_id AND fp.voided_at IS NULL),''),
		py.deductions_total,(SELECT COUNT(*) FROM payment_splits sc WHERE sc.payment_id=py.id),COALESCE((SELECT vu.name FROM users vu WHERE vu.id=py.voided_by),''),
		` + paymentPayeeSQL("py", "pr") + ` ` + paymentFrom

// paymentFrom is the FROM clause behind paymentSelect, which the ledger's
// count and total reuse so they match exactly the rows listed.
const paymentFrom = `FROM payments py LEFT JOIN heads h ON h.id=py.head_id LEFT JOIN projects p ON p.id=h.project_id JOIN users u ON u.id=py.entered_by LEFT JOIN payment_requests pr ON pr.id=py.request_id`

// scanPayment reads one row selected with paymentSelect. A single-row lookup
// that finds nothing returns ErrNotFound.
func scanPayment(sc rowScanner) (Payment, error) {
	var p Payment
	var paidOnVerbal int
	err := sc.Scan(&p.ID, &p.HeadID, &p.ProjectID, &p.Project, &p.Head, &p.PaidOn, &p.Amount, &p.VendorPayee, &p.PaymentMode, &p.InvoiceNo, &p.ReferenceNo, &p.Remarks, &p.EnteredBy, &p.EnteredByName, &p.UpdatedBy, &p.VoidedBy, &p.VoidReason, &p.VoidedAt, &p.CreatedAt, &p.UpdatedAt, &p.RequestID, &p.Settlement, &p.PartialReason, &p.Treatment,
		&paidOnVerbal, &p.ApprovalRecordedAt, &p.VerbalDisputedAt, &p.RequestFirstPaidOn, &p.DeductionsTotal, &p.SplitHeads, &p.VoidedByName, &p.Payee)
	p.PaidOnVerbal = paidOnVerbal == 1
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// Payment reads one ledger row, or returns ErrNotFound. The request's treatment
// rides along so the detail screen can say "Recoverable" where a budget payment
// names its project and head.
func (s *Store) Payment(ctx context.Context, id int64) (Payment, error) {
	return scanPayment(s.db.QueryRowContext(ctx, paymentSelect+` WHERE py.id=?`, id))
}

// PaymentForRequest returns the latest payment linked to a request that has
// not been reversed, or ErrNotFound when there is none. The requester's
// outcome view shows it. A reversed payment (ReversePayment) is no longer the
// request's outcome; RequestPayments still lists it.
func (s *Store) PaymentForRequest(ctx context.Context, requestID int64) (Payment, error) {
	return scanPayment(s.db.QueryRowContext(ctx, paymentSelect+` WHERE py.request_id=? AND py.voided_at IS NULL ORDER BY py.id DESC LIMIT 1`, requestID))
}

// paymentInTx reads the payment's own columns inside the caller's transaction.
// It deliberately reads no joined names (project, head, entered by): edit and
// void record this snapshot as the audit "before", and names present only on
// that side would look like changes on the audit screen.
func paymentInTx(ctx context.Context, tx *sql.Tx, id int64) (Payment, error) {
	var p Payment
	err := tx.QueryRowContext(ctx, `SELECT id,COALESCE(head_id,0),paid_on,amount,COALESCE(vendor_payee,''),COALESCE(payment_mode,''),COALESCE(invoice_no,''),COALESCE(reference_no,''),COALESCE(remarks,''),entered_by,updated_by,voided_by,COALESCE(void_reason,''),voided_at,created_at,updated_at,request_id,COALESCE(settlement,''),COALESCE(partial_reason,'') FROM payments WHERE id=?`, id).
		Scan(&p.ID, &p.HeadID, &p.PaidOn, &p.Amount, &p.VendorPayee, &p.PaymentMode, &p.InvoiceNo, &p.ReferenceNo, &p.Remarks, &p.EnteredBy, &p.UpdatedBy, &p.VoidedBy, &p.VoidReason, &p.VoidedAt, &p.CreatedAt, &p.UpdatedAt, &p.RequestID, &p.Settlement, &p.PartialReason)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// paymentFromInput builds the audit snapshot of a payment from its input.
func paymentFromInput(id int64, actor User, in PaymentInput) Payment {
	return Payment{ID: id, HeadID: in.HeadID, PaidOn: in.PaidOn, Amount: in.Amount, VendorPayee: in.VendorPayee, PaymentMode: in.PaymentMode, InvoiceNo: in.InvoiceNo, ReferenceNo: in.ReferenceNo, Remarks: in.Remarks, EnteredBy: actor.ID, EnteredByName: actor.Name}
}

// paymentLedgerPageSize is how many payments one ledger page shows, and the
// cap ListPayments applies when opts.Limit is 0.
const paymentLedgerPageSize = 300

// PaymentPage is one page of the ledger plus what the whole filter matches:
// the number of payments and the total of those not voided, both counted in
// SQL so neither depends on which rows are on screen.
type PaymentPage struct {
	Payments []Payment
	Total    int
	// ActiveTotal sums the matching payments that are not voided. In a head-
	// or project-filtered list a split payment adds the share its lines
	// charge that head or project, as applySplitShares shows it.
	ActiveTotal int64
	Offset      int
	Limit       int
	Truncated   bool
}

// paymentCountSelect counts the payments a ledger filter matches and totals
// the ones not voided; paymentWhere's clause follows it.
const paymentCountSelect = `SELECT COUNT(*), COALESCE(SUM(CASE WHEN py.voided_at IS NULL THEN py.amount END),0) ` + paymentFrom

// paymentShareCountSelect is paymentCountSelect for a head- or
// project-filtered list: a split payment adds the share its lines charge that
// head or project (the lines applySplitShares reads), and a payment with none
// its whole amount. Its four arguments (head, head, project, project) come
// before paymentWhere's.
const paymentShareCountSelect = `SELECT COUNT(*), COALESCE(SUM(CASE WHEN py.voided_at IS NULL THEN
	COALESCE((SELECT SUM(ps.amount) FROM payment_splits ps JOIN heads sh ON sh.id=ps.head_id
		WHERE ps.payment_id=py.id AND (?=0 OR ps.head_id=?) AND (?=0 OR sh.project_id=?)),py.amount) END),0) ` + paymentFrom

// ListPaymentsPage returns a page of the ledger with the count and active
// total of everything the filter matches. An offset past the end shows the
// last page instead.
func (s *Store) ListPaymentsPage(ctx context.Context, opts PaymentListOptions) (PaymentPage, error) {
	if opts.Limit <= 0 {
		opts.Limit = paymentLedgerPageSize
	}
	opts.Offset = max(opts.Offset, 0)
	clause, args := paymentWhere(opts)
	page := PaymentPage{Limit: opts.Limit}
	count, countArgs := paymentCountSelect+clause, args
	if opts.HeadID > 0 || opts.ProjectID > 0 {
		count, countArgs = paymentShareCountSelect+clause, append([]any{opts.HeadID, opts.HeadID, opts.ProjectID, opts.ProjectID}, args...)
	}
	if err := s.db.QueryRowContext(ctx, count, countArgs...).Scan(&page.Total, &page.ActiveTotal); err != nil {
		return PaymentPage{}, err
	}
	opts.Offset = PageOffset(opts.Offset, page.Total, opts.Limit)
	page.Offset = opts.Offset
	var err error
	if page.Payments, err = s.ListPayments(ctx, opts); err != nil {
		return PaymentPage{}, err
	}
	page.Truncated = opts.Offset+len(page.Payments) < page.Total
	return page, nil
}

// paymentRuleSQL is the payment rule of ruling R3-6 as a predicate over the
// payments row aliased as alias, with its bound arguments: the payment data
// scope (paymentScopeSQL) and, for a payment against a request, a request
// data scope (requestScopeSQL) that reaches that request. A payment with no
// request follows the payment scope only. The app's userReadsPayment applies
// the same rule to one payment; every list of payments uses this one.
func paymentRuleSQL(alias, scope, requestScope string, viewerID int64) (string, []any) {
	pay, args := paymentScopeSQL(alias, scope, viewerID)
	if requestScope == ScopeAll {
		// Every request is reached, and request_id is a foreign key.
		return pay, args
	}
	req, reqArgs := requestScopeSQL("rr", requestScope, viewerID)
	return `(` + pay + ` AND (` + alias + `.request_id IS NULL OR EXISTS(SELECT 1 FROM payment_requests rr WHERE rr.id=` + alias + `.request_id AND ` + req + `)))`,
		append(args, reqArgs...)
}

// paymentWhere turns the ledger filters into a WHERE clause over paymentFrom.
func paymentWhere(opts PaymentListOptions) (string, []any) {
	// The payment rule of ruling R3-6, so the list holds exactly the
	// payments whose page opens.
	rule, args := paymentRuleSQL("py", opts.Scope, opts.RequestScope, opts.ViewerID)
	where := []string{rule}
	var paidRange string
	var rangeArgs []any
	if validMonth(opts.Month) {
		// A date range, not substr(paid_on,…), so idx_payments_paid_on serves it.
		from, to := monthBounds(opts.Month)
		if validMonth(opts.ToMonth) && opts.ToMonth > opts.Month {
			_, to = monthBounds(opts.ToMonth)
		}
		paidRange, rangeArgs = ` AND hp.paid_on>=? AND hp.paid_on<?`, []any{from, to}
		where = append(where, `py.paid_on>=? AND py.paid_on<?`)
		args = append(args, from, to)
	}
	if opts.ProjectID > 0 {
		// A split statutory payment belongs to every project its lines charge.
		where = append(where, `(h.project_id=? OR EXISTS(SELECT 1 FROM payment_splits ps JOIN heads sh ON sh.id=ps.head_id WHERE ps.payment_id=py.id AND sh.project_id=?))`)
		args = append(args, opts.ProjectID, opts.ProjectID)
	}
	if opts.HeadID > 0 {
		// The head's own payments in the range (idx_payments_head_paid_on) and
		// the payments with a split line on it. Written as an OR with EXISTS,
		// only the paid_on range could drive the query, and a long report
		// period read most of the ledger.
		where = append(where, `py.id IN (SELECT hp.id FROM payments hp WHERE hp.head_id=?`+paidRange+`
			UNION ALL SELECT ps.payment_id FROM payment_splits ps WHERE ps.head_id=?)`)
		args = append(append(append(args, opts.HeadID), rangeArgs...), opts.HeadID)
	}
	// The same COALESCE Grid uses, so a payment with no request stays in, as it
	// counts as spend there.
	if opts.ExcludeRecoverable {
		where = append(where, `COALESCE(pr.treatment,'') <> 'recoverable'`)
	}
	if opts.PaidOnVerbal {
		where = append(where, `pr.paid_on_verbal=1`)
	}
	switch opts.Status {
	case "voided":
		where = append(where, `py.voided_at IS NOT NULL`)
	case "all":
	default:
		// The unary + keeps the planner off idx_payments_voided, which holds
		// NULL for every live payment: without it, a month's list walks the
		// whole ledger instead of reading idx_payments_paid_on.
		where = append(where, `+py.voided_at IS NULL`)
	}
	// Not lower-cased in Go: lower() and LIKE fold ASCII only, so the search
	// text is folded by the same rule as the columns (QUA-05).
	//
	// Every word must match some field (searchWords, F6), so the text a row
	// prints, "Growth / Travel", finds it. One word is the search as before.
	for _, search := range searchWords(opts.Query) {
		// Joiners are ignored when matching (decision 7, search_match.go);
		// a word of nothing but joiners searches nothing.
		n := newLikeNeedle(search)
		if n.text == "" {
			continue
		}
		// The payee is matched as screens name it (paymentPayeeMatchSQL), and a
		// split payment by every head and project its lines charge, not only
		// the first line's that the row carries (leak fix e-L01..03).
		where = append(where, `(`+n.like("lower(p.name)")+` OR `+n.like("lower(h.name)")+` OR `+paymentPayeeMatchSQL("py", "pr", n)+`
 OR `+n.like("lower(COALESCE(py.invoice_no,''))")+` OR `+n.like("lower(COALESCE(py.reference_no,''))")+` OR `+n.like("lower(COALESCE(py.remarks,''))")+`
 OR py.id IN (SELECT ps.payment_id FROM payment_splits ps WHERE ps.head_id IN (SELECT sh.id FROM heads sh JOIN projects sp ON sp.id=sh.project_id
	WHERE `+n.like("lower(sh.name)")+` OR `+n.like("lower(sp.name)")+`)))`)
		for range 10 {
			args = append(args, n.pattern)
		}
	}
	return ` WHERE ` + strings.Join(where, ` AND `), args
}

// paymentListOrder is the ledger's order and page window, after paymentWhere.
const paymentListOrder = ` ORDER BY py.paid_on DESC, py.created_at DESC, py.id DESC LIMIT ? OFFSET ?`

// ListPayments returns ledger payments matching opts, newest payment date
// first (paymentLedgerPageSize at most when opts.Limit is 0), limited to the
// viewer's payment data scope.
func (s *Store) ListPayments(ctx context.Context, opts PaymentListOptions) ([]Payment, error) {
	if opts.Limit <= 0 {
		opts.Limit = paymentLedgerPageSize
	}
	clause, args := paymentWhere(opts)
	q := paymentSelect + clause + paymentListOrder
	args = append(args, opts.Limit, max(opts.Offset, 0))
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Payment
	for rows.Next() {
		// request_id travels with the row because the ledger has to tell a
		// linked payment from a direct one: a linked payment cannot be
		// edited, and a screen that cannot see the difference would offer an
		// Edit button the store refuses.
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if opts.HeadID > 0 || opts.ProjectID > 0 {
		if err := s.applySplitShares(ctx, out, opts.HeadID, opts.ProjectID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// RecentLinkedPayments returns the payments matching opts that settle a
// request, most recently entered first (created_at, then id), at most limit
// of them. It is the "Recently paid by you" panel: ranked and limited in SQL,
// so payments dated later, or direct ledger rows, never crowd an entry out.
func (s *Store) RecentLinkedPayments(ctx context.Context, opts PaymentListOptions, limit int) ([]Payment, error) {
	clause, args := paymentWhere(opts)
	rows, err := s.db.QueryContext(ctx, paymentSelect+clause+` AND py.request_id IS NOT NULL ORDER BY py.created_at DESC, py.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Payment
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// applySplitShares narrows each split payment in a head- or project-filtered
// list to the share its payment_splits lines charge that head or project, as
// the grid does: Amount becomes the share, Head and Project name what it
// charged (the head is blank when several heads of the project share it), and
// SplitTotal keeps the whole payment. The deductions belong to the whole bank
// payment, so a share carries none. Payments without splits are untouched.
func (s *Store) applySplitShares(ctx context.Context, payments []Payment, headID, projectID int64) error {
	for i := range payments {
		p := &payments[i]
		var lines, heads int
		var share, hid, pid int64
		var head, project string
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*),COUNT(DISTINCT ps.head_id),COALESCE(SUM(ps.amount),0),
			COALESCE(MIN(ps.head_id),0),COALESCE(MIN(h.name),''),COALESCE(MIN(h.project_id),0),COALESCE(MIN(pj.name),'')
			FROM payment_splits ps JOIN heads h ON h.id=ps.head_id JOIN projects pj ON pj.id=h.project_id
			WHERE ps.payment_id=? AND (?=0 OR ps.head_id=?) AND (?=0 OR h.project_id=?)`,
			p.ID, headID, headID, projectID, projectID).Scan(&lines, &heads, &share, &hid, &head, &pid, &project); err != nil {
			return err
		}
		if lines == 0 {
			continue
		}
		if heads > 1 {
			hid, head = 0, ""
		}
		p.SplitTotal, p.Amount, p.DeductionsTotal = p.Amount, share, 0
		p.HeadID, p.Head, p.ProjectID, p.Project = hid, head, pid, project
	}
	return nil
}

// AddAttachment adds a file to a ledger payment. The payment must be writable
// by actor, not voided, not linked to a request and not in a locked month.
func (s *Store) AddAttachment(ctx context.Context, actor User, paymentID int64, original, stored, mime string, size int64) error {
	attachment := AttachmentInput{OriginalName: original, StoredPath: stored, MimeType: mime, SizeBytes: size}
	if err := validateAttachment(attachment); err != nil {
		return err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := paymentInTx(ctx, tx, paymentID)
	if err != nil {
		return err
	}
	if err := paymentWriteAccess(ctx, tx, actor.ID, p); err != nil {
		return err
	}
	// A payment that settles a request is read-only, like edit and void. (The
	// settlement's own proof is attached inside RecordPaymentForRequest's
	// transaction, which never passes through here.)
	if p.RequestID != nil {
		return fmt.Errorf("%w: a payment linked to a request cannot receive a new attachment", ErrValidation)
	}
	if p.VoidedAt != nil {
		return fmt.Errorf("%w: cannot attach files to a voided payment", ErrValidation)
	}
	locked, err := isLocked(ctx, tx, p.PaidOn[:7])
	if err != nil {
		return err
	}
	if locked {
		return ErrLockedMonth
	}
	if _, err := addAttachmentTx(ctx, tx, actor, paymentID, attachment); err != nil {
		return err
	}
	return tx.Commit()
}

// addAttachmentTx inserts an attachment row and its audit row inside tx and
// returns the attachment id.
func addAttachmentTx(ctx context.Context, tx *sql.Tx, actor User, paymentID int64, attachment AttachmentInput) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO payment_attachments(payment_id,original_name,stored_path,mime_type,size_bytes,uploaded_by) VALUES(?,?,?,?,?,?)`, paymentID, attachment.OriginalName, attachment.StoredPath, attachment.MimeType, attachment.SizeBytes, actor.ID)
	if err != nil {
		return 0, classify(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := recordAuditTx(ctx, tx, auditBy(actor, "attach", "payment", &paymentID, "Uploaded attachment "+attachment.OriginalName).withChange(nil, map[string]any{"id": id, "name": attachment.OriginalName})); err != nil {
		return 0, err
	}
	return id, nil
}

// AttachmentByID retrieves a single attachment for authorized download
// handlers. Authorization is intentionally left to the app's permission layer.
func (s *Store) AttachmentByID(ctx context.Context, id int64) (Attachment, error) {
	var a Attachment
	err := s.db.QueryRowContext(ctx, `SELECT id,payment_id,original_name,stored_path,COALESCE(mime_type,''),size_bytes,uploaded_by,created_at FROM payment_attachments WHERE id=?`, id).
		Scan(&a.ID, &a.PaymentID, &a.OriginalName, &a.StoredPath, &a.MimeType, &a.SizeBytes, &a.UploadedBy, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// AttachmentWithPayment resolves a payment attachment to the payment it
// belongs to, in one call, so a download or upload handler can walk from the
// attachment to its payment and — through Payment.RequestID — to the request
// whose data scope governs it. Authorization stays with the
// app layer; this only supplies the ownership chain it needs.
func (s *Store) AttachmentWithPayment(ctx context.Context, id int64) (Attachment, Payment, error) {
	a, err := s.AttachmentByID(ctx, id)
	if err != nil {
		return Attachment{}, Payment{}, err
	}
	p, err := s.Payment(ctx, a.PaymentID)
	if err != nil {
		return Attachment{}, Payment{}, err
	}
	return a, p, nil
}

// RequestAttachmentByID resolves a request document from its own table.
// Request documents live in request_attachments, not payment_attachments —
// the two id spaces are unrelated — so the request-document route
// must resolve here and scope by the owning RequestID, never through
// AttachmentByID. Authorization is intentionally left to the app layer.
func (s *Store) RequestAttachmentByID(ctx context.Context, id int64) (RequestAttachment, error) {
	var a RequestAttachment
	err := s.db.QueryRowContext(ctx, `SELECT id,request_id,original_name,stored_path,COALESCE(mime_type,''),size_bytes,uploaded_by,created_at FROM request_attachments WHERE id=?`, id).
		Scan(&a.ID, &a.RequestID, &a.OriginalName, &a.StoredPath, &a.MimeType, &a.SizeBytes, &a.UploadedBy, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// Attachments lists a payment's files, oldest first.
func (s *Store) Attachments(ctx context.Context, paymentID int64) ([]Attachment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,payment_id,original_name,stored_path,COALESCE(mime_type,''),size_bytes,uploaded_by,created_at FROM payment_attachments WHERE payment_id=? ORDER BY created_at`, paymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.PaymentID, &a.OriginalName, &a.StoredPath, &a.MimeType, &a.SizeBytes, &a.UploadedBy, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// paymentModes is the one vocabulary of payment modes, in the order a form
// offers them when configuration names none. Every payment form builds its
// options from it and validatePaymentTx refuses anything outside it.
var paymentModes = []string{"neft", "rtgs", "bank_transfer", "cheque", "upi", "cash", "card", "dd", "other"}

// PaymentModes returns a copy of the payment-mode vocabulary.
func PaymentModes() []string { return append([]string(nil), paymentModes...) }

// CanonicalPaymentMode maps what a person or the configuration may write
// ("NEFT", "Bank transfer", "Demand draft") to the stored key ("neft",
// "bank_transfer", "dd"). A value outside the vocabulary comes back trimmed but
// otherwise unchanged.
func CanonicalPaymentMode(value string) string {
	switch key := strings.ToLower(strings.TrimSpace(value)); key {
	case "bank transfer":
		return "bank_transfer"
	case "demand draft":
		return "dd"
	default:
		for _, mode := range paymentModes {
			if key == mode {
				return mode
			}
		}
		return strings.TrimSpace(value)
	}
}

// IsPaymentMode reports whether value names a mode in the vocabulary, in any
// of the spellings CanonicalPaymentMode accepts.
func IsPaymentMode(value string) bool {
	canonical := CanonicalPaymentMode(value)
	for _, mode := range paymentModes {
		if canonical == mode {
			return true
		}
	}
	return false
}

// paymentModeLabels are the words for each payment mode key.
var paymentModeLabels = map[string]string{
	"neft":          "NEFT",
	"rtgs":          "RTGS",
	"dd":            "Demand draft",
	"bank_transfer": "Bank transfer",
	"cash":          "Cash",
	"cheque":        "Cheque",
	"card":          "Card",
	"upi":           "UPI",
	"other":         "Other",
}

// PaymentModeLabel is the label of a payment mode. Older rows may store a
// label ("Bank transfer") rather than a key, so the mode is first turned into
// its key; a mode with no label is shown exactly as stored.
func PaymentModeLabel(mode string) string {
	if label, ok := paymentModeLabels[CanonicalPaymentMode(mode)]; ok {
		return label
	}
	return mode
}

// CompanyPaymentModes are the stored codes of the modes the company offers
// (the "Payment modes offered" setting, raw), in its order and without
// repeats, keeping only modes in the vocabulary. An empty result means the
// setting names none, which only older data can hold (configuration refuses
// a blank list): every mode is then offered and accepted.
func CompanyPaymentModes(raw string) []string {
	var out []string
	for _, label := range strings.Split(raw, ",") {
		if mode := CanonicalPaymentMode(label); IsPaymentMode(mode) && !slices.Contains(out, mode) {
			out = append(out, mode)
		}
	}
	return out
}

// ErrPaymentModeNotOffered refuses a payment mode the company does not use.
var ErrPaymentModeNotOffered = fmt.Errorf("%w: choose a payment mode from the list", ErrValidation)

// checkCompanyPaymentModeTx refuses mode on a payment against a request when
// it is not one the company offers (CompanyPaymentModes), read on q. keep is
// the payment's current mode on a correction, which stays allowed so an
// unrelated fix never forces a new mode; "" on a new payment.
func checkCompanyPaymentModeTx(ctx context.Context, q rowQuerier, mode, keep string) error {
	mode = CanonicalPaymentMode(mode)
	if !IsPaymentMode(mode) {
		return ErrPaymentModeNotOffered
	}
	raw, err := appSetting(ctx, q, "payment_modes")
	if err != nil {
		return err
	}
	offered := CompanyPaymentModes(raw)
	if len(offered) == 0 || slices.Contains(offered, mode) || (keep != "" && CanonicalPaymentMode(keep) == mode) {
		return nil
	}
	return ErrPaymentModeNotOffered
}

// validatePayment runs the check against the pool, for the callers that have not
// opened a transaction yet.
func (s *Store) validatePayment(ctx context.Context, in PaymentInput, headOptional bool) error {
	return validatePaymentTx(ctx, s.db, in, headOptional)
}

// validatePaymentTx checks a payment's own facts on a caller-supplied querier, so
// that a caller already holding a write transaction validates inside it rather
// than from a second pooled connection.
//
// headOptional is true only when the payment settles a recoverable request: a
// deposit or advance belongs to no budget head, and the grid and report exclude
// recoverables anyway. Every other payment needs an active head.
//
// It also refuses a mode outside the list, a date after today and a locked
// month.
func validatePaymentTx(ctx context.Context, q rowQuerier, in PaymentInput, headOptional bool) error {
	if !validDate(in.PaidOn) {
		return fmt.Errorf("%w: enter the date the money left the bank, as YYYY-MM-DD", ErrValidation)
	}
	if in.Amount <= 0 || in.Amount > money.MaxAmount || (in.HeadID == 0 && !headOptional) {
		return fmt.Errorf("%w: valid head, date, and positive amount are required", ErrValidation)
	}
	// The mode is optional, but when given it must be one the forms offer:
	// every payment form builds its options from PaymentModes, so anything else
	// arrived from outside the product.
	if strings.TrimSpace(in.PaymentMode) != "" && !IsPaymentMode(in.PaymentMode) {
		return fmt.Errorf("%w: choose a payment mode from the list", ErrValidation)
	}
	// paid_on records when money left the bank, so a date after today records
	// something that has not happened. "Today" is in.Now when a test injects a
	// clock, otherwise the server clock; a missing clock always means "check".
	//
	// It is the server's LOCAL day, not UTC, because the ledger and the grid
	// call "this month" in local time too. With UTC, a payment dated today in
	// IST was refused as "future" between 00:00 and 05:30.
	//
	// paid_on and the formatted clock share the YYYY-MM-DD shape, so a plain
	// string comparison is a correct date comparison.
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	if in.PaidOn > now.Format("2006-01-02") {
		return fmt.Errorf("%w: paid on cannot be a future date — money cannot have left the bank after today", ErrValidation)
	}
	locked, err := isLocked(ctx, q, in.PaidOn[:7])
	if err != nil {
		return err
	}
	if locked {
		return ErrLockedMonth
	}
	if in.HeadID == 0 {
		return nil
	}
	var c RetiredCharge
	err = q.QueryRowContext(ctx, `SELECT p.name, h.name, p.active=0, h.active=0 FROM heads h JOIN projects p ON p.id=h.project_id WHERE h.id=?`, in.HeadID).
		Scan(&c.Project, &c.Head, &c.ProjectRetired, &c.HeadRetired)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInactiveHead
	}
	if err != nil {
		return err
	}
	if c.ProjectRetired || c.HeadRetired {
		// The refusal names what was retired and who can undo it (V-bud-02).
		return fmt.Errorf("%w: %s. Ask an administrator to reactivate it before paying.", ErrInactiveHead, upperFirstASCII(RetiredChargesText([]RetiredCharge{c})))
	}
	return nil
}

// validateAttachment checks an attachment's metadata before it is stored.
func validateAttachment(in AttachmentInput) error {
	if strings.TrimSpace(in.OriginalName) == "" || strings.TrimSpace(in.StoredPath) == "" || in.SizeBytes < 0 {
		return fmt.Errorf("%w: valid attachment metadata is required", ErrValidation)
	}
	return nil
}
