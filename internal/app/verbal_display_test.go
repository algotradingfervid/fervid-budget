package app

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

func TestVerbalHowText(t *testing.T) {
	for how, want := range map[string]string{
		"phone": "Phone call", "in_person": "In person", "message": "Message", "": "", "fax": "fax",
	} {
		if got := verbalHowText(how); got != want {
			t.Errorf("verbalHowText(%q) = %q, want %q", how, got, want)
		}
	}
}

// localAt is a timestamp at hh:mm on a local calendar day.
func localAt(day string, hh, mm int) *time.Time {
	d, err := time.ParseInLocation(time.DateOnly, day, time.Local)
	if err != nil {
		panic(err)
	}
	t := d.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
	return &t
}

// While the approver still has to record a paid verbal approval the pill says
// so; before any payment, or once recorded, the usual pill shows.
func TestStatusPillWhileApprovalIsToBeRecorded(t *testing.T) {
	recorded := localAt("2026-11-21", 10, 5)
	for _, tc := range []struct {
		name string
		req  store.Request
		want Pill
	}{
		{"paid, to be recorded", store.Request{Status: "completed", PaidOnVerbal: true, PaidAmount: 100}, Pill{"paidwait", "Paid · approval to be recorded"}},
		{"partly paid, to be recorded", store.Request{Status: "approved", PaidOnVerbal: true, PaidAmount: 100}, Pill{"paidwait", "Paid · approval to be recorded"}},
		{"nothing paid yet", store.Request{Status: "processing", PaidOnVerbal: true}, Pill{"processing", "With Accounts"}},
		{"recorded", store.Request{Status: "completed", PaidOnVerbal: true, PaidAmount: 100, ApprovalRecordedAt: recorded}, Pill{"completed", "Completed"}},
		{"ordinary", store.Request{Status: "completed", PaidAmount: 100}, Pill{"completed", "Completed"}},
		// Only approved, processing and completed read as paid; a status that
		// says more keeps its own pill (the "Paid on verbal approval" pill
		// still shows beside it).
		{"partial review, to be recorded", store.Request{Status: "partial_review", PaidOnVerbal: true, PaidAmount: 100},
			Pill{pillClass("partial_review"), requestStatusText("partial_review")}},
		{"completed partial, to be recorded", store.Request{Status: "completed_partial", PaidOnVerbal: true, PaidAmount: 100},
			Pill{pillClass("completed_partial"), requestStatusText("completed_partial")}},
	} {
		if got := statusPill(tc.req, 1); got != tc.want {
			t.Errorf("%s: statusPill = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestApprovalRecordedText(t *testing.T) {
	for _, tc := range []struct {
		recorded    *time.Time
		firstPaidOn string
		want        string
	}{
		{nil, "2026-11-18", "To be recorded"},
		{localAt("2026-11-21", 10, 5), "2026-11-18", "21 November 2026 · 3 days later"},
		{localAt("2026-11-19", 0, 1), "2026-11-18", "19 November 2026 · 1 day later"},
		{localAt("2026-11-18", 23, 59), "2026-11-18", "18 November 2026 · the same day"},
		{localAt("2026-11-17", 9, 0), "2026-11-18", "17 November 2026 · before payment"},
		{localAt("2026-11-17", 9, 0), "", "17 November 2026 · before payment"},
	} {
		if got := approvalRecordedText(tc.recorded, tc.firstPaidOn); got != tc.want {
			t.Errorf("approvalRecordedText(%v, %q) = %q, want %q", tc.recorded, tc.firstPaidOn, got, tc.want)
		}
	}
}

func TestVerbalLedgerPill(t *testing.T) {
	for _, tc := range []struct {
		p    store.Payment
		want Pill
	}{
		{store.Payment{PaidOnVerbal: true, RequestFirstPaidOn: "2026-11-18"}, Pill{"paidwait", "Paid on verbal approval · to be recorded"}},
		{store.Payment{PaidOnVerbal: true, RequestFirstPaidOn: "2026-11-18", ApprovalRecordedAt: localAt("2026-11-21", 10, 5)}, Pill{"verbal", "Paid on verbal approval · recorded 3 days later"}},
		{store.Payment{PaidOnVerbal: true, RequestFirstPaidOn: "2026-11-18", ApprovalRecordedAt: localAt("2026-11-17", 10, 5)}, Pill{"verbal", "Paid on verbal approval · recorded before payment"}},
	} {
		if got := verbalLedgerPill(tc.p); got != tc.want {
			t.Errorf("verbalLedgerPill(%+v) = %+v, want %+v", tc.p, got, tc.want)
		}
	}
}

func TestVerbalApprovalText(t *testing.T) {
	req := store.Request{ManagerName: "Kavita Rao", VerbalHow: "phone", VerbalOn: "2026-11-18"}
	if got, want := verbalApprovalText(req), "Kavita Rao · Phone call · 18 November 2026"; got != want {
		t.Errorf("verbalApprovalText = %q, want %q", got, want)
	}
	if got := verbalApprovalText(store.Request{ManagerName: "Kavita Rao"}); got != "" {
		t.Errorf("verbalApprovalText with no verbal approval = %q, want empty", got)
	}
}

// The request conversation draws the three CR-01 actions with their own dots.
func TestThreadDotsForVerbalApprovalActions(t *testing.T) {
	for action, want := range map[string][2]string{
		"mark_urgent": {"warn", "!"}, "reserve_verbal": {"brand", "◷"}, "record_approval": {"ok", "✓"},
	} {
		e := store.ThreadEntry{Kind: "event", Action: action}
		if got := threadDot(e); got != want[0] {
			t.Errorf("threadDot(%s) = %q, want %q", action, got, want[0])
		}
		if got := threadGlyph(e); got != want[1] {
			t.Errorf("threadGlyph(%s) = %q, want %q", action, got, want[1])
		}
	}
}

// verbalFixture is a completed request paid on a verbal approval (payment on
// 18 Sep 2026, approval recorded 21 Sep) beside an ordinary settled one.
type verbalFixture struct {
	reqID, payID, plainReqID, plainPayID int64
}

func seedVerbalFixture(t *testing.T, s *appTestServer) verbalFixture {
	t.Helper()
	_, headID := s.seedHead("Verbal")
	s.loginAdmin()
	var f verbalFixture
	f.reqID, f.payID = s.settleOneRequest(961, headID, 18500000, "185000.00", "settled", "2026-09-18")
	f.plainReqID, f.plainPayID = s.settleOneRequest(962, headID, 2500000, "25000.00", "settled", "2026-09-20")
	accountant := s.seedRoleUser("priya.verbal@example.test", "Priya Nair", "AccountsPass123", "Accounts")
	requester := s.seedRequester("arun.verbal@example.test", "Arun Mehta", "RequesterPass123")
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET urgent=1, paid_on_verbal=1, verbal_how='phone',
		verbal_on='2026-09-18', verbal_note='Away at Pune audit; approved on call 10:40.',
		verbal_recorded_by=?, verbal_checked_by=? WHERE id=?`, requester.ID, accountant.ID, f.reqID); err != nil {
		t.Fatal(err)
	}
	admin := s.admin()
	for _, a := range []string{"mark_urgent", "reserve_verbal", "record_approval"} {
		if err := s.st.RecordAudit(s.ctx, store.AuditInput{ActorID: &admin.ID, ActorName: admin.Name, Action: a,
			EntityType: "payment_request", EntityID: &f.reqID, Summary: admin.Name + " did " + a}); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// recordApproval stamps the fixture's approval as recorded on local 21 Sep.
func (f verbalFixture) recordApproval(t *testing.T, s *appTestServer) {
	t.Helper()
	if _, err := s.st.DB().Exec(`UPDATE payment_requests SET approval_recorded_at=? WHERE id=?`,
		localAt("2026-09-21", 10, 5).UTC(), f.reqID); err != nil {
		t.Fatal(err)
	}
}

func TestVerbalApprovalShowsOnRequestPageHistoryAndPaymentDetail(t *testing.T) {
	s := newAppTestServer(t)
	f := seedVerbalFixture(t, s)

	page := s.get(fmt.Sprintf("/requests/%d", f.reqID))
	mustContain(t, "request page before recording", page,
		`<span class="pill paidwait">Paid · approval to be recorded</span>`,
		`<span class="pill verbal no-dot">Paid on verbal approval</span>`,
		`<span class="tl-dot warn" aria-hidden="true">!</span>`,
		`<span class="tl-dot brand" aria-hidden="true">◷</span>`,
		`<span class="tl-dot ok" aria-hidden="true">✓</span>`)
	list := s.get("/requests?scope=all&bucket=all")
	mustContain(t, "requests list", list, `<span class="pill verbal no-dot">Paid on verbal approval</span>`)

	detail := s.get(fmt.Sprintf("/payments/%d", f.payID))
	mustContain(t, "payment detail before recording", detail,
		`<span class="pill verbal no-dot">Paid on verbal approval</span>`,
		"<dt>Verbal approval</dt>", "Phone call · 18 September 2026",
		"<dt>Verbal approval recorded by</dt><dd>Arun Mehta · checked by Priya Nair</dd>",
		"<dt>Approval recorded</dt><dd>To be recorded</dd>",
		"Away at Pune audit; approved on call 10:40.")

	f.recordApproval(t, s)
	page = s.get(fmt.Sprintf("/requests/%d", f.reqID))
	mustContain(t, "request page after recording", page, `<span class="pill completed">Completed</span>`)
	mustNotContain(t, "request page after recording", page, "Paid · approval to be recorded")
	detail = s.get(fmt.Sprintf("/payments/%d", f.payID))
	mustContain(t, "payment detail after recording", detail, "<dt>Approval recorded</dt><dd>21 September 2026 · 3 days later</dd>")

	plain := s.get(fmt.Sprintf("/payments/%d", f.plainPayID))
	mustNotContain(t, "ordinary payment detail", plain, "Verbal approval", "Paid on verbal approval")
}

func TestLedgerFiltersPaidOnVerbalApproval(t *testing.T) {
	s := newAppTestServer(t)
	f := seedVerbalFixture(t, s)

	all := s.get("/payments?month=2026-09")
	mustContain(t, "ledger", all, `<option value="verbal" >Paid on verbal approval</option>`,
		fmt.Sprintf(`href="/payments/%d"`, f.payID), fmt.Sprintf(`href="/payments/%d"`, f.plainPayID),
		`<span class="pill paidwait no-dot">Paid on verbal approval · to be recorded</span>`)

	verbal := s.get("/payments?month=2026-09&show=verbal")
	mustContain(t, "verbal ledger", verbal, `<option value="verbal" selected>Paid on verbal approval</option>`,
		fmt.Sprintf(`href="/payments/%d"`, f.payID))
	mustNotContain(t, "verbal ledger", verbal, fmt.Sprintf(`href="/payments/%d"`, f.plainPayID))

	f.recordApproval(t, s)
	mustContain(t, "ledger after recording", s.get("/payments?month=2026-09&show=verbal"),
		`<span class="pill verbal no-dot">Paid on verbal approval · recorded 3 days later</span>`)
}

func TestRequestsCSVCarriesTheVerbalApprovalColumns(t *testing.T) {
	s := newAppTestServer(t)
	f := seedVerbalFixture(t, s)
	f.recordApproval(t, s)

	resp := s.request(http.MethodGet, "/requests/export.csv?scope=all&bucket=all", nil, "")
	requireStatus(t, resp, http.StatusOK)
	records, err := csv.NewReader(strings.NewReader(responseBody(t, resp))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	header := records[0]
	wantCols := []string{"Paid on verbal approval", "Verbal approver", "How", "Verbal approval date",
		"Recorded by", "Checked by", "Approval recorded", "Gap (days)", "Verbal note"}
	start := slices.Index(header, wantCols[0])
	if start < 0 || !slices.Equal(header[start:start+len(wantCols)], wantCols) {
		t.Fatalf("CSV header = %v, want it to carry %v", header, wantCols)
	}
	rows := map[string][]string{}
	for _, rec := range records[1:] {
		rows[rec[0]] = rec[start : start+len(wantCols)]
	}
	// The verbal approver is the request's approver: settleOneRequest's
	// stand-in, since the admin who pays may not approve it (ruling R3-5).
	approver := mustUser(t, s, s.accountsR3Approver())
	want := []string{"Yes", approver.Name, "Phone call", "2026-09-18", "Arun Mehta", "Priya Nair", "2026-09-21", "3",
		"Away at Pune audit; approved on call 10:40."}
	if got := rows[requestNumber(961)]; !slices.Equal(got, want) {
		t.Errorf("verbal row = %q, want %q", got, want)
	}
	if got := rows[requestNumber(962)]; !slices.Equal(got, make([]string, len(wantCols))) {
		t.Errorf("ordinary row = %q, want blanks", got)
	}
}
