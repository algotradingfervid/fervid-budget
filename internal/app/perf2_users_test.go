package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// PERF-08: /users lists userPageSize users a page, with Previous and Next
// links, a search over name and email, and no edit sheet per row, so the page
// no longer grows by a sheet for every user. Without JavaScript an Edit
// button still opens that user's sheet, from any page or search.
func TestPerf2UsersScreenIsPagedWithSheetsOnDemand(t *testing.T) {
	s := newAppTestServer(t)
	var last int64
	for i := 0; i < userPageSize+20; i++ {
		last = s.seedRequester(fmt.Sprintf("perf2-user-%03d@example.test", i), fmt.Sprintf("Perf2 User %03d", i), "StrongTestPassword!42").ID
	}
	s.loginAdmin()

	first := s.get("/users")
	if n := strings.Count(first, `<input type="hidden" name="edit"`); n != userPageSize {
		t.Fatalf("first page lists %d users, want %d", n, userPageSize)
	}
	total := userPageSize + 20 + 1 // and the admin
	mustContain(t, "first page", first, fmt.Sprintf("Showing 1–%d of %d", userPageSize, total), fmt.Sprintf(`href="/users?q=&amp;offset=%d">Next →`, userPageSize))
	mustNotContain(t, "first page", first, `class="overlay" id="user-`+fmt.Sprint(last)+`"`, "← Previous")
	// Each row's sheet used to add about 2.8 KB; a page is now far smaller
	// than one sheet per user would make it.
	if len(first) > 200*1024 {
		t.Fatalf("first page is %d bytes", len(first))
	}

	second := s.get(fmt.Sprintf("/users?offset=%d", userPageSize))
	mustContain(t, "second page", second, fmt.Sprintf("Showing %d–%d of %d", userPageSize+1, total, total), "← Previous")
	mustNotContain(t, "second page", second, "Next →")

	// Search narrows the list, and its Edit buttons keep the search.
	found := s.get("/users?q=" + "PERF2-USER-007")
	if n := strings.Count(found, `<input type="hidden" name="edit"`); n != 1 {
		t.Fatalf("search lists %d users, want 1", n)
	}
	mustContain(t, "search", found, `<input type="hidden" name="q" value="PERF2-USER-007">`)
	mustContain(t, "no match", s.get("/users?q=nobody-at-all"), "No users match this search.")

	// The sheet of a user on the second page opens on demand, filled.
	sheet := s.get(fmt.Sprintf("/users?edit=%d", last))
	mustContain(t, "sheet on demand", sheet, fmt.Sprintf(`<div class="overlay" id="user-%d" data-open-on-load>`, last), `name="default_approver_id"`)
	if n := strings.Count(sheet, `class="overlay" id="user-`) - strings.Count(sheet, `id="user-new"`); n != 1 {
		t.Fatalf("%d user sheets drawn, want 1", n)
	}
}

// A sheet opened from a searched or later page goes back to that list: its
// Cancel and close keep q and offset, and a refused save keeps showing it.
func TestPerf2UserSheetKeepsTheListItCameFrom(t *testing.T) {
	s := newAppTestServer(t)
	var last int64
	for i := 0; i < userPageSize+5; i++ {
		last = s.seedRequester(fmt.Sprintf("perf2-keep-%03d@example.test", i), fmt.Sprintf("Perf2 Keep %03d", i), "StrongTestPassword!42").ID
	}
	s.loginAdmin()
	back := fmt.Sprintf(`href="/users?q=perf2&amp;offset=%d" data-close="user-%d"`, userPageSize, last)

	sheet := s.get(fmt.Sprintf("/users?edit=%d&q=perf2&offset=%d", last, userPageSize))
	if n := strings.Count(sheet, back); n != 2 {
		t.Fatalf("%d of Cancel and close go back to the list, want 2:\n%s", n, sheet[strings.Index(sheet, fmt.Sprintf(`id="user-%d"`, last)):])
	}
	mustContain(t, "the sheet", sheet, `<input type="hidden" name="q" value="perf2">`, fmt.Sprintf(`<input type="hidden" name="offset" value="%d">`, userPageSize))

	// A refused save (a user may not approve their own requests) redraws the
	// same list behind the sheet.
	res := s.postForm("/users", url.Values{"id": {strconvFormat(last)}, "email": {fmt.Sprintf("perf2-keep-%03d@example.test", userPageSize+4)},
		"name": {"Kept"}, "role": {"data_entry"}, "active": {"on"}, "role_ids": {s.roleIDByName(t, "Requester")},
		"default_approver_id": {strconvFormat(last)}, "q": {"perf2"}, "offset": {strconv.Itoa(userPageSize)}})
	requireStatus(t, res, http.StatusBadRequest)
	body := responseBody(t, res)
	mustContain(t, "the refused save", body, fmt.Sprintf("Showing %d–%d of %d", userPageSize+1, userPageSize+5, userPageSize+5), back, `role="alert"`)

	// Positive control: from the plain list both go back to the plain list.
	plain := s.get(fmt.Sprintf("/users?edit=%d", last))
	if n := strings.Count(plain, fmt.Sprintf(`href="/users" data-close="user-%d"`, last)); n != 2 {
		t.Fatalf("%d of Cancel and close go back to /users, want 2", n)
	}
}
