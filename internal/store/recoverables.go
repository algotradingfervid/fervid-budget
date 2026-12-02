// recoverables.go covers money that is expected to come back: deposits,
// guarantees and advances raised with the "recoverable" treatment. It holds the
// admin-managed recoverable categories (with their migration and seed) and the
// recoverables register: the list, the dashboard tiles and the grouped totals.
// Every register query applies the viewer's request scope in SQL.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// recoverableCategorySeed is the six default categories. code is the stable
// identity that payment_requests.recoverable_category stores; name is the
// label an admin may rename. The flags match recoverableCategoryRules exactly,
// and TestSeededCategoriesMatchPhase2Rules fails if the two ever drift.
var recoverableCategorySeed = []struct {
	code, name     string
	proj, cp, sort int
}{
	{"employee_advance", "Employee advance", 0, 0, 1},
	{"emd", "EMD", 1, 0, 2},
	{"pbg", "PBG", 1, 0, 3},
	{"icd", "ICD", 0, 1, 4},
	{"security_deposit", "Security deposit", 0, 1, 5},
	{"other", "Other", 0, 0, 6},
}

// upRecoverableCategories is migration v6: it creates the admin-configurable
// recoverable_categories table, seeds the six defaults and links existing
// requests to them. It is idempotent: re-running it on a migrated database
// inserts and re-links nothing.
func upRecoverableCategories(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS recoverable_categories (
  id INTEGER PRIMARY KEY,
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  requires_project INTEGER NOT NULL DEFAULT 0,
  requires_counterparty INTEGER NOT NULL DEFAULT 0,
  active INTEGER NOT NULL DEFAULT 1,
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_recoverable_categories_code ON recoverable_categories(code);
CREATE UNIQUE INDEX IF NOT EXISTS idx_recoverable_categories_name_nocase ON recoverable_categories(lower(name));`); err != nil {
		return err
	}
	for _, c := range recoverableCategorySeed {
		if _, err := tx.Exec(`INSERT INTO recoverable_categories(code,name,requires_project,requires_counterparty,active,sort_order)
			SELECT ?,?,?,?,1,? WHERE NOT EXISTS(SELECT 1 FROM recoverable_categories WHERE code=?)`,
			c.code, c.name, c.proj, c.cp, c.sort, c.code); err != nil {
			return err
		}
	}
	return backfillRecoverableCategoryIDs(tx)
}

// upRecoverableIndexes is migration v31 (PERF-04, PERF-11), safe to re-run.
// idx_requests_recoverable holds only recoverable requests, so the register
// reads about a tenth of payment_requests; it is partial so that no other
// query's plan changes. idx_requests_recoverable_category serves the
// Configuration screen's "In use" counts and the delete guard.
func upRecoverableIndexes(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE INDEX IF NOT EXISTS idx_requests_recoverable ON payment_requests(id) WHERE treatment='recoverable';
CREATE INDEX IF NOT EXISTS idx_requests_recoverable_category ON payment_requests(recoverable_category_id) WHERE recoverable_category_id IS NOT NULL;`)
	return err
}

// backfillRecoverableCategoryIDs sets recoverable_category_id on requests
// written before the categories table existed, matching on the stored category
// code. The register joins on the id, so without this older requests would show
// a blank category. It only fills NULLs, so it never overwrites a later change.
func backfillRecoverableCategoryIDs(tx *sql.Tx) error {
	_, err := tx.Exec(`UPDATE payment_requests
		SET recoverable_category_id = (SELECT rc.id FROM recoverable_categories rc WHERE rc.code = payment_requests.recoverable_category)
		WHERE recoverable_category_id IS NULL
		  AND COALESCE(recoverable_category,'') <> ''
		  AND EXISTS(SELECT 1 FROM recoverable_categories rc WHERE rc.code = payment_requests.recoverable_category)`)
	return err
}

// Requires renders the two per-category field rules as one phrase for the
// Configuration screen. The presentation lives here, not in the template, so a
// category an admin adds later describes itself correctly with no template edit.
func (c RecoverableCategory) Requires() string {
	switch {
	case c.RequiresProject && c.RequiresCounterparty:
		return "Related project and counterparty company"
	case c.RequiresProject:
		return "Related project"
	case c.RequiresCounterparty:
		return "Counterparty company"
	default:
		return "Nothing extra"
	}
}

// categoryCode derives the stable code for a newly added category from its
// name: its letters, combining marks and digits in any script (the vowel signs
// of an Indian script are marks), lower-cased, with an underscore for each run
// of anything else. Existing rows keep the code they were created with, so
// renaming a category never orphans the requests pointing at it.
func categoryCode(name string) string {
	var b strings.Builder
	lastUnderscore := true // trims leading separators
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastUnderscore = false
		case !lastUnderscore:
			b.WriteRune('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}

// freeCategoryCode is base, or base with the first free "_2", "_3" … suffix.
// A renamed category keeps its code, so a new category may take the old name
// (or a name that derives the same code) and still needs a code of its own.
func freeCategoryCode(ctx context.Context, tx *sql.Tx, base string) (string, error) {
	code := base
	for n := 2; ; n++ {
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM recoverable_categories WHERE code=?)`, code).Scan(&taken); err != nil || !taken {
			return code, err
		}
		code = fmt.Sprintf("%s_%d", base, n)
	}
}

// recoverableRules is the rule set validateRequestInput enforces, read from the
// table so a category an admin adds is usable at once. Only active categories
// are included, so deactivating one stops new requests from naming it. It reads
// through q (the database or the caller's transaction).
func recoverableRules(ctx context.Context, q querier) (map[string]recoverableRule, error) {
	cats, err := listRecoverableCategories(ctx, q, true)
	if err != nil {
		return nil, err
	}
	rules := make(map[string]recoverableRule, len(cats))
	for _, c := range cats {
		rules[c.Code] = recoverableRule{RequiresProject: c.RequiresProject, RequiresCounterparty: c.RequiresCounterparty}
	}
	return rules, nil
}

// recoverableCategoryLink resolves a request's category code to the row id
// stored in payment_requests.recoverable_category_id, or nil when the request
// is not recoverable. The register queries join on that id.
func recoverableCategoryLink(ctx context.Context, q rowQuerier, treatment, code string) (any, error) {
	if treatment != "recoverable" || strings.TrimSpace(code) == "" {
		return nil, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM recoverable_categories WHERE code=?`, code).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil // validation already rejected unknown codes
	}
	if err != nil {
		return nil, err
	}
	return id, nil
}

// recoverableCategorySelect reads recoverable_categories rows for
// scanRecoverableCategory.
const recoverableCategorySelect = `SELECT id,code,name,requires_project,requires_counterparty,active,sort_order,created_at
	FROM recoverable_categories`

// scanRecoverableCategory reads one recoverableCategorySelect row.
func scanRecoverableCategory(sc rowScanner) (RecoverableCategory, error) {
	var c RecoverableCategory
	var rp, rc, active int
	if err := sc.Scan(&c.ID, &c.Code, &c.Name, &rp, &rc, &active, &c.SortOrder, &c.CreatedAt); err != nil {
		return c, err
	}
	c.RequiresProject, c.RequiresCounterparty, c.Active = rp == 1, rc == 1, active == 1
	c.Revision = recoverableCategoryRevision(c)
	return c, nil
}

// ListRecoverableCategories lists the categories in display order, only the
// active ones when activeOnly is set.
func (s *Store) ListRecoverableCategories(ctx context.Context, activeOnly bool) ([]RecoverableCategory, error) {
	return listRecoverableCategories(ctx, s.db, activeOnly)
}

// listRecoverableCategories is ListRecoverableCategories through q (the
// database or a transaction).
func listRecoverableCategories(ctx context.Context, q querier, activeOnly bool) ([]RecoverableCategory, error) {
	query := recoverableCategorySelect
	if activeOnly {
		query += ` WHERE active=1`
	}
	query += ` ORDER BY sort_order,name`
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecoverableCategory
	for rows.Next() {
		c, err := scanRecoverableCategory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertRecoverableCategory creates a category (id 0) or updates one, and
// returns its id. A new category's code is derived from its name; an existing
// category keeps its code, because requests resolve their rules by it.
func (s *Store) UpsertRecoverableCategory(ctx context.Context, actor User, id int64, name string, requiresProject, requiresCounterparty, active bool, sortOrder int) (int64, error) {
	return s.UpsertRecoverableCategoryAtRevision(ctx, actor, id, "", name, requiresProject, requiresCounterparty, active, sortOrder)
}

// UpsertRecoverableCategoryAtRevision is UpsertRecoverableCategory from a row
// drawn at revision (RecoverableCategory.Revision): an update from a row
// older than the category is refused with StaleRevisionError and nothing is
// written (ruling R4-3). A blank revision is not checked.
func (s *Store) UpsertRecoverableCategoryAtRevision(ctx context.Context, actor User, id int64, revision, name string, requiresProject, requiresCounterparty, active bool, sortOrder int) (int64, error) {
	name = CleanLine(name)
	if err := checkName("recoverable category", name); err != nil {
		return 0, err
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// A category another admin deleted since the page was opened is reported
	// as gone before its name is compared (ADM-08).
	var before map[string]any
	if id != 0 {
		current, err := scanRecoverableCategory(tx.QueryRowContext(ctx, recoverableCategorySelect+` WHERE id=?`, id))
		if err != nil {
			return 0, notFound(err)
		}
		if err := requireFormRevision("recoverable category", revision, recoverableCategoryRevision(current)); err != nil {
			return 0, err
		}
		before = recoverableCategoryAudit(current.Name, current.RequiresProject, current.RequiresCounterparty, current.Active, current.SortOrder)
	}
	// The name clash is checked here, in the write transaction, with NameKey
	// as every other master's is (R4-4), so a twin that differs only in case,
	// spacing or invisible characters is reported as a taken name.
	taken, err := nameTakenTx(ctx, tx, name, `SELECT name FROM recoverable_categories WHERE id<>?`, id)
	if err != nil {
		return 0, err
	}
	if taken {
		return 0, fmt.Errorf("%w: a recoverable category named %s already exists", ErrDuplicate, name)
	}
	after := recoverableCategoryAudit(name, requiresProject, requiresCounterparty, active, sortOrder)
	// A save that changes nothing writes nothing (R5-11).
	if id != 0 {
		if same, err := sameAudit(before, after); err != nil || same {
			return id, err
		}
	}
	var savedID int64
	action := "update"
	if id == 0 {
		code := categoryCode(name)
		if code == "" {
			return 0, fmt.Errorf("%w: recoverable category name must contain a letter or digit", ErrValidation)
		}
		if code, err = freeCategoryCode(ctx, tx, code); err != nil {
			return 0, err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO recoverable_categories(code,name,requires_project,requires_counterparty,active,sort_order) VALUES(?,?,?,?,?,?)`,
			code, name, boolInt(requiresProject), boolInt(requiresCounterparty), boolInt(active), sortOrder)
		if err != nil {
			return 0, classify(err)
		}
		if savedID, err = res.LastInsertId(); err != nil {
			return 0, err
		}
		action = "create"
	} else {
		// code is deliberately not in the SET list: it is the identity existing
		// requests resolve their field rules by.
		if _, err := tx.ExecContext(ctx, `UPDATE recoverable_categories SET name=?, requires_project=?, requires_counterparty=?, active=?, sort_order=? WHERE id=?`,
			name, boolInt(requiresProject), boolInt(requiresCounterparty), boolInt(active), sortOrder, id); err != nil {
			return 0, classify(err)
		}
		savedID = id
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name, Action: action,
		EntityType: "recoverable_category", EntityID: &savedID, Summary: "Saved recoverable category " + name,
		Before: before, After: after}); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return savedID, nil
}

// recoverableCategoryAudit is a category's editable fields as its audit row
// records them.
func recoverableCategoryAudit(name string, requiresProject, requiresCounterparty, active bool, sortOrder int) map[string]any {
	return map[string]any{"name": name, "requires_project": requiresProject, "requires_counterparty": requiresCounterparty, "active": active, "sort_order": sortOrder}
}

// BuiltIn reports whether c is the Employee advance category, which the
// employee advance request type depends on by its code. It can be deactivated
// but never deleted.
func (c RecoverableCategory) BuiltIn() bool {
	return c.Code == employeeAdvanceCategory
}

// DeleteRecoverableCategory removes a category that no request uses yet, such
// as one added by mistake. The built-in Employee advance category is always
// refused (ADM-15). A category in use is refused with ErrForbidden and
// the number of requests using it; deactivating it is the way to retire it. The
// check runs in the same transaction as the delete, because the database has no
// foreign key that would stop a delete from orphaning requests. The count is
// the same one ListRecoverableCategoriesWithUsage shows as InUse.
func (s *Store) DeleteRecoverableCategory(ctx context.Context, actor User, id int64) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var c RecoverableCategory
	err = tx.QueryRowContext(ctx, `SELECT name,code FROM recoverable_categories WHERE id=?`, id).Scan(&c.Name, &c.Code)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	name := c.Name
	if c.BuiltIn() {
		return fmt.Errorf("%w: %s is built in: employee advance requests depend on it, so it cannot be deleted. Deactivate it instead by unticking Active.", ErrForbidden, name)
	}
	var inUse int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_requests WHERE recoverable_category_id=?`, id).Scan(&inUse); err != nil {
		return err
	}
	if inUse > 0 {
		return fmt.Errorf("%w: %s is used by %d %s — deactivate it instead, so those requests keep their category",
			ErrForbidden, name, inUse, pluralRequests(inUse))
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM recoverable_categories WHERE id=?`, id); err != nil {
		return classify(err)
	}
	if err := recordAuditTx(ctx, tx, AuditInput{ActorID: &actor.ID, ActorName: actor.Name, Action: "delete",
		EntityType: "recoverable_category", EntityID: &id, Summary: "Deleted recoverable category " + name,
		Before: map[string]any{"id": id, "name": name}}); err != nil {
		return err
	}
	return tx.Commit()
}

// pluralRequests is "request" or "requests" for n.
func pluralRequests(n int) string {
	if n == 1 {
		return "request"
	}
	return "requests"
}

// ListRecoverableCategoriesWithUsage lists every category with the number of
// requests that use it, for the configuration screen.
func (s *Store) ListRecoverableCategoriesWithUsage(ctx context.Context) ([]RecoverableCategoryUsage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id,c.code,c.name,c.requires_project,c.requires_counterparty,c.active,c.sort_order,c.created_at,
		(SELECT COUNT(*) FROM payment_requests pr WHERE pr.recoverable_category_id=c.id)
		FROM recoverable_categories c ORDER BY c.sort_order,c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecoverableCategoryUsage
	for rows.Next() {
		var u RecoverableCategoryUsage
		var rp, rc, active int
		if err := rows.Scan(&u.ID, &u.Code, &u.Name, &rp, &rc, &active, &u.SortOrder, &u.CreatedAt, &u.InUse); err != nil {
			return nil, err
		}
		u.RequiresProject, u.RequiresCounterparty, u.Active = rp == 1, rc == 1, active == 1
		u.Revision = recoverableCategoryRevision(u.RecoverableCategory)
		out = append(out, u)
	}
	return out, rows.Err()
}

// recoverableBaseWhere is the single definition of "a live recoverable", shared
// by RecoverableReport, RecoverableMetrics and RecoverableRollups so the
// dashboard totals can never drift from the list underneath them. A request
// that died before any money left never held money, so it is not outstanding.
const recoverableBaseWhere = `pr.treatment='recoverable' AND (pr.status NOT IN ('rejected','cancelled','withdrawn') OR EXISTS(SELECT 1 FROM payments live_pay WHERE live_pay.request_id=pr.id AND live_pay.voided_at IS NULL))`

// recoverableAmount is a recoverable's outstanding balance: what was paid out
// (voided payments excluded) less what came back (recovery events). It uses the
// py and re aliases that recoverableJoins adds.
const recoverableAmount = `COALESCE(py.amount,0)-COALESCE(re.amount,0)`

// recoverableJoins adds, per request, the paid total, first payment id and
// date (py) and the recovered total (re). Payments are summed before the join,
// so a request paid in installments still appears once. Only recoverable
// requests' payments are summed: the CROSS JOIN makes SQLite walk
// idx_requests_recoverable and look each one's payments up by request, rather
// than read every unvoided payment in the ledger (PERF-04).
const recoverableJoins = ` LEFT JOIN (SELECT rq.id AS request_id,MIN(pay.id) AS id,SUM(pay.amount) AS amount,MIN(pay.paid_on) AS paid_on
   FROM payment_requests rq CROSS JOIN payments pay
   WHERE rq.treatment='recoverable' AND pay.request_id=rq.id AND pay.voided_at IS NULL GROUP BY rq.id) py ON py.request_id=pr.id
 LEFT JOIN (SELECT request_id,SUM(amount) AS amount FROM recovery_events GROUP BY request_id) re ON re.request_id=pr.id `

// recoverableCounterparty is who owes the money back: the employee for an
// employee advance, otherwise the counterparty, else the payee.
const recoverableCounterparty = `CASE WHEN pr.type='employee_advance' AND pr.recoverable_category='employee_advance' THEN COALESCE(NULLIF(u.name,''),'Employee') ELSE COALESCE(NULLIF(pr.counterparty,''),NULLIF(pr.vendor_payee,''),'Not recorded') END`

// recoverableScope is the row-visibility half of recoverableBaseWhere: the same
// request data scope the detail page applies, expressed in SQL for the `pr`
// alias so every recoverable read enforces it in the query rather than after
// the fact. The register is a second view over payment_requests, and a row it
// shows whose detail page answers 404, or one it hides whose detail page opens,
// would be a disagreement about who may see what. An unrecognised or empty
// scope reads no rows. See RecoverableViewer.
func recoverableScope(v RecoverableViewer) (string, []any) {
	predicate, args := requestScopeSQL("pr", v.Scope, v.ViewerID)
	return ` AND ` + predicate, args
}

// recoverableAgeing turns a row's payment state and its distance from the
// expected return date into the pill text and pill modifier the register
// renders. days is whole calendar days from "now" to the expected return date
// (negative = overdue).
func recoverableAgeing(paidOn, expectedReturn string, onHold bool, days int) (label, tone string, overdue bool) {
	switch {
	case onHold:
		return "On hold", "hold", false
	case paidOn == "":
		return "Awaiting payment", "approved", false
	case expectedReturn == "":
		return "No fixed date", "neutral", false
	case days < 0:
		if days == -1 {
			return "1 day overdue", "bad", true
		}
		return fmt.Sprintf("%d days overdue", -days), "bad", true
	case days == 0:
		return "Due today", "neutral", false
	default:
		if days == 1 {
			return "1 day to go", "neutral", false
		}
		return fmt.Sprintf("%d days to go", days), "neutral", false
	}
}

// recoverableToday is the date ageing is measured against: opts.AsOf, or
// today when it is zero.
func recoverableToday(opts RecoverableReportOptions) string {
	if opts.AsOf.IsZero() {
		return time.Now().Format("2006-01-02")
	}
	return opts.AsOf.Format("2006-01-02")
}

// recoverableReportFrom is the FROM and WHERE of the register for opts, shared
// by the rows query and the page's count and total so the two always agree.
// Filters combine with AND: one request (RequestID), a payment month range
// (From/To), category, counterparty, an ageing bucket and a free-text search.
func recoverableReportFrom(opts RecoverableReportOptions, today string) (string, []any) {
	scopeClause, args := recoverableScope(opts.Viewer)
	q := ` FROM payment_requests pr
		` + recoverableJoins + `
		LEFT JOIN recoverable_categories rc ON rc.id=pr.recoverable_category_id
		LEFT JOIN projects p ON p.id=pr.project_id
		LEFT JOIN users u ON u.id=pr.requester_id
		LEFT JOIN users pu ON pu.id=pr.processing_by
		WHERE ` + recoverableBaseWhere + scopeClause

	if opts.RequestID > 0 {
		q += ` AND pr.id=?`
		args = append(args, opts.RequestID)
	}
	if from, to, ok := opts.PaidMonthRange(); ok {
		_, paidBefore := monthBounds(to)
		q += ` AND EXISTS(SELECT 1 FROM payments fp WHERE fp.request_id=pr.id AND fp.voided_at IS NULL AND fp.paid_on>=? AND fp.paid_on<?)`
		args = append(args, from, paidBefore)
	}
	if opts.CategoryID > 0 {
		q += ` AND pr.recoverable_category_id=?`
		args = append(args, opts.CategoryID)
	}
	if cp := strings.TrimSpace(opts.Counterparty); cp != "" {
		// NOCASE ignores ASCII case, as lower() did, without lowering every row.
		q += ` AND (` + recoverableCounterparty + `)=? COLLATE NOCASE`
		args = append(args, cp)
	}
	switch opts.Ageing {
	case "outstanding", "overdue", "due30", "later":
		q += ` AND (` + recoverableAmount + `)>0`
	}
	switch opts.Ageing {
	case "overdue":
		// Paid rows only, as recoverableAgeing and RecoverableMetrics decide it:
		// the tile links here, so the filter must list what the tile counts.
		q += ` AND COALESCE(py.paid_on,'') <> '' AND COALESCE(pr.expected_return_date,'') <> '' AND pr.expected_return_date < ?`
		args = append(args, today)
	case "due30":
		q += ` AND COALESCE(pr.expected_return_date,'') <> '' AND pr.expected_return_date >= ?
			AND julianday(pr.expected_return_date) - julianday(?) <= 30`
		args = append(args, today, today)
	case "later":
		q += ` AND (COALESCE(pr.expected_return_date,'') = '' OR julianday(pr.expected_return_date) - julianday(?) > 30)`
		args = append(args, today)
	case "unpaid":
		q += ` AND py.id IS NULL`
	case "recovered":
		q += ` AND py.id IS NOT NULL AND (` + recoverableAmount + `)=0`
	}
	if n := newLikeNeedle(opts.Query); n.text != "" {
		// LIKE ignores ASCII case, as lowering the columns did, with
		// no string function called on every row (R2-25). The payee is
		// matched by the one payee rule (requestPayeeMatchSQL): an employee
		// advance by the employee's current name, never the payee text
		// stored before a rename (r2b-L05). Joiners are ignored when matching
		// (decision 7).
		q += ` AND (` + n.like("pr.number") + ` OR ` + n.like("COALESCE(pr.counterparty,'')") + ` OR ` + n.like("COALESCE(p.name,'')") + ` OR ` + n.like("COALESCE(u.name,'')") + `
 OR ` + requestPayeeMatchSQL("pr", n) + `)`
		for range 7 {
			args = append(args, n.pattern)
		}
	}
	return q, args
}

// PaidMonthRange is the payment-month range the register filters on for
// opts: From and To as YYYY-MM, a lone valid month standing for both ends, in
// order. ok is false when neither is a valid month, and then no range applies.
// The export's audit row names this range, so it records what was applied.
func (opts RecoverableReportOptions) PaidMonthRange() (from, to string, ok bool) {
	from, to = opts.From, opts.To
	if !validMonth(from) && !validMonth(to) {
		return "", "", false
	}
	if !validMonth(from) {
		from = to
	}
	if !validMonth(to) {
		to = from
	}
	if to < from {
		from, to = to, from
	}
	return from, to, true
}

// recoverableReportQuery is the register's rows query for opts: the columns
// RecoverableReport scans, in the order opts.Order picks (by default overdue
// first, then the soonest expected return), and one page of them when
// opts.Limit is set.
func recoverableReportQuery(opts RecoverableReportOptions) (string, []any) {
	return recoverableRowsQuery(opts, false)
}

// recoverableRowsQuery is recoverableReportQuery, and with totals each row
// also carries the count and outstanding total of every row the filter
// matches (window totals, worked out before the LIMIT), so a page needs no
// second pass over the payments.
func recoverableRowsQuery(opts RecoverableReportOptions, totals bool) (string, []any) {
	today := recoverableToday(opts)
	from, fromArgs := recoverableReportFrom(opts, today)
	totalColumns := ""
	if totals {
		totalColumns = `, COUNT(*) OVER (), COALESCE(SUM(` + recoverableAmount + `) OVER (),0)`
	}
	q := `SELECT pr.id, pr.number, COALESCE(rc.name,''), ` + recoverableCounterparty + `, COALESCE(p.name,''),
		` + recoverableAmount + ` AS amt, COALESCE(py.amount,0), COALESCE(re.amount,0),
		COALESCE(py.paid_on,''), COALESCE(pr.expected_return_date,''), COALESCE(pr.repayment_notes,''),
		pr.status, COALESCE(u.name,''), COALESCE(pr.on_hold,0),
		pr.processing_by, COALESCE(pu.name,''), COALESCE(pr.concern_open,0),
		CAST(julianday(COALESCE(NULLIF(pr.expected_return_date,''),?)) - julianday(?) AS INTEGER) AS days` + totalColumns + from
	args := append([]any{today, today}, fromArgs...)
	switch opts.Order {
	case "amount":
		q += ` ORDER BY amt DESC, pr.number`
	case "paid_on":
		q += ` ORDER BY COALESCE(py.paid_on,'') DESC, pr.number`
	case "number":
		q += ` ORDER BY pr.number`
	default:
		// Overdue first, then the soonest expected return; undated rows sort last.
		q += ` ORDER BY CASE WHEN COALESCE(pr.expected_return_date,'') <> '' AND pr.expected_return_date < ? THEN 0 ELSE 1 END,
			COALESCE(NULLIF(pr.expected_return_date,''),'9999-12-31'), pr.number`
		args = append(args, today)
	}
	if opts.Limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, opts.Limit, max(opts.Offset, 0))
	}
	return q, args
}

// RecoverableReportPage is one page of RecoverableReport (opts.Limit rows from
// opts.Offset) with the count and outstanding total of every row the filter
// matches. The count and total come with the rows (see recoverableReportQuery);
// only a page past the end, which has no row to carry them, counts on its own,
// and then the last page is read instead.
func (s *Store) RecoverableReportPage(ctx context.Context, opts RecoverableReportOptions) (RecoverablePage, error) {
	opts.Offset = max(opts.Offset, 0)
	page := RecoverablePage{Offset: opts.Offset, Limit: opts.Limit}
	var err error
	if page.Rows, err = s.recoverableRows(ctx, opts, &page.Total, &page.Outstanding); err != nil {
		return RecoverablePage{}, err
	}
	if len(page.Rows) == 0 && opts.Offset > 0 {
		from, args := recoverableReportFrom(opts, recoverableToday(opts))
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(`+recoverableAmount+`),0)`+from, args...).
			Scan(&page.Total, &page.Outstanding); err != nil {
			return RecoverablePage{}, err
		}
		// Past the end: read the last page instead (R5-7).
		if last := PageOffset(opts.Offset, page.Total, opts.Limit); last < opts.Offset {
			opts.Offset = last
			return s.RecoverableReportPage(ctx, opts)
		}
	}
	page.Truncated = opts.Offset+len(page.Rows) < page.Total
	return page, nil
}

// RecoverableReport lists the recoverables the viewer may see, with what was
// paid out, what has come back, what is outstanding and how the expected return
// date compares to AsOf (today when zero). See recoverableReportFrom for the
// filters and recoverableReportQuery for the order and paging.
func (s *Store) RecoverableReport(ctx context.Context, opts RecoverableReportOptions) ([]RecoverableRow, error) {
	return s.recoverableRows(ctx, opts, nil, nil)
}

// recoverableRows runs the register query for opts. With total and
// outstanding set, it also reads the whole filter's window totals into them.
func (s *Store) recoverableRows(ctx context.Context, opts RecoverableReportOptions, total *int, outstanding *int64) ([]RecoverableRow, error) {
	q, args := recoverableRowsQuery(opts, total != nil)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecoverableRow
	for rows.Next() {
		var r RecoverableRow
		var onHold, concernOpen int
		var processingBy sql.NullInt64
		dest := []any{&r.RequestID, &r.Number, &r.Category, &r.Counterparty, &r.Project, &r.Amount, &r.PaidAmount, &r.RecoveredAmount,
			&r.PaidOn, &r.ExpectedReturnDate, &r.RepaymentNotes, &r.Status, &r.Requester, &onHold,
			&processingBy, &r.ProcessingByName, &concernOpen, &r.DaysToReturn}
		if total != nil {
			dest = append(dest, total, outstanding)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		r.OnHold = onHold == 1
		r.ConcernOpen = concernOpen == 1
		if processingBy.Valid {
			v := processingBy.Int64
			r.ProcessingBy = &v
		}
		r.HasReturnDate = r.ExpectedReturnDate != ""
		if !r.HasReturnDate {
			// The days expression substitutes today for an undated row so
			// julianday never scans NULL into an int; the label says
			// "No fixed date" rather than "Due today".
			r.DaysToReturn = 0
		}
		r.AgeingLabel, r.AgeingTone, r.Overdue = recoverableAgeing(r.PaidOn, r.ExpectedReturnDate, r.OnHold, r.DaysToReturn)
		if r.PaidAmount > 0 && r.Amount == 0 {
			r.AgeingLabel, r.AgeingTone, r.Overdue = "Reconciled", "good", false
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// recoverablePaidInMonthSQL totals the recoverable payments made in a paid_on
// range; the caller appends the viewer's scope. The unary + keeps the planner
// on idx_payments_paid_on rather than idx_payments_voided, whose NULLs cover
// every live payment.
const recoverablePaidInMonthSQL = `SELECT COALESCE(SUM(py.amount),0),COUNT(*) FROM payments py JOIN payment_requests pr ON pr.id=py.request_id
	WHERE +py.voided_at IS NULL AND py.paid_on>=? AND py.paid_on<? AND ` + recoverableBaseWhere

// RecoverableSummary is what the recoverables dashboard shows: the tiles and
// the outstanding balances rolled up by category and by counterparty.
type RecoverableSummary struct {
	Metrics        RecoverableMetrics
	ByCategory     []RecoverableRollup
	ByCounterparty []RecoverableRollup
}

// RecoverableDashboard totals the register for the dashboard: the outstanding
// balance, the part overdue, the part due within 30 days of asOf, what was paid
// out on recoverables in asOf's month, and the outstanding rows grouped by
// category and by counterparty, largest balance first. The tiles and both
// roll-ups come from one query that works out each request's balance once
// (PERF-06), over the rows the "outstanding" list shows (recoverableReportFrom),
// so the tiles, the roll-ups and the lists they link to always agree. Calendar
// ageing stays independent of an operational payment hold.
func (s *Store) RecoverableDashboard(ctx context.Context, asOf time.Time, viewer RecoverableViewer) (RecoverableSummary, error) {
	if asOf.IsZero() {
		asOf = time.Now()
	}
	q, qArgs := recoverableDashboardQuery(viewer, asOf.Format("2006-01-02"))
	rows, err := s.db.QueryContext(ctx, q, qArgs...)
	if err != nil {
		return RecoverableSummary{}, err
	}
	defer rows.Close()
	var out RecoverableSummary
	m := &out.Metrics
	for rows.Next() {
		var kind int
		var r RecoverableRollup
		var overdueCount, due30Count int
		var due30 int64
		if err := rows.Scan(&kind, &r.Label, &r.Detail, &r.Count, &r.Outstanding, &r.Overdue, &overdueCount, &due30, &due30Count, &r.Oldest, &r.ExpectedBack); err != nil {
			return RecoverableSummary{}, err
		}
		switch kind {
		case 0:
			m.OutstandingAmount, m.OutstandingCount = r.Outstanding, r.Count
			m.OverdueAmount, m.OverdueCount = r.Overdue, overdueCount
			m.DueIn30Amount, m.DueIn30Count = due30, due30Count
		case 1:
			out.ByCategory = append(out.ByCategory, r)
		case 2:
			out.ByCounterparty = append(out.ByCounterparty, r)
		}
	}
	if err := rows.Err(); err != nil {
		return RecoverableSummary{}, err
	}
	scope, args := recoverableScope(viewer)
	monthFrom, monthTo := monthBounds(asOf.Format("2006-01"))
	args = append([]any{monthFrom, monthTo}, args...)
	err = s.db.QueryRowContext(ctx, recoverablePaidInMonthSQL+scope, args...).Scan(&m.PaidThisMonthAmount, &m.PaidThisMonthCount)
	if err != nil {
		return RecoverableSummary{}, err
	}
	return out, nil
}

// recoverableDashboardQuery is the one query behind RecoverableDashboard. The
// MATERIALIZED CTE works out each outstanding request's balance and ageing
// once; three aggregates read it:
//   - kind 0, always exactly one row: the tiles;
//   - kind 1: one row per category;
//   - kind 2: one row per counterparty, grouped without ASCII case as the
//     list's counterparty filter matches (QUA-04), labelled with the spelling
//     that sorts first by byte order (MIN), so "PUNE" before "Pune".
//
// Columns: kind, label, detail (a counterparty's distinct categories), count,
// outstanding, overdue amount and count, due-in-30 amount and count, oldest
// payment date and earliest expected return. Overdue counts paid rows only,
// like the overdue list; every row here is paid, since its balance is above 0.
func recoverableDashboardQuery(viewer RecoverableViewer, today string) (string, []any) {
	from, fromArgs := recoverableReportFrom(RecoverableReportOptions{Viewer: viewer, Ageing: "outstanding"}, today)
	const overdue = `ret<>'' AND days<0`
	return `WITH b AS MATERIALIZED (SELECT ` + recoverableAmount + ` AS amt,
			COALESCE(py.paid_on,'') AS paid, COALESCE(pr.expected_return_date,'') AS ret,
			CAST(julianday(COALESCE(NULLIF(pr.expected_return_date,''),?)) - julianday(?) AS INTEGER) AS days,
			COALESCE(NULLIF(rc.name,''),'Uncategorised') AS cat, rc.name AS catname, ` + recoverableCounterparty + ` AS cp` + from + `)
		SELECT 0, '', '', COUNT(*), COALESCE(SUM(amt),0),
			COALESCE(SUM(CASE WHEN ` + overdue + ` THEN amt END),0), COUNT(CASE WHEN ` + overdue + ` THEN 1 END),
			COALESCE(SUM(CASE WHEN ret<>'' AND days BETWEEN 0 AND 30 THEN amt END),0), COUNT(CASE WHEN ret<>'' AND days BETWEEN 0 AND 30 THEN 1 END),
			'', '' FROM b
		UNION ALL
		SELECT 1, cat, '', COUNT(*), SUM(amt), COALESCE(SUM(CASE WHEN ` + overdue + ` THEN amt END),0), 0, 0, 0,
			COALESCE(MIN(NULLIF(paid,'')),''), COALESCE(MIN(NULLIF(ret,'')),'') FROM b GROUP BY cat
		UNION ALL
		SELECT 2, MIN(cp), COALESCE(GROUP_CONCAT(DISTINCT catname),''), COUNT(*), SUM(amt), COALESCE(SUM(CASE WHEN ` + overdue + ` THEN amt END),0), 0, 0, 0,
			COALESCE(MIN(NULLIF(paid,'')),''), COALESCE(MIN(NULLIF(ret,'')),'') FROM b GROUP BY cp COLLATE NOCASE
		ORDER BY 1, 5 DESC, 2`, append([]any{today, today}, fromArgs...)
}
