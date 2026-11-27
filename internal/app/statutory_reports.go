package app

// Reports → Statutory (CR-03/05): the register of statutory payment requests
// and the monthly TDS/TCS comparison, with its drill-down and both CSV
// exports. The comparison is for reporting only: nothing is matched,
// enforced or blocked (D9).

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// StatutoryReportView is what the statutory report page draws.
type StatutoryReportView struct {
	View                       string // "register" or "comparison"
	From, To, Category, Status string
	RangeLabel                 string // "Apr 2026 to Nov 2026"
	Categories                 []store.StatutoryCategory
	// Links: the two views, this view's CSV, and the other report tabs for
	// the same range.
	RegisterURL, ComparisonURL, ExportURL string
	MonthlyURL, ProjectsURL, HeadsURL     string

	// The register. Total, PenaltyTotal and ShownLabel cover every request
	// that matches the filters; Rows only those the reader's payment access
	// reaches, and RowNote says why any are held back.
	Rows                []statRegisterLine
	Total, PenaltyTotal int64
	ShownLabel          string // "4 shown", or "1 of 4 shown"
	RowNote             string
	DueMonthLabel       string // "Due in November"
	DueCount            int
	DueAmount           int64
	OverdueCount        int
	OverdueFoot         string
	LateCount           int
	LateFoot            string
	Penalties           int64

	// The comparison.
	Comparison []statComparisonLine
	Hero       *statComparisonLine
}

// statRegisterLine is one register row with its display text.
type statRegisterLine struct {
	store.StatutoryRow
	Label, PeriodLabel, DueLabel, PaidLabel, StateLabel, StatePill string
}

// statComparisonLine is one comparison row with its display text, and its
// drill-down when open.
type statComparisonLine struct {
	store.ComparisonRow
	Key, PeriodLabel, KindLabel, DueLabel string
	Gap                                   int64  // the difference without its sign
	GapWord                               string // "more deducted" or "more paid"
	NotDueYet, Open                       bool
	OpenURL, HideURL, DrillURL            string
	Drill                                 *statDrill
}

// statDrill is the drill-down under a comparison row: the deductions grouped
// by vendor, section and project, and the total per project. Note says why
// payments are held back when the reader's payment access does not reach
// them all.
type statDrill struct {
	Title     string
	Groups    []statDrillGroup
	ByProject string // "Headquarters ₹75,000.00 · Ridge Metro ₹50,400.00"
	Note      string
}

type statDrillGroup struct {
	Vendor, Section, Project string
	Payments                 int
	Amount                   int64
	Lines                    []store.DeductionDetailRow
}

// The notes shown where individual payments are held back from a report
// reader (R5): one for a reader without payment:view, one for a reader whose
// payment data scope leaves some out.
const (
	statNoPaymentAccess = "Individual payments need payment access."
	statOutsideScope    = "Payments outside your payment access are counted in the totals but not listed."
)

// statPaymentAccess is what the reader may see of the individual payments
// behind the statutory report. The aggregate report permission does not
// grant permission to individual payments, so the totals use report:view and
// every row uses payment:view and the payment data scope, as the ledger does.
func (a *App) statPaymentAccess(r *http.Request) store.PaymentAccess {
	u := auth.CurrentUser(r)
	return store.PaymentAccess{View: a.auth.Can(u, "payment", "view"), Scope: a.auth.Scope(u, "payment"), ViewerID: u.ID}
}

// fullPaymentAccess reports whether access reaches every payment, so that
// lists naming individual requests may be shown in full.
func fullPaymentAccess(access store.PaymentAccess) bool {
	return access.View && access.Scope == store.ScopeAll
}

// statStates are the register states, their labels and pills (N13).
var statStates = map[string][2]string{
	"paid_on_time": {"Paid on time", "good"},
	"paid_late":    {"Paid late", "warn"},
	"due":          {"Due", "info"},
	"overdue":      {"Overdue", "bad"},
}

// statReportDefaultRange is the financial year to date: April of the current
// financial year to this month.
func statReportDefaultRange(now time.Time) (from, to string) {
	year := now.Year()
	if now.Month() < time.April {
		year--
	}
	return fmt.Sprintf("%04d-04", year), now.Format("2006-01")
}

// statReportRange reads ?from= and ?to=, defaulting to the financial year to
// date, swapped if given backwards.
func statReportRange(r *http.Request) (string, string) {
	defFrom, defTo := statReportDefaultRange(time.Now())
	from := validMonthOrFallback(r.URL.Query().Get("from"), defFrom)
	to := validMonthOrFallback(r.URL.Query().Get("to"), defTo)
	if from > to {
		from, to = to, from
	}
	return from, to
}

// statutoryReport draws Reports → Statutory: ?view=register (the default) or
// ?view=comparison, with ?open=YYYY-MM-kind drawing one comparison row's
// drill-down in place (the no-JavaScript path of the htmx drill-down).
func (a *App) statutoryReport(w http.ResponseWriter, r *http.Request) {
	from, to := statReportRange(r)
	v := StatutoryReportView{View: "register", From: from, To: to, RangeLabel: statMonthLabel(from) + " to " + statMonthLabel(to)}
	if r.URL.Query().Get("view") == "comparison" {
		v.View = "comparison"
	}
	q := url.Values{"from": {from}, "to": {to}}
	var err error
	if v.View == "register" {
		v.Category, v.Status = r.URL.Query().Get("category"), r.URL.Query().Get("status")
		if _, ok := statStates[v.Status]; !ok {
			v.Status = ""
		}
		if v.Categories, err = a.st.ListStatutoryCategories(r.Context(), false); err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		err = a.fillStatRegister(r, &v)
		if v.Category != "" {
			q.Set("category", v.Category)
		}
		if v.Status != "" {
			q.Set("status", v.Status)
		}
	} else {
		err = a.fillStatComparison(r, &v, r.URL.Query().Get("open"))
	}
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	rng := url.Values{"from": {from}, "to": {to}}.Encode()
	v.RegisterURL = "/reports/statutory?view=register&" + rng
	v.ComparisonURL = "/reports/statutory?view=comparison&" + rng
	v.MonthlyURL, v.ProjectsURL, v.HeadsURL = "/reports/monthly?"+rng, "/reports/projects?"+rng, "/reports/heads?"+rng
	v.ExportURL = "/reports/statutory/comparison.csv?" + rng
	if v.View == "register" {
		v.ExportURL = "/reports/statutory.csv?" + q.Encode()
	}
	a.render(w, r, "statutory_report", PageData{Title: "Reports", StatutoryReport: &v})
}

// fillStatRegister loads the register rows for the filters and the tiles,
// which always cover every live statutory request: due this month, overdue,
// and paid late and penalties this financial year. The totals and tiles count
// every request; only the rows the reader's payment access reaches are drawn.
func (a *App) fillStatRegister(r *http.Request, v *StatutoryReportView) error {
	access := a.statPaymentAccess(r)
	rows, err := a.st.StatutoryRegister(r.Context(), v.From, v.To, v.Category, 0, access)
	if err != nil {
		return err
	}
	matched := 0
	for _, row := range rows {
		if v.Status != "" && row.State != v.Status {
			continue
		}
		matched++
		v.Total += row.Amount
		v.PenaltyTotal += row.Penalty
		if row.Listed {
			v.Rows = append(v.Rows, statRegisterLineOf(row))
		}
	}
	v.ShownLabel = fmt.Sprintf("%d shown", len(v.Rows))
	if len(v.Rows) < matched {
		v.ShownLabel = fmt.Sprintf("%d of %d shown", len(v.Rows), matched)
	}
	switch {
	case !access.View:
		v.RowNote = statNoPaymentAccess
	case len(v.Rows) < matched:
		v.RowNote = statOutsideScope
	}

	// The tiles are aggregates only, so they need no payment access.
	all, err := a.st.StatutoryRegister(r.Context(), "", "", "", 0, store.PaymentAccess{})
	if err != nil {
		return err
	}
	now := time.Now()
	month := now.Format("2006-01")
	fyStart, _ := statReportDefaultRange(now)
	v.DueMonthLabel = "Due in " + now.Format("January")
	for _, row := range all {
		switch {
		case row.State == "due" && strings.HasPrefix(row.DueOn, month):
			v.DueCount++
			v.DueAmount += row.Amount
		case row.State == "overdue":
			v.OverdueCount++
			if v.OverdueFoot == "" {
				v.OverdueFoot = statCategoryLabel(row) + " · " + statPeriodLabel(row.Period)
			}
		}
		if row.PaidOn >= fyStart {
			if row.State == "paid_late" {
				v.LateCount++
				if v.LateFoot == "" {
					v.LateFoot = statCategoryLabel(row) + " · " + statPeriodLabel(row.Period)
				}
			}
			v.Penalties += row.Penalty
		}
	}
	return nil
}

func statRegisterLineOf(row store.StatutoryRow) statRegisterLine {
	l := statRegisterLine{StatutoryRow: row, Label: statCategoryLabel(row), PeriodLabel: statPeriodLabel(row.Period),
		DueLabel: statDayLabel(row.DueOn), PaidLabel: "not paid"}
	if row.PaidOn != "" {
		l.PaidLabel = "paid " + statDayLabel(row.PaidOn)
	}
	if l.DueLabel == "" {
		l.DueLabel = "—"
	}
	state := statStates[row.State]
	l.StateLabel, l.StatePill = state[0], state[1]
	return l
}

// fillStatComparison loads the comparison rows, opens the one named by open
// ("YYYY-MM-kind") and picks the hero tiles: the newest TDS month that is due.
func (a *App) fillStatComparison(r *http.Request, v *StatutoryReportView, open string) error {
	rows, err := a.st.DeductionComparison(r.Context(), v.From, v.To)
	if err != nil {
		return err
	}
	today := time.Now().Format("2006-01-02")
	full := fullPaymentAccess(a.statPaymentAccess(r))
	for _, row := range rows {
		if !full {
			// PaidBy names the individual statutory requests behind a total.
			row.PaidBy = ""
		}
		line := a.statComparisonLineOf(row, v.From, v.To, today)
		if line.Key == open {
			if line.Drill, err = a.statDrillFor(r, row); err != nil {
				return err
			}
			line.Open = true
		}
		v.Comparison = append(v.Comparison, line)
	}
	for _, kind := range []string{"tds", "tcs"} {
		for i := range v.Comparison {
			if c := &v.Comparison[i]; c.Kind == kind && !c.NotDueYet {
				v.Hero = c
				return nil
			}
		}
	}
	return nil
}

func (a *App) statComparisonLineOf(row store.ComparisonRow, from, to, today string) statComparisonLine {
	key := row.Period + "-" + row.Kind
	base := url.Values{"view": {"comparison"}, "from": {from}, "to": {to}}
	hide := "/reports/statutory?" + base.Encode() + "#cmp-" + key
	base.Set("open", key)
	drill := url.Values{"period": {row.Period}, "kind": {row.Kind}, "from": {from}, "to": {to}}
	gap, word := row.Difference, "more deducted"
	if gap < 0 {
		gap, word = -gap, "more paid"
	}
	return statComparisonLine{ComparisonRow: row, Gap: gap, GapWord: word, Key: key, PeriodLabel: statPeriodLabel(row.Period),
		KindLabel: strings.ToUpper(row.Kind), DueLabel: statDayLabel(row.DueOn),
		NotDueYet: row.Paid == 0 && row.DueOn != "" && row.DueOn >= today,
		OpenURL:   "/reports/statutory?" + base.Encode() + "#cmp-" + key, HideURL: hide,
		DrillURL: "/reports/statutory/deductions?" + drill.Encode()}
}

// statDrillFor groups the deductions behind comparison row c by vendor,
// section and project. The lines are individual payments, so only those the
// reader's payment access reaches are grouped; the row's own totals still
// count them all.
func (a *App) statDrillFor(r *http.Request, c store.ComparisonRow) (*statDrill, error) {
	access := a.statPaymentAccess(r)
	lines, err := a.st.DeductionDetail(r.Context(), c.Period, c.Kind, access)
	if err != nil {
		return nil, err
	}
	month, _ := time.Parse("2006-01", c.Period)
	d := &statDrill{Title: strings.ToUpper(c.Kind) + " deducted in " + month.Format("January 2006") + ", by vendor and project"}
	index := map[string]int{}
	projects := map[string]int64{}
	var projectOrder []string
	var listed int64
	for _, l := range lines {
		listed += l.Amount
		section := l.Section
		if l.Rate != "" && section != "" {
			section += " · " + l.Rate + "%"
		} else if l.Rate != "" {
			section = l.Rate + "%"
		}
		key := l.Vendor + "\x00" + section + "\x00" + l.Project
		i, ok := index[key]
		if !ok {
			i = len(d.Groups)
			index[key] = i
			d.Groups = append(d.Groups, statDrillGroup{Vendor: l.Vendor, Section: section, Project: l.Project})
		}
		g := &d.Groups[i]
		if len(g.Lines) == 0 || g.Lines[len(g.Lines)-1].PaymentID != l.PaymentID {
			g.Payments++
		}
		g.Amount += l.Amount
		g.Lines = append(g.Lines, l)
		if _, seen := projects[l.Project]; !seen {
			projectOrder = append(projectOrder, l.Project)
		}
		projects[l.Project] += l.Amount
	}
	sort.SliceStable(d.Groups, func(i, j int) bool { return d.Groups[i].Amount > d.Groups[j].Amount })
	sort.SliceStable(projectOrder, func(i, j int) bool { return projects[projectOrder[i]] > projects[projectOrder[j]] })
	parts := make([]string, 0, len(projectOrder))
	for _, p := range projectOrder {
		name := p
		if name == "" {
			name = "No project"
		}
		parts = append(parts, name+" "+money.FormatPaise(projects[p]))
	}
	d.ByProject = strings.Join(parts, " · ")
	switch {
	case !access.View:
		d.Note = statNoPaymentAccess
	case listed < c.Deducted:
		d.Note = statOutsideScope
	}
	return d, nil
}

// statutoryDeductions answers the htmx drill-down: the comparison row for
// ?period= and ?kind=, opened, with its drill-down row after it.
func (a *App) statutoryDeductions(w http.ResponseWriter, r *http.Request) {
	period, kind := r.URL.Query().Get("period"), r.URL.Query().Get("kind")
	if !store.ValidPeriod("month", period) || (kind != "tds" && kind != "tcs") {
		a.respondError(w, r, http.StatusBadRequest, "Choose a month and TDS or TCS.", nil)
		return
	}
	from, to := statReportRange(r)
	rows, err := a.st.DeductionComparison(r.Context(), period, period)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	row := store.ComparisonRow{Period: period, Kind: kind}
	for _, c := range rows {
		if c.Kind == kind {
			row = c
		}
	}
	line := a.statComparisonLineOf(row, from, to, time.Now().Format("2006-01-02"))
	if line.Drill, err = a.statDrillFor(r, row); err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	line.Open = true
	v := StatutoryReportView{View: "comparison", From: from, To: to, Comparison: []statComparisonLine{line}}
	a.renderPartial(w, r, "statutory_comparison_rows", PageData{StatutoryReport: &v})
}

// exportStatutoryRegister downloads the register for the page's filters. The
// export is audited. Every line of it is an individual statutory payment, so
// it needs payment:view as well as report:export, and holds only the rows the
// reader's payment data scope reaches (R5).
func (a *App) exportStatutoryRegister(w http.ResponseWriter, r *http.Request) {
	access := a.statPaymentAccess(r)
	if !access.View {
		a.respondError(w, r, http.StatusForbidden, "Exporting the statutory register needs payment access.", nil)
		return
	}
	from, to := statReportRange(r)
	category, status := r.URL.Query().Get("category"), r.URL.Query().Get("status")
	rows, err := a.st.StatutoryRegister(r.Context(), from, to, category, 0, access)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	u := auth.CurrentUser(r)
	a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "export", EntityType: "report", Summary: "Exported statutory register " + from + " to " + to})
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		if !row.Listed || (status != "" && row.State != status) {
			continue
		}
		projects := row.Projects
		if projects == "" {
			projects = "Outside budget"
		}
		cells = append(cells, []string{csvText(statCategoryLabel(row)), csvText(row.Period), csvText(projects), csvText(row.Authority),
			csvText(row.DueOn), csvText(row.PaidOn), csvText(row.Reference), csvAmount(row.Amount), csvAmount(row.Penalty), statStates[row.State][0]})
	}
	a.sendCSV(w, r, "statutory-register-"+from+"-to-"+to+".csv",
		[]string{"Category", "Period", "Projects", "Authority", "Due", "Paid", "Reference", "Amount", "Interest & penalty", "Status"}, cells)
}

// exportStatutoryComparison downloads the TDS/TCS comparison for the range.
// The export is audited. It holds monthly totals only, no individual
// payment, so report:export is enough.
func (a *App) exportStatutoryComparison(w http.ResponseWriter, r *http.Request) {
	from, to := statReportRange(r)
	rows, err := a.st.DeductionComparison(r.Context(), from, to)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	u := auth.CurrentUser(r)
	a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "export", EntityType: "report", Summary: "Exported statutory TDS/TCS comparison " + from + " to " + to})
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{row.Period, strings.ToUpper(row.Kind), csvAmount(row.Deducted), csvAmount(row.Paid), csvAmount(row.Difference)})
	}
	a.sendCSV(w, r, "statutory-comparison-"+from+"-to-"+to+".csv",
		[]string{"Period", "Kind", "Deducted", "Paid to government", "Difference"}, cells)
}

// statCategoryLabel is a category's short name: the code in capitals for
// TDS, TCS, GST, EPF and ESI, otherwise the category's name.
func statCategoryLabel(row store.StatutoryRow) string {
	switch row.Category {
	case "tds", "tcs", "gst", "epf", "esi":
		return strings.ToUpper(row.Category)
	}
	if row.CategoryName != "" {
		return row.CategoryName
	}
	return row.Category
}

// statMonthLabel writes "2026-10" as "Oct 2026".
func statMonthLabel(month string) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return month
	}
	return t.Format("Jan 2006")
}

// statPeriodLabel writes a statutory period for reading: "Oct 2026",
// "Q3 FY2026-27" or "FY2026-27".
func statPeriodLabel(period string) string {
	if store.ValidPeriod("month", period) {
		return statMonthLabel(period)
	}
	if fy, q, ok := strings.Cut(period, "-Q"); ok && store.ValidPeriod("quarter_or_fy", period) {
		return "Q" + q + " " + fy
	}
	return period
}

// statDayLabel writes "2026-11-07" as "7 Nov", adding the year when it is
// not this year. "" stays "".
func statDayLabel(iso string) string {
	t, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return iso
	}
	if t.Year() != time.Now().Year() {
		return t.Format("2 Jan 2006")
	}
	return t.Format("2 Jan")
}
