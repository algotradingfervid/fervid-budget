package app

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// wordingNoDocumentField is the "say why there is no document" field as an
// edit form draws it, or "" when it is not drawn.
func wordingNoDocumentField(page string) string {
	at := strings.Index(page, `<label for="att-exception">`)
	if at < 0 {
		return ""
	}
	open := strings.LastIndex(page[:at], `<div class="field span-12"`)
	return page[open:at]
}

// (a) The reason for having no document is asked only while the request has
// none, or when the stored reason would be refused (R3-12). The new-request
// form marks it for fervid-app.js to hide once a file is chosen.
func TestWordingNoDocumentReasonOnlyWithoutADocument(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Docs")
	requester := s.seedRequester("wording.docs@example.test", "Wording Docs", "WordingDocs12345")
	approver := seedSecondApprover(t, s)
	if err := s.st.SetAppSetting(s.ctx, s.admin(), "require_attachments", "1"); err != nil {
		t.Fatal(err)
	}
	raise := func() int64 {
		t.Helper()
		id, err := s.st.CreateRequest(s.ctx, requester, store.RequestInput{Treatment: "budget", Type: "reimbursement",
			ProjectID: projectOf(t, s, headID), HeadID: headID, ShortTitle: "Courier", Amount: 50000,
			Purpose: "Courier to site", ExpenseDate: formkeepToday(), ManagerID: approver, AttachmentExceptionReason: "The bill comes Monday"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	without, with := raise(), raise()
	if _, err := s.st.AddRequestAttachment(s.ctx, requester, with, s.seedAttachmentFile("wording-bill.txt", "bill")); err != nil {
		t.Fatal(err)
	}
	s.login(requester.Email, "WordingDocs12345")

	mustContain(t, "new form", s.get("/requests/new?type=reimbursement"), `<div class="field span-12" data-hides-with-file>`)
	if field := wordingNoDocumentField(s.get(fmt.Sprintf("/requests/%d/edit", without))); !strings.Contains(field, "data-hides-with-file") {
		t.Errorf("edit without a document: field %q, want it drawn and hidden once a file is chosen", field)
	}
	if field := wordingNoDocumentField(s.get(fmt.Sprintf("/requests/%d/edit", with))); field != "" {
		t.Errorf("edit with a document: the no-document reason is still asked for: %q", field)
	}

	// A stored reason the store would refuse is drawn so it can be corrected,
	// even beside a document, and is not hidden by choosing a file.
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET attachment_exception_reason=? WHERE id=?`, strings.Repeat("x", store.MaxReasonRunes+1), with); err != nil {
		t.Fatal(err)
	}
	field := wordingNoDocumentField(s.get(fmt.Sprintf("/requests/%d/edit", with)))
	if field == "" || strings.Contains(field, "data-hides-with-file") {
		t.Errorf("edit with a refused stored reason: field %q, want it drawn and never hidden", field)
	}
}

// (a) The statutory edit form asks for the reason only while there is no
// challan or working attached.
func TestWordingStatutoryNoDocumentReasonOnlyWithoutADocument(t *testing.T) {
	f := newStatutoryFixture(t)
	if err := f.s.st.SetAppSetting(f.s.ctx, f.s.admin(), "require_attachments", "1"); err != nil {
		t.Fatal(err)
	}
	form := f.tdsForm()
	form.Set("attachment_exception_reason", "The challan is generated on the portal later")
	id := createdID(t, f.s.postForm("/requests", form))
	edit := fmt.Sprintf("/requests/%d/edit", id)
	if field := wordingNoDocumentField(f.s.get(edit)); !strings.Contains(field, "data-hides-with-file") {
		t.Errorf("statutory edit without a document: field %q, want it drawn", field)
	}
	if _, err := f.s.st.AddRequestAttachment(f.s.ctx, f.am, id, f.s.seedAttachmentFile("wording-challan.txt", "challan")); err != nil {
		t.Fatal(err)
	}
	if field := wordingNoDocumentField(f.s.get(edit)); field != "" {
		t.Errorf("statutory edit with a document: the no-document reason is still asked for: %q", field)
	}
}

// (c) The queue is called the Accounts queue on its page, its search and the
// Home link, as it is in the menu.
func TestWordingAccountsQueueIsNamedAlike(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Queue")
	s.seedApprovedRequest(61, admin.ID, seedSecondApprover(t, s), headID, 120000)
	s.loginAdmin()
	page := s.get("/accounts-queue")
	mustContain(t, "queue page", page, "<title>Accounts queue", "<h1>Accounts queue</h1>", `aria-label="Search the Accounts queue"`)
	mustNotContain(t, "queue page", strings.ToLower(page), "payment queue")
	home := s.get("/")
	mustContain(t, "home", home, "Open the Accounts queue →")
	mustNotContain(t, "home", strings.ToLower(home), "payment queue")
}

// (d) The CSV exports name and work out the screen's columns: Remaining
// (budget less actual) and Used % (actual over budget, as usedText shows it).
func TestWordingReportCSVReadsAsTheScreen(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Csv")
	month := time.Now().Format("2006-01")
	if err := draftSetBudget(s.st, s.ctx, admin, headID, month, 100000); err != nil {
		t.Fatal(err)
	}
	draftPublishAllApp(t, s)
	reqID := s.seedApprovedRequest(62, admin.ID, seedSecondApprover(t, s), headID, 100000)
	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'installment')`,
		headID, month+"-01", int64(54000), "Csv Payee", admin.ID, reqID); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()
	if used := usedText(100000, 54000); used != "54%" {
		t.Fatalf("usedText = %q, want 54%%", used)
	}
	for _, c := range []struct{ what, path, header string }{
		{"report", "/reports/ytd.csv?from=" + month + "&to=" + month + "&level=heads", "\uFEFFPeriod,Project,Head,Budget,Actual,Remaining,Used %\n"},
		{"grid", "/export.csv?month=" + month, "\uFEFFProject,Head,Budget,Actual,Remaining,Used %,Status\n"},
	} {
		resp := s.get(c.path)
		if !strings.HasPrefix(resp, c.header) {
			t.Errorf("%s CSV header: %q, want %q", c.what, firstLines(resp), c.header)
		}
		row := regexp.MustCompile(`(?m)^.*Csv.*$`).FindString(strings.TrimPrefix(resp, c.header))
		if !strings.Contains(row, "460.00,54%") {
			t.Errorf("%s CSV row %q, want remaining 460.00 and Used 54%% as on screen", c.what, row)
		}
	}
}

// (e) The report pages and the variance grid offer Print, and print the
// period they show as a heading.
func TestWordingReportsOfferPrint(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	month := time.Now().Format("2006-01")
	for path, heading := range map[string]string{
		"/reports/heads?from=2026-03&to=2026-05":     `<h2 class="print-heading">2026-03 to 2026-05</h2>`,
		"/grid?month=" + month:                       `<h2 class="print-heading">` + month + ` · `,
		"/reports/statutory?from=2026-04&to=2026-05": `<h2 class="print-heading">Statutory · `,
	} {
		mustContain(t, path, s.get(path), `<button class="btn outline" type="button" data-print hidden>Print</button>`, heading)
	}
}

// (e) The phone layouts are screen-only, so a printed page keeps its tables
// as tables, and the stylesheet's braces still balance.
func TestWordingPrintKeepsTheDesktopLayout(t *testing.T) {
	css, err := os.ReadFile("../../web/static/fervid-ds.css")
	if err != nil {
		t.Fatal(err)
	}
	text := string(css)
	if n := regexp.MustCompile(`@media \((max-width|min-width): 86[01]px\)`).FindAllString(text, -1); len(n) > 1 {
		// The one left is .cat-cell's min-width, which applies on paper too.
		t.Errorf("phone-width media queries that also apply to print: %v", n)
	}
	mustContain(t, "print stylesheet", text, "@media print, (min-width: 861px) {\n  .m-only { display: none !important; }",
		"thead {\n    display: table-header-group;")
	if open, closed := strings.Count(text, "{"), strings.Count(text, "}"); open != closed {
		t.Errorf("fervid-ds.css has %d { and %d }", open, closed)
	}
}

// (f) Deactivating a head or an approver with a single open request speaks
// of it in the singular.
func TestWordingDeactivationSingular(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Single")
	requester := s.seedRequester("wording.single@example.test", "Wording Single", "WordingSingle12345")
	s.seedPendingRequest(963, requester.ID, seedSecondApprover(t, s), headID, 120000)
	s.loginAdmin()
	body := responseBody(t, s.postForm("/heads", url.Values{"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectOf(t, s, headID))},
		"name": {"Rent Single"}, "due_day": {"5"}, "sort_order": {"1"}}))
	mustContain(t, "head confirmation", body, "A payment needs an active head, so it cannot be paid while the head is inactive. Reactivate the head to pay it.",
		"I understand this request cannot be paid until the head is active again")
	mustNotContain(t, "head confirmation", body, "these requests", "none of these")

	f := newReviewAppFixture(t)
	f.s.loginAdmin()
	kavita := mustUser(t, f.s, f.approverID)
	resp := f.s.postForm("/users", strandUserForm(kavita, false, f.s.roleIDByName(t, "Manager")))
	page := responseBody(t, resp)
	mustContain(t, "user confirmation", page, "this request stays stuck until someone reassigns it. Open it and use Reassign approval.",
		"I will reassign this request to another approver")
	mustNotContain(t, "user confirmation", page, "these requests")
}

// (f) The statutory split hint names no project.
func TestWordingStatutorySplitHintNamesNoProject(t *testing.T) {
	f := newStatutoryFixture(t)
	page := f.s.get("/requests/new/statutory-fields?statutory_category=epf")
	mustContain(t, "statutory split hint", page, "Split across projects", "Charge head-office staff to the project that carries head-office costs.")
	mustNotContain(t, "statutory split hint", page, "Headquarters")
}
