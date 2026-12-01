// statutory_request.go holds the rules for a statutory payment request
// (CR-03/05): a tax or contribution owed to the government, raised by the
// Accounts Manager or an admin and approved by management like any request.
//
// A category that counts in the budget (EPF, ESI, professional tax) is
// charged through one or more split lines (project, head, amount) that add up
// to the amount; the request row carries the first line's project and head
// for display only. A category outside the budget (TDS, TCS, GST, income tax)
// has no lines and no project or head at all. The writers in requests.go and
// request_transitions.go call validateStatutoryTx, the duplicate guard and
// replaceRequestSplitsTx inside their write transactions.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"fervidbudget/internal/money"
)

// statutoryShortNames are the short names of the seeded categories, used in
// titles, list pills and messages ("TDS for October 2026"). Codes never
// change, so a renamed category keeps its short name.
var statutoryShortNames = map[string]string{
	"tds": "TDS", "tcs": "TCS", "gst": "GST", "epf": "EPF", "esi": "ESI",
	"pt": "Professional tax", "income_tax": "Income tax",
}

// StatutoryShortName is a category's short name: "TDS" for "tds". An unknown
// code is returned as it is.
func StatutoryShortName(code string) string {
	if n, ok := statutoryShortNames[code]; ok {
		return n
	}
	return code
}

// StatutoryPeriodLabel writes a statutory period for people: "October 2026"
// (short: "Oct 2026") for a month, "FY 2026-27" for a financial year and
// "Q3 FY 2026-27" for a quarter. Anything else is returned unchanged.
func StatutoryPeriodLabel(period string, short bool) string {
	if monthPeriod.MatchString(period) {
		t, err := time.Parse("2006-01", period)
		if err != nil {
			return period
		}
		if short {
			return t.Format("Jan 2006")
		}
		return t.Format("January 2006")
	}
	if m := fyPeriod.FindStringSubmatch(period); m != nil {
		fy := "FY " + m[1] + "-" + m[2]
		if m[3] != "" {
			return strings.TrimPrefix(m[3], "-") + " " + fy
		}
		return fy
	}
	return period
}

// MaxSplitLines is how many project lines one statutory request may have.
// It keeps the form, which offers every head on each line, a bounded size.
const MaxSplitLines = 50

// MsgTooManySplitLines refuses a statutory request with more lines than that.
var MsgTooManySplitLines = fmt.Sprintf("A statutory payment can be split across at most %d project lines.", MaxSplitLines)

// SplitTotalError refuses split lines that do not add up to the request's
// amount. It is a validation error whose figures the form shows in its
// banner.
type SplitTotalError struct{ Lines, Amount int64 }

func (e *SplitTotalError) Error() string {
	gap := e.Amount - e.Lines
	fix := "Add " + money.FormatPaise(gap) + " to a line, or add another project."
	if gap < 0 {
		fix = "Take " + money.FormatPaise(-gap) + " off the lines."
	}
	return fmt.Sprintf("%s: The project lines add up to %s. They must equal the amount, %s. %s",
		ErrValidation, money.FormatPaise(e.Lines), money.FormatPaise(e.Amount), fix)
}

func (e *SplitTotalError) Unwrap() error { return ErrValidation }

// StatutoryDuplicateError is the duplicate warning for a statutory request:
// the same category and period (and, for split categories, the same
// projects) is already live. An override reason of at least 10 characters
// lets it through. Msg names the matching request, MatchID; a screen shows
// it only to a reader who may open that request.
type StatutoryDuplicateError struct {
	Msg     string
	MatchID int64
}

func (e *StatutoryDuplicateError) Error() string { return ErrValidation.Error() + ": " + e.Msg }
func (e *StatutoryDuplicateError) Unwrap() error { return ErrValidation }

// statutoryRefusal is a plain statutory validation error.
func statutoryRefusal(msg string) error { return fmt.Errorf("%w: %s", ErrValidation, msg) }

// validateStatutoryTx checks a statutory request inside the writer's
// transaction: the requester may raise one, the category is active, the
// period fits the category, the authority and due date are given, the
// penalty is within the amount, and the split lines match the category's
// budget scope. It runs after prepareRequestInput, so in has been scrubbed
// and in.RequesterID is the actor. Other types pass untouched.
func validateStatutoryTx(ctx context.Context, tx *sql.Tx, in *RequestInput) error {
	if in.Type != "statutory" {
		return nil
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users u
 JOIN user_roles ur ON ur.user_id=u.id
 JOIN role_permissions rp ON rp.role_id=ur.role_id
 WHERE u.id=? AND u.active=1 AND rp.resource='request' AND rp.action='create_statutory'`, in.RequesterID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: only an Accounts Manager or an administrator can raise a statutory payment", ErrForbidden)
	}
	cat, err := scanStatutoryCategory(tx.QueryRowContext(ctx, statutoryCategorySelect+` WHERE code=?`, in.StatutoryCategory))
	if errors.Is(err, sql.ErrNoRows) {
		return statutoryRefusal("choose a statutory category")
	}
	if err != nil {
		return err
	}
	if !cat.Active {
		return statutoryRefusal("that statutory category has been retired — choose one that is still in use")
	}
	if !ValidPeriod(cat.PeriodKind, in.StatutoryPeriod) {
		if cat.PeriodKind == "month" {
			return statutoryRefusal("choose the month the period belongs to")
		}
		return statutoryRefusal("choose the financial year or quarter the period belongs to")
	}
	if PeriodBeyondNextFY(in.StatutoryPeriod, time.Now()) {
		return statutoryRefusal("the period can't be later than the next financial year")
	}
	if strings.TrimSpace(in.VendorPayee) == "" {
		return statutoryRefusal("say which authority is paid")
	}
	if !validDate(in.NeededBy) {
		return statutoryRefusal("enter the date it is due by")
	}
	// The due date may be in the past (R2-8a), but not before 2000 (R3-15).
	if in.NeededBy < "2000-01-01" {
		return statutoryRefusal("the due date can't be before 1 January 2000")
	}
	if in.PenaltyAmount < 0 {
		return statutoryRefusal("interest or penalty can't be negative")
	}
	if in.PenaltyAmount > in.Amount {
		return statutoryRefusal("Interest or penalty can't be more than the amount.")
	}
	if !cat.CountsInBudget() {
		if len(in.Splits) > 0 || in.ProjectID > 0 || in.HeadID > 0 {
			return statutoryRefusal(StatutoryShortName(cat.Code) + " is outside the budget, so it is not split across projects")
		}
		return nil
	}
	if len(in.Splits) == 0 {
		return statutoryRefusal(StatutoryShortName(cat.Code) + " counts on the project budgets — split it across at least one project")
	}
	if len(in.Splits) > MaxSplitLines {
		return statutoryRefusal(MsgTooManySplitLines)
	}
	var total int64
	for i, sp := range in.Splits {
		if sp.ProjectID <= 0 || sp.HeadID <= 0 || sp.Amount <= 0 {
			return statutoryRefusal(fmt.Sprintf("Line %d needs a project, a head and an amount above zero.", i+1))
		}
		if err := splitHeadOfProjectTx(ctx, tx, i+1, sp); err != nil {
			return err
		}
		if err := validateRequestRefs(ctx, tx, RequestInput{ManagerID: in.ManagerID, ProjectID: sp.ProjectID, HeadID: sp.HeadID}); err != nil {
			return err
		}
		if total, err = addLine(total, sp.Amount); err != nil {
			return err
		}
	}
	if total != in.Amount {
		return &SplitTotalError{Lines: total, Amount: in.Amount}
	}
	return nil
}

// requireStatutoryDuplicateReasonTx warns about a statutory request whose
// category and period are already live on another request (for a split
// category, only when that request charges any of the same projects, V-req-02:
// a subset or a superset of the projects is the same month paid twice for
// those projects; a company that raises EPF per project, on disjoint
// projects, is not warned). Like the
// vendor-invoice guard it is a warning: an override reason of at least 10
// characters lets it through. excludeID is the request being edited.
func requireStatutoryDuplicateReasonTx(ctx context.Context, tx *sql.Tx, in RequestInput, excludeID int64) error {
	if in.Type != "statutory" || !shortDuplicateReason(in.DuplicateReason) {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,number FROM payment_requests WHERE id<>? AND type='statutory'
 AND statutory_category=? AND statutory_period=? AND status NOT IN ('withdrawn','rejected','cancelled') ORDER BY id`,
		excludeID, in.StatutoryCategory, in.StatutoryPeriod)
	if err != nil {
		return err
	}
	type match struct {
		id     int64
		number string
	}
	var matches []match
	for rows.Next() {
		var m match
		if err := rows.Scan(&m.id, &m.number); err != nil {
			rows.Close()
			return err
		}
		matches = append(matches, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	want := splitProjectSet(in.Splits)
	for _, m := range matches {
		splits, err := requestSplitsQ(ctx, tx, m.id)
		if err != nil {
			return err
		}
		have := splitProjectSet(splits)
		which := ""
		if len(want) > 0 || len(have) > 0 {
			shared := slices.DeleteFunc(slices.Clone(want), func(id int64) bool { return !slices.Contains(have, id) })
			if len(shared) == 0 {
				continue
			}
			names, err := projectNamesTx(ctx, tx, shared)
			if err != nil {
				return err
			}
			which = ", which also charges " + joinAnd(names)
		}
		return &StatutoryDuplicateError{Msg: fmt.Sprintf("%s for %s was already raised as %s%s. Give a reason to raise it again.",
			StatutoryShortName(in.StatutoryCategory), StatutoryPeriodLabel(in.StatutoryPeriod, false), m.number, which), MatchID: m.id}
	}
	return nil
}

// projectNamesTx is the names of the projects ids, in id order.
func projectNamesTx(ctx context.Context, tx *sql.Tx, ids []int64) ([]string, error) {
	var names []string
	for _, id := range ids {
		var name string
		if err := tx.QueryRowContext(ctx, `SELECT name FROM projects WHERE id=?`, id).Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

// joinAnd reads a list as "A", "A and B" or "A, B and C".
func joinAnd(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// splitProjectSet is the sorted, distinct project ids of some split lines.
func splitProjectSet(splits []Split) []int64 {
	var out []int64
	for _, sp := range splits {
		out = append(out, sp.ProjectID)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// requestSplitsQ reads a request's split lines through q (the database or a
// transaction), without the names.
func requestSplitsQ(ctx context.Context, q querier, requestID int64) ([]Split, error) {
	rows, err := q.QueryContext(ctx, `SELECT project_id,head_id,amount FROM request_splits WHERE request_id=? ORDER BY sort_order,id`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Split
	for rows.Next() {
		var sp Split
		if err := rows.Scan(&sp.ProjectID, &sp.HeadID, &sp.Amount); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// replaceRequestSplitsTx makes splits the request's split lines, in order.
func replaceRequestSplitsTx(ctx context.Context, tx *sql.Tx, requestID int64, splits []Split) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM request_splits WHERE request_id=?`, requestID); err != nil {
		return err
	}
	for i, sp := range splits {
		if _, err := tx.ExecContext(ctx, `INSERT INTO request_splits(request_id,project_id,head_id,amount,sort_order) VALUES(?,?,?,?,?)`,
			requestID, sp.ProjectID, sp.HeadID, sp.Amount, i+1); err != nil {
			return classify(err)
		}
	}
	return nil
}

// checkStatutoryTx runs the statutory checks a writer needs inside its
// transaction: the field rules, then the duplicate warning.
func checkStatutoryTx(ctx context.Context, tx *sql.Tx, in *RequestInput, excludeID int64) error {
	if err := validateStatutoryTx(ctx, tx, in); err != nil {
		return err
	}
	return requireStatutoryDuplicateReasonTx(ctx, tx, *in, excludeID)
}

// splitHeadOfProjectTx refuses split line n (from 1) when its head belongs to
// another project than the line names, naming both (V-pay-29): "Line 2: Pune
// Metro / Staff salaries is not a head of Nashik Highway Widening." A head or
// project that does not exist is left to validateRequestRefs.
func splitHeadOfProjectTx(ctx context.Context, tx *sql.Tx, n int, sp Split) error {
	var headProject int64
	var headName, headProjectName, lineProjectName string
	err := tx.QueryRowContext(ctx, `SELECT h.project_id, h.name, p.name, COALESCE((SELECT name FROM projects WHERE id=?),'')
 FROM heads h JOIN projects p ON p.id=h.project_id WHERE h.id=?`, sp.ProjectID, sp.HeadID).
		Scan(&headProject, &headName, &headProjectName, &lineProjectName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if headProject == sp.ProjectID || lineProjectName == "" {
		return nil
	}
	return statutoryRefusal(fmt.Sprintf("Line %d: %s / %s is not a head of %s.", n, headProjectName, headName, lineProjectName))
}
