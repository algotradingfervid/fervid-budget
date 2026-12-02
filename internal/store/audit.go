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
// type (and, with entityID > 0, one row of it). Rows of one second are ordered
// by id, so the cut at limit keeps the newest.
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
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	return s.queryAudit(ctx, q, args...)
}

// queryAudit runs query, which selects auditSelectSQL's columns, and reads
// its rows.
func (s *Store) queryAudit(ctx context.Context, query string, args ...any) ([]AuditEntry, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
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
//     reaches the request (requestScopeSQL): CanViewRequest.
//   - A mail_outbox row about a request's email (its before_json names a
//     RequestID) follows the same rule for that request: it copies the
//     email's subject and recipients, which name the request (R5-6). One
//     about no request (a password reset, Retry all) is shown.
//   - A payment row needs payment:view and the payment rule
//     (paymentAccessSQL with RequestScope): a payment scope that reaches the
//     payment and, for a payment against a request, a request scope that
//     reaches that request: the app's userReadsPayment.
//   - Such a row without an id, or whose record is gone, is hidden.
//   - Every other row (budgets, users, settings …) is shown.
//
// The failed-mail list uses the request half too (FailedMail).
type AuditReader struct {
	ViewerID     int64
	RequestView  bool
	RequestScope string
	Payment      PaymentAccess
}

// requestSeenSQL is CanViewRequest as a predicate on the request whose id is
// the SQL expression idExpr, with its bound arguments: request:view and a
// request scope that reaches a request that exists.
func requestSeenSQL(rd AuditReader, idExpr string) (string, []any) {
	if !rd.RequestView {
		return `0`, nil
	}
	inScope, args := requestScopeSQL("r", rd.RequestScope, rd.ViewerID)
	return `EXISTS(SELECT 1 FROM payment_requests r WHERE r.id=` + idExpr + ` AND ` + inScope + `)`, args
}

// mailRequestSQL is the request a mail_outbox audit row's email was about:
// its before_json RequestID, 0 for none, and NULL when before_json is not
// JSON, so such a row matches neither "about no request" nor any request and
// is hidden. json_extract on text that is not JSON would fail the whole
// query; CASE never evaluates it there.
const mailRequestSQL = `(CASE WHEN json_valid(audit_log.before_json) THEN COALESCE(json_extract(audit_log.before_json,'$.RequestID'),0) END)`

// auditReaderSQL is AuditReader's rule as a predicate over audit_log, with its
// bound arguments. Each record is read by its primary key.
func auditReaderSQL(rd AuditReader) (string, []any) {
	requestRow, args := requestSeenSQL(rd, `audit_log.entity_id`)
	mailRow, mailArgs := requestSeenSQL(rd, mailRequestSQL)
	args = append(args, mailArgs...)
	// The payment rule (paymentAccessSQL), with the reader's request scope.
	access := rd.Payment
	access.RequestScope = rd.RequestScope
	payInScope, payArgs := paymentAccessSQL("py", access)
	paymentRow := `EXISTS(SELECT 1 FROM payments py WHERE py.id=audit_log.entity_id AND ` + payInScope + `)`
	args = append(args, payArgs...)
	return `(COALESCE(entity_type,'') NOT IN ('payment','payment_request','mail_outbox')
		OR (entity_type='payment_request' AND ` + requestRow + `)
		OR (entity_type='mail_outbox' AND (before_json IS NULL OR ` + mailRequestSQL + `=0 OR ` + mailRow + `))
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
	cond, args := auditWhere(q, true)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE `+cond, args...).Scan(&total); err != nil {
		return AuditPage{}, err
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	// An offset past the end (a stale or hand-edited URL) shows the last page
	// with rows, without a second count and walk.
	q.Offset = PageOffset(q.Offset, total, q.Limit)
	query, rowArgs := auditPageSQL(q, total)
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

// auditPageSQL is AuditPage's query for the rows matching q, newest first,
// before any window, given the total q matches. An actor filter's page reads
// its rows through idx_audit_actor_created and sorts them while they are at
// most auditActorSortMax; SQLite would otherwise walk an entity type's whole
// index for a rare name, because that index is already in date order. Past
// that, the matches are dense enough that walking the log newest first fills
// the page sooner than sorting them all.
func auditPageSQL(q AuditQuery, total int) (string, []any) {
	query := auditSelectSQL
	seek := true
	if strings.TrimSpace(q.Actor) != "" {
		if seek = total <= auditActorSortMax; seek {
			query += ` INDEXED BY idx_audit_actor_created`
		}
	}
	cond, args := auditWhere(q, seek)
	return query + ` WHERE ` + cond + ` ORDER BY created_at DESC, id DESC`, args
}

// auditActorSortMax is how many rows an actor filter may match for its page
// to read them through idx_audit_actor_created and sort them. Sorting costs
// under a microsecond a row, so 50,000 is some 40 ms (PERF-05).
const auditActorSortMax = 50000

// auditActorNamesSQL lists the distinct actor names on the log that contain
// the bound text, ignoring ASCII case. It hops from one name to the next
// through idx_audit_actor_created, one seek per distinct name, instead of
// reading every row: the log holds a few hundred names and millions of rows.
const auditActorNamesSQL = `WITH RECURSIVE actor_names(name) AS (
	SELECT MIN(actor_name) FROM audit_log
	UNION ALL
	SELECT (SELECT MIN(actor_name) FROM audit_log WHERE actor_name>actor_names.name) FROM actor_names WHERE name IS NOT NULL)
	SELECT name FROM actor_names WHERE instr(lower(name),lower(?))>0`

// auditWhere is AuditPage's filter as a predicate over audit_log, with its
// bound arguments. With actorSeek an actor filter seeks its rows through
// idx_audit_actor_created; without, it tests each row the plan reads, so a
// page can walk idx_audit_created in order.
func auditWhere(q AuditQuery, actorSeek bool) (string, []any) {
	where := []string{"1=1"}
	var args []any
	switch {
	case q.EntityType == "budget_month" && q.EntityID > 0:
		// One month's history is its plan rows and its lock and unlock rows,
		// both keyed by MonthKey. IN seeks idx_audit_entity_id_created once
		// per type; the month's few rows are then sorted.
		where = append(where, "entity_type IN ('budget_month','month_lock')", "entity_id=?")
		args = append(args, q.EntityID)
	case q.EntityType != "":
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
	// The actor filter matches a substring of the stored actor_name, so a
	// renamed person's older rows and rows without an actor id (reminders,
	// failed sign-ins) are found by the name they were written with. SQLite's
	// lower() folds both sides, by the same ASCII-only rule as the other
	// searches' LIKE (QUA-05). The unary + keeps the plan off the actor index
	// (PERF-05).
	if actor := strings.TrimSpace(q.Actor); actor != "" {
		col := "actor_name"
		if !actorSeek {
			col = "+actor_name"
		}
		where = append(where, col+" IN ("+auditActorNamesSQL+")")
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
