// accounts_manager_types.go holds the types and small helpers that Accounts
// review, deductions and statutory payments (CR-03/05) share: deduction lines,
// statutory split lines, the statutory category master, period checks and the
// switch that turns Accounts review on.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"

	"fervidbudget/internal/money"
)

// SettingAccountsReview is the app setting that turns Accounts review on
// ("1") or off ("0", the default). While it is off, a manager's approval
// works exactly as before.
const SettingAccountsReview = "accounts_review_enabled"

// AccountsReviewEnabled reports whether every manager approval now goes to
// Accounts review first.
func (s *Store) AccountsReviewEnabled(ctx context.Context) (bool, error) {
	v, err := s.AppSetting(ctx, SettingAccountsReview)
	return v == "1", err
}

// SettingSelfReviewException is the app setting ("1" on, "0" off, the
// default) that lets an Accounts Manager complete the Accounts review of a
// request they approved, with a reason that is recorded and told to the
// administrators: the separation-of-duties exception for Accounts review. It
// never lets the person who raised a request review it.
const SettingSelfReviewException = "accounts_review_self_exception"

// SelfReviewExceptionEnabled reports whether SettingSelfReviewException is on.
func (s *Store) SelfReviewExceptionEnabled(ctx context.Context) (bool, error) {
	v, err := s.AppSetting(ctx, SettingSelfReviewException)
	return v == "1", err
}

// Deduction is one amount withheld from a payment: TDS, TCS, GST or another
// kind, with an optional section (for example "194C"), rate and note.
// Amount is in paise.
type Deduction struct {
	Kind, Section, Rate, Note string
	Amount                    int64
}

// deductionKinds are the kinds a Deduction may have.
var deductionKinds = map[string]bool{"tds": true, "tcs": true, "gst": true, "other": true}

// MsgLineTooLarge refuses a deduction or split line above money.MaxAmount,
// the cap on any one financial entry.
const MsgLineTooLarge = "No single line can be more than ₹100 crore."

// addLine adds one line's amount to a running total of lines, refusing a line
// above money.MaxAmount and a total that would overflow int64. Without these,
// lines near MaxInt64 wrap the total round to a small number that passes the
// "adds up" and "leaves something to transfer" checks.
func addLine(total, amount int64) (int64, error) {
	if amount > money.MaxAmount {
		return 0, fmt.Errorf("%w: %s", ErrValidation, MsgLineTooLarge)
	}
	// Backstop: with every line capped at MaxAmount it would take some 92
	// million lines to overflow, so real input never reaches this. It stays
	// so the sum is safe on its own, whatever the cap becomes.
	if amount > 0 && total > math.MaxInt64-amount {
		return 0, fmt.Errorf("%w: The lines add up to more than the app can hold.", ErrValidation)
	}
	return total + amount, nil
}

// ValidateDeductions checks deduction lines against the gross amount they are
// withheld from: every kind is known, every amount is above zero and within
// the entry cap, and the lines leave something to transfer. An empty list is
// valid.
func ValidateDeductions(gross int64, ds []Deduction) error {
	var total int64
	for _, d := range ds {
		if !deductionKinds[d.Kind] {
			return fmt.Errorf("%w: Choose TDS, TCS, GST or Other for each deduction.", ErrValidation)
		}
		if d.Amount <= 0 {
			return fmt.Errorf("%w: Each deduction needs an amount above zero.", ErrValidation)
		}
		var err error
		if total, err = addLine(total, d.Amount); err != nil {
			return err
		}
	}
	if len(ds) > 0 && total >= gross {
		return fmt.Errorf("%w: The deductions leave nothing to transfer.", ErrValidation)
	}
	return nil
}

// DeductionsTotal is the sum of the lines' amounts.
func DeductionsTotal(ds []Deduction) int64 {
	var total int64
	for _, d := range ds {
		total += d.Amount
	}
	return total
}

// Split is one project line of a statutory payment request: the project and
// head charged and the amount, with their names joined in for display.
type Split struct {
	ProjectID, HeadID, Amount int64
	ProjectName, HeadName     string
}

// StatutoryCategory is one row of the statutory category master. Code,
// PeriodKind ("month" or "quarter_or_fy") and BudgetScope ("split" or
// "outside") are fixed rules; the name, default authority, active flag and
// sort order are editable.
type StatutoryCategory struct {
	ID                                                    int64
	Code, Name, PeriodKind, BudgetScope, DefaultAuthority string
	Active                                                bool
	SortOrder                                             int
	// Revision is the row's revision on the Configuration screen (R4-3).
	Revision string
}

// CountsInBudget reports whether a payment in this category is charged to
// project heads through its split lines (EPF, ESI, professional tax). The
// others (TDS, TCS, GST, income tax) never count as budget spend.
func (c StatutoryCategory) CountsInBudget() bool {
	return c.BudgetScope == "split"
}

// statutoryCategorySeed is what v22 seeds, in sort order.
var statutoryCategorySeed = []StatutoryCategory{
	{Code: "tds", Name: "TDS — tax deducted at source", PeriodKind: "month", BudgetScope: "outside", DefaultAuthority: "Income Tax Department (TDS)"},
	{Code: "tcs", Name: "TCS — tax collected at source", PeriodKind: "month", BudgetScope: "outside", DefaultAuthority: "Income Tax Department (TCS)"},
	{Code: "gst", Name: "GST", PeriodKind: "month", BudgetScope: "outside", DefaultAuthority: "GST — Government of India"},
	{Code: "epf", Name: "EPF — provident fund", PeriodKind: "month", BudgetScope: "split", DefaultAuthority: "EPFO"},
	{Code: "esi", Name: "ESI", PeriodKind: "month", BudgetScope: "split", DefaultAuthority: "ESIC"},
	{Code: "pt", Name: "Professional tax", PeriodKind: "month", BudgetScope: "split", DefaultAuthority: "Professional Tax — State Government"},
	{Code: "income_tax", Name: "Income tax", PeriodKind: "quarter_or_fy", BudgetScope: "outside", DefaultAuthority: "Income Tax Department"},
}

var (
	monthPeriod = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)
	fyPeriod    = regexp.MustCompile(`^FY(\d{4})-(\d{2})(-Q[1-4])?$`)
)

// ValidPeriod reports whether period is a valid period for a category's
// period kind: "2026-10" for "month"; "FY2026-27" (a financial year) or
// "FY2026-27-Q3" (a quarter of it) for "quarter_or_fy", where the second year
// must follow the first. No period starts before 2000 (R3-15), so a year
// typed as "26" (0026) is refused rather than filed outside every
// financial-year view.
func ValidPeriod(kind, period string) bool {
	switch kind {
	case "month":
		return monthPeriod.MatchString(period) && period >= minPeriodYear
	case "quarter_or_fy":
		m := fyPeriod.FindStringSubmatch(period)
		if m == nil || m[1] < minPeriodYear {
			return false
		}
		start, _ := strconv.Atoi(m[1])
		end, _ := strconv.Atoi(m[2])
		return end == (start+1)%100
	}
	return false
}

// PeriodBeyondNextFY reports whether a valid period lies after the financial
// year that follows the one now falls in (April to March, on the app's local
// clock): in November 2026, "2028-03" and "FY2027-28" are the latest allowed
// (R3-15). ValidPeriod stays clock-free. Only writers apply this: a stored
// period is shown and opened in the reports whatever its year.
func PeriodBeyondNextFY(period string, now time.Time) bool {
	now = now.In(time.Local)
	next := now.Year() + 1 // the start year of the next financial year
	if now.Month() < time.April {
		next--
	}
	if m := fyPeriod.FindStringSubmatch(period); m != nil {
		start, err := strconv.Atoi(m[1])
		return err != nil || start > next
	}
	return period > fmt.Sprintf("%04d-03", next+1)
}

// minPeriodYear is the first year a statutory period may start in. The
// patterns fix the year at four digits, so it compares as text.
const minPeriodYear = "2000"

// RequestDeductions lists a request's deduction lines in their saved order.
func (s *Store) RequestDeductions(ctx context.Context, requestID int64) ([]Deduction, error) {
	return queryDeductions(ctx, s.db, `SELECT kind,section,rate,note,amount FROM request_deductions
		WHERE request_id=? ORDER BY sort_order,id`, requestID)
}

// PaymentDeductions lists the deduction lines a payment carried.
func (s *Store) PaymentDeductions(ctx context.Context, paymentID int64) ([]Deduction, error) {
	return queryDeductions(ctx, s.db, `SELECT kind,section,rate,note,amount FROM payment_deductions
		WHERE payment_id=? ORDER BY id`, paymentID)
}

// queryDeductions reads deduction rows selected as kind,section,rate,note,amount.
func queryDeductions(ctx context.Context, q querier, query string, args ...any) ([]Deduction, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Deduction
	for rows.Next() {
		var d Deduction
		if err := rows.Scan(&d.Kind, &d.Section, &d.Rate, &d.Note, &d.Amount); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RequestSplits lists a statutory request's project lines in their saved
// order, with the project and head names.
func (s *Store) RequestSplits(ctx context.Context, requestID int64) ([]Split, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rs.project_id,rs.head_id,rs.amount,COALESCE(p.name,''),COALESCE(h.name,'')
		FROM request_splits rs LEFT JOIN projects p ON p.id=rs.project_id LEFT JOIN heads h ON h.id=rs.head_id
		WHERE rs.request_id=? ORDER BY rs.sort_order,rs.id`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Split
	for rows.Next() {
		var sp Split
		if err := rows.Scan(&sp.ProjectID, &sp.HeadID, &sp.Amount, &sp.ProjectName, &sp.HeadName); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

const statutoryCategorySelect = `SELECT id,code,name,period_kind,budget_scope,default_authority,active,sort_order FROM statutory_categories`

// scanStatutoryCategory reads one statutoryCategorySelect row.
func scanStatutoryCategory(sc rowScanner) (StatutoryCategory, error) {
	var c StatutoryCategory
	var active int
	err := sc.Scan(&c.ID, &c.Code, &c.Name, &c.PeriodKind, &c.BudgetScope, &c.DefaultAuthority, &active, &c.SortOrder)
	c.Active = active == 1
	c.Revision = statutoryCategoryRevision(c)
	return c, err
}

// ListStatutoryCategories lists the statutory categories in sort order, only
// the active ones when activeOnly is set.
func (s *Store) ListStatutoryCategories(ctx context.Context, activeOnly bool) ([]StatutoryCategory, error) {
	q := statutoryCategorySelect
	if activeOnly {
		q += ` WHERE active=1`
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY sort_order,name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StatutoryCategory
	for rows.Next() {
		c, err := scanStatutoryCategory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// StatutoryCategoryByCode loads one category, active or not, or ErrNotFound.
func (s *Store) StatutoryCategoryByCode(ctx context.Context, code string) (StatutoryCategory, error) {
	c, err := scanStatutoryCategory(s.db.QueryRowContext(ctx, statutoryCategorySelect+` WHERE code=?`, code))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}
