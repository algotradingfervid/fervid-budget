// migrations.go upgrades an existing database one step at a time. Read the
// comment on migrations before adding one.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// migration is one upgrade step: Up moves the database to Version.
type migration struct {
	Version int
	Name    string
	Up      func(*sql.Tx) error
}

// migrations upgrade an existing database one step at a time. The schema in
// schema.go is version 0; each entry below moves the database to its Version.
// migrate runs every entry newer than the database's PRAGMA user_version, each
// in its own transaction, and records the new version in the same transaction.
//
// To add a migration:
//
//  1. Append {Version: <last+1>, Name: "...", Up: upSomething}. Never renumber,
//     reorder or edit a shipped entry: installed databases have already run it.
//  2. Make Up safe to run twice: CREATE ... IF NOT EXISTS, addColumnIfMissing
//     for a new column, INSERT ... ON CONFLICT DO NOTHING for seed rows.
//  3. After v1, never overwrite rows an administrator can edit (role grants,
//     notification rules). Only add new rows, or update rows that still hold
//     exactly the old default.
//
// What each version did:
//
//	v1  roles, role grants, data scopes and user roles; the four starter roles
//	v2  vendor master
//	v3  payment requests, attachments, comments, app settings
//	v4  link a payment to the request it settles
//	v5  give the Accounts role reserve and release
//	v6  recoverable categories
//	v7  notification rules and in-app notifications
//	v8  allow payments without a budget head (table rebuild)
//	v9  nine more notification rules
//	v10 payments.vendor_id
//	v11 notification rules for reassignment and approver cancellation
//	v12 let the Manager role open request attachments
//	v13 reword the reassignment notification
//	v14 settlement notifications show the amount actually paid
//	v15 payment_requests.concern_open flag
//	v16 recovery events
//	v17 request installments
//	v18 password reset tokens and throttle
//	v19 session revocation (users.session_version)
//	v20 budget lines
//	v21 verbal approval: payment_requests verbal columns, payment:pay_verbal
//	    for Accounts and Admin, two notification rules
//	v22 accounts review and statutory payments: review, assignment and
//	    statutory columns, deduction / split / statutory category tables,
//	    the accounts_review_enabled setting (off), new grants for Admin, the
//	    Accounts Manager role, three notification rules
//	v23 idx_requests_list_order: the request lists' sort order as an index
//	v24 index payments(entered_by, voided_at) for the "my payments" badge
//	v25 financial limits keep a running total per table (financial_totals)
//	    instead of re-adding the whole table on every row written; the
//	    triggers are rebuilt and the totals counted from the existing rows
//	v26 the mail outbox (queued email, sent with retry by a background
//	    worker) and the Accounts review reminder rule
//	v27 payment_requests.reraised_from_id, unique, so a request is re-raised
//	    once, and payment_requests.duplicate_override_reason; both back-filled
//	    from the audit trail
//	v28 index payment_requests(head_id, status), (project_id, status) and
//	    request_splits(head_id), (project_id) for the deactivation listing
//	v29 payment_requests.submission_key, unique per requester, so one press
//	    of the new-request form raises one request (R2 DAT-01)
//	v30 partial indexes for the mail worker's housekeeping and the failed
//	    email list; the payment_settled email names the amount transferred
//	    and the deductions (R2-16)
//	v31 recoverables indexes: payment_requests by recoverable category, and
//	    the recoverable requests alone, for the register and category counts
//	v32 indexes for the per-user caps (R2-1, R2-12): requests by requester and
//	    time, attachments by uploader and time, and request attachments by
//	    stored file
//	v33 payment_requests.invoice_key (the normalised invoice number every
//	    duplicate check compares, back-filled), indexed with vendor and
//	    invoice date; and an index on created_at for the similar-request
//	    window (R2-10)
//	v34 the "hold answered" notification rule, to the Accounts group (R2 USR-06)
//	v35 index payments(head_id, paid_on) for a head's payments over a report
//	    period (R3 PERF-04)
//	v36 vendors.name_key (NameKey of the name, back-filled and indexed), so
//	    look-alike vendor names count as one; stored twins are kept and each
//	    is listed in the audit log for the admin (R3-15)
//	v37 the "balance closed unpaid" notification rule, to the requester and
//	    the approver (R3 ACCOUNTS-Q3)
//	v38 request_search, an FTS5 trigram index over what the request list
//	    searches, kept by triggers and back-filled (R3-14, PERF-03)
//	v39 partial index payment_requests(approved_at, id) over the paid
//	    statuses, the Accounts "Paid" tab's order (R3 PERF-08)
//	v40 payment_requests.reminder_wait_from, so an edit, a reassignment or a
//	    send-back restarts the reminder wait (R3 JOB-01); and the
//	    record-approval reminder rule (R3 JOB-07)
//	v41 mail_outbox rebuilt with a 'dropped' status, request_state,
//	    token_hash and dropped_at, and an index on (request_id, event): stale
//	    email is dropped unsent and Retry all queues one copy per request and
//	    event (R3-17, MAILQ)
//	v42 the stored payee and counterparty of every request cleaned as
//	    CleanLine cleans new ones, so old twins that differ only in spacing
//	    or invisible characters group together (R3-15)
//	v44 mail_outbox.priority, set for password resets and urgent-request
//	    mail, and the due index rebuilt to claim them first (R4-6, JOB-01)
//	v45 notification_replaced (tombstones of replaced reminders), partial
//	    indexes for the batched daily cleanup, and one unread reminder per
//	    person, request and event, the newest (R4-6);
//	    and the cancellation-requested notice names the approver as the one
//	    who decides, on a row still holding the v7 text (USR-09)
//	v47 audit_log.created_at rewritten as "YYYY-MM-DD HH:MM:SS" where a row
//	    spelled it otherwise; index audit_log(entity_type, created_at), so
//	    the audit filters seek a date range and an entity type's rows newest
//	    first, and audit_log(entity_type, entity_id, created_at), so one
//	    record's history reads just its rows newest first; it replaces
//	    idx_audit_entity, its prefix (R4 PERF-04)
//	v48 the "balance kept payable" notification rule, to the requester and
//	    the Accounts group (R4 USR-10)
//	v54 payment:reverse for the system Admin role and the Accounts Manager
//	    role, and the "payment reversed" notification rule
//	v49 payment_requests.invoice_key and vendors.name_key re-keyed now that
//	    CleanToken strips control and filler characters, so a number or name
//	    stored with one matches its plain twin; vendors that become twins are kept
//	    and each vendor in a twin group that changed gets a fresh name_clash
//	    line in the audit log naming its twins (R5-12, INP-01, INP-04)
//	v50 stored users whose names are one NameKey (twins an approver picker
//	    cannot tell apart) are each listed once in the audit log for the
//	    admin; no user row changes (R5-11, ADM-03)
//	v51 index audit_log(actor_name, entity_type, created_at), so the audit log's actor
//	    filter seeks the matching names' rows instead of reading the whole
//	    log (R5 PERF-05)
//	v52 partial index payment_requests(manager_id) over verbal pay-outs whose
//	    approval is not yet recorded, so the Approvals "To approve" count
//	    reads those few rows, not the approver's whole history (R5 PERF-02)
//	v56 partial index audit_log(decider, entity_id) over the approve,
//	    record-approval, verbal pay-out, reject, return and cancel rows of
//	    payment requests, so an approver's Decided tab reads their own
//	    decisions, not the whole log
//	v59 payment_requests.verbal_approver_id (who gave a verbal approval,
//	    back-filled from the history), verbal_disputed_at and
//	    verbal_dispute_note; a verbal pay-out still to record goes back to
//	    its active giver; and the "verbal approval disputed" and "withdrawn
//	    after a verbal approval" notification rules
//	v60 payment_requests.invoice_key re-keyed now that InvoiceKey drops
//	    every dash and punctuation mark (V-req-12), and vendors.name_key
//	    re-keyed with VendorKey, which reads "&" as "and" and ignores
//	    punctuation (V-req-14); vendors that become twins are kept and listed
//	    in the audit log, as v49 did
var migrations = []migration{
	{
		Version: 1,
		Name:    "permission schema",
		Up: func(tx *sql.Tx) error {
			if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS roles (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  is_system INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_roles_name_nocase ON roles(lower(name));

CREATE TABLE IF NOT EXISTS role_permissions (
  role_id INTEGER NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
  resource TEXT NOT NULL,
  action TEXT NOT NULL,
  PRIMARY KEY(role_id, resource, action)
);

CREATE TABLE IF NOT EXISTS role_data_scope (
  role_id INTEGER NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
  resource TEXT NOT NULL,
  scope TEXT NOT NULL,
  PRIMARY KEY(role_id, resource)
);

CREATE TABLE IF NOT EXISTS user_roles (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role_id INTEGER NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
  PRIMARY KEY(user_id, role_id)
);
`); err != nil {
				return err
			}
			if err := seedSystemRoles(tx); err != nil {
				return err
			}
			if err := backfillUserRoles(tx); err != nil {
				return err
			}
			return addDefaultApproverColumn(tx)
		},
	},
	// v2: the vendor master. Bank columns live on the vendor row; they are kept
	// from the wrong eyes by the store never selecting them for a caller without
	// vendor_bank:view (see vendors.go). payments.vendor_payee stays as the payee
	// snapshot for payments with no vendor row; v10 adds vendor_id beside it.
	{
		Version: 2,
		Name:    "vendors",
		Up: func(tx *sql.Tx) error {
			_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS vendors (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  display_name TEXT NOT NULL DEFAULT '',
  vendor_type TEXT NOT NULL DEFAULT 'company',   -- company | proprietor | individual
  status TEXT NOT NULL DEFAULT 'active',         -- active | inactive
  categories TEXT NOT NULL DEFAULT '',
  gstin TEXT NOT NULL DEFAULT '',
  pan TEXT NOT NULL DEFAULT '',
  msme_udyam TEXT NOT NULL DEFAULT '',
  tds_section TEXT NOT NULL DEFAULT '',
  tds_rate TEXT NOT NULL DEFAULT '',
  contact_person TEXT NOT NULL DEFAULT '',
  phone TEXT NOT NULL DEFAULT '',
  email TEXT NOT NULL DEFAULT '',
  address TEXT NOT NULL DEFAULT '',
  city TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT '',
  state_code TEXT NOT NULL DEFAULT '',
  bank_account_name TEXT NOT NULL DEFAULT '',
  bank_account_number TEXT NOT NULL DEFAULT '',
  bank_ifsc TEXT NOT NULL DEFAULT '',
  bank_name TEXT NOT NULL DEFAULT '',
  bank_branch TEXT NOT NULL DEFAULT '',
  upi_id TEXT NOT NULL DEFAULT '',
  default_payment_mode TEXT NOT NULL DEFAULT '',
  payment_terms_days INTEGER NOT NULL DEFAULT 0,
  notes TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_vendors_name_nocase ON vendors(lower(name));
CREATE INDEX IF NOT EXISTS idx_vendors_status ON vendors(status);`)
			return err
		},
	},
	// v3: the request workflow. There are no drafts: status has no DEFAULT and a
	// CHECK forbids 'draft'. vendor_id points at the vendor master, and
	// vendor_payee is the payee snapshot for requests with no vendor row.
	//
	// The SQL comment on recoverable_category_id below is shipped text and is
	// left as it was. Its last sentence is out of date: the recoverable
	// categories table and the back-fill come from v6, not v5.
	{
		Version: 3,
		Name:    "requests",
		Up: func(tx *sql.Tx) error {
			if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS payment_requests (
  id INTEGER PRIMARY KEY,
  number TEXT NOT NULL UNIQUE,
  -- D1: there are no drafts. status has no DEFAULT, so every writer must name
  -- one, and the CHECK makes 'draft' unrepresentable for the life of the table.
  status TEXT NOT NULL CHECK (status <> 'draft'),
  treatment TEXT NOT NULL,
  type TEXT NOT NULL,
  recoverable_category TEXT NOT NULL DEFAULT '',
  -- A21: the category *code* lives in recoverable_category and drives the
  -- Phase-2 rules; recoverable_category_id stays NULL until Phase 4 creates
  -- recoverable_categories and back-fills it. The column deliberately carries
  -- no REFERENCES clause: with PRAGMA foreign_keys=ON (store.Open sets it),
  -- SQLite rejects *every* write to a child table whose parent table does not
  -- exist yet — even when the value is NULL — so a forward reference here would
  -- make CreateRequest fail until Phase 4 ships. Phase 4's v5 migration owns the
  -- link.
  recoverable_category_id INTEGER,
  project_id INTEGER REFERENCES projects(id),
  head_id INTEGER REFERENCES heads(id),
  vendor_id INTEGER REFERENCES vendors(id),
  vendor_payee TEXT NOT NULL DEFAULT '',
  short_title TEXT NOT NULL DEFAULT '',
  amount INTEGER NOT NULL,
  purpose TEXT NOT NULL,
  needed_by TEXT,
  invoice_no TEXT NOT NULL DEFAULT '',
  invoice_date TEXT,
  expense_date TEXT,
  advance_reason TEXT NOT NULL DEFAULT '',
  counterparty TEXT NOT NULL DEFAULT '',
  expected_return_date TEXT,
  repayment_notes TEXT NOT NULL DEFAULT '',
  urgent INTEGER NOT NULL DEFAULT 0,
  urgency_reason TEXT NOT NULL DEFAULT '',
  attachment_exception_reason TEXT NOT NULL DEFAULT '',
  requester_id INTEGER NOT NULL REFERENCES users(id),
  manager_id INTEGER NOT NULL REFERENCES users(id),
  approved_amount INTEGER,
  approved_by INTEGER REFERENCES users(id),
  approved_at DATETIME,
  decision_reason TEXT NOT NULL DEFAULT '',
  cancel_reason TEXT NOT NULL DEFAULT '',
  on_hold INTEGER NOT NULL DEFAULT 0,
  hold_reason TEXT NOT NULL DEFAULT '',
  processing_by INTEGER REFERENCES users(id),
  processing_at DATETIME,
  reminder_last_sent DATETIME,
  submitted_at DATETIME,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_requests_status ON payment_requests(status);
CREATE INDEX IF NOT EXISTS idx_requests_manager ON payment_requests(manager_id, status);
CREATE INDEX IF NOT EXISTS idx_requests_requester ON payment_requests(requester_id, status);
CREATE INDEX IF NOT EXISTS idx_requests_vendor ON payment_requests(vendor_id, created_at);

CREATE TABLE IF NOT EXISTS request_attachments (
  id INTEGER PRIMARY KEY,
  request_id INTEGER NOT NULL REFERENCES payment_requests(id),
  original_name TEXT NOT NULL,
  stored_path TEXT NOT NULL,
  mime_type TEXT,
  size_bytes INTEGER NOT NULL,
  uploaded_by INTEGER NOT NULL REFERENCES users(id),
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_request_attachments_request ON request_attachments(request_id);

CREATE TABLE IF NOT EXISTS request_comments (
  id INTEGER PRIMARY KEY,
  request_id INTEGER NOT NULL REFERENCES payment_requests(id),
  author_id INTEGER NOT NULL REFERENCES users(id),
  body TEXT NOT NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_request_comments_request ON request_comments(request_id);

CREATE TABLE IF NOT EXISTS request_number_seq (
  year TEXT PRIMARY KEY,
  last INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS app_settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL DEFAULT ''
);
-- D6: the Phase-2 half of the Configuration screen. Phases 3-5 append keys.
INSERT INTO app_settings(key,value) VALUES
  ('number_prefix','PR'),
  ('number_year_mode','calendar'),
  ('number_width','6'),
  ('require_attachments','0'),
  ('attachment_max_mb','10'),
  ('urgency_mode','reason'),
  ('allow_approver_choice','1'),
  ('allow_direct_payments','0'),
  ('payment_modes','NEFT, RTGS, UPI, Cheque, Cash, Card, DD')
ON CONFLICT(key) DO NOTHING;
`); err != nil {
				return err
			}
			// v1 already adds this column; the guard makes adding it here too
			// harmless, and covers a database that skipped v1's copy.
			return addDefaultApproverColumn(tx)
		},
	},
	// v4: link a payment to the request it settles. Older payments keep
	// request_id NULL. The partial unique index allows at most one payment per
	// request.
	{
		Version: 4,
		Name:    "payments_request_linking",
		Up: func(tx *sql.Tx) error {
			adds := []struct{ col, def string }{
				{"request_id", `INTEGER REFERENCES payment_requests(id)`},
				{"settlement", `TEXT NOT NULL DEFAULT ''`},
				{"partial_reason", `TEXT NOT NULL DEFAULT ''`},
			}
			for _, a := range adds {
				if err := addColumnIfMissing(tx, "payments", a.col, a.def); err != nil {
					return err
				}
			}
			_, err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_payments_request ON payments(request_id) WHERE request_id IS NOT NULL`)
			return err
		},
	},
	// v5: give the Accounts role reservation:reserve and reservation:release on
	// databases v1 seeded before those actions existed. It adds the two grants
	// and nothing else, so an administrator's changes to the role survive.
	{
		Version: 5,
		Name:    "accounts_reservation_grants",
		Up: func(tx *sql.Tx) error {
			for _, action := range []string{"reserve", "release"} {
				if _, err := tx.Exec(`INSERT OR IGNORE INTO role_permissions(role_id,resource,action)
					SELECT id,'reservation',? FROM roles WHERE is_system=1 AND lower(name)='accounts'`, action); err != nil {
					return err
				}
			}
			return nil
		},
	},
	// v6: the recoverable categories table that
	// payment_requests.recoverable_category_id points at, and the back-fill of
	// that column for existing requests.
	{
		Version: 6,
		Name:    "recoverable_categories",
		Up:      upRecoverableCategories,
	},
	// v7: notification_settings (the twelve admin-editable event rules) and the
	// in-app notifications table behind the bell.
	{
		Version: 7,
		Name:    "notifications",
		Up:      upNotifications,
	},
	// v8: a recoverable request has no budget head, so the payment that settles
	// it cannot carry a NOT NULL head_id. SQLite cannot drop NOT NULL in place,
	// so the table is rebuilt (see upPaymentsHeadNullable).
	{
		Version: 8,
		Name:    "payments_head_nullable",
		Up:      upPaymentsHeadNullable,
	},
	{
		// v9: rules for nine more workflow events. Adds rows only, so an
		// administrator's edits to v7's twelve survive.
		Version: 9,
		Name:    "notification_events_audit",
		Up:      upAuditNotificationEvents,
	},
	// v10: record which vendor each payment went to.
	{
		Version: 10,
		Name:    "payments_vendor_id",
		Up:      upPaymentsVendorID,
	},
	// v11: notify the new approver on reassignment, and the requester when an
	// approver cancels their request.
	{
		Version: 11,
		Name:    "notification_events_reassignment",
		Up:      upReassignmentNotificationEvents,
	},
	// v12: let the Manager role open the attachments on requests it approves.
	{
		Version: 12,
		Name:    "approver_can_view_attachments",
		Up:      upApproverAttachmentView,
	},
	// v13: the reassignment notice no longer says "needs your approval", which
	// was wrong for most statuses a request can be reassigned in.
	{
		Version: 13,
		Name:    "notification_reassigned_wording",
		Up:      upReassignedNotificationWording,
	},
	// v14: the four settlement notices used {{amount}} (the amount requested)
	// where they meant the amount paid. Rewrites only rules still on the old
	// default text.
	{
		Version: 14,
		Name:    "notification_paid_amount",
		Up:      upPaidAmountTemplates,
	},
	// v15: concern_open marks a partial payment the approver raised a concern
	// about that Accounts has not answered yet. It is a flag, not a status.
	{
		Version: 15,
		Name:    "request_concern_open",
		Up:      upRequestConcernOpen,
	},
	{Version: 16, Name: "recovery_events", Up: upRecoveryEvents},
	{Version: 17, Name: "request_installments", Up: upInstallments},
	{Version: 18, Name: "password_reset", Up: upPasswordReset},
	{Version: 19, Name: "session_revocation", Up: upSessionRevocation},
	{Version: 20, Name: "budget_lines", Up: upBudgetLines},
	{Version: 21, Name: "verbal_approval", Up: upVerbalApproval},
	{Version: 22, Name: "accounts_manager_statutory", Up: upAccountsManagerStatutory},
	{Version: 23, Name: "request_list_order_index", Up: upRequestListOrderIndex},
	{Version: 24, Name: "payments_entered_by_index", Up: upPaymentsEnteredByIndex},
	{Version: 25, Name: "financial_running_totals", Up: installFinancialLimitsTx},
	{Version: 26, Name: "mail_outbox", Up: upMailOutbox},
	{Version: 27, Name: "reraise_link", Up: upReraiseLink},
	{Version: 28, Name: "head_project_request_indexes", Up: upHeadProjectRequestIndexes},
	{Version: 29, Name: "request_submission_key", Up: upRequestSubmissionKey},
	{Version: 30, Name: "mail_housekeeping", Up: upMailHousekeeping},
	{Version: 31, Name: "recoverable_indexes", Up: upRecoverableIndexes},
	{Version: 32, Name: "caps_indexes", Up: upCapsIndexes},
	{Version: 33, Name: "request_invoice_key", Up: upInvoiceKey},
	{Version: 34, Name: "hold_answered_notification", Up: upHoldAnsweredNotification},
	{Version: 35, Name: "payments_head_paid_on_index", Up: upPaymentsHeadPaidOnIndex},
	{Version: 36, Name: "vendor_name_key", Up: upVendorNameKey},
	{Version: 37, Name: "balance_closed_notification", Up: upBalanceClosedNotification},
	{Version: 38, Name: "request_search_index", Up: upRequestSearch},
	{Version: 39, Name: "requests_paid_order_index", Up: upRequestsPaidOrderIndex},
	{Version: 40, Name: "reminder_wait_from", Up: upReminderWait},
	{Version: 41, Name: "mail_outbox_dropped", Up: upMailOutboxDropped},
	{Version: 42, Name: "clean_request_payees", Up: upCleanRequestPayees},
	{Version: 44, Name: "mail_outbox_priority", Up: upMailOutboxPriority},
	{Version: 45, Name: "notification_tidy", Up: upNotificationTidy},
	{Version: 47, Name: "audit_filter_index", Up: upAuditFilterIndex},
	{Version: 48, Name: "balance_payable_notification", Up: upBalancePayableNotification},
	{Version: 49, Name: "invoice_key_controls", Up: upInvoiceKeyControls},
	{Version: 50, Name: "user_name_twins", Up: upUserNameTwins},
	{Version: 51, Name: "audit_actor_index", Up: upAuditActorIndex},
	{Version: 52, Name: "approval_to_record_index", Up: upApprovalToRecordIndex},
	{Version: 53, Name: "accounts_read_grants", Up: upAccountsReadGrants},
	{Version: 54, Name: "payment_reverse", Up: upPaymentReverse},
	{Version: 55, Name: "accounts_queue_wording", Up: upAccountsQueueWording},
	{Version: 56, Name: "audit_decider_index", Up: upAuditDeciderIndex},
	{Version: 57, Name: "vendor_bank_change", Up: upVendorBankChange},
	{Version: 59, Name: "verbal_giver", Up: upVerbalGiver},
	{Version: 60, Name: "dupes_rekey", Up: upDupesRekey},
	{Version: 61, Name: "payux_notifications", Up: upPayuxNotifications},
	{Version: 62, Name: "reqflow_notifications", Up: upReqflowNotifications},
	// v63 (fix round 2, budget): a due day saved as "05" is stored as "5",
	// as new saves now are (V-bud-25).
	{Version: 63, Name: "due_day_digits", Up: func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE heads SET due_day=CAST(CAST(due_day AS INTEGER) AS TEXT)
			WHERE due_day GLOB '0[1-9]' OR due_day GLOB '0[1-3][0-9]'`)
		return err
	}},
	// v64 (month drafts): a month's budget is a Draft until published; the
	// plan row records who published it and when.
	{Version: 64, Name: "month_draft", Up: upMonthDraft},
	{Version: 65, Name: "draft_masters", Up: upDraftMasters},
	// v66 (leak fixes, verbal): the dispute bar on a request, resolved
	// verbal-approval notices and the verbal_approval_lapsed rule.
	{Version: 66, Name: "verbal_bar", Up: upVerbalBar},
	{Version: 68, Name: "reversal_wording", Up: upReversalWording},
	// v69 (leak fix, notices): notifications.superseded_at, set when the
	// action a notice asked for no longer applies to its reader, and the
	// "reservation handed on" rule for the previous holder (a-L07, b-L07).
	{Version: 69, Name: "notices", Up: upNotices},
	{Version: 71, Name: "payee_vendor_link", Up: upPayeeVendorLink},
	// v72 (walk fix F1): the dispute notice says what the dispute left.
	{Version: 72, Name: "dispute_wording", Up: upDisputeWording},
	// v73 (final walk F5): the "reservation released" notice says where the
	// release sent the request ({{after_release}}).
	{Version: 73, Name: "release_wording", Up: upReleaseWording},
	// v74 (round 2 fix, verbal): a lapsed verbal approval stays lapsed.
	{Version: 74, Name: "verbal_lapse", Up: upVerbalLapse},
	// v76 (round 2 fixes, months): ids never reused on budgets, budget_lines,
	// roles and recoverable_categories; heads.live_at; month audit keys.
	{Version: 76, Name: "months_fix", Up: upMonthsFix},
	// v77 (round 2 fix, decision 7): request_search holds joiner-free text,
	// so search ignores ZWJ and ZWNJ when matching.
	{Version: 77, Name: "search_joiners", Up: upSearchJoiners},
	// v78 (round 2 fix, wording): the cancellation-declined and assigned-to-pay
	// notices say what really happened (r2a-L05, r2d-L05).
	{Version: 78, Name: "notice_wording", Up: upNoticeWording},
	// v79 (round 2 fix, w2notices): the rejected notice names who rejected
	// ({{actor}}, N2); notifications.retired_for_reader marks a notice
	// retired only because its reader could not act, which comes back when
	// they can again (N3).
	{Version: 79, Name: "w2notices", Up: upW2Notices},
	// v80 (AM self-review): the separation-of-duties exception for Accounts
	// review, off by default; who used it on a request, when and why; and
	// the rule that tells the administrators.
	{Version: 80, Name: "self_review", Up: upSelfReview},
}

// upPayeeVendorLink is migration v71 (leak fix d-L04), safe to re-run. A
// vendor's totals and Payments tab now follow payments.vendor_id alone, never
// the payee text, so the links the old name match stood in for are stored
// once, here, where the match is unambiguous today:
//   - a payment settling a request takes the request's vendor_id (only vendor
//     invoices and vendor advances carry one), as v10 did;
//   - a legacy ledger payment with no request takes the one vendor whose
//     current name equals its payee exactly (trimmed, any case), and none
//     when no vendor or several do.
//
// Deposits, statutory payments, reimbursements and employee advances settle
// requests with no vendor, so they stay unlinked and leave every vendor page:
// an employee's reimbursement is never a vendor payment.
func upPayeeVendorLink(tx *sql.Tx) error {
	if _, err := tx.Exec(`UPDATE payments
		SET vendor_id=(SELECT r.vendor_id FROM payment_requests r WHERE r.id=payments.request_id)
		WHERE vendor_id IS NULL AND request_id IS NOT NULL`); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE payments
		SET vendor_id=(SELECT MIN(v.id) FROM vendors v WHERE lower(trim(v.name))=lower(trim(payments.vendor_payee)))
		WHERE vendor_id IS NULL AND request_id IS NULL AND trim(COALESCE(vendor_payee,''))<>''
		AND (SELECT COUNT(*) FROM vendors v WHERE lower(trim(v.name))=lower(trim(payments.vendor_payee)))=1`)
	return err
}

// upAccountsReadGrants is migration v53, safe to re-run. It gives the system
// Accounts role and the Accounts Manager role vendor_bank:view, so the pay
// screen shows the vendor's payment destination, and gives the Accounts
// Manager month:view and budget:view together, so Monthly plans and Budgets
// (which link to each other) open read only. It adds grants and nothing else,
// the way v5 and v21 did, so an administrator's other changes to either role
// survive. Editing bank details, budgets and months stays with whoever already
// holds those grants.
//
// Roles have no key column. The Accounts role is a system role, and
// updateRoleTx refuses to rename a system role, so is_system plus its name is
// stable (v5 and v21 find it the same way). The Accounts Manager role is an
// editable role an administrator may have renamed, so it is found by what it
// does: a non-system role holding accounts_review:approve, the grant that
// defines it (CR-03/05), or one still named Accounts Manager.
func upAccountsReadGrants(tx *sql.Tx) error {
	const accounts = `SELECT id FROM roles WHERE is_system=1 AND lower(name)='accounts'`
	const accountsManager = `SELECT id FROM roles WHERE is_system=0 AND (lower(name)='accounts manager'
		OR id IN (SELECT role_id FROM role_permissions WHERE resource='accounts_review' AND action='approve'))`
	for _, g := range []struct{ roles, resource, action string }{
		{accounts, "vendor_bank", "view"},
		{accountsManager, "vendor_bank", "view"},
		{accountsManager, "month", "view"},
		{accountsManager, "budget", "view"},
	} {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO role_permissions(role_id,resource,action)
			SELECT id,?,? FROM (`+g.roles+`)`, g.resource, g.action); err != nil {
			return err
		}
	}
	return nil
}

// upInvoiceKeyControls is migration v49 (R5-12, INP-01, INP-04), safe to
// re-run. CleanToken now strips control characters and filler characters (the
// Hangul fillers, the Braille blank and similar), which changes InvoiceKey and
// NameKey for any invoice number or vendor name stored with one. The invoice
// keys are rebuilt by the v33 back-fill, which rewrites only the keys that are
// out of date; the vendor keys by rekeyVendorNamesV49. Neither key has a
// unique index, so no row is merged or refused: two requests that now share
// an invoice key are the duplicate the guard is for.
func upInvoiceKeyControls(tx *sql.Tx) error {
	if err := upInvoiceKey(tx); err != nil {
		return err
	}
	return rekeyVendorNamesV49(tx, NameKey, "case, spacing and invisible characters are ignored")
}

// rekeyVendorNamesV49 rewrites every out-of-date vendors.name_key. Stored
// twins are kept, never merged. A twin group whose members changed (a vendor
// joined or left it) gets a fresh name_clash line in the audit log for each
// vendor still in it, naming its twins as they now stand, even a vendor v36
// already listed: v36's line names only the twins of its day. A re-run finds
// no out-of-date key, so it adds no line. key is the name key of the day
// (NameKey for v49, VendorKey for v60) and ignored says, for the audit line,
// what it ignores.
func rekeyVendorNamesV49(tx *sql.Tx, key func(string) string, ignored string) error {
	type vendor struct {
		id        int64
		name, key string
	}
	rows, err := tx.Query(`SELECT id, name, name_key FROM vendors ORDER BY id`)
	if err != nil {
		return err
	}
	byKey := map[string][]vendor{}
	stale := map[int64]string{}
	changed := map[string]bool{} // keys whose group gained or lost a vendor
	for rows.Next() {
		var v vendor
		var stored string
		if err := rows.Scan(&v.id, &v.name, &stored); err != nil {
			rows.Close()
			return err
		}
		v.key = key(v.name)
		if v.key != stored {
			stale[v.id] = v.key
			changed[v.key], changed[stored] = true, true
		}
		byKey[v.key] = append(byKey[v.key], v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, k := range stale {
		if _, err := tx.Exec(`UPDATE vendors SET name_key=? WHERE id=?`, k, id); err != nil {
			return err
		}
	}
	ctx := context.Background()
	for k := range changed {
		group := byKey[k]
		if len(group) < 2 {
			continue
		}
		for _, v := range group {
			var twins []string
			for _, other := range group {
				if other.id != v.id {
					twins = append(twins, fmt.Sprintf("%q (vendor #%d)", other.name, other.id))
				}
			}
			id := v.id
			if err := recordAuditTx(ctx, tx, AuditInput{ActorName: "Fervid Budget", Action: "name_clash", EntityType: "vendor", EntityID: &id,
				Summary: fmt.Sprintf("Vendor %q has the same name as %s once %s. Rename all but one of them: until then each is refused when it is saved, and the duplicate-invoice check treats them as one vendor.",
					v.name, strings.Join(twins, ", "), ignored)}); err != nil {
				return err
			}
		}
	}
	return nil
}

// upAuditActorIndex is migration v51 (R5 PERF-05), safe to re-run. The audit
// log's actor filter lists the distinct actor names that match, one index
// seek per name, then counts and pages those names' rows through the same
// index (store.auditActorNamesSQL); entity_type second lets the count with
// an entity filter read the index alone. It indexes the stored actor_name,
// not actor_id: the filter matches the name a row was written with, and
// reminders and failed sign-ins have no actor id.
func upAuditActorIndex(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_audit_actor_created ON audit_log(actor_name, entity_type, created_at)`)
	return err
}

// upCleanRequestPayees is migration v42 (R3-15), safe to re-run. New requests
// store their payee and counterparty through CleanLine; this cleans the rows
// saved before, so the recoverables rollup and the verbal-approval payee
// check see one name where the old rows held spacing or invisible-character
// variants. Titles are not grouped, so they are left as they are.
func upCleanRequestPayees(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id, COALESCE(vendor_payee,''), COALESCE(counterparty,'') FROM payment_requests WHERE vendor_payee<>'' OR counterparty<>''`)
	if err != nil {
		return err
	}
	type cleaned struct{ payee, counterparty string }
	changed := map[int64]cleaned{}
	for rows.Next() {
		var id int64
		var payee, counterparty string
		if err := rows.Scan(&id, &payee, &counterparty); err != nil {
			rows.Close()
			return err
		}
		if c := (cleaned{CleanLine(payee), CleanLine(counterparty)}); c.payee != payee || c.counterparty != counterparty {
			changed[id] = c
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	update, err := tx.Prepare(`UPDATE payment_requests SET vendor_payee=?, counterparty=? WHERE id=?`)
	if err != nil {
		return err
	}
	defer update.Close()
	for id, c := range changed {
		if _, err := update.Exec(c.payee, c.counterparty, id); err != nil {
			return err
		}
	}
	return nil
}

// A migration that rebuilds payment_requests, vendors or users must re-create these triggers.
//
// upRequestSearch is migration v38 (R3-14), safe to re-run. v77
// (upSearchJoiners) replaces its text and triggers with joiner-free ones. request_search is
// an FTS5 trigram index over the six things the request list searches: the
// number, short title, purpose, invoice number, payee as displayed (the
// vendor's name, else the typed payee) and the requester's name, one row per
// request with the request's id as its rowid. A trigram index finds any
// substring of three characters or more, so it can stand in front of the LIKE
// search (see requestWhere). Triggers keep it exact on every row written: a
// request's own columns, a vendor's rename (only that vendor's requests) and a
// person's rename (only their requests). The index is rebuilt from the
// requests here, so it is complete whatever was there before.
func upRequestSearch(tx *sql.Tx) error {
	const row = `SELECT r.id, r.number, r.short_title, r.purpose, r.invoice_no,
 COALESCE((SELECT v.name FROM vendors v WHERE v.id=r.vendor_id), r.vendor_payee),
 (SELECT u.name FROM users u WHERE u.id=r.requester_id)
 FROM payment_requests r`
	_, err := tx.Exec(`
CREATE VIRTUAL TABLE IF NOT EXISTS request_search USING fts5(number, short_title, purpose, invoice_no, payee, requester, tokenize='trigram');
DELETE FROM request_search;
INSERT INTO request_search(rowid, number, short_title, purpose, invoice_no, payee, requester) ` + row + `;
DROP TRIGGER IF EXISTS request_search_insert;
DROP TRIGGER IF EXISTS request_search_update;
DROP TRIGGER IF EXISTS request_search_delete;
DROP TRIGGER IF EXISTS request_search_vendor_name;
DROP TRIGGER IF EXISTS request_search_requester_name;
CREATE TRIGGER request_search_insert AFTER INSERT ON payment_requests BEGIN
 INSERT INTO request_search(rowid, number, short_title, purpose, invoice_no, payee, requester) ` + row + ` WHERE r.id=NEW.id;
END;
CREATE TRIGGER request_search_update AFTER UPDATE OF id, number, short_title, purpose, invoice_no, vendor_id, vendor_payee, requester_id ON payment_requests
 WHEN OLD.id IS NOT NEW.id OR OLD.number IS NOT NEW.number OR OLD.short_title IS NOT NEW.short_title OR OLD.purpose IS NOT NEW.purpose
 OR OLD.invoice_no IS NOT NEW.invoice_no OR OLD.vendor_id IS NOT NEW.vendor_id OR OLD.vendor_payee IS NOT NEW.vendor_payee
 OR OLD.requester_id IS NOT NEW.requester_id BEGIN
 DELETE FROM request_search WHERE rowid=OLD.id;
 INSERT INTO request_search(rowid, number, short_title, purpose, invoice_no, payee, requester) ` + row + ` WHERE r.id=NEW.id;
END;
CREATE TRIGGER request_search_delete AFTER DELETE ON payment_requests BEGIN
 DELETE FROM request_search WHERE rowid=OLD.id;
END;
CREATE TRIGGER request_search_vendor_name AFTER UPDATE OF name ON vendors WHEN OLD.name IS NOT NEW.name BEGIN
 UPDATE request_search SET payee=NEW.name WHERE rowid IN (SELECT id FROM payment_requests WHERE vendor_id=NEW.id);
END;
CREATE TRIGGER request_search_requester_name AFTER UPDATE OF name ON users WHEN OLD.name IS NOT NEW.name BEGIN
 UPDATE request_search SET requester=NEW.name WHERE rowid IN (SELECT id FROM payment_requests WHERE requester_id=NEW.id);
END;`)
	return err
}

// upRequestsPaidOrderIndex is migration v39, safe to re-run. The Accounts
// "Paid" tab lists the paid requests newest approval first; this index holds
// them in that order, so a page reads one page of rows instead of sorting
// every paid request. Its WHERE must stay the tab's status filter word for word, or SQLite
// cannot use it.
func upRequestsPaidOrderIndex(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_requests_paid_order ON payment_requests(approved_at, id) WHERE status IN ('completed','completed_partial')`)
	return err
}

// upApprovalToRecordIndex is migration v52 (R5 PERF-02), safe to re-run. The
// index holds only requests paid on a verbal approval still to be recorded, so
// only a query whose WHERE states that same condition can use it
// (approvalToRecordSQL); no other query on the table can change plan.
func upApprovalToRecordIndex(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_requests_approval_to_record ON payment_requests(manager_id)
		WHERE paid_on_verbal=1 AND approval_recorded_at IS NULL`)
	return err
}

// upDupesRekey is migration v60 (V-req-12, V-req-14), safe to re-run. It
// rewrites every out-of-date invoice key (the v33 back-fill, now with
// InvoiceKey ignoring dashes and punctuation) and every out-of-date vendor
// name key, now VendorKey. Neither key has a unique index, so no row is merged
// or refused: two requests that now share an invoice key are the duplicate
// the guard is for, and vendors that now share a name key are each listed in
// the audit log for the admin to rename, as v49 did.
func upDupesRekey(tx *sql.Tx) error {
	if err := upInvoiceKey(tx); err != nil {
		return err
	}
	return rekeyVendorNamesV49(tx, VendorKey, "case, spacing, punctuation, \"&\" for \"and\" and invisible characters are ignored")
}

// upAuditDeciderIndex is migration v56, safe to re-run. The index keys each
// approver decision on a payment request by who decided it: the actor, or for
// a verbal pay-out the approver it was taken on (approvalActorSQL), so the
// Decided tab (decidedBySQL) seeks the viewer's own rows. It is partial, so
// only a query whose WHERE states the same entity type and action list can use
// it; no other query on audit_log can change plan.
func upAuditDeciderIndex(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_audit_decider ON audit_log(
		(CASE WHEN action='reserve_verbal' THEN json_extract(after_json,'$.approved_by') ELSE actor_id END), entity_id)
		WHERE entity_type='payment_request' AND action IN ('approve','record_approval','reserve_verbal','reject','return','cancel')`)
	return err
}

// upAuditFilterIndex is migration v47 (R4 PERF-04), safe to re-run.
//
// The audit filters compare created_at as stored, so a row spelled other than
// CURRENT_TIMESTAMP's "YYYY-MM-DD HH:MM:SS" is rewritten that way first; a
// value datetime() cannot read is left as it is. Every row the app writes
// takes CURRENT_TIMESTAMP, so production rows are already in that form and
// the rewrite changes nothing there: it guards rows written by hand or by a
// tool.
//
// idx_audit_entity_created serves an entity type's rows newest first, and an
// entity type over a date range. idx_audit_entity_id_created serves one
// record's history (store.Audit, the vendor history) newest first: without
// it SQLite prefers idx_audit_entity_created for those queries too, and walks
// the whole entity type. idx_audit_entity (entity_type, entity_id) is a prefix
// of the new index, so it is dropped (schema.go no longer creates it).
func upAuditFilterIndex(tx *sql.Tx) error {
	for _, stmt := range []string{
		`UPDATE audit_log SET created_at=datetime(created_at)
		WHERE datetime(created_at) IS NOT NULL AND created_at IS NOT datetime(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_entity_created ON audit_log(entity_type, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_entity_id_created ON audit_log(entity_type, entity_id, created_at)`,
		`DROP INDEX IF EXISTS idx_audit_entity`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

// upPaymentsHeadPaidOnIndex is migration v35, safe to re-run. A one-head
// report lists that head's payments over the whole period; this index reads
// just those, where idx_payments_paid_on would read every head's payments in
// the period.
func upPaymentsHeadPaidOnIndex(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_payments_head_paid_on ON payments(head_id, paid_on)`)
	return err
}

// upVendorNameKey is migration v36 (R3-15). name_key holds NameKey of the
// vendor's name, so the name check and the duplicate-invoice guard treat
// look-alike names (case, NBSP, repeated spaces, invisible characters, width)
// as one vendor. The key needs Unicode normalisation, which SQL cannot do, so
// existing rows are filled here in Go. Stored vendors whose keys collide are
// kept as they are, never merged: each is listed once in the audit log
// (action name_clash) for the admin to rename one. Safe to re-run.
func upVendorNameKey(tx *sql.Tx) error {
	if err := addColumnIfMissing(tx, "vendors", "name_key", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	type vendor struct {
		id        int64
		name, key string
	}
	rows, err := tx.Query(`SELECT id, name, name_key FROM vendors ORDER BY id`)
	if err != nil {
		return err
	}
	var all []vendor
	byKey := map[string][]vendor{}
	stale := map[int64]string{}
	for rows.Next() {
		var v vendor
		var stored string
		if err := rows.Scan(&v.id, &v.name, &stored); err != nil {
			rows.Close()
			return err
		}
		v.key = NameKey(v.name)
		if v.key != stored {
			stale[v.id] = v.key
		}
		all = append(all, v)
		byKey[v.key] = append(byKey[v.key], v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, key := range stale {
		if _, err := tx.Exec(`UPDATE vendors SET name_key=? WHERE id=?`, key, id); err != nil {
			return err
		}
	}
	ctx := context.Background()
	for _, v := range all {
		var twins []string
		for _, other := range byKey[v.key] {
			if other.id != v.id {
				twins = append(twins, fmt.Sprintf("%q (vendor #%d)", other.name, other.id))
			}
		}
		if len(twins) == 0 {
			continue
		}
		var listed bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM audit_log WHERE entity_type='vendor' AND entity_id=? AND action='name_clash')`, v.id).Scan(&listed); err != nil {
			return err
		}
		if listed {
			continue
		}
		id := v.id
		if err := recordAuditTx(ctx, tx, AuditInput{ActorName: "Fervid Budget", Action: "name_clash", EntityType: "vendor", EntityID: &id,
			Summary: fmt.Sprintf("Vendor %q has the same name as %s once case, spacing and invisible characters are ignored. Rename all but one of them: until then each is refused when it is saved, and the duplicate-invoice check treats them as one vendor.",
				v.name, strings.Join(twins, ", "))}); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`CREATE INDEX IF NOT EXISTS idx_vendors_name_key ON vendors(name_key)`)
	return err
}

// upUserNameTwins is migration v50 (R5-11). A new or renamed user may not
// take another user's name once case, spacing and invisible characters are
// ignored (NameKey). Users stored before that rule are kept exactly as they
// are: each user with a twin is listed once in the audit log (action
// name_clash) for the admin to rename. Safe to re-run.
func upUserNameTwins(tx *sql.Tx) error {
	type user struct {
		id          int64
		name, email string
	}
	rows, err := tx.Query(`SELECT id, name, email FROM users ORDER BY id`)
	if err != nil {
		return err
	}
	var all []user
	byKey := map[string][]user{}
	for rows.Next() {
		var u user
		if err := rows.Scan(&u.id, &u.name, &u.email); err != nil {
			rows.Close()
			return err
		}
		all = append(all, u)
		byKey[NameKey(u.name)] = append(byKey[NameKey(u.name)], u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ctx := context.Background()
	for _, u := range all {
		var twins []string
		for _, other := range byKey[NameKey(u.name)] {
			if other.id != u.id {
				twins = append(twins, fmt.Sprintf("%q (%s)", other.name, other.email))
			}
		}
		if len(twins) == 0 {
			continue
		}
		var listed bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM audit_log WHERE entity_type='user' AND entity_id=? AND action='name_clash')`, u.id).Scan(&listed); err != nil {
			return err
		}
		if listed {
			continue
		}
		id := u.id
		if err := recordAuditTx(ctx, tx, AuditInput{ActorName: "Fervid Budget", Action: "name_clash", EntityType: "user", EntityID: &id,
			Summary: fmt.Sprintf("User %q (%s) has the same name as %s once case, spacing and invisible characters are ignored, so approver lists cannot tell them apart. Rename all but one of them, for example with an initial or a surname.",
				u.name, u.email, strings.Join(twins, ", "))}); err != nil {
			return err
		}
	}
	return nil
}

// upCapsIndexes is migration v32, safe to re-run. The request-creation
// throttle counts a requester's requests in the last ten minutes, and the
// upload cap adds up a user's attachments in the last 24 hours, leaving out a
// re-raise's copies of an earlier row for the same stored file. Each of these
// reads one of these indexes instead of the user's whole history.
func upCapsIndexes(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE INDEX IF NOT EXISTS idx_requests_requester_created ON payment_requests(requester_id, created_at);
CREATE INDEX IF NOT EXISTS idx_request_attachments_uploaded ON request_attachments(uploaded_by, created_at);
CREATE INDEX IF NOT EXISTS idx_payment_attachments_uploaded ON payment_attachments(uploaded_by, created_at);
CREATE INDEX IF NOT EXISTS idx_request_attachments_stored ON request_attachments(stored_path);`)
	return err
}

// upInvoiceKey is migration v33 (R2-10). invoice_key holds InvoiceKey of the
// invoice number, so the duplicate warning and the save check match on one
// stored, indexed value instead of lower() in SQL or EqualFold in Go. The key
// needs Unicode normalisation, which SQL cannot do, so existing rows are filled
// here in Go. Safe to re-run: it fills only rows whose key is out of date.
func upInvoiceKey(tx *sql.Tx) error {
	if err := addColumnIfMissing(tx, "payment_requests", "invoice_key", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT id, invoice_no, invoice_key FROM payment_requests WHERE invoice_no<>''`)
	if err != nil {
		return err
	}
	keys := map[int64]string{}
	for rows.Next() {
		var id int64
		var no, key string
		if err := rows.Scan(&id, &no, &key); err != nil {
			rows.Close()
			return err
		}
		if k := InvoiceKey(no); k != key {
			keys[id] = k
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	update, err := tx.Prepare(`UPDATE payment_requests SET invoice_key=? WHERE id=?`)
	if err != nil {
		return err
	}
	defer update.Close()
	for id, k := range keys {
		if _, err := update.Exec(k, id); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`
CREATE INDEX IF NOT EXISTS idx_requests_invoice_key ON payment_requests(vendor_id, invoice_key, invoice_date);
CREATE INDEX IF NOT EXISTS idx_requests_created ON payment_requests(created_at);`)
	return err
}

// upHeadProjectRequestIndexes is migration v28 (R2-20). Retiring a head or
// project lists the open requests filed under it or with a split line on it
// (openOnColumnWhere); these indexes let that read only those rows. Safe to
// re-run.
func upHeadProjectRequestIndexes(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE INDEX IF NOT EXISTS idx_requests_head_status ON payment_requests(head_id, status);
CREATE INDEX IF NOT EXISTS idx_requests_project_status ON payment_requests(project_id, status);
CREATE INDEX IF NOT EXISTS idx_request_splits_head ON request_splits(head_id);
CREATE INDEX IF NOT EXISTS idx_request_splits_project ON request_splits(project_id);`)
	return err
}

// upReraiseLink is migration v27 (R1-7), safe to re-run.
//
// reraised_from_id names the rejected request a request was re-raised from;
// the unique index lets each request be re-raised once. Requests re-raised
// earlier are linked from their "reraise" audit rows, whose after_json names
// the source by number. Where the old code re-raised one request more than
// once, only the first copy is linked.
//
// duplicate_override_reason keeps the reason a requester gave for going ahead
// with a duplicate invoice or statutory period, so a re-raise passes the same
// duplicate checks the original did. Requests raised earlier take it from
// their latest submit row's after_json or, for an edit, from the audit
// summary, the only place an edit recorded it (duplicateNote). As in
// updateRequestTx, a reason covers one invoice or statutory period: a reason
// recorded before a later edit changed any duplicate key (before_json against
// after_json) is not used.
//
// Audit JSON is read only where json_valid says it parses.
// upRequestSubmissionKey adds payment_requests.submission_key: the one-time
// key the new-request form carries. It is unique per requester when set, so a
// double click or a retried post cannot raise the same request twice.
func upRequestSubmissionKey(tx *sql.Tx) error {
	if err := addColumnIfMissing(tx, "payment_requests", "submission_key", "TEXT"); err != nil {
		return err
	}
	_, err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_request_submission ON payment_requests(requester_id, submission_key) WHERE submission_key IS NOT NULL`)
	return err
}

func upReraiseLink(tx *sql.Tx) error {
	for _, c := range []struct{ col, def string }{
		{"reraised_from_id", "INTEGER REFERENCES payment_requests(id)"},
		{"duplicate_override_reason", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumnIfMissing(tx, "payment_requests", c.col, c.def); err != nil {
			return err
		}
	}
	const source = `CASE WHEN json_valid(a.after_json) THEN json_extract(a.after_json, '$.source') END`
	const note = `' — duplicate override: '`
	const reason = `CASE
    WHEN a.action='submit' AND json_valid(a.after_json) THEN COALESCE(json_extract(a.after_json, '$.duplicate_override_reason'), '')
    WHEN a.action='update' AND instr(a.summary, ` + note + `) > 0 THEN substr(a.summary, instr(a.summary, ` + note + `) + length(` + note + `))
    ELSE '' END`
	// An edit row e that changed a key duplicateKeyChanged compares.
	const keyChanged = `e.action='update' AND json_valid(e.before_json) AND json_valid(e.after_json) AND (
    json_extract(e.before_json, '$.VendorID') IS NOT json_extract(e.after_json, '$.VendorID') OR
    json_extract(e.before_json, '$.InvoiceNo') IS NOT json_extract(e.after_json, '$.InvoiceNo') OR
    json_extract(e.before_json, '$.InvoiceDate') IS NOT json_extract(e.after_json, '$.InvoiceDate') OR
    json_extract(e.before_json, '$.StatutoryCategory') IS NOT json_extract(e.after_json, '$.StatutoryCategory') OR
    json_extract(e.before_json, '$.StatutoryPeriod') IS NOT json_extract(e.after_json, '$.StatutoryPeriod'))`
	_, err := tx.Exec(`
UPDATE payment_requests SET reraised_from_id = (
  SELECT src.id FROM audit_log a JOIN payment_requests src ON src.number = ` + source + `
  WHERE a.action='reraise' AND a.entity_type='payment_request' AND a.entity_id=payment_requests.id)
WHERE reraised_from_id IS NULL AND id IN (
  SELECT MIN(a.entity_id) FROM audit_log a JOIN payment_requests src ON src.number = ` + source + `
  WHERE a.action='reraise' AND a.entity_type='payment_request'
  GROUP BY src.id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_requests_reraised_from ON payment_requests(reraised_from_id) WHERE reraised_from_id IS NOT NULL;
UPDATE payment_requests SET duplicate_override_reason = COALESCE((
  SELECT ` + reason + ` FROM audit_log a
  WHERE a.entity_type='payment_request' AND a.entity_id=payment_requests.id AND a.action IN ('submit','update')
    AND (` + reason + `) <> ''
    AND NOT EXISTS (SELECT 1 FROM audit_log e WHERE e.entity_type='payment_request' AND e.entity_id=a.entity_id
      AND e.id > a.id AND ` + keyChanged + `)
  ORDER BY a.id DESC LIMIT 1), '')
WHERE duplicate_override_reason = '';`)
	return err
}

// upPaymentsEnteredByIndex is migration v24: the "my payments" nav badge counts
// a user's unvoided payments on every page, and without this index that read
// every payment row.
func upPaymentsEnteredByIndex(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_payments_entered_by ON payments(entered_by, voided_at)`)
	return err
}

// upRequestListOrderIndex is migration v23. It indexes payment_requests in the
// request lists' order (urgent first, then oldest, then id; see
// requestListQuery), so a page of a list reads its rows off the index instead
// of sorting every matching request first. Safe to re-run.
func upRequestListOrderIndex(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_requests_list_order ON payment_requests(urgent DESC, created_at, id)`)
	return err
}

// upAccountsManagerStatutory is migration v22 (CR-03/05, Accounts review and
// statutory payments). It is additive only and safe to re-run:
//
//   - the review, assignment, statutory and pre-cancel columns on
//     payment_requests, and payments.deductions_total;
//   - the deduction, split and statutory category tables, the categories
//     seeded by code;
//   - the accounts_review_enabled setting, off ("0") unless already set;
//   - every new action for the system Admin role;
//   - the editable "Accounts Manager" role, created only when no role of
//     that name exists, so an administrator's later edits survive a re-run;
//   - the three notification rules after v21's.
func upAccountsManagerStatutory(tx *sql.Tx) error {
	for _, c := range []struct{ table, col, def string }{
		{"payment_requests", "accounts_reviewed_by", "INTEGER REFERENCES users(id)"},
		{"payment_requests", "accounts_reviewed_at", "TEXT"},
		{"payment_requests", "assigned_by", "INTEGER REFERENCES users(id)"},
		{"payment_requests", "assign_note", "TEXT NOT NULL DEFAULT ''"},
		{"payment_requests", "statutory_category", "TEXT NOT NULL DEFAULT ''"},
		{"payment_requests", "statutory_period", "TEXT NOT NULL DEFAULT ''"},
		{"payment_requests", "challan_ref", "TEXT NOT NULL DEFAULT ''"},
		{"payment_requests", "penalty_amount", "INTEGER NOT NULL DEFAULT 0"},
		// The status a request left when its requester asked for cancellation
		// ('approved' or 'accounts_review'), so a declined cancellation
		// returns it there. '' on older rows means 'approved'.
		{"payment_requests", "pre_cancel_status", "TEXT NOT NULL DEFAULT ''"},
		{"payments", "deductions_total", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := addColumnIfMissing(tx, c.table, c.col, c.def); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS request_deductions (
  id INTEGER PRIMARY KEY,
  request_id INTEGER NOT NULL REFERENCES payment_requests(id),
  kind TEXT NOT NULL,
  section TEXT NOT NULL DEFAULT '',
  rate TEXT NOT NULL DEFAULT '',
  amount INTEGER NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  sort_order INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_request_deductions_request ON request_deductions(request_id);

CREATE TABLE IF NOT EXISTS payment_deductions (
  id INTEGER PRIMARY KEY,
  payment_id INTEGER NOT NULL REFERENCES payments(id),
  kind TEXT NOT NULL,
  section TEXT NOT NULL DEFAULT '',
  rate TEXT NOT NULL DEFAULT '',
  amount INTEGER NOT NULL,
  note TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_payment_deductions_payment ON payment_deductions(payment_id);

CREATE TABLE IF NOT EXISTS request_splits (
  id INTEGER PRIMARY KEY,
  request_id INTEGER NOT NULL REFERENCES payment_requests(id),
  project_id INTEGER NOT NULL REFERENCES projects(id),
  head_id INTEGER NOT NULL REFERENCES heads(id),
  amount INTEGER NOT NULL,
  sort_order INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_request_splits_request ON request_splits(request_id);

CREATE TABLE IF NOT EXISTS payment_splits (
  id INTEGER PRIMARY KEY,
  payment_id INTEGER NOT NULL REFERENCES payments(id),
  head_id INTEGER NOT NULL REFERENCES heads(id),
  amount INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_payment_splits_payment ON payment_splits(payment_id);
CREATE INDEX IF NOT EXISTS idx_payment_splits_head ON payment_splits(head_id);

CREATE TABLE IF NOT EXISTS statutory_categories (
  id INTEGER PRIMARY KEY,
  code TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  period_kind TEXT NOT NULL,
  budget_scope TEXT NOT NULL,
  default_authority TEXT NOT NULL DEFAULT '',
  active INTEGER NOT NULL DEFAULT 1,
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_requests_statutory ON payment_requests(type, statutory_category, statutory_period);

INSERT INTO app_settings(key,value) VALUES('accounts_review_enabled','0') ON CONFLICT(key) DO NOTHING;`); err != nil {
		return err
	}
	for i, c := range statutoryCategorySeed {
		if _, err := tx.Exec(`INSERT INTO statutory_categories(code,name,period_kind,budget_scope,default_authority,active,sort_order)
			VALUES(?,?,?,?,?,1,?) ON CONFLICT(code) DO NOTHING`,
			c.Code, c.Name, c.PeriodKind, c.BudgetScope, c.DefaultAuthority, (i+1)*10); err != nil {
			return err
		}
	}
	for _, g := range accountsManagerNewGrants {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO role_permissions(role_id,resource,action)
			SELECT id,?,? FROM roles WHERE is_system=1 AND lower(name)='admin'`, g.Resource, g.Action); err != nil {
			return err
		}
	}
	if err := createAccountsManagerRole(tx); err != nil {
		return err
	}
	return upAccountsManagerNotificationEvents(tx)
}

// accountsManagerNewGrants are the actions v22 adds to the vocabulary; the
// system Admin role is given every one.
var accountsManagerNewGrants = []Grant{
	{"accounts_review", "approve"}, {"accounts_review", "return"},
	{"reservation", "assign"}, {"request", "create_statutory"},
	{"statutory_category", "view"}, {"statutory_category", "edit"},
}

// accountsManagerExtraGrants are what the Accounts Manager role holds on top
// of a copy of the system Accounts role's grants. The Accounts role cannot
// raise requests, so the request grants let the Accounts Manager raise, edit,
// withdraw and re-raise its statutory payments without a second role.
var accountsManagerExtraGrants = []Grant{
	{"accounts_review", "approve"}, {"accounts_review", "return"},
	{"reservation", "assign"}, {"reservation", "reassign"}, {"reservation", "release"},
	{"request", "create_statutory"}, {"statutory_category", "view"},
	{"request", "create"}, {"request", "edit"}, {"request", "withdraw"}, {"request", "reraise"},
	{"payment", "pay_verbal"},
	// Monthly plans and Budgets, read only (v53 adds them to a role created
	// before they were here). Creating, editing and locking stay with Admin.
	{"month", "view"}, {"budget", "view"},
	// Reverse a payment recorded against a request, or correct its
	// reference, mode or remarks; v54 adds it to databases created before it.
	{"payment", "reverse"},
}

// createAccountsManagerRole creates the editable "Accounts Manager" starter
// role: the system Accounts role's grants and data scopes as they stand now,
// plus accountsManagerExtraGrants. It does nothing when a role of that name
// already exists, so it never undoes an administrator's edits.
func createAccountsManagerRole(tx *sql.Tx) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM roles WHERE lower(name)='accounts manager'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	res, err := tx.Exec(`INSERT INTO roles(name,description,is_system) VALUES('Accounts Manager',?,0)`,
		"Review approved requests, record deductions and assign them to Accounts; raise statutory payments.")
	if err != nil {
		return err
	}
	roleID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO role_permissions(role_id,resource,action)
		SELECT ?,rp.resource,rp.action FROM role_permissions rp JOIN roles r ON r.id=rp.role_id
		WHERE r.is_system=1 AND lower(r.name)='accounts'`, roleID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO role_data_scope(role_id,resource,scope)
		SELECT ?,ds.resource,ds.scope FROM role_data_scope ds JOIN roles r ON r.id=ds.role_id
		WHERE r.is_system=1 AND lower(r.name)='accounts'`, roleID); err != nil {
		return err
	}
	for _, g := range accountsManagerExtraGrants {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO role_permissions(role_id,resource,action) VALUES(?,?,?)`, roleID, g.Resource, g.Action); err != nil {
			return err
		}
	}
	return nil
}

// upVerbalApproval is migration v21 (CR-01, paid on verbal approval). It adds
// the verbal-approval columns to payment_requests, gives payment:pay_verbal to
// the system Accounts and Admin roles the way v5 added the reservation grants
// (adding only, so an administrator's changes to a role survive), and seeds
// the two notification rules after v11's. Every step is safe to re-run.
func upVerbalApproval(tx *sql.Tx) error {
	for _, c := range []struct{ col, def string }{
		{"verbal_how", "TEXT NOT NULL DEFAULT ''"},
		{"verbal_on", "TEXT"},
		{"verbal_note", "TEXT NOT NULL DEFAULT ''"},
		{"verbal_recorded_by", "INTEGER REFERENCES users(id)"},
		{"verbal_checked_by", "INTEGER REFERENCES users(id)"},
		{"paid_on_verbal", "INTEGER NOT NULL DEFAULT 0"},
		{"approval_recorded_at", "TIMESTAMP"},
	} {
		if err := addColumnIfMissing(tx, "payment_requests", c.col, c.def); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO role_permissions(role_id,resource,action)
		SELECT id,'payment','pay_verbal' FROM roles WHERE is_system=1 AND lower(name) IN ('accounts','admin')`); err != nil {
		return err
	}
	return upVerbalApprovalNotificationEvents(tx)
}

// upRequestConcernOpen adds payment_requests.concern_open.
func upRequestConcernOpen(tx *sql.Tx) error {
	return addColumnIfMissing(tx, "payment_requests", "concern_open", "INTEGER NOT NULL DEFAULT 0")
}

// upApproverAttachmentView grants attachment:view to the system Manager role,
// so an approver can open the invoice on the request they are deciding.
// Custom roles are left alone. It does nothing if the grant is already there
// or the Manager role has been renamed or removed.
func upApproverAttachmentView(tx *sql.Tx) error {
	var roleID int64
	err := tx.QueryRow(`SELECT id FROM roles WHERE lower(name)='manager' AND is_system=1`).Scan(&roleID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(
		`INSERT INTO role_permissions(role_id,resource,action) VALUES(?,'attachment','view')
		 ON CONFLICT(role_id,resource,action) DO NOTHING`, roleID)
	return err
}

// upPaymentsVendorID records which vendor each payment went to. It adds
// payments.vendor_id (adding a column that defaults to NULL is allowed with
// foreign keys on, so no rebuild is needed), back-fills it from the request
// each payment settles, touching only rows still NULL, and indexes it for
// vendorPaidThisYear. Payments that settle no request stay NULL and are
// matched by payee name instead. Every step is safe to re-run.
func upPaymentsVendorID(tx *sql.Tx) error {
	if err := addColumnIfMissing(tx, "payments", "vendor_id", "INTEGER REFERENCES vendors(id)"); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE payments
		SET vendor_id = (SELECT r.vendor_id FROM payment_requests r WHERE r.id = payments.request_id)
		WHERE vendor_id IS NULL AND request_id IS NOT NULL`); err != nil {
		return err
	}
	_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_payments_vendor ON payments(vendor_id)`)
	return err
}

// upPaymentsHeadNullable rebuilds payments so head_id is nullable, preserving
// every row (including historical payments with request_id NULL), every column
// v4 added, and every index, including the partial unique index
// idx_payments_request that allows at most one payment per request.
//
// Three constraints shape it:
//
//   - PRAGMA foreign_keys rides on the DSN (store.Open) and cannot change
//     inside a transaction, and the migration runner wraps each Up in one.
//     payment_attachments.payment_id references payments, so the rebuild must
//     happen with enforcement live. PRAGMA defer_foreign_keys CAN be set
//     inside a transaction — it postpones any transient violation to COMMIT
//     and resets itself there — and is kept on as the belt. It is not enough
//     on its own, though: SQLite tracks deferred violations as a counter that
//     only DML adjusts, so the violations counted when DROP TABLE implicitly
//     deletes the referenced rows are never cancelled by the later RENAME
//     (DDL), and COMMIT would still refuse. The braces are therefore to stash
//     the payment_attachments rows, empty that table so the DROP sees no
//     child reference and the counter never moves, and restore the rows —
//     ids included — once the rebuilt table is back under its own name.
//
//   - The order is create-new → copy → drop-old → rename-new. Renaming the
//     old table aside first would not work: ALTER TABLE RENAME rewrites the
//     REFERENCES clauses in child tables (verified against this driver, which
//     does so even under PRAGMA legacy_alter_table=ON), so
//     payment_attachments would end up pointing at the temporary name.
//
//   - Columns are copied explicitly by name, never SELECT *, so the copy
//     cannot silently reorder if the source schema drifts.
//
// Guarded by columnNotNull so a re-run against an already-rebuilt table is a
// no-op.
func upPaymentsHeadNullable(tx *sql.Tx) error {
	notNull, err := columnNotNull(tx, "payments", "head_id")
	if err != nil {
		return err
	}
	if !notNull {
		return nil // already rebuilt; re-running is a no-op
	}
	if _, err := tx.Exec(`PRAGMA defer_foreign_keys = ON`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
CREATE TABLE payment_attachments_v8_stash AS
  SELECT id,payment_id,original_name,stored_path,mime_type,size_bytes,uploaded_by,created_at
  FROM payment_attachments;
DELETE FROM payment_attachments;
CREATE TABLE payments_v8 (
  id INTEGER PRIMARY KEY,
  head_id INTEGER REFERENCES heads(id),
  paid_on TEXT NOT NULL,
  amount INTEGER NOT NULL,
  vendor_payee TEXT,
  payment_mode TEXT,
  invoice_no TEXT,
  reference_no TEXT,
  remarks TEXT,
  entered_by INTEGER NOT NULL REFERENCES users(id),
  updated_by INTEGER REFERENCES users(id),
  voided_by INTEGER REFERENCES users(id),
  void_reason TEXT,
  voided_at DATETIME,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  request_id INTEGER REFERENCES payment_requests(id),
  settlement TEXT NOT NULL DEFAULT '',
  partial_reason TEXT NOT NULL DEFAULT ''
);
INSERT INTO payments_v8
  (id,head_id,paid_on,amount,vendor_payee,payment_mode,invoice_no,reference_no,remarks,
   entered_by,updated_by,voided_by,void_reason,voided_at,created_at,updated_at,
   request_id,settlement,partial_reason)
  SELECT id,head_id,paid_on,amount,vendor_payee,payment_mode,invoice_no,reference_no,remarks,
   entered_by,updated_by,voided_by,void_reason,voided_at,created_at,updated_at,
   request_id,settlement,partial_reason
  FROM payments;
DROP TABLE payments;
ALTER TABLE payments_v8 RENAME TO payments;
INSERT INTO payment_attachments
  (id,payment_id,original_name,stored_path,mime_type,size_bytes,uploaded_by,created_at)
  SELECT id,payment_id,original_name,stored_path,mime_type,size_bytes,uploaded_by,created_at
  FROM payment_attachments_v8_stash;
DROP TABLE payment_attachments_v8_stash;
CREATE INDEX IF NOT EXISTS idx_payments_head ON payments(head_id);
CREATE INDEX IF NOT EXISTS idx_payments_paid_on ON payments(paid_on);
CREATE INDEX IF NOT EXISTS idx_payments_voided ON payments(voided_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_payments_request ON payments(request_id) WHERE request_id IS NOT NULL;
`); err != nil {
		return err
	}
	return nil
}

// addDefaultApproverColumn adds users.default_approver_id, the approver
// pre-selected on a user's new requests. Both v1 and v3 call it.
func addDefaultApproverColumn(tx *sql.Tx) error {
	return addColumnIfMissing(tx, "users", "default_approver_id", "INTEGER REFERENCES users(id)")
}

// systemRoleDef is one seeded starter role.
type systemRoleDef struct {
	Name        string
	Description string
	Grants      []Grant
	Scopes      []ScopeGrant
}

// systemRoleDefaults are the seeded starter roles. Admin holds every action in
// the vocabulary.
var systemRoleDefaults = []systemRoleDef{
	{
		Name:        "Requester",
		Description: "Raise and manage your own payment requests.",
		Grants: []Grant{
			{"request", "view"}, {"request", "create"}, {"request", "edit"},
			{"request", "withdraw"}, {"request", "reraise"}, {"request", "comment"},
			// After approval it is too late to withdraw, so the requester asks
			// for cancellation and an approver decides.
			{"request", "cancel"},
			{"attachment", "view"}, {"attachment", "create"},
		},
		Scopes: []ScopeGrant{{"request", "own"}},
	},
	{
		Name:        "Manager",
		Description: "Review and decide on payment requests.",
		Grants: []Grant{
			{"request", "view"}, {"request", "comment"},
			{"approval", "approve"}, {"approval", "reject"}, {"approval", "return"},
			{"approval", "reassign"}, {"approval", "accept_partial"},
			// Decides a requester's cancellation, or cancels an approved
			// request outright with a reason.
			{"approval", "cancel"},
			{"grid", "view"}, {"report", "view"},
		},
		Scopes: []ScopeGrant{{"request", "all"}},
	},
	{
		Name:        "Accounts",
		Description: "Process approved requests and record payments.",
		Grants: []Grant{
			{"request", "view"}, {"request", "comment"},
			{"payment", "view"}, {"payment", "create"}, {"payment", "edit"}, {"payment", "void"},
			{"payment", "process"}, {"payment", "settle"}, {"payment", "mark_partial"}, {"payment", "hold"},
			// Pay an urgent request on the approver's verbal approval (CR-01);
			// v21 adds it to databases seeded before it existed.
			{"payment", "pay_verbal"},
			// Accounts takes work from the queue; reassigning work away from
			// somebody else stays with an administrator.
			{"reservation", "reserve"}, {"reservation", "release"},
			{"attachment", "view"}, {"attachment", "create"},
			{"grid", "view"}, {"report", "view"}, {"report", "export"},
			{"recoverable_report", "view"}, {"recoverable_report", "export"},
			// The vendor's payment destination on the pay screen, read only;
			// v53 adds it to databases seeded before it was here. Editing bank
			// details stays with an administrator.
			{"vendor_bank", "view"},
		},
		Scopes: []ScopeGrant{{"request", "all"}, {"payment", "all"}},
	},
	{
		Name:        "Admin",
		Description: "Full administrative access.",
		Grants:      adminGrants(),
		Scopes:      []ScopeGrant{{"request", "all"}, {"payment", "all"}},
	},
}

// adminGrants is every (resource, action) pair in the vocabulary, in
// resourceOrder.
func adminGrants() []Grant {
	var out []Grant
	for _, res := range resourceOrder {
		for _, act := range resourceActions[res] {
			out = append(out, Grant{res, act})
		}
	}
	return out
}

// seedSystemRoles is idempotent: it upserts each system role by name and resets
// its grants and scopes to the canonical defaults. Only v1 calls it; later
// migrations must add grants instead, so an administrator's changes survive.
func seedSystemRoles(tx *sql.Tx) error {
	for _, def := range systemRoleDefaults {
		var roleID int64
		err := tx.QueryRow(`SELECT id FROM roles WHERE lower(name)=lower(?)`, def.Name).Scan(&roleID)
		switch err {
		case sql.ErrNoRows:
			res, insErr := tx.Exec(`INSERT INTO roles(name,description,is_system) VALUES(?,?,1)`, def.Name, def.Description)
			if insErr != nil {
				return insErr
			}
			if roleID, err = res.LastInsertId(); err != nil {
				return err
			}
		case nil:
			if _, err := tx.Exec(`UPDATE roles SET is_system=1, description=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`, def.Description, roleID); err != nil {
				return err
			}
		default:
			return err
		}
		if _, err := tx.Exec(`DELETE FROM role_permissions WHERE role_id=?`, roleID); err != nil {
			return err
		}
		for _, g := range def.Grants {
			if _, err := tx.Exec(`INSERT INTO role_permissions(role_id,resource,action) VALUES(?,?,?)`, roleID, g.Resource, g.Action); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM role_data_scope WHERE role_id=?`, roleID); err != nil {
			return err
		}
		for _, sc := range def.Scopes {
			if _, err := tx.Exec(`INSERT INTO role_data_scope(role_id,resource,scope) VALUES(?,?,?)`, roleID, sc.Resource, sc.Scope); err != nil {
				return err
			}
		}
	}
	return nil
}

// backfillUserRoles gives every existing user the system role that matches
// their legacy users.role (see systemRoleForLegacy).
func backfillUserRoles(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id, role FROM users`)
	if err != nil {
		return err
	}
	type u struct {
		id   int64
		role string
	}
	var users []u
	for rows.Next() {
		var one u
		if err := rows.Scan(&one.id, &one.role); err != nil {
			rows.Close()
			return err
		}
		users = append(users, one)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, one := range users {
		var roleID int64
		if err := tx.QueryRow(`SELECT id FROM roles WHERE lower(name)=lower(?)`, systemRoleForLegacy(one.role)).Scan(&roleID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO user_roles(user_id,role_id) VALUES(?,?) ON CONFLICT(user_id,role_id) DO NOTHING`, one.id, roleID); err != nil {
			return err
		}
	}
	return nil
}

// systemRoleForLegacy maps the legacy users.role value to a starter role name:
// "admin" becomes Admin, anything else Accounts.
func systemRoleForLegacy(legacyRole string) string {
	if legacyRole == "admin" {
		return "Admin"
	}
	return "Accounts"
}

// assignDefaultRoleTx gives a freshly created user the starter role matching
// their legacy role (see systemRoleForLegacy), so every user resolves to a
// concrete permission set. It does nothing if that role no longer exists.
func assignDefaultRoleTx(ctx context.Context, tx *sql.Tx, userID int64, legacyRole string) error {
	var roleID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM roles WHERE lower(name)=lower(?)`, systemRoleForLegacy(legacyRole)).Scan(&roleID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO user_roles(user_id,role_id) VALUES(?,?) ON CONFLICT(user_id,role_id) DO NOTHING`, userID, roleID)
	return err
}

// ErrDatabaseTooNew refuses a database whose user_version is above the newest
// migration this build knows: a newer build has migrated it, and this one
// would write rows that miss that build's columns and back-fills (JOB-03).
var ErrDatabaseTooNew = errors.New("the database was migrated by a newer build of Fervid Budget")

// migrate creates the base schema (schema.go), then applies every registered
// migration whose Version is greater than the database's current PRAGMA
// user_version, each inside its own transaction, then stamps user_version.
// Re-running against a migrated DB is a no-op. A database newer than the
// newest migration is refused with ErrDatabaseTooNew before any schema or row
// is written. Only its journal mode may change: Open's DSN switches it to WAL
// before migrate runs.
func migrate(db *sql.DB) error {
	var current int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&current); err != nil {
		return fmt.Errorf("read user_version: %w", err)
	}
	if latest := migrations[len(migrations)-1].Version; current > latest {
		return fmt.Errorf("%w: its schema version is %d, and the newest this build knows is %d. Run the newer build, or restore a backup taken before it was deployed", ErrDatabaseTooNew, current, latest)
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		return err
	}
	for _, m := range migrations {
		if m.Version <= current {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if err := m.Up(tx); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
		// PRAGMA cannot be parameterized; the version is a trusted integer literal.
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, m.Version)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("stamp user_version %d: %w", m.Version, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// addColumnIfMissing runs ALTER TABLE table ADD COLUMN col def unless the
// column already exists, so the migration is safe to re-run. def is the column
// definition exactly as it would follow the column name, for example
// "INTEGER NOT NULL DEFAULT 0". table, col and def must be literals from the
// migration itself, never user input.
func addColumnIfMissing(tx *sql.Tx, table, col, def string) error {
	has, err := columnExists(tx, table, col)
	if err != nil || has {
		return err
	}
	_, err = tx.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, col, def))
	return err
}

// tableColumn reads PRAGMA table_info for table and reports whether col exists
// and whether it is NOT NULL.
func tableColumn(tx *sql.Tx, table, col string) (found, notNull bool, err error) {
	rows, err := tx.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, false, err
		}
		if name == col {
			return true, notnull == 1, nil
		}
	}
	return false, false, rows.Err()
}

// columnNotNull reports whether table.col carries a NOT NULL constraint, and
// is an error if the column does not exist. It is the re-run guard for rebuild
// migrations (v8): once the rebuild has happened the constraint is gone and
// the migration is a no-op.
func columnNotNull(tx *sql.Tx, table, col string) (bool, error) {
	found, notNull, err := tableColumn(tx, table, col)
	if err != nil {
		return false, err
	}
	if !found {
		return false, fmt.Errorf("column %s.%s not found", table, col)
	}
	return notNull, nil
}

// columnExists reports whether table.col exists. It guards additive column
// migrations (see addColumnIfMissing).
func columnExists(tx *sql.Tx, table, col string) (bool, error) {
	found, _, err := tableColumn(tx, table, col)
	return found, err
}
