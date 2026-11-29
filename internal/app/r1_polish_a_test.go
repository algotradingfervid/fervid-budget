package app

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"fervidbudget/internal/store"
)

// Round-1 polish A: wording and small UI fixes left over from the reviews.

// Item 1: the sidebar names the /requests list the way its heading does: "My
// requests" for an own-scope reader, "All requests" for a wider scope.
func TestR1PolishASidebarNamesTheRequestListByScope(t *testing.T) {
	grants := []store.Grant{{Resource: "request", Action: "view"}}
	for _, tc := range []struct {
		scope, want string
	}{
		{store.ScopeOwn, "My requests"},
		{store.ScopeAssigned, "All requests"},
		{store.ScopeAll, "All requests"},
	} {
		perms := store.NewPermissionSet(grants, []store.ScopeGrant{{Resource: "request", Scope: tc.scope}})
		got := visibleLabels(buildShell(perms), false)
		if !slices.Contains(got, tc.want) {
			t.Errorf("scope %s: sidebar = %v, want %q", tc.scope, got, tc.want)
		}
	}
}

// r1PolishAAllRequests is navSpec's labels as a reader with a wider request
// scope than own sees them.
func r1PolishAAllRequests(labels []string) []string {
	out := slices.Clone(labels)
	for i, label := range out {
		if label == "My requests" {
			out[i] = "All requests"
		}
	}
	slices.Sort(out)
	return out
}

// Item 2: the deduction-reason star shows only when the store requires the
// reason: for a shortfall review always, and for "Fully settled" only when the
// payment is short.
func TestR1PolishADeductionReasonStarFollowsTheStoreRule(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Star")
	reqID := s.seedApprovedRequest(1, s.accountsR3Raiser(), s.accountsR3Approver(), headID, 5000000)
	s.loginAdmin()
	requireStatus(t, s.postForm(fmt.Sprintf("/requests/%d/record-payment", reqID), url.Values{}), http.StatusSeeOther)
	preview := func(amount string) string {
		form := url.Values{"amount": {amount}, "paid_on": {"2026-07-23"}, "payment_mode": {"bank_transfer"}, "reference_no": {"UTR-STAR"}}
		return responseBody(t, s.postFormHX(fmt.Sprintf("/requests/%d/settlement-preview", reqID), form))
	}
	star := func(sheet string) string {
		return between(t, sheet, `<label for="partial_reason">`, `</label>`)
	}
	short := star(preview("45000.00"))
	mustContain(t, "short payment star", short, `data-when="settlement:partial|settled"`, " hidden")
	full := star(preview("50000.00"))
	mustContain(t, "full payment star", full, `data-when="settlement:partial"`, " hidden")
	mustNotContain(t, "full payment star", full, "settled\"")

	// Positive control: a short "Fully settled" refused for want of a reason
	// comes back with the star showing.
	form := url.Values{"request_id": {strconvFormat(reqID)}, "head_id": {strconvFormat(headID)}, "paid_on": {"2026-07-23"},
		"amount": {"45000.00"}, "vendor_payee": {"Acme Landlord"}, "settlement": {"settled"},
		"reference_no": {"UTR-STAR"}, "payment_mode": {"bank_transfer"}}
	resp := s.postPayment(form)
	requireStatus(t, resp, http.StatusBadRequest)
	refused := star(responseBody(t, resp))
	mustContain(t, "refused short settlement star", refused, `data-when="settlement:partial|settled">*</span>`)
}

// Item 3: counts on the grid, the ledger and the review page agree with their
// nouns.
func TestR1PolishACountsArePluralised(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Plural")
	s.loginAdmin()
	month := "2026-07"
	ledger := func() string {
		return between(t, s.get("/payments?month="+month), `<p class="sub muted">`, `</p>`)
	}
	mustContain(t, "empty ledger", ledger(), " 0 entries ")
	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by) VALUES(?,?,?,?,?)`,
		headID, month+"-10", int64(100000), "Acme", admin.ID); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "one-entry ledger", ledger(), " 1 entry ")

	// The grid's filtered note and Month Close summary, and the review page's
	// phone summary (which always has at least three checks today).
	perms := store.NewPermissionSet(store.AllGrants(), nil)
	grid := func(heads, noActivity int) string {
		rows := make([]store.GridRow, heads)
		return r1PolishARender(t, "grid", PageData{Perms: perms, Month: month,
			Grid:      store.GridData{Filtered: true, Rows: rows[:1]},
			CloseGrid: store.GridData{Rows: rows, NoActivity: noActivity}})
	}
	mustContain(t, "one-head grid", grid(1, 1), "Showing 1 of 1 head.", "1 head has no budget or activity")
	mustContain(t, "two-head grid", grid(2, 2), "Showing 1 of 2 heads.", "2 heads have no budget or activity")
	review := func(checks int) string {
		return r1PolishARender(t, "accounts_review_page", PageData{Perms: perms,
			AccountsReview: AccountsReviewView{CheckCount: checks}})
	}
	mustContain(t, "one-check review", review(1), "· 1 check<")
	mustContain(t, "three-check review", review(3), "· 3 checks<")
}

// r1PolishARender executes one of the app's templates on its own.
func r1PolishARender(t *testing.T, name string, data PageData) string {
	t.Helper()
	var buf bytes.Buffer
	if err := parseTemplates().ExecuteTemplate(&buf, name, data); err != nil {
		t.Fatalf("render %s: %v", name, err)
	}
	return buf.String()
}

// Item 4: refusing an edit offers cancellation only when the Request
// cancellation button would be there: never once part of it is paid.
func TestR1PolishAEditRefusalOffersCancellationOnlyWhenAvailable(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("EditRefusal")
	requester := s.seedRequester("editrefusal@example.test", "Edit Refusal", "RequesterPass123")
	id := s.seedApprovedRequest(51, requester.ID, admin.ID, headID, 1200000)
	edit := fmt.Sprintf("/requests/%d/edit", id)
	s.login(requester.Email, "RequesterPass123")

	// Positive control: unpaid, so cancellation is really available.
	resp := s.request(http.MethodGet, edit, nil, "")
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "unpaid edit refusal", responseBody(t, resp), "It is approved and locked.", "Ask for it to be cancelled instead.")

	if _, err := s.st.DB().ExecContext(s.ctx, `INSERT INTO payments(head_id,paid_on,amount,vendor_payee,entered_by,request_id,settlement) VALUES(?,?,?,?,?,?,'installment')`,
		headID, "2026-11-18", int64(700000), "Acme Landlord", admin.ID, id); err != nil {
		t.Fatal(err)
	}
	resp = s.request(http.MethodGet, edit, nil, "")
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "partly-paid edit refusal", body, "It is approved and locked.")
	mustNotContain(t, "partly-paid edit refusal", body, "cancelled instead")
}

// Item 4: a requester without request:cancel is not offered it either.
func TestR1PolishAEditRefusalWithoutTheCancelGrant(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("EditNoCancel")
	requester := s.seedProbeUser("editnocancel@example.test", "Edit No Cancel", "RequesterPass123", "Editor only",
		[]store.Grant{{Resource: "request", Action: "view"}, {Resource: "request", Action: "edit"}}, []store.ScopeGrant{{Resource: "request", Scope: store.ScopeOwn}})
	id := s.seedApprovedRequest(52, requester.ID, admin.ID, headID, 1200000)
	s.login(requester.Email, "RequesterPass123")
	resp := s.request(http.MethodGet, fmt.Sprintf("/requests/%d/edit", id), nil, "")
	requireStatus(t, resp, http.StatusBadRequest)
	mustNotContain(t, "no-cancel edit refusal", responseBody(t, resp), "cancelled instead")
}

// Item 5: a rejected request that was already re-raised links to the copy
// instead of offering "Raise it again".
func TestR1PolishAReraisedRequestLinksToItsCopy(t *testing.T) {
	s := newAppTestServer(t)
	admin, headID := s.seedHead("Reraised link")
	requester := s.seedRequester("reraised@example.test", "Reraised Requester", "ReraisedPass123")
	rejected := s.seedPendingRequest(912, requester.ID, admin.ID, headID, 130000)
	s.loginAdmin()
	requireStatus(t, s.submitScreen(fmt.Sprintf("/requests/%d/reject", rejected),
		url.Values{"reason": {"Wrong head"}}), http.StatusSeeOther)

	s.login("reraised@example.test", "ReraisedPass123")
	path := fmt.Sprintf("/requests/%d", rejected)
	// Positive control: not yet re-raised, so it offers to raise it again.
	page := s.get(path)
	mustContain(t, "rejected, not re-raised", page, ">Raise it again</button>")
	mustNotContain(t, "rejected, not re-raised", page, "View re-raised request")

	resp := s.postForm(path+"/reraise", url.Values{})
	requireStatus(t, resp, http.StatusSeeOther)
	var copyID int64
	if _, err := fmt.Sscanf(resp.Header.Get("Location"), "/requests/%d/submitted", &copyID); err != nil {
		t.Fatalf("re-raise went to %q: %v", resp.Header.Get("Location"), err)
	}
	page = s.get(path)
	mustContain(t, "rejected and re-raised", page, fmt.Sprintf(`<a class="btn primary" href="/requests/%d">View re-raised request</a>`, copyID))
	mustNotContain(t, "rejected and re-raised", page, "Raise it again")
}

// Item 6: an approver who may record a verbal pay-out reads "Waiting on you to
// record your approval" on every screen that shows the waiting line, not just
// the request page.
func TestR1PolishAWaitingOnNamesTheRecordStepEverywhere(t *testing.T) {
	s := newAppTestServer(t)
	seedSecondApprover(t, s)
	id, _, _ := verbalRecordFixture(t, s, 53, "2026-11-18")
	want := `<span class="waiting you">Waiting on you to record your approval</span>`
	s.login("kavita@example.test", "ApproverPass123")

	mustContain(t, "requests list", s.get("/requests?bucket=all"), want)
	mustContain(t, "dashboard", s.get("/"), want)
	// The payment screens need the approver to work payments too.
	s.grantAlso(mustUserByEmail(t, s, "kavita@example.test"), "Approver who pays", []store.Grant{
		{Resource: "payment", Action: "view"}, {Resource: "payment", Action: "create"}, {Resource: "payment", Action: "process"}},
		[]store.ScopeGrant{{Resource: "payment", Scope: store.ScopeAll}})
	var payID int64
	if err := s.st.DB().QueryRowContext(s.ctx, `SELECT id FROM payments WHERE request_id=?`, id).Scan(&payID); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "payment page", s.get(fmt.Sprintf("/payments/%d", payID)), want)
	mustContain(t, "entry screen for a completed request", s.get(fmt.Sprintf("/payments/new?request=%d", id)), want)
	// The partial-review screen passes the permissions too, but there the
	// approver already has the turn, which keeps its own wording.
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE payment_requests SET status='partial_review' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "partial review", s.get(fmt.Sprintf("/requests/%d/partial-review", id)), `<span class="waiting you">Waiting on you</span>`)
}

// Item 7: a refused role save shows the Roles screen again with the reason and
// what was posted, not a bare error page. An existing name over the limit is
// the case that reaches it through the form.
func TestR1PolishARefusedRoleSaveKeepsTheForm(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	requireStatus(t, s.postForm("/roles/new", url.Values{"name": {"Long Name"}}), http.StatusSeeOther)
	roleID := s.roleIDByName(t, "Long Name")
	long := strings.Repeat("L", store.MaxNameLength+1)
	if _, err := s.st.DB().ExecContext(s.ctx, `UPDATE roles SET name=? WHERE id=?`, long, roleID); err != nil {
		t.Fatal(err)
	}
	save := url.Values{"role_id": {roleID}, "name": {long}, "description": {"Typed description"}, "perm": {"request:view"}}
	resp := s.postForm("/roles", save)
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refused role save", body,
		"<h1>Roles &amp; permissions</h1>",
		"Role name must be at most 120 characters.",
		`value="Typed description"`,
		`<input type="checkbox" name="perm" value="request:view" data-cell="requests:view" checked>`)
	if grants, _, err := s.st.RolePermissions(s.ctx, parseID(roleID)); err != nil || len(grants) != 0 {
		t.Fatalf("refused save wrote grants %v (%v)", grants, err)
	}

	// A name another role already has gets the duplicate sentence.
	save.Set("name", "Admin")
	resp = s.postForm("/roles", save)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "duplicate role name", responseBody(t, resp), "A role with this name already exists. Choose a different name.")

	// Positive control: a name within the limit saves.
	save.Set("name", "Short Name")
	requireStatus(t, s.postForm("/roles", save), http.StatusSeeOther)
	if grants, _, err := s.st.RolePermissions(s.ctx, parseID(roleID)); err != nil || len(grants) != 1 {
		t.Fatalf("saved grants = %v (%v), want request:view", grants, err)
	}
}

// Item 9: a stored mode that is one of the configured modes in another
// spelling ("neft" for "NEFT") is offered once, selected.
func TestR1PolishAStoredModeInAnotherSpellingIsOfferedOnce(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	id := s.seedVendorWithBank("Spelling Supplier")
	path := "/vendors/" + strconvFormat(id)
	setMode := func(mode string) {
		if _, err := s.st.DB().Exec(`UPDATE vendors SET default_payment_mode=? WHERE id=?`, mode, id); err != nil {
			t.Fatal(err)
		}
	}
	modeSelect := func() string { return between(t, s.get(path), `<select id="b-mode"`, `</select>`) }

	setMode("neft")
	got := modeSelect()
	mustContain(t, "stored neft", got, `<option value="neft" selected>`)
	if n := strings.Count(strings.ToLower(got), `<option value="neft"`); n != 1 {
		t.Fatalf("NEFT offered %d times:\n%s", n, got)
	}

	// Positive control: the configured spelling is selected as it is.
	setMode("RTGS")
	got = modeSelect()
	mustContain(t, "stored RTGS", got, `<option value="RTGS" selected>`, `<option value="NEFT" >`)
}
