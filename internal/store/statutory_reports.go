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
//
// Listed says the reader's payment access reaches this row (R5). A row that
// is not listed still carries what the totals and tiles need, but its
// RequestID, Number and Reference are blank, so the individual payment never
// leaves the store.
type StatutoryRow struct {
	RequestID                                                                             int64
	Number, Category, CategoryName, Period, Projects, Authority, DueOn, PaidOn, Reference string
	Amount, Penalty                                                                       int64
	State                                                                                 string
	Listed                                                                                bool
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

// StatutoryRegister lists the live statutory payment requests, newest period
// first. from and to ("YYYY-MM", either may be "") bound the period: a month
// period counts in its month, a quarter in its last month and a financial
// year in March. category ("" for all) is a category code. projectID (0 for
// all) keeps requests with a split line on that project, which leaves out the
// categories outside the budget (C13).
//
// Every matching request is returned, so totals and tiles count them all,
// but only the rows access reaches are Listed. With every payment in scope
// that is every row, paid or not. A narrower scope lists a request only once
// one of its live payments is inside the scope: until then there is no
// payment of the reader's to show.
//
// The row's state follows every live payment on the request, but a listed
// row's paid date and bank reference come only from the payments access
// reaches, so a scoped reader never sees a reference someone else entered.
func (s *Store) StatutoryRegister(ctx context.Context, from, to, category string, projectID int64, access PaymentAccess) ([]StatutoryRow, error) {
	listed, args := `1`, []any(nil)
	if !access.View || access.Scope != ScopeAll || access.RequestScope != ScopeAll {
		pred, predArgs := paymentAccessSQL("lp", access)
		listed = `EXISTS(SELECT 1 FROM payments lp WHERE lp.request_id=r.id AND lp.voided_at IS NULL AND ` + pred + `)`
		args = predArgs
	}
	inScope, inScopeArgs := paymentAccessSQL("py", access)
	args = append(append(args, inScopeArgs...), inScopeArgs...)
	q := `SELECT ` + listed + `,r.id,r.number,r.statutory_category,COALESCE(c.name,r.statutory_category),r.statutory_period,r.vendor_payee,
		COALESCE(r.needed_by,''),r.challan_ref,COALESCE(r.approved_amount,r.amount),r.penalty_amount,r.status,
		COALESCE((SELECT MAX(py.paid_on) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL),''),
		COALESCE((SELECT MAX(py.paid_on) FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL AND ` + inScope + `),''),
		COALESCE((SELECT py.reference_no FROM payments py WHERE py.request_id=r.id AND py.voided_at IS NULL AND ` + inScope + `
			ORDER BY py.paid_on DESC,py.id DESC LIMIT 1),'')
		FROM payment_requests r LEFT JOIN statutory_categories c ON c.code=r.statutory_category
		WHERE r.type='statutory' AND r.status NOT IN ` + statutoryUnlisted
	if category != "" {
		q += ` AND r.statutory_category=?`
		args = append(args, category)
	}
	if projectID > 0 {
		q += ` AND EXISTS (SELECT 1 FROM request_splits rs WHERE rs.request_id=r.id AND rs.project_id=?)`
		args = append(args, projectID)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	today := time.Now().Format("2006-01-02")
	var out []StatutoryRow
	for rows.Next() {
		var r StatutoryRow
		var status, lastPaid, ownPaid, ownRef string
		if err := rows.Scan(&r.Listed, &r.RequestID, &r.Number, &r.Category, &r.CategoryName, &r.Period, &r.Authority,
			&r.DueOn, &r.Reference, &r.Amount, &r.Penalty, &status, &lastPaid, &ownPaid, &ownRef); err != nil {
			return nil, err
		}
		if end := periodEndMonth(r.Period); (from != "" && end < from) || (to != "" && end > to) {
			continue
		}
		settled := status == "completed" || status == "completed_partial"
		if settled {
			r.PaidOn = lastPaid
		}
		// The state is the request's own, judged on its settling payment;
		// the tiles count it whoever entered that payment.
		r.State = statutoryState(r.DueOn, r.PaidOn, today)
		if r.Listed {
			if settled {
				r.PaidOn = ownPaid
			}
			if r.Reference == "" {
				r.Reference = ownRef
			}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.fillStatutoryProjects(ctx, out); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := periodEndMonth(out[i].Period), periodEndMonth(out[j].Period)
		if a != b {
			return a > b
		}
		if out[i].DueOn != out[j].DueOn {
			return out[i].DueOn < out[j].DueOn
		}
		return out[i].RequestID < out[j].RequestID
	})
	for i := range out {
		if !out[i].Listed {
			out[i].RequestID, out[i].Number, out[i].Reference = 0, "", ""
		}
	}
	return out, nil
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

// statutoryState is a register row's state (N13): paid on or before the due
// date is on time, after it late; unpaid is due until the due date passes,
// then overdue. A row with no due date is due until paid.
func statutoryState(dueOn, paidOn, today string) string {
	switch {
	case paidOn != "" && (dueOn == "" || paidOn <= dueOn):
		return "paid_on_time"
	case paidOn != "":
		return "paid_late"
	case dueOn == "" || dueOn >= today:
		return "due"
	default:
		return "overdue"
	}
}

// periodEndMonth is the month ("YYYY-MM") a statutory period counts in: a
// month itself, the last month of a quarter (Q1 Apr–Jun … Q4 Jan–Mar), or
// March for a financial year. Anything else is returned unchanged.
func periodEndMonth(period string) string {
	if monthPeriod.MatchString(period) {
		return period
	}
	m := fyPeriod.FindStringSubmatch(period)
	if m == nil {
		return period
	}
	start, _ := strconv.Atoi(m[1])
	switch m[3] {
	case "-Q1":
		return fmt.Sprintf("%04d-06", start)
	case "-Q2":
		return fmt.Sprintf("%04d-09", start)
	case "-Q3":
		return fmt.Sprintf("%04d-12", start)
	}
	return fmt.Sprintf("%04d-03", start+1)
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

// deductionDetailSQL lists one kind's deduction lines over a paid_on range,
// narrowed by the payment access predicate scope. The unary + is there for the
// reason deductionTotalsSQL gives.
func deductionDetailSQL(scope string) string {
	return `SELECT py.id,COALESCE(py.request_id,0),COALESCE(r.number,''),
		COALESCE(NULLIF(v.name,''),NULLIF(py.vendor_payee,''),NULLIF(r.vendor_payee,''),''),
		COALESCE(p.name,''),pd.section,pd.rate,py.paid_on,pd.amount
		FROM payment_deductions pd JOIN payments py ON py.id=pd.payment_id
		LEFT JOIN payment_requests r ON r.id=py.request_id
		LEFT JOIN vendors v ON v.id=COALESCE(py.vendor_id,r.vendor_id)
		LEFT JOIN heads h ON h.id=py.head_id LEFT JOIN projects p ON p.id=h.project_id
		WHERE +py.voided_at IS NULL AND pd.kind=? AND py.paid_on>=? AND py.paid_on<? AND ` + scope + `
		ORDER BY 4,py.paid_on,py.id,pd.id`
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
