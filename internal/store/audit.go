// audit.go writes and reads the audit log: one row per change, with who made
// it, a one-line summary and JSON snapshots of the row before and after.

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// execer is what *sql.DB and *sql.Tx have in common for writing, so the audit
// writer works both inside a caller's transaction and on its own.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// writeAudit appends one row to the audit log. Before and After are stored as
// JSON; a nil value is stored as SQL NULL rather than the text "null".
func writeAudit(ctx context.Context, db execer, in AuditInput) error {
	before, _ := json.Marshal(in.Before)
	after, _ := json.Marshal(in.After)
	_, err := db.ExecContext(ctx, `INSERT INTO audit_log(actor_id,actor_name,action,entity_type,entity_id,summary,before_json,after_json,ip) VALUES(?,?,?,?,?,?,?,?,?)`,
		in.ActorID, in.ActorName, in.Action, in.EntityType, in.EntityID, in.Summary, nullJSON(before), nullJSON(after), in.IP)
	return err
}

// recordAuditTx writes an audit row inside tx, so it commits or rolls back with
// the change it describes. Every store writer uses this.
func recordAuditTx(ctx context.Context, tx *sql.Tx, in AuditInput) error {
	return writeAudit(ctx, tx, in)
}

// RecordAudit writes an audit row on its own, for callers outside the store
// whose change is not part of a store transaction.
func (s *Store) RecordAudit(ctx context.Context, in AuditInput) error {
	return writeAudit(ctx, s.db, in)
}

// auditBy starts an audit entry made by actor. The actor id is always recorded,
// even when it is 0: audit_log.actor_id references users, so a write without a
// real actor fails instead of silently recording nobody. entityID may be nil
// for entries that name no single row.
func auditBy(actor User, action, entityType string, entityID *int64, summary string) AuditInput {
	return AuditInput{ActorID: &actor.ID, ActorName: actor.Name, Action: action, EntityType: entityType, EntityID: entityID, Summary: summary}
}

// withChange attaches the before and after snapshots to an audit entry.
func (in AuditInput) withChange(before, after any) AuditInput {
	in.Before, in.After = before, after
	return in
}

// auditSelectSQL reads every AuditEntry column of audit_log rows.
const auditSelectSQL = `SELECT id,actor_id,COALESCE(actor_name,''),action,COALESCE(entity_type,''),entity_id,COALESCE(summary,''),COALESCE(before_json,''),COALESCE(after_json,''),COALESCE(ip,''),created_at FROM audit_log`

// Audit returns the newest limit audit rows, optionally only for one entity
// type (and, with entityID > 0, one row of it).
func (s *Store) Audit(ctx context.Context, entityType string, entityID int64, limit int) ([]AuditEntry, error) {
	q := auditSelectSQL
	var args []any
	if entityType != "" {
		q += ` WHERE entity_type=?`
		args = append(args, entityType)
		if entityID > 0 {
			q += ` AND entity_id=?`
			args = append(args, entityID)
		}
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var a AuditEntry
		if err := rows.Scan(&a.ID, &a.ActorID, &a.ActorName, &a.Action, &a.EntityType, &a.EntityID, &a.Summary, &a.BeforeJSON, &a.AfterJSON, &a.IP, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AuditQuery is every /audit filter, all applied in SQL over the whole log.
// From is inclusive and To exclusive; the zero time leaves that side open.
// Limit 0 returns every matching row. Reader nil reads the whole log.
type AuditQuery struct {
	EntityType string
	EntityID   int64
	Action     string
	// Actor matches a substring of actor_name, ignoring ASCII case.
	Actor  string
	From   time.Time
	To     time.Time
	Limit  int
	Offset int
	Reader *AuditReader
}

// AuditReader is what one reader of the audit log may see of requests and
// payments: their request:view and request scope, and their payment:view and
// payment scope. Rows are hidden, not blanked: a row about a request or a
// payment carries the whole record, so it follows that record's own page.
//
//   - A payment_request row needs request:view and a request scope that
//     reaches the request (requestScopeSQL).
//   - A payment row needs payment:view and the payment rule
//     (paymentAccessSQL with RequestScope): a payment scope that reaches the
//     payment and, for a payment against a request, a request scope that
//     reaches that request: the app's userReadsPayment.
//   - Such a row without an id, or whose record is gone, is hidden.
//   - Every other row (budgets, users, settings …) is shown.
type AuditReader struct {
	ViewerID     int64
	RequestView  bool
	RequestScope string
	Payment      PaymentAccess
}

// auditReaderSQL is AuditReader's rule as a predicate over audit_log, with its
// bound arguments. Each record is read by its primary key.
func auditReaderSQL(rd AuditReader) (string, []any) {
	requestRow, args := `0`, []any(nil)
	if rd.RequestView {
		inScope, scopeArgs := requestScopeSQL("r", rd.RequestScope, rd.ViewerID)
		requestRow = `EXISTS(SELECT 1 FROM payment_requests r WHERE r.id=audit_log.entity_id AND ` + inScope + `)`
		args = scopeArgs
	}
	// The payment rule (paymentAccessSQL), with the reader's request scope.
	access := rd.Payment
	access.RequestScope = rd.RequestScope
	payInScope, payArgs := paymentAccessSQL("py", access)
	paymentRow := `EXISTS(SELECT 1 FROM payments py WHERE py.id=audit_log.entity_id AND ` + payInScope + `)`
	args = append(args, payArgs...)
	return `(COALESCE(entity_type,'') NOT IN ('payment','payment_request')
		OR (entity_type='payment_request' AND ` + requestRow + `)
		OR (entity_type='payment' AND ` + paymentRow + `))`, args
}

// AuditPage is a window onto the matching audit rows with the total the same
// filter matches, so the screen can say what it is not showing.
type AuditPage struct {
	Entries   []AuditEntry
	Total     int
	Offset    int
	Limit     int
	Truncated bool
}

// AuditPage returns one page of the audit rows matching q, newest first, with
// the total the filters match. Every filter is applied in SQL over the whole
// log, so older rows are never hidden from a filter. With a Limit, an Offset
// past the last row shows the last page that has rows.
func (s *Store) AuditPage(ctx context.Context, q AuditQuery) (AuditPage, error) {
	cond, args := auditWhere(q)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE `+cond, args...).Scan(&total); err != nil {
		return AuditPage{}, err
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	// An offset past the end (a stale or hand-edited URL) shows the last page
	// with rows, without a second count and walk.
	if q.Limit > 0 && total > 0 && q.Offset >= total {
		q.Offset = (total - 1) / q.Limit * q.Limit
	}
	query := auditSelectSQL + ` WHERE ` +
		cond + ` ORDER BY created_at DESC, id DESC`
	rowArgs := append([]any{}, args...)
	if q.Limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		rowArgs = append(rowArgs, q.Limit, q.Offset)
	} else {
		q.Offset = 0
	}
	rows, err := s.db.QueryContext(ctx, query, rowArgs...)
	if err != nil {
		return AuditPage{}, err
	}
	defer rows.Close()
	page := AuditPage{Total: total, Offset: q.Offset, Limit: q.Limit}
	for rows.Next() {
		var a AuditEntry
		if err := rows.Scan(&a.ID, &a.ActorID, &a.ActorName, &a.Action, &a.EntityType, &a.EntityID, &a.Summary, &a.BeforeJSON, &a.AfterJSON, &a.IP, &a.CreatedAt); err != nil {
			return AuditPage{}, err
		}
		page.Entries = append(page.Entries, a)
	}
	page.Truncated = page.Offset+len(page.Entries) < total
	return page, rows.Err()
}

// auditWhere is AuditPage's filter as a predicate over audit_log, with its
// bound arguments.
func auditWhere(q AuditQuery) (string, []any) {
	where := []string{"1=1"}
	var args []any
	if q.EntityType != "" {
		where = append(where, "entity_type=?")
		args = append(args, q.EntityType)
		if q.EntityID > 0 {
			where = append(where, "entity_id=?")
			args = append(args, q.EntityID)
		}
	}
	if q.Action != "" {
		where = append(where, "action=?")
		args = append(args, q.Action)
	}
	// SQLite's lower() folds both sides, by the same ASCII-only rule as the
	// other searches' LIKE (QUA-05).
	if actor := strings.TrimSpace(q.Actor); actor != "" {
		where = append(where, "instr(lower(COALESCE(actor_name,'')),lower(?))>0")
		args = append(args, actor)
	}
	// created_at is CURRENT_TIMESTAMP text, "YYYY-MM-DD HH:MM:SS" in UTC, and
	// migration v47 rewrote any row spelled otherwise. So the range compares
	// the raw column and seeks idx_audit_created or idx_audit_entity_created,
	// where datetime(created_at) read the whole log (R4 PERF-04).
	if !q.From.IsZero() {
		where = append(where, "created_at>=?")
		args = append(args, q.From.UTC().Format(time.DateTime))
	}
	if !q.To.IsZero() {
		where = append(where, "created_at<?")
		args = append(args, q.To.UTC().Format(time.DateTime))
	}
	if q.Reader != nil {
		pred, predArgs := auditReaderSQL(*q.Reader)
		where = append(where, pred)
		args = append(args, predArgs...)
	}
	return strings.Join(where, " AND "), args
}
