// statutory_reports.go builds Reports → Statutory (CR-03/05): the register of
// statutory payment requests, and the monthly comparison of TDS and TCS
// deducted on payments against TDS and TCS paid to the government. Both are
// for reporting only; nothing here matches, enforces or blocks anything (D9).

package store

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// StatutoryRow is one statutory payment request in the register. State is
// paid_on_time, paid_late, due or overdue. Projects is "" for a category
// outside the budget, the project's name for one project, or "N projects".
// PaidOn is the settling payment's date, "" while the request is unsettled.
// Reference is the request's challan reference, otherwise the settling
// payment's reference number.
type StatutoryRow struct {
	RequestID                                                                             int64
	Number, Category, CategoryName, Period, Projects, Authority, DueOn, PaidOn, Reference string
	Amount, Penalty                                                                       int64
	State                                                                                 string
}

// PaymentAccess is what the reader of a report may see of the individual
// payments behind it. The aggregate report permission does not grant
// permission to individual payments: View is the reader's payment:view,
// Scope and ViewerID their payment data scope, and RequestScope their request
// data scope, which a payment against a request must reach too (R3-6).
type PaymentAccess struct {
	View         bool
	Scope        string
	RequestScope string
	ViewerID     int64
}

// paymentAccessSQL is a predicate over the payments row aliased as alias,
// with its bound arguments, that holds when access reaches that payment: the
// payment rule (paymentRuleSQL), and none at all without payment:view.
func paymentAccessSQL(alias string, access PaymentAccess) (string, []any) {
	if !access.View {
		return `0`, nil
	}
	return paymentRuleSQL(alias, access.Scope, access.RequestScope, access.ViewerID)
}

// statutoryUnlisted are the request statuses the register leaves out: the
// request will never be paid.
const statutoryUnlisted = `('rejected','withdrawn','cancelled')`

// StatutoryRegisterOptions filters the register. From and To ("YYYY-MM",
// either may be "") bound the period: a month period counts in its month, a
// quarter in its last month and a financial year in March. Category ("" for
// all) is a category code, and State ("" for all) a register state.
// ProjectID (0 for all) keeps requests with a split line on that project,
// which leaves out the categories outside the budget (C13). Access is the
// reader's payment access. Limit 0 lists every row; otherwise Limit rows from
// Offset.
type StatutoryRegisterOptions struct {
	From, To, Category, State string
	ProjectID                 int64
	Access                    PaymentAccess
	Limit, Offset             int
}

// StatutoryRegisterPage is one page of the register. Rows are the rows the
// reader's payment access reaches. Matched, Amount and Penalty count every
// request the filters match, reached or not; Listed counts those reached,
// which Rows pages through.
type StatutoryRegisterPage struct {
	Rows            []StatutoryRow
	Matched, Listed int
	Amount, Penalty int64
	Offset          int
	Truncated       bool
}

// statutoryEndMonthSQL is the month ("YYYY-MM") r.statutory_period counts in:
// a month itself, the last month of a quarter (Q1 Apr–Jun … Q4 Jan–Mar), or
// March for a financial year. Anything else is itself.
const statutoryEndMonthSQL = `CASE
		WHEN r.statutory_period GLOB 'FY[0-9][0-9][0-9][0-9]-[0-9][0-9]-Q1' THEN substr(r.statutory_period,3,4)||'-06'
		WHEN r.statutory_period GLOB 'FY[0-9][0-9][0-9][0-9]-[0-9][0-9]-Q2' THEN substr(r.statutory_period,3,4)||'-09'
		WHEN r.statutory_period GLOB 'FY[0-9][0-9][0-9][0-9]-[0-9][0-9]-Q3' THEN substr(r.statutory_period,3,4)||'-12'
		WHEN r.statutory_period GLOB 'FY[0-9][0-9][0-9][0-9]-[0-9][0-9]' OR r.statutory_period GLOB 'FY[0-9][0-9][0-9][0-9]-[0-9][0-9]-Q4'
			THEN printf('%04d-03',CAST(substr(r.statutory_period,3,4) AS INTEGER)+1)
		ELSE r.statutory_period END`

// statutoryRegisterSQL selects the live statutory requests opts' period,
// category and project filters match, one row each with the columns listed,
// id, number, category, category_name, period, end_month, authority, due_on,
// challan, amount, penalty, paid_on and state, and its arguments. listed says
// opts.Access reaches the request: with every payment in scope that is every
// request, paid or not, and a narrower scope reaches a request only once one
// of its live payments is inside the scope. paid_on is the settling payment's
// date and state the request's own (N13), judged on every live payment
// whoever entered it, against today: paid on or before the due date is on
// time, after it late; unpaid is due until the due date passes, then overdue,
// and a request with no due date is due until paid.
func statutoryRegisterSQL(opts StatutoryRegisterOptions, today string) (string, []any) {
	listed, args := `1`, []any(nil)
	if a := opts.Access; !a.View || a.Scope != ScopeAll || a.RequestScope != ScopeAll {
		pred, predArgs := paymentAccessSQL("lp", a)
		listed = `EXISTS(SELECT 1 FROM payments lp WHERE lp.request_id=r.id AND lp.voided_at IS NULL AND ` + pred + `)`
		args = append(args, predArgs...)
	}
	// The requests are read once, so the state reads paid_on without its
	// subquery running again for every mention.
	q := `WITH base AS MATERIALIZED (SELECT ` + listed + ` AS listed,r.id AS id,r.number AS number,r.statutory_category AS category,
		COALESCE(c.name,r.statutory_category) AS category_name,r.statutory_period AS period,` + statutoryEndMonthSQL + ` AS end_month,
		r.vendor_payee AS authority,COALESCE(r.needed_by,'') AS due_on,r.challan_ref AS challan,
		COALESCE(r.approved_amount,r.amount) AS amount,r.penalty_amount AS penalty,
		CASE WHEN r.status IN ('completed','completed_partial')
			THEN COALESCE((SELECT MAX(py.paid_on) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL),'') ELSE '' END AS paid_on
		FROM payment_requests r LEFT JOIN statutory_categories c ON c.code=r.statutory_category
		WHERE r.type='statutory' AND r.status NOT IN ` + statutoryUnlisted
	if opts.Category != "" {
		q += ` AND r.statutory_category=?`
		args = append(args, opts.Category)
	}
	if opts.ProjectID > 0 {
		q += ` AND EXISTS (SELECT 1 FROM request_splits rs WHERE rs.request_id=r.id AND rs.project_id=?)`
		args = append(args, opts.ProjectID)
	}
	if opts.From != "" {
		q += ` AND ` + statutoryEndMonthSQL + `>=?`
		args = append(args, opts.From)
	}
	if opts.To != "" {
		q += ` AND ` + statutoryEndMonthSQL + `<=?`
		args = append(args, opts.To)
	}
	q += `) SELECT *,CASE WHEN paid_on<>'' AND (due_on='' OR paid_on<=due_on) THEN 'paid_on_time' WHEN paid_on<>'' THEN 'paid_late'
		WHEN due_on='' OR due_on>=? THEN 'due' ELSE 'overdue' END AS state FROM base`
	args = append(args, today)
	if opts.State != "" {
		q = `SELECT * FROM (` + q + `) WHERE state=?`
		args = append(args, opts.State)
	}
	return q, args
}

// statutoryRegisterSummarySQL counts and totals every request
// statutoryRegisterSQL matches, and those of them access reaches.
func statutoryRegisterSummarySQL(opts StatutoryRegisterOptions, today string) (string, []any) {
	reg, args := statutoryRegisterSQL(opts, today)
	return `SELECT COUNT(*),COALESCE(SUM(listed),0),COALESCE(SUM(amount),0),COALESCE(SUM(penalty),0) FROM (` + reg + `)`, args
}

// statutoryRegisterRowsSQL lists the requests statutoryRegisterSQL matches
// that access reaches, newest period first, then by due date, with the paid
// date and bank reference of the reader's own in-scope payments, so a scoped
// reader never sees a reference someone else entered. With a Limit its last
// two arguments are the limit and offset.
func statutoryRegisterRowsSQL(opts StatutoryRegisterOptions, today string) (string, []any) {
	reg, regArgs := statutoryRegisterSQL(opts, today)
	inScope, inScopeArgs := paymentAccessSQL("py", opts.Access)
	q := `SELECT g.id,g.number,g.category,g.category_name,g.period,g.authority,g.due_on,g.challan,g.amount,g.penalty,g.state,
		CASE WHEN g.paid_on='' THEN '' ELSE COALESCE((SELECT MAX(py.paid_on) FROM payments py WHERE py.request_id=g.id AND py.voided_at IS NULL AND ` + inScope + `),'') END,
		COALESCE((SELECT py.reference_no FROM payments py WHERE py.request_id=g.id AND py.voided_at IS NULL AND ` + inScope + `
			ORDER BY py.paid_on DESC,py.id DESC LIMIT 1),'')
		FROM (` + reg + `) g WHERE g.listed ORDER BY g.end_month DESC,g.due_on,g.id`
	args := append(append(append([]any{}, inScopeArgs...), inScopeArgs...), regArgs...)
	if opts.Limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, opts.Limit, opts.Offset)
	}
	return q, args
}

// StatutoryRegister lists the live statutory payment requests opts matches,
// one page of them when opts has a Limit, with the count and totals of every
// request the filters match. Every filter runs in SQL, so the totals cover
// the whole filter. An Offset past the last row shows the last page, and the
// first when the reader reaches no row at all.
func (s *Store) StatutoryRegister(ctx context.Context, opts StatutoryRegisterOptions) (StatutoryRegisterPage, error) {
	today := time.Now().Format("2006-01-02")
	opts.Offset = max(opts.Offset, 0)
	var page StatutoryRegisterPage
	q, args := statutoryRegisterSummarySQL(opts, today)
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&page.Matched, &page.Listed, &page.Amount, &page.Penalty); err != nil {
		return page, err
	}
	if opts.Limit <= 0 || page.Listed == 0 {
		opts.Offset = 0
	} else if opts.Offset >= page.Listed {
		opts.Offset = (page.Listed - 1) / opts.Limit * opts.Limit
	}
	page.Offset = opts.Offset
	err := s.statutoryRows(ctx, opts, today, func(batch []StatutoryRow) error {
		page.Rows = append(page.Rows, batch...)
		return nil
	})
	page.Truncated = page.Offset+len(page.Rows) < page.Listed
	return page, err
}

// EachStatutoryRow calls fn with every register row opts matches that the
// reader's payment access reaches, in the register's order and with no cap,
// reading them a batch at a time: an export streams them to the response
// instead of holding the whole register in memory (R2-26). opts.Limit and
// opts.Offset are ignored. It stops at fn's first error and returns it.
func (s *Store) EachStatutoryRow(ctx context.Context, opts StatutoryRegisterOptions, fn func(StatutoryRow) error) error {
	opts.Limit, opts.Offset = 0, 0
	return s.statutoryRows(ctx, opts, time.Now().Format("2006-01-02"), func(batch []StatutoryRow) error {
		for _, r := range batch {
			if err := fn(r); err != nil {
				return err
			}
		}
		return nil
	})
}

// statutoryRowsBatch is how many register rows statutoryRows reads before it
// fills their projects and hands them on.
const statutoryRowsBatch = 500

// statutoryRows runs statutoryRegisterRowsSQL for opts and calls fn with the
// rows a batch at a time, their projects filled. fn must not keep the batch.
func (s *Store) statutoryRows(ctx context.Context, opts StatutoryRegisterOptions, today string, fn func([]StatutoryRow) error) error {
	q, args := statutoryRegisterRowsSQL(opts, today)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	batch := make([]StatutoryRow, 0, statutoryRowsBatch)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := s.fillStatutoryProjects(ctx, batch); err != nil {
			return err
		}
		err := fn(batch)
		batch = batch[:0]
		return err
	}
	for rows.Next() {
		var r StatutoryRow
		var ownRef string
		if err := rows.Scan(&r.RequestID, &r.Number, &r.Category, &r.CategoryName, &r.Period, &r.Authority,
			&r.DueOn, &r.Reference, &r.Amount, &r.Penalty, &r.State, &r.PaidOn, &ownRef); err != nil {
			return err
		}
		if r.Reference == "" {
			r.Reference = ownRef
		}
		batch = append(batch, r)
		if len(batch) == statutoryRowsBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return flush()
}

// StatutoryTiles are the register's tiles, over every live statutory
// request whatever the filters and the reader's payment access, as they are
// aggregates only: what falls due this month and is still due, what is
// overdue, and, since the start of the financial year, what was paid late and
// the interest and penalties paid. FirstOverdue and FirstLate are the first
// such request in the register's order, with only Category, CategoryName and
// Period set; zero when there is none.
type StatutoryTiles struct {
	DueCount, OverdueCount, LateCount int
	DueAmount, Penalties              int64
	FirstOverdue, FirstLate           StatutoryRow
}

// StatutoryTiles counts the register's tiles as of now, with the financial
// year starting in fyStart ("YYYY-MM").
func (s *Store) StatutoryTiles(ctx context.Context, now time.Time, fyStart string) (StatutoryTiles, error) {
	q, args := statutoryTilesSQL(now, fyStart)
	var t StatutoryTiles
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&t.DueCount, &t.DueAmount, &t.OverdueCount, &t.LateCount, &t.Penalties,
		&t.FirstOverdue.Category, &t.FirstOverdue.CategoryName, &t.FirstOverdue.Period,
		&t.FirstLate.Category, &t.FirstLate.CategoryName, &t.FirstLate.Period)
	return t, err
}

// statutoryTilesSQL is StatutoryTiles' query and its arguments. A paid date
// is a day, so it is on or after fyStart's first day when it is >= fyStart.
func statutoryTilesSQL(now time.Time, fyStart string) (string, []any) {
	// The tiles never read listed; full access keeps it the constant 1.
	all := PaymentAccess{View: true, Scope: ScopeAll, RequestScope: ScopeAll}
	reg, regArgs := statutoryRegisterSQL(StatutoryRegisterOptions{Access: all}, now.Format("2006-01-02"))
	monthFrom, monthTo := monthBounds(now.Format("2006-01"))
	first := func(where string) string {
		return `(SELECT category,category_name,period FROM reg WHERE ` + where + ` ORDER BY end_month DESC,due_on,id LIMIT 1)`
	}
	q := `WITH reg AS MATERIALIZED (` + reg + `)
		SELECT t.*,COALESCE(o.category,''),COALESCE(o.category_name,''),COALESCE(o.period,''),
			COALESCE(l.category,''),COALESCE(l.category_name,''),COALESCE(l.period,'')
		FROM (SELECT COALESCE(SUM(state='due' AND due_on>=? AND due_on<?),0),
			COALESCE(SUM(CASE WHEN state='due' AND due_on>=? AND due_on<? THEN amount END),0),
			COALESCE(SUM(state='overdue'),0),
			COALESCE(SUM(state='paid_late' AND paid_on>=?),0),
			COALESCE(SUM(CASE WHEN paid_on>=? THEN penalty END),0) FROM reg) t
		LEFT JOIN ` + first(`state='overdue'`) + ` o ON 1
		LEFT JOIN ` + first(`state='paid_late' AND paid_on>=?`) + ` l ON 1`
	args := append(regArgs, monthFrom+"-01", monthTo+"-01", monthFrom+"-01", monthTo+"-01", fyStart, fyStart, fyStart)
	return q, args
}

// fillStatutoryProjects sets each row's Projects from its split lines.
func (s *Store) fillStatutoryProjects(ctx context.Context, rows []StatutoryRow) error {
	if len(rows) == 0 {
		return nil
	}
	index := make(map[int64]int, len(rows))
	ids := make([]string, 0, len(rows))
	for i, r := range rows {
		index[r.RequestID] = i
		ids = append(ids, strconv.FormatInt(r.RequestID, 10))
	}
	// The ids are integers read from the database, so joining them is safe.
	res, err := s.db.QueryContext(ctx, `SELECT rs.request_id,p.name FROM request_splits rs JOIN projects p ON p.id=rs.project_id
		WHERE rs.request_id IN (`+strings.Join(ids, ",")+`) GROUP BY rs.request_id,p.id ORDER BY rs.request_id,MIN(rs.sort_order),MIN(rs.id)`)
	if err != nil {
		return err
	}
	defer res.Close()
	names := map[int64][]string{}
	for res.Next() {
		var id int64
		var name string
		if err := res.Scan(&id, &name); err != nil {
			return err
		}
		names[id] = append(names[id], name)
	}
	if err := res.Err(); err != nil {
		return err
	}
	for id, list := range names {
		r := &rows[index[id]]
		if len(list) == 1 {
			r.Projects = list[0]
		} else {
			r.Projects = fmt.Sprintf("%d projects", len(list))
		}
	}
	return nil
}

// ComparisonRow is one month and kind (tds or tcs) of the comparison.
// Deducted is what payments made that month withheld; Paid is what
// statutory requests for that period paid to the government, less their
// interest or penalty, which is shown on its own in Penalty (C10).
// Difference is Deducted − Paid. DeductionPayments counts the payments
// behind Deducted, PaidBy names the statutory requests behind Paid, and
// DueOn is when that period's payment falls due: the statutory request's due
// date when one was raised, otherwise the statutory default (the 7th of the
// next month; 30 April for March).
type ComparisonRow struct {
	Period, Kind               string
	Deducted, Paid, Difference int64
	Penalty                    int64
	DeductionPayments          int
	PaidBy, DueOn              string
}

// deductionTotalsSQL totals TDS and TCS withheld by month over a paid_on
// range. The unary + keeps the planner on idx_payments_paid_on rather than
// idx_payments_voided, whose NULLs cover every live payment.
const deductionTotalsSQL = `SELECT substr(py.paid_on,1,7),pd.kind,SUM(pd.amount),COUNT(DISTINCT py.id)
		FROM payment_deductions pd JOIN payments py ON py.id=pd.payment_id
		WHERE +py.voided_at IS NULL AND pd.kind IN ('tds','tcs') AND py.paid_on>=? AND py.paid_on<?
		GROUP BY 1,2`

// DeductionComparison compares TDS and TCS deducted with TDS and TCS paid,
// month by month from fromMonth to toMonth ("YYYY-MM", inclusive). Voided
// payments count on neither side. Only months with something deducted or
// paid have a row, newest first, TDS before TCS (D8, D9, C9, C10).
//
// The totals are aggregates and count every payment. PaidBy names individual
// statutory requests, so it lists only those with a live payment that access
// reaches (R5).
func (s *Store) DeductionComparison(ctx context.Context, fromMonth, toMonth string, access PaymentAccess) ([]ComparisonRow, error) {
	byKey := map[string]*ComparisonRow{}
	row := func(period, kind string) *ComparisonRow {
		key := period + "/" + kind
		if byKey[key] == nil {
			byKey[key] = &ComparisonRow{Period: period, Kind: kind}
		}
		return byKey[key]
	}

	_, paidBefore := monthBounds(toMonth)
	ded, err := s.db.QueryContext(ctx, deductionTotalsSQL, fromMonth, paidBefore)
	if err != nil {
		return nil, err
	}
	defer ded.Close()
	for ded.Next() {
		var period, kind string
		var amount int64
		var count int
		if err := ded.Scan(&period, &kind, &amount, &count); err != nil {
			return nil, err
		}
		r := row(period, kind)
		r.Deducted, r.DeductionPayments = amount, count
	}
	if err := ded.Err(); err != nil {
		return nil, err
	}

	inScope, inScopeArgs := paymentAccessSQL("py", access)
	paid, err := s.db.QueryContext(ctx, `SELECT r.number,r.statutory_category,r.statutory_period,r.penalty_amount,COALESCE(r.needed_by,''),
		(SELECT COALESCE(SUM(py.amount),0) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL),
		EXISTS(SELECT 1 FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL AND `+inScope+`)
		FROM payment_requests r
		WHERE r.type='statutory' AND r.statutory_category IN ('tds','tcs') AND r.status NOT IN `+statutoryUnlisted+`
		  AND r.statutory_period BETWEEN ? AND ?
		ORDER BY r.number`, append(inScopeArgs, fromMonth, toMonth)...)
	if err != nil {
		return nil, err
	}
	defer paid.Close()
	dueOn := map[string]string{}
	for paid.Next() {
		var number, kind, period, due string
		var penalty, amount int64
		var listed bool
		if err := paid.Scan(&number, &kind, &period, &penalty, &due, &amount, &listed); err != nil {
			return nil, err
		}
		key := period + "/" + kind
		if due != "" && (dueOn[key] == "" || due < dueOn[key]) {
			dueOn[key] = due
		}
		if amount <= 0 {
			continue
		}
		r := row(period, kind)
		penalty = min(penalty, amount)
		r.Paid += amount - penalty
		r.Penalty += penalty
		if !listed {
			continue
		}
		if r.PaidBy != "" {
			r.PaidBy += ", "
		}
		r.PaidBy += number
	}
	if err := paid.Err(); err != nil {
		return nil, err
	}

	out := make([]ComparisonRow, 0, len(byKey))
	for key, r := range byKey {
		r.Difference = r.Deducted - r.Paid
		r.DueOn = dueOn[key]
		if r.DueOn == "" {
			r.DueOn = statutoryDefaultDue(r.Period)
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Period != out[j].Period {
			return out[i].Period > out[j].Period
		}
		return out[i].Kind > out[j].Kind // "tds" before "tcs"
	})
	return out, nil
}

// statutoryDefaultDue is when TDS or TCS for a month falls due: the 7th of
// the following month, except March's, which is due on 30 April.
func statutoryDefaultDue(period string) string {
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return ""
	}
	if t.Month() == time.March {
		return fmt.Sprintf("%04d-04-30", t.Year())
	}
	return t.AddDate(0, 1, 6).Format("2006-01-02")
}

// DeductionDetailRow is one deduction line behind a comparison row: the
// payment that carried it, its vendor, and the project its head belongs to.
type DeductionDetailRow struct {
	PaymentID, RequestID                           int64
	Number, Vendor, Project, Section, Rate, PaidOn string
	Amount                                         int64
}

// deductionLinesSQL is one kind's deduction lines over a paid_on range,
// narrowed by the payment access predicate scope, unordered and with named
// columns. Its arguments are the kind, the range and then scope's. The unary
// + is there for the reason deductionTotalsSQL gives.
func deductionLinesSQL(scope string) string {
	return `SELECT py.id AS payment_id,COALESCE(py.request_id,0) AS request_id,COALESCE(r.number,'') AS number,
		COALESCE(NULLIF(v.name,''),NULLIF(py.vendor_payee,''),NULLIF(r.vendor_payee,''),'') AS vendor,
		COALESCE(p.name,'') AS project,pd.section AS section,pd.rate AS rate,py.paid_on AS paid_on,pd.amount AS amount,pd.id AS line_id
		FROM payment_deductions pd JOIN payments py ON py.id=pd.payment_id
		LEFT JOIN payment_requests r ON r.id=py.request_id
		LEFT JOIN vendors v ON v.id=COALESCE(py.vendor_id,r.vendor_id)
		LEFT JOIN heads h ON h.id=py.head_id LEFT JOIN projects p ON p.id=h.project_id
		WHERE +py.voided_at IS NULL AND pd.kind=? AND py.paid_on>=? AND py.paid_on<? AND ` + scope
}

// deductionDetailSQL lists deductionLinesSQL's lines by vendor, then date.
func deductionDetailSQL(scope string) string {
	return `SELECT payment_id,request_id,number,vendor,project,section,rate,paid_on,amount
		FROM (` + deductionLinesSQL(scope) + `) ORDER BY vendor,paid_on,payment_id,line_id`
}

// DeductionDetail lists the deduction lines of one kind on payments made in
// one month ("YYYY-MM"), voided payments left out, by vendor then date. Each
// line is an individual payment, so only payments access reaches are listed
// (R5); the comparison's totals come from DeductionComparison instead.
func (s *Store) DeductionDetail(ctx context.Context, period, kind string, access PaymentAccess) ([]DeductionDetailRow, error) {
	scope, scopeArgs := paymentAccessSQL("py", access)
	from, to := monthBounds(period)
	rows, err := s.db.QueryContext(ctx, deductionDetailSQL(scope), append([]any{kind, from, to}, scopeArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeductionDetailRow
	for rows.Next() {
		var d DeductionDetailRow
		if err := rows.Scan(&d.PaymentID, &d.RequestID, &d.Number, &d.Vendor, &d.Project, &d.Section, &d.Rate, &d.PaidOn, &d.Amount); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeductionDrillCap is how many groups, and how many payment lines behind
// them, one drill-down shows (R4-9). The totals count every line, and the CSV
// (DeductionDetail) holds them all.
const DeductionDrillCap = 200

// DeductionGroup is one vendor, project, section and rate's deductions in a
// drill-down: how many payments and lines, and their total.
type DeductionGroup struct {
	Vendor, Project, Section, Rate string
	Payments, Lines                int
	Amount                         int64
}

// DeductionProject is one project's total in a drill-down.
type DeductionProject struct {
	Project string
	Amount  int64
}

// DeductionDrill is the drill-down behind one comparison row. Groups and
// Lines are capped at DeductionDrillCap; the counts and totals are over every
// line the reader's payment access reaches.
type DeductionDrill struct {
	Groups     []DeductionGroup     // the largest groups first
	GroupCount int                  // every group
	LineCount  int                  // every line
	Listed     int64                // every line's amount
	Projects   []DeductionProject   // every project, the largest first
	Lines      []DeductionDetailRow // the shown groups' lines, group by group, then by date
}

// deductionGroupsSQL groups deductionLinesSQL's lines (as d) by vendor,
// project, section and rate, the largest first, with the number of groups.
// Its last argument is the cap.
const deductionGroupsSQL = `SELECT vendor,project,section,rate,COUNT(DISTINCT payment_id),COUNT(*),SUM(amount) AS amount,COUNT(*) OVER ()
		FROM d GROUP BY vendor,project,section,rate ORDER BY amount DESC,vendor,project,section,rate LIMIT ?`

// DeductionDrillDown groups the deduction lines of one kind on payments made
// in one month ("YYYY-MM"), as DeductionDetail lists them, for the
// comparison's drill-down: the largest groups with their totals, every
// project's total, and the lines behind the groups shown, each part capped in
// SQL.
func (s *Store) DeductionDrillDown(ctx context.Context, period, kind string, access PaymentAccess) (DeductionDrill, error) {
	scope, scopeArgs := paymentAccessSQL("py", access)
	from, to := monthBounds(period)
	lines := `WITH d AS (` + deductionLinesSQL(scope) + `) `
	args := append([]any{kind, from, to}, scopeArgs...)
	var drill DeductionDrill

	rows, err := s.db.QueryContext(ctx, lines+deductionGroupsSQL, append(args, DeductionDrillCap)...)
	if err != nil {
		return drill, err
	}
	for rows.Next() {
		var g DeductionGroup
		if err := rows.Scan(&g.Vendor, &g.Project, &g.Section, &g.Rate, &g.Payments, &g.Lines, &g.Amount, &drill.GroupCount); err != nil {
			rows.Close()
			return drill, err
		}
		drill.Groups = append(drill.Groups, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return drill, err
	}

	rows, err = s.db.QueryContext(ctx, lines+`SELECT project,COUNT(*),SUM(amount) AS amount FROM d GROUP BY project ORDER BY amount DESC,project`, args...)
	if err != nil {
		return drill, err
	}
	for rows.Next() {
		var p DeductionProject
		var n int
		if err := rows.Scan(&p.Project, &n, &p.Amount); err != nil {
			rows.Close()
			return drill, err
		}
		drill.Projects = append(drill.Projects, p)
		drill.LineCount += n
		drill.Listed += p.Amount
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return drill, err
	}

	rows, err = s.db.QueryContext(ctx, lines+`, g AS (`+deductionGroupsSQL+`)
		SELECT d.payment_id,d.request_id,d.number,d.vendor,d.project,d.section,d.rate,d.paid_on,d.amount
		FROM d JOIN g ON g.vendor=d.vendor AND g.project=d.project AND g.section=d.section AND g.rate=d.rate
		ORDER BY g.amount DESC,g.vendor,g.project,g.section,g.rate,d.paid_on,d.payment_id,d.line_id LIMIT ?`,
		append(args, DeductionDrillCap, DeductionDrillCap)...)
	if err != nil {
		return drill, err
	}
	defer rows.Close()
	for rows.Next() {
		var d DeductionDetailRow
		if err := rows.Scan(&d.PaymentID, &d.RequestID, &d.Number, &d.Vendor, &d.Project, &d.Section, &d.Rate, &d.PaidOn, &d.Amount); err != nil {
			return drill, err
		}
		drill.Lines = append(drill.Lines, d)
	}
	return drill, rows.Err()
}
