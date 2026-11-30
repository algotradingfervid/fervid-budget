package app

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"fervidbudget/internal/money"
)

// QUA-09 / USR-08 / PERF-05: the All recoverables list draws one page, and its
// footer count and outstanding total cover the whole filter. The pager keeps
// every filter.
func TestR2RecovListIsPagedWithWholeFilterTotals(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Recoverable")
	n := recoverablePageSize + 1
	var total int64
	for i := 1; i <= n; i++ {
		amount := int64(i) * 1000
		seedRecoverable(t, s, headID, fmt.Sprintf("PR-2026-%06d", i), "emd", "Ridge Metro", r4TextReturnDate, "2026-01-05", amount)
		total += amount
	}
	s.loginAdmin()

	body := s.get("/recoverables/list?order=number&q=PR-2026")
	if rows := strings.Count(body, `class="t-lead" data-label="Request"`); rows != recoverablePageSize {
		t.Fatalf("the list drew %d rows, want one page of %d", rows, recoverablePageSize)
	}
	mustContain(t, "the first page", html.UnescapeString(body),
		fmt.Sprintf("Showing 1–%d of %d", recoverablePageSize, n),
		money.FormatPaise(total),
		fmt.Sprintf("offset=%d", recoverablePageSize),
		"order=number", "q=PR-2026",
	)
	last := s.get(fmt.Sprintf("/recoverables/list?order=number&q=PR-2026&offset=%d", recoverablePageSize))
	if rows := strings.Count(last, `class="t-lead" data-label="Request"`); rows != 1 {
		t.Fatalf("the last page drew %d rows, want 1", rows)
	}
	mustContain(t, "the last page", html.UnescapeString(last), fmt.Sprintf("PR-2026-%06d", n), money.FormatPaise(total), "offset=0")

	// Positive control: a short list shows every row and no pager.
	short := s.get("/recoverables/list?q=PR-2026-000001")
	if strings.Contains(short, "Showing ") || strings.Count(short, `class="t-lead" data-label="Request"`) != 1 {
		t.Fatalf("a one-row filter is paged or misses its row")
	}
}

// PERF-04: the detail page reads its register row by request id. A search by
// number would also match PR-2026-0008011, so the page must still show
// PR-2026-000801's own balance and ageing.
func TestR2RecovDetailReadsItsOwnRowByID(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Recoverable")
	want := seedRecoverable(t, s, headID, "PR-2026-000801", "emd", "Coastal Power", "2026-06-30", "2026-02-12", 200000)
	seedRecoverable(t, s, headID, "PR-2026-0008011", "emd", "Coastal Power", "2099-06-30", "2026-02-12", 90000)
	s.loginAdmin()

	body := html.UnescapeString(s.get(fmt.Sprintf("/recoverables/%d", want)))
	mustContain(t, "the detail page", body,
		`<span class="rh-amt">`+money.FormatPaise(200000)+`</span>`,
		"Outstanding balance · "+money.FormatPaise(200000),
		"days overdue", "Past its expected return date")
	if strings.Contains(body, money.FormatPaise(90000)) || strings.Contains(body, "days to go") {
		t.Fatal("the detail page shows PR-2026-0008011's figures")
	}
}

// ADM-05: a refused category save is a sentence on the Configuration screen,
// with what the admin typed still in the field.
func TestR2RecovRefusedCategorySaveStaysOnConfiguration(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()

	// A new category with a taken name.
	resp := s.postForm("/configuration/recoverable-categories", url.Values{
		"id": {"0"}, "name": {"emd"}, "requires": {"project"}, "active": {"on"},
	})
	requireStatus(t, resp, http.StatusBadRequest)
	body := html.UnescapeString(responseBody(t, resp))
	mustContain(t, "refused create", body, "Recoverable categories", "A recoverable category named emd already exists. Choose another name.", `id="nc-name" name="name" placeholder="e.g. Retention deposit" maxlength="120" required value="emd"`)
	newForm := body[strings.Index(body, `id="nc-req"`):]
	if !strings.HasPrefix(newForm[strings.Index(newForm, `<option value="project"`):], `<option value="project" selected>`) {
		t.Fatal("the refused new category lost its requirement")
	}

	// A rename to a taken name keeps the typed name, the unticked Active box
	// and the posted order in that row.
	pbg := recoverableCategoryID(t, s, "PBG")
	resp = s.postForm("/configuration/recoverable-categories", url.Values{
		"id": {fmt.Sprint(pbg)}, "name": {" EMD "}, "requires": {"none"}, "sort_order": {"7"},
	})
	requireStatus(t, resp, http.StatusBadRequest)
	body = html.UnescapeString(responseBody(t, resp))
	mustContain(t, "refused rename", body, "A recoverable category named EMD already exists. Choose another name.",
		fmt.Sprintf(`<input form="rc-%d" name="name" aria-label="Name for PBG" value=" EMD "`, pbg))
	row := body[strings.Index(body, fmt.Sprintf(`<form id="rc-%d"`, pbg)):]
	row = row[:strings.Index(row, "</form>")]
	if !strings.Contains(row, `name="sort_order" value="7"`) || strings.Contains(row, "checked") {
		t.Fatalf("the refused row lost its order or Active box: %s", row)
	}

	// A requirement the form never offers is refused on the same screen.
	resp = s.postForm("/configuration/recoverable-categories", url.Values{"id": {"0"}, "name": {"Retention"}, "requires": {"everything"}})
	requireStatus(t, resp, http.StatusBadRequest)
	body = html.UnescapeString(responseBody(t, resp))
	mustContain(t, "unknown requirement", body, "Recoverable categories", "That category requirement is not recognised.", `value="Retention"`)

	// Positive control: an Indic name is saved and listed.
	resp = s.postForm("/configuration/recoverable-categories", url.Values{"id": {"0"}, "name": {"जमानत राशि"}, "requires": {"none"}, "active": {"on"}})
	requireStatus(t, resp, http.StatusSeeOther)
	_ = responseBody(t, resp)
	if recoverableCategoryID(t, s, "जमानत राशि") == 0 {
		t.Fatal("the Indic category was not saved")
	}
}
