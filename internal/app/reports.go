package app

// Budget-versus-actual reports and the grid and report CSV exports.

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// report shows budget against actual for a range of months (from/to, or a
// single ?month=), grouped by the last path segment: monthly, projects or
// heads. It can be narrowed to one project or head (by id, since names can
// repeat or change); choosing a head always groups by head. When one head is
// chosen and the reader has payment:view, that head's payments in the range
// are listed below.
func (a *App) report(w http.ResponseWriter, r *http.Request) {
	from := validMonthOrCurrent(queryDefault(r, "from", r.URL.Query().Get("month")))
	to := validMonthOrFallback(r.URL.Query().Get("to"), from)
	if from > to {
		from, to = to, from
	}
	mode := strings.TrimPrefix(r.URL.Path, "/reports/")
	projectID, headID := parseID(r.URL.Query().Get("project_id")), parseID(r.URL.Query().Get("head_id"))
	if headID > 0 {
		mode = "heads"
	} else if projectID > 0 && mode == "monthly" {
		mode = "projects"
	}
	rows, err := a.st.Report(r.Context(), from, to, mode)
	if errors.Is(err, store.ErrValidation) {
		// A range the report refuses (over 120 months) is explained on the
		// Reports form, with the months chosen kept (V-bud-17).
		a.renderStatus(w, r, http.StatusBadRequest, "reports", PageData{Title: "Reports", From: from, To: to, Mode: mode,
			Error: sentence(friendly(err)), ReportURL: "/reports/" + mode})
		return
	}
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	// Preserve an explicitly selected project/head even in a period with no
	// activity, so date shortcuts retain a visible scope and budget link.
	if mode != "monthly" && projectID == 0 && headID == 0 {
		rows = nonEmptyReportRows(rows)
	}
	filtered := rows[:0]
	contextLabel := ""
	for _, row := range rows {
		if projectID > 0 && row.ProjectID != projectID {
			continue
		}
		if headID > 0 && row.HeadID != headID {
			continue
		}
		filtered = append(filtered, row)
		if projectID > 0 {
			contextLabel = row.Project
		}
		if headID > 0 {
			contextLabel = row.Project + " / " + row.Head
		}
	}
	rows = filtered
	// A retired head may have no grid row in the new month. Still name the
	// selected scope, rather than making an empty result appear unfiltered.
	if contextLabel == "" && headID > 0 {
		heads, err := a.st.ListHeads(r.Context(), false)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		for _, head := range heads {
			if head.ID == headID && head.DraftMonth == "" && (projectID == 0 || head.ProjectID == projectID) {
				contextLabel = head.Project + " / " + head.Name
				break
			}
		}
	} else if contextLabel == "" && projectID > 0 {
		projects, err := a.st.ListProjects(r.Context(), false)
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		for _, project := range projects {
			if project.ID == projectID && project.DraftMonth == "" {
				contextLabel = project.Name
				break
			}
		}
	}
	back := safeReportBack(r.URL.Query().Get("back"))
	query := url.Values{"from": {from}, "to": {to}}
	if projectID > 0 {
		query.Set("project_id", strconv.FormatInt(projectID, 10))
	}
	if headID > 0 {
		query.Set("head_id", strconv.FormatInt(headID, 10))
	}
	if back != "" {
		query.Set("back", back)
	}
	// The totals cover every row in the range; the table shows one page of
	// them, so a long range of heads stays a page a phone can load.
	// ReportURL is this page, offset included, so links back from the detail
	// behind a row return to it.
	page := pageReportRows(len(rows), int(parseID(r.URL.Query().Get("offset"))))
	at := func(offset int) string {
		q := maps.Clone(query)
		q.Set("offset", strconv.Itoa(offset))
		return "/reports/" + mode + "?" + q.Encode()
	}
	self := "/reports/" + mode + "?" + query.Encode()
	if page.Offset > 0 {
		self = at(page.Offset)
		page.PrevURL = at(max(page.Offset-reportPageSize, 0))
	}
	if page.Truncated {
		page.NextURL = at(page.Offset + page.Shown)
	}
	data := PageData{Title: "Reports", Reports: rows[page.Offset : page.Offset+page.Shown], ReportPage: page,
		Summary: summarizeReports(rows), From: from, To: to, Mode: mode,
		ReportProjectID: projectID, ReportHeadID: headID, ReportBack: back,
		ReportURL: self, ReportContext: contextLabel}
	u := auth.CurrentUser(r)
	// The aggregate report permission does not grant permission to individual payments.
	if headID > 0 && a.auth.Can(u, "payment", "view") {
		// One ranged query for the whole period, a page at a time; the count
		// and total cover every matching payment, not the page.
		payments, err := a.st.ListPaymentsPage(r.Context(), store.PaymentListOptions{Month: from, ToMonth: to,
			HeadID: headID, ProjectID: projectID, ExcludeRecoverable: true,
			Scope: a.auth.Scope(u, "payment"), RequestScope: a.auth.Scope(u, "request"), ViewerID: u.ID,
			Offset: int(parseID(r.URL.Query().Get("payments_offset")))})
		if err != nil {
			a.respondStoreError(w, r, err)
			return
		}
		data.Payments, data.PaymentPage = payments.Payments, payments
		paymentsAt := func(offset int) string {
			q := maps.Clone(query)
			if page.Offset > 0 {
				q.Set("offset", strconv.Itoa(page.Offset))
			}
			if offset > 0 {
				q.Set("payments_offset", strconv.Itoa(offset))
			}
			return "/reports/" + mode + "?" + q.Encode()
		}
		if payments.Offset > 0 {
			data.ReportURL = paymentsAt(payments.Offset)
			data.ReportPaymentsPrevURL = paymentsAt(max(payments.Offset-payments.Limit, 0))
		}
		if payments.Truncated {
			data.ReportPaymentsNextURL = paymentsAt(payments.Offset + len(payments.Payments))
		}
	}
	a.render(w, r, "reports", data)
}

// reportPageSize is how many report rows one screen shows.
const reportPageSize = 200

// reportPage is the window of report rows on screen: Shown rows from Offset,
// out of Total, with links to the pages either side ("" when there is none).
type reportPage struct {
	Offset, Shown, Total int
	Truncated            bool
	PrevURL, NextURL     string
}

// pageReportRows places a page of reportPageSize rows at offset. An offset
// past the last row (a stale or hand-edited URL) shows the last page, as the
// store's pagers do (R4-9).
func pageReportRows(total, offset int) reportPage {
	offset = store.PageOffset(offset, total, reportPageSize)
	shown := min(reportPageSize, total-offset)
	return reportPage{Offset: offset, Shown: shown, Total: total, Truncated: offset+shown < total}
}

// safeReportBack keeps a "back" link only when it points at one of the three
// report pages on this site; anything else becomes "".
func safeReportBack(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" {
		return ""
	}
	switch u.Path {
	case "/reports/monthly", "/reports/projects", "/reports/heads":
		return u.RequestURI()
	}
	return ""
}

// reportDetailURL is the link from a report row to the next level down for
// that row's month: a project's heads, or one head.
func reportDetailURL(row store.ReportRow, back string) string {
	mode := "projects"
	q := url.Values{"from": {row.Period}, "to": {row.Period}}
	if row.ProjectID > 0 {
		mode = "heads"
		q.Set("project_id", strconv.FormatInt(row.ProjectID, 10))
	}
	if row.HeadID > 0 {
		q.Set("head_id", strconv.FormatInt(row.HeadID, 10))
	}
	if back = safeReportBack(back); back != "" {
		q.Set("back", back)
	}
	return "/reports/" + mode + "?" + q.Encode()
}

// exportGrid downloads the variance grid for a month (with the grid's
// status and search filters) as variance-YYYY-MM.csv. The export is audited.
// Its columns read as the screen does: Remaining (budget less actual) and
// Used % (actual as a share of budget, usedText) and Status in the grid's
// words (statusText), never its codes (br3-B05).
func (a *App) exportGrid(w http.ResponseWriter, r *http.Request) {
	month := validMonthOrCurrent(r.URL.Query().Get("month"))
	grid, err := a.st.Grid(r.Context(), month, r.URL.Query().Get("status"), r.URL.Query().Get("q"))
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	u := auth.CurrentUser(r)
	a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "export", EntityType: "report", Summary: "Exported grid " + month})
	rows := make([][]string, 0, len(grid.Rows))
	for _, row := range grid.Rows {
		rows = append(rows, []string{csvText(row.Project), csvText(row.Head), csvAmount(row.Budget), csvAmount(row.Actual), csvAmount(row.Variance), usedText(row.Budget, row.Actual), csvText(statusText(row.Status))})
	}
	a.sendCSV(w, r, "variance-"+month+".csv",
		[]string{"Project", "Head", "Budget", "Actual", "Remaining", "Used %", "Status"}, rows)
}

// reportLevels are the three groupings store.Report knows, which are also the
// three /reports/* paths.
var reportLevels = map[string]bool{"monthly": true, "projects": true, "heads": true}

// exportYTD downloads a report as CSV for a month range at the ?level= of
// the tab it was pressed from (default "heads"). With no from/to the range is
// the financial year to date, April to this month (decision 16); ?year=2025
// asks for the financial year starting April 2025 (to this month while it is
// still running). A year or month that does not read is refused, never
// replaced (V-bud-03). The export is audited. Remaining and Used % are the
// screen's columns, worked out the same way, and, like the screen, the Heads
// and Projects levels leave out rows with no budget and no spend (V-bud-14).
func (a *App) exportYTD(w http.ResponseWriter, r *http.Request) {
	from, to := statReportDefaultRange(time.Now())
	if year := strings.TrimSpace(r.URL.Query().Get("year")); year != "" {
		y, err := strconv.Atoi(year)
		if err != nil || len(year) != 4 || y < 2000 {
			a.respondError(w, r, http.StatusBadRequest, "Choose the financial year by the year it starts in, as four digits, such as 2026.", nil)
			return
		}
		from = fmt.Sprintf("%04d-04", y)
		if end := fmt.Sprintf("%04d-03", y+1); end < to {
			to = end
		}
	}
	for _, f := range []struct {
		name string
		dst  *string
	}{{"from", &from}, {"to", &to}} {
		if raw := strings.TrimSpace(r.URL.Query().Get(f.name)); raw != "" {
			if !validMonthInput(raw) {
				a.respondError(w, r, http.StatusBadRequest, "Choose the months as YYYY-MM, such as 2026-04.", nil)
				return
			}
			*f.dst = raw
		}
	}
	if from > to {
		from, to = to, from
	}
	level := strings.TrimSpace(r.URL.Query().Get("level"))
	if !reportLevels[level] {
		level = "heads"
	}
	rows, err := a.st.Report(r.Context(), from, to, level)
	if err != nil {
		a.respondStoreError(w, r, err)
		return
	}
	if level != "monthly" {
		rows = nonEmptyReportRows(rows)
	}
	u := auth.CurrentUser(r)
	a.recordAudit(r, store.AuditInput{ActorID: &u.ID, ActorName: u.Name, Action: "export", EntityType: "report", Summary: "Exported " + level + " report " + from + " to " + to})
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{csvText(row.Period), csvText(row.Project), csvText(row.Head), csvAmount(row.Budget), csvAmount(row.Actual), csvAmount(row.Variance), usedText(row.Budget, row.Actual)})
	}
	a.sendCSV(w, r, "report-"+from+"-to-"+to+".csv",
		[]string{"Period", "Project", "Head", "Budget", "Actual", "Remaining", "Used %"}, cells)
}

// nonEmptyReportRows drops rows with neither budget nor spend.
func nonEmptyReportRows(rows []store.ReportRow) []store.ReportRow {
	out := rows[:0]
	for _, row := range rows {
		if row.Budget != 0 || row.Actual != 0 {
			out = append(out, row)
		}
	}
	return out
}

// summarizeReports adds up the report rows into the totals row.
func summarizeReports(rows []store.ReportRow) ReportSummary {
	var s ReportSummary
	s.Rows = len(rows)
	for _, row := range rows {
		s.Budget += row.Budget
		s.Actual += row.Actual
		switch statusForView(row.Budget, row.Actual) {
		case "over":
			s.Over++
		case "under":
			s.Under++
		case "on-track":
			s.OnTrack++
		case "not-paid":
			s.NotPaid++
		}
	}
	s.Variance = s.Budget - s.Actual
	s.VariancePercent = money.Percent(s.Variance, s.Budget)
	s.UsedPercent = usedText(s.Budget, s.Actual)
	return s
}
