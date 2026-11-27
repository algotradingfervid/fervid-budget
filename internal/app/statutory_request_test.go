package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

const statAMPassword = "AccountsMgr12345"

// statutoryFixture signs in an Accounts Manager and seeds an approver and two
// projects with one head each.
type statutoryFixture struct {
	s                   *appTestServer
	am                  store.User
	approver            int64
	hqProject, hqHead   int64
	metProject, metHead int64
}

func newStatutoryFixture(t *testing.T) statutoryFixture {
	t.Helper()
	s := newAppTestServer(t)
	f := statutoryFixture{s: s}
	// The Accounts Manager holds only the seeded Accounts Manager role: v22
	// gives it request:create/edit/withdraw/reraise so it can raise statutory
	// payments on its own.
	f.am = s.seedRoleUser("priya@example.test", "Priya Nair", statAMPassword, "Accounts Manager")
	f.approver = seedSecondApprover(t, s)
	_, f.hqHead = s.seedHead("HQ")
	f.hqProject = projectOf(t, s, f.hqHead)
	_, f.metHead = s.seedHead("Metro")
	f.metProject = projectOf(t, s, f.metHead)
	s.login("priya@example.test", statAMPassword)
	return f
}

func (f statutoryFixture) tdsForm() url.Values {
	return url.Values{
		"type": {"statutory"}, "treatment": {"budget"}, "statutory_category": {"tds"}, "statutory_period": {"2026-10"},
		"needed_by": {"2026-11-07"}, "vendor_payee": {"Income Tax Department (TDS)"}, "amount": {"1,48,600"},
		"penalty_amount": {"0"}, "purpose": {"TDS deducted on vendor payments in October 2026"},
		"manager_id": {strconvFormat(f.approver)},
	}
}

func (f statutoryFixture) epfForm(lines ...string) url.Values {
	v := url.Values{
		"type": {"statutory"}, "treatment": {"budget"}, "statutory_category": {"epf"}, "statutory_period": {"2026-10"},
		"needed_by": {"2026-11-15"}, "vendor_payee": {"EPFO"}, "amount": {"2,46,000"},
		"purpose": {"EPF for October 2026"}, "manager_id": {strconvFormat(f.approver)},
		"split_project_id": {strconvFormat(f.hqProject), strconvFormat(f.metProject)},
		"split_head_id":    {strconvFormat(f.hqHead), strconvFormat(f.metHead)},
		"split_amount":     lines,
	}
	return v
}

// createdID reads the new request id from the redirect to the submitted page.
func createdID(t *testing.T, resp *http.Response) int64 {
	t.Helper()
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	var id int64
	if _, err := fmt.Sscanf(resp.Header.Get("Location"), "/requests/%d/submitted", &id); err != nil {
		t.Fatalf("redirected to %q, want the submitted screen", resp.Header.Get("Location"))
	}
	return id
}

// The Statutory payment card is shown only to holders of
// request:create_statutory: six cards for the Accounts Manager, five for
// everybody else (mock-up screen I, note N15).
func TestStatutoryPickerCardIsGated(t *testing.T) {
	f := newStatutoryFixture(t)
	body := f.s.get("/requests/new")
	if n := strings.Count(body, `class="type-card`); n != 6 {
		t.Fatalf("the Accounts Manager sees %d type cards, want 6", n)
	}
	mustContain(t, "the Accounts Manager's chooser", body,
		`href="/requests/new?type=statutory"`, "Statutory payment",
		"TDS, TCS, GST, EPF, ESI, professional tax or income tax owed to the government.",
		"Paid to the authority · needs category and period")

	f.s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	f.s.login("rhea@example.test", "RheaPass12345")
	body = f.s.get("/requests/new")
	if n := strings.Count(body, `class="type-card`); n != 5 {
		t.Fatalf("a requester sees %d type cards, want 5", n)
	}
	mustNotContain(t, "a requester's chooser", body, "type=statutory", "Statutory payment")
}

func TestStatutoryFormForbiddenWithoutPermission(t *testing.T) {
	f := newStatutoryFixture(t)
	f.s.seedRequester("rhea@example.test", "Rhea Requester", "RheaPass12345")
	f.s.login("rhea@example.test", "RheaPass12345")
	requireStatus(t, f.s.request(http.MethodGet, "/requests/new?type=statutory", nil, ""), http.StatusForbidden)
	requireStatus(t, f.s.htmxGet("/requests/new/statutory-fields?statutory_category=tds"), http.StatusForbidden)
	resp := f.s.postForm("/requests", f.tdsForm())
	requireStatus(t, resp, http.StatusForbidden)
	var n int
	if err := f.s.st.DB().QueryRowContext(f.s.ctx, `SELECT COUNT(*) FROM payment_requests WHERE type='statutory'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("a requester raised %d statutory requests", n)
	}
}

// Changing the category swaps the middle of the form: TDS has no project
// section, EPF has the split editor (mock-up F1 and F2).
func TestStatutoryCategorySwapsFields(t *testing.T) {
	f := newStatutoryFixture(t)
	page := f.s.get("/requests/new?type=statutory")
	mustContain(t, "the statutory form", page, "<h1>Statutory payment</h1>",
		"A tax or contribution owed to the government. Management approves it like any other request.",
		"Statutory details", `name="statutory_category"`, `hx-get="/requests/new/statutory-fields"`,
		"Submit for approval", `name="type" value="statutory"`)

	resp := f.s.htmxGet("/requests/new/statutory-fields?statutory_category=tds")
	requireStatus(t, resp, http.StatusOK)
	tds := responseBody(t, resp)
	mustContain(t, "the TDS fields", tds, "Outside the budget",
		"TDS is not charged to a project. Each vendor payment already counted it at the full amount.",
		`value="Income Tax Department (TDS)"`, `type="month"`, "The month the tax belongs to, not the month you pay.",
		"Left empty, it takes the bank reference after payment.", "Of which interest or penalty")
	mustNotContain(t, "the TDS fields", tds, `name="split_project_id"`, "<html")

	epf := responseBody(t, f.s.htmxGet("/requests/new/statutory-fields?statutory_category=epf&vendor_payee=Income+Tax+Department+(TDS)&amount=2%2C46%2C000"))
	mustContain(t, "the EPF fields", epf, "Split across projects", `name="split_project_id"`, `name="split_head_id"`,
		`name="split_amount"`, "＋ Add project", `value="EPFO"`,
		"For EPF, ESI and professional tax this counts on the project heads too.")
	mustNotContain(t, "the EPF fields", epf, "Outside the budget")

	// Adding a project line keeps the lines already typed.
	q := url.Values{"statutory_category": {"epf"}, "amount": {"2,46,000"}, "split_op": {"add"},
		"split_project_id": {strconvFormat(f.hqProject)}, "split_head_id": {strconvFormat(f.hqHead)}, "split_amount": {"68,000"}}
	two := responseBody(t, f.s.htmxGet("/requests/new/statutory-fields?"+q.Encode()))
	if n := strings.Count(two, `name="split_project_id"`); n != 2 {
		t.Fatalf("after adding a project there are %d lines, want 2", n)
	}
	mustContain(t, "the split total", two, "Lines total ₹68,000.00 of ₹2,46,000.00", "₹1,78,000.00 not split yet")
}

func TestStatutoryCreateAndListMeta(t *testing.T) {
	f := newStatutoryFixture(t)
	tdsID := createdID(t, f.s.postForm("/requests", f.tdsForm()))
	tds, err := f.s.st.Request(f.s.ctx, tdsID)
	if err != nil {
		t.Fatal(err)
	}
	if tds.Type != "statutory" || tds.StatutoryCategory != "tds" || tds.StatutoryPeriod != "2026-10" ||
		tds.HeadID != nil || tds.ShortTitle != "TDS for October 2026" || tds.Amount != 14860000 {
		t.Fatalf("stored TDS request: %+v", tds)
	}
	epfID := createdID(t, f.s.postForm("/requests", f.epfForm("68,000", "1,78,000")))
	splits, err := f.s.st.RequestSplits(f.s.ctx, epfID)
	if err != nil {
		t.Fatal(err)
	}
	if len(splits) != 2 || splits[0].Amount != 6800000 || splits[1].Amount != 17800000 {
		t.Fatalf("stored splits: %+v", splits)
	}
	list := f.s.get("/requests?scope=all&bucket=all")
	mustContain(t, "the request list", list, `<span class="pill statutory no-dot">Statutory · TDS · Oct 2026</span>`,
		"Outside the budget", `<span class="pill statutory no-dot">Statutory · EPF · Oct 2026</span>`, "Split across projects")
}

// A user holding only the seeded Accounts Manager role opens the statutory
// form and submits a TDS statutory payment (no Requester role needed).
func TestAccountsManagerRoleAloneRaisesStatutory(t *testing.T) {
	f := newStatutoryFixture(t)
	roles, err := f.s.st.UserRoles(f.s.ctx, f.am.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 1 || roles[0].Name != "Accounts Manager" {
		t.Fatalf("the Accounts Manager holds roles %+v, want only Accounts Manager", roles)
	}
	requireStatus(t, f.s.request(http.MethodGet, "/requests/new?type=statutory", nil, ""), http.StatusOK)
	id := createdID(t, f.s.postForm("/requests", f.tdsForm()))
	req, err := f.s.st.Request(f.s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if req.Type != "statutory" || req.Status != "pending" || req.RequesterID != f.am.ID {
		t.Fatalf("stored request: type=%q status=%q requester=%d", req.Type, req.Status, req.RequesterID)
	}
}

func TestStatutorySplitMismatchShowsBanner(t *testing.T) {
	f := newStatutoryFixture(t)
	resp := f.s.postForm("/requests", f.epfForm("68,000", "1,66,000"))
	if resp.StatusCode == http.StatusSeeOther || resp.StatusCode >= 500 {
		t.Fatalf("status = %d, want the form again", resp.StatusCode)
	}
	body := responseBody(t, resp)
	mustContain(t, "the refused EPF form", body,
		"<b>The project lines add up to ₹2,34,000.00</b>",
		"They must equal the amount, ₹2,46,000.00. Add ₹12,000.00 to a line, or add another project.",
		`split-total is-bad`, "Lines total ₹2,34,000.00 of ₹2,46,000.00", "₹12,000.00 not split yet",
		`value="1,66,000.00"`)
}

func TestStatutoryDuplicateAsksForReason(t *testing.T) {
	f := newStatutoryFixture(t)
	first := createdID(t, f.s.postForm("/requests", f.tdsForm()))
	req, err := f.s.st.Request(f.s.ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	resp := f.s.postForm("/requests", f.tdsForm())
	body := responseBody(t, resp)
	mustContain(t, "the duplicate warning", body,
		"TDS for October 2026 was already raised as "+req.Number+". Give a reason to raise it again.",
		`name="duplicate_reason"`)
	again := f.tdsForm()
	again.Set("duplicate_reason", "Arrears top-up after the revised return")
	createdID(t, f.s.postForm("/requests", again))
}

// The edit screen shows the split lines as saved and saves new ones.
func TestStatutoryEditRoundTripsSplits(t *testing.T) {
	f := newStatutoryFixture(t)
	id := createdID(t, f.s.postForm("/requests", f.epfForm("68,000", "1,78,000")))
	page := f.s.get(fmt.Sprintf("/requests/%d/edit", id))
	mustContain(t, "the statutory edit screen", page, "Split across projects", `value="68,000.00"`, `value="1,78,000.00"`,
		`name="revision"`, `action="/requests/`+strconvFormat(id)+`/edit"`)
	if n := strings.Count(page, `name="split_project_id"`); n != 2 {
		t.Fatalf("the edit screen shows %d lines, want 2", n)
	}
	form := f.epfForm("1,00,000", "1,46,000")
	form.Set("revision", requestRevisionFromPage(t, page))
	resp := f.s.postForm(fmt.Sprintf("/requests/%d/edit", id), form)
	requireStatus(t, resp, http.StatusSeeOther)
	splits, err := f.s.st.RequestSplits(f.s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(splits) != 2 || splits[0].Amount != 10000000 || splits[1].Amount != 14600000 {
		t.Fatalf("splits after edit: %+v", splits)
	}
}

// Both Type filters on the request list (desktop toolbar and phone sheet)
// offer "Statutory payment", and choosing it keeps it selected and lists the
// statutory request.
func TestRequestListTypeFilterOffersStatutory(t *testing.T) {
	f := newStatutoryFixture(t)
	tdsID := createdID(t, f.s.postForm("/requests", f.tdsForm()))
	tds, err := f.s.st.Request(f.s.ctx, tdsID)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(f.s.get("/requests?scope=all&bucket=all"), `<option value="statutory" >Statutory payment</option>`); n != 2 {
		t.Fatalf("the request list offers Statutory payment in %d type filters, want 2", n)
	}
	page := f.s.get("/requests?scope=all&bucket=all&type=statutory")
	mustContain(t, "the filtered list", page, `<option value="statutory" selected>Statutory payment</option>`, tds.Number)
}
