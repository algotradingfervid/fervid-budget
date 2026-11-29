package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// R2-18: without JavaScript "＋ Add a deduction" and a line's ✕ post the
// review form back (ded_op). The page comes back with the line added or
// removed, everything typed kept, the net drawn from the typed lines, and
// nothing saved.
func TestR2NojsDeductionOpsRedrawTheReview(t *testing.T) {
	f := newReviewAppFixture(t)
	s := f.s
	s.login(f.am.Email, amPassword)
	page := s.get(f.path("accounts-review"))
	mustContain(t, "the review page", page, `name="ded_op" value="add"`, `name="ded_op" value="remove:0"`, `name="ded_op" value="refresh"`)

	twoLines := func(op string) url.Values {
		form := f.approveForm(t, "2,000")
		form["ded_kind"] = []string{"tds", "gst"}
		form["ded_section"] = []string{"194C", ""}
		form["ded_rate"] = []string{"2", ""}
		form["ded_amount"] = []string{"2,000", "500"}
		form["ded_note"] = []string{"", "Input credit"}
		form.Set("ded_op", op)
		return form
	}

	resp := s.postForm(f.path("accounts-approve"), twoLines("add"))
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	if n := strings.Count(body, `name="ded_kind"`); n != 3 {
		t.Fatalf("after adding a line there are %d, want 3", n)
	}
	mustContain(t, "the added line", body, `value="2,000"`, `value="500"`, `value="Input credit"`,
		"Pay before Friday — vendor is holding delivery.", "₹97,500.00")
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("adding a line saved the review: status %q", got)
	}

	resp = s.postForm(f.path("accounts-approve"), twoLines("remove:0"))
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	if n := strings.Count(body, `name="ded_kind"`); n != 1 {
		t.Fatalf("after removing a line there are %d, want 1", n)
	}
	mustContain(t, "the line left", body, `value="500"`, "₹99,500.00")
	mustNotContain(t, "the removed line", body, `value="2,000"`)

	// Update the net: the same lines, the net drawn from them.
	resp = s.postForm(f.path("accounts-approve"), twoLines("refresh"))
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	mustContain(t, "the refreshed net", body, `value="2,000"`, `value="500"`, "₹97,500.00")

	// An op the page never offers is refused, and saves nothing.
	resp = s.postForm(f.path("accounts-approve"), twoLines("remove:x"))
	requireStatus(t, resp, http.StatusBadRequest)
	resp.Body.Close()
	if got := requestStatusApp(t, s, f.id); got != "accounts_review" {
		t.Fatalf("status = %q", got)
	}

	// Positive control: without ded_op the form still approves.
	form := f.approveForm(t, "2,000")
	resp = s.postForm(f.path("accounts-approve"), form)
	requireStatus(t, resp, http.StatusSeeOther)
	resp.Body.Close()
	if got := requestStatusApp(t, s, f.id); got != "processing" {
		t.Fatalf("status = %q", got)
	}
}

// R2-18: without JavaScript the statutory form's "＋ Add project", a line's ✕
// and "Update the form" post the whole form (split_op), which comes back with
// the lines changed, everything typed kept and nothing raised.
func TestR2NojsStatutorySplitOpsRedrawTheForm(t *testing.T) {
	f := newStatutoryFixture(t)
	page := f.s.get("/requests/new?type=statutory")
	mustContain(t, "the statutory form", page, `name="split_op" value="refresh"`)
	countStatutory := func() int {
		var n int
		if err := f.s.st.DB().QueryRowContext(f.s.ctx, `SELECT COUNT(*) FROM payment_requests WHERE type='statutory'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	form := f.epfForm("68,000", "1,78,000")
	form.Set("split_op", "add")
	resp := f.s.postForm("/requests", form)
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	if n := strings.Count(body, `name="split_project_id"`); n != 3 {
		t.Fatalf("after adding a project there are %d lines, want 3", n)
	}
	mustContain(t, "the redrawn form", body, `value="68,000.00"`, `value="1,78,000.00"`, `value="EPF for October 2026"`,
		"Lines total ₹2,46,000.00 of ₹2,46,000.00", `name="split_op" value="remove:2"`, `name="submission_key"`)
	if n := countStatutory(); n != 0 {
		t.Fatalf("adding a project raised %d requests", n)
	}

	form.Set("split_op", "remove:1")
	body = responseBody(t, f.s.postForm("/requests", form))
	if n := strings.Count(body, `name="split_project_id"`); n != 1 {
		t.Fatalf("after removing a project there are %d lines, want 1", n)
	}
	mustContain(t, "the line left", body, `value="68,000.00"`, "₹1,78,000.00 not split yet")

	// A new category with JavaScript off: "Update the form" redraws for it.
	tds := f.tdsForm()
	tds.Set("split_op", "refresh")
	body = responseBody(t, f.s.postForm("/requests", tds))
	mustContain(t, "the TDS fields", body, "Outside the budget", `value="TDS deducted on vendor payments in October 2026"`)
	mustNotContain(t, "the TDS fields", body, `name="split_project_id"`)

	bad := f.epfForm("68,000", "1,78,000")
	bad.Set("split_op", "remove:9")
	resp = f.s.postForm("/requests", bad)
	requireStatus(t, resp, http.StatusBadRequest)
	resp.Body.Close()
	if n := countStatutory(); n != 0 {
		t.Fatalf("a split op raised %d requests", n)
	}

	// The edit screen: adding a line keeps the stored request as it was.
	id := createdID(t, f.s.postForm("/requests", f.epfForm("68,000", "1,78,000")))
	edit := f.s.get(fmt.Sprintf("/requests/%d/edit", id))
	change := f.epfForm("1,00,000", "1,46,000")
	change.Set("revision", requestRevisionFromPage(t, edit))
	change.Set("split_op", "add")
	resp = f.s.postForm(fmt.Sprintf("/requests/%d/edit", id), change)
	body = responseBody(t, resp)
	requireStatus(t, resp, http.StatusOK)
	if n := strings.Count(body, `name="split_project_id"`); n != 3 {
		t.Fatalf("the edit screen has %d lines after adding one, want 3", n)
	}
	mustContain(t, "the edit redraw", body, `value="1,00,000.00"`, `value="1,46,000.00"`, `action="/requests/`+strconvFormat(id)+`/edit"`)
	splits, err := f.s.st.RequestSplits(f.s.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(splits) != 2 || splits[0].Amount != 6800000 {
		t.Fatalf("adding a line on the edit screen saved it: %+v", splits)
	}

	// Positive control: the redrawn form still saves without split_op.
	change.Del("split_op")
	change.Set("revision", requestRevisionFromPage(t, body))
	requireStatus(t, f.s.postForm(fmt.Sprintf("/requests/%d/edit", id), change), http.StatusSeeOther)
}

// A user whose saved default approver can no longer approve: the edit sheet
// shows that approver, marked, instead of quietly showing None, and saving it
// is refused on the sheet with nothing cleared. Picking an eligible approver
// then saves.
func TestR2NojsUserEditKeepsAnIneligibleApprover(t *testing.T) {
	s := newAppTestServer(t)
	former := s.seedManager("r2nojs-former@example.test", "Nojs Former", "StrongTestPassword!42")
	current := s.seedManager("r2nojs-current@example.test", "Nojs Current", "StrongTestPassword!42")
	subject := s.seedRequester("r2nojs-subject@example.test", "Nojs Subject", "StrongTestPassword!42")
	admin := s.admin()
	if err := s.st.SetUserDefaultApprover(s.ctx, admin, subject.ID, former.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.st.SetUserRoles(s.ctx, admin, former.ID, []int64{s.roleID(t, "Requester")}); err != nil {
		t.Fatal(err)
	}
	s.loginAdmin()

	page := s.get("/users")
	mustContain(t, "the JS list's marker", page, `data-chosen-name="Nojs Former"`)
	page = s.get(fmt.Sprintf("/users?edit=%d", subject.ID))
	mustContain(t, "the served sheet", page,
		fmt.Sprintf(`<option value="%d" selected>Nojs Former (can't approve now)</option>`, former.ID))

	form := url.Values{"id": {strconvFormat(subject.ID)}, "email": {subject.Email}, "name": {"Nojs Subject Renamed"},
		"role": {subject.Role}, "role_ids": {s.roleIDByName(t, "Requester")}, "active": {"on"},
		"default_approver_id": {strconvFormat(former.ID)}}
	resp := s.postForm("/users", form)
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusBadRequest)
	mustContain(t, "the refused save", body,
		fmt.Sprintf(`<div class="overlay" id="user-%d" data-open-on-load>`, subject.ID),
		"Choose an active default approver with permission to approve requests",
		`value="Nojs Subject Renamed"`,
		fmt.Sprintf(`<option value="%d" selected>Nojs Former (can't approve now)</option>`, former.ID))
	saved, err := s.st.UserByID(s.ctx, subject.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.DefaultApproverID != former.ID || saved.Name != "Nojs Subject" {
		t.Fatalf("a refused save changed the user: approver %d, name %q", saved.DefaultApproverID, saved.Name)
	}

	form.Set("default_approver_id", strconvFormat(current.ID))
	requireStatus(t, s.postForm("/users", form), http.StatusSeeOther)
	saved, err = s.st.UserByID(s.ctx, subject.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.DefaultApproverID != current.ID || saved.Name != "Nojs Subject Renamed" {
		t.Fatalf("the corrected save: approver %d, name %q", saved.DefaultApproverID, saved.Name)
	}
}

// Saving a user id that does not exist is not a mistake the admin can fix on
// a sheet: it gets the 404 error page, not the users screen.
func TestR2NojsUserEditOfAMissingUserIs404(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	form := url.Values{"id": {"999999"}, "email": {"nobody@example.test"}, "name": {"Nobody"},
		"role": {"data_entry"}, "role_ids": {s.roleIDByName(t, "Requester")}, "active": {"on"}, "default_approver_id": {"0"}}
	resp := s.postForm("/users", form)
	body := responseBody(t, resp)
	requireStatus(t, resp, http.StatusNotFound)
	mustContain(t, "the missing user's save", body, "Return to dashboard")
	mustNotContain(t, "the missing user's save", body, `data-open-on-load`, "<h1>Users</h1>")
}
