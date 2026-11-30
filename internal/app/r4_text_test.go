package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// r4TextReturnDate is an expected return date a year from today: inside the
// range the request form allows (R4-4) whenever the tests run. Fixtures use it
// instead of a literal date, which would fall out of range once it passed.
var r4TextReturnDate = time.Now().AddDate(1, 0, 0).Format("2006-01-02")

// ADM-08: saving or deleting a recoverable category another admin has deleted
// shows the Configuration screen with a sentence, not a 500 or a bare error
// page. An existing category still saves.
func TestR4TextDeletedCategoryShowsSentence(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	for _, tc := range []struct {
		what string
		resp *http.Response
	}{
		{"save", s.postForm("/configuration/recoverable-categories", url.Values{"id": {"999"}, "name": {"Ghost"}, "requires": {"none"}})},
		{"save under a taken name", s.postForm("/configuration/recoverable-categories", url.Values{"id": {"999"}, "name": {"Other"}, "requires": {"none"}})},
		{"delete", s.postForm("/configuration/recoverable-categories/999/delete", url.Values{})},
	} {
		requireStatus(t, tc.resp, http.StatusNotFound)
		mustContain(t, tc.what+" of a deleted category", responseBody(t, tc.resp),
			"That recoverable category no longer exists.", `action="/configuration/recoverable-categories"`)
	}
	// Positive control.
	other := categoryIDByCode(t, s, "other")
	requireStatus(t, s.postForm("/configuration/recoverable-categories", url.Values{"id": {fmt.Sprint(other)}, "name": {"Other deposits"}, "requires": {"none"}, "active": {"on"}, "sort_order": {"6"}}), http.StatusSeeOther)
}

// INP-03: an expected return date out of range is refused on the request
// form's own field, with what was typed kept; one in range is raised.
func TestR4TextExpectedReturnDateMarksItsField(t *testing.T) {
	s := newAppTestServer(t)
	approver := seedSecondApprover(t, s)
	s.loginAdmin()
	form := func(date string) url.Values {
		return url.Values{
			"type": {"recoverable"}, "treatment": {"recoverable"},
			"recoverable_category": {"other"}, "short_title": {"Site deposit"}, "vendor_payee": {"Ravi Traders"},
			"amount": {"1,000.00"}, "purpose": {"Deposit for the site office"},
			"expected_return_date": {date}, "repayment_notes": {"Refunded on exit"},
			"manager_id": {strconvFormat(approver)},
		}
	}
	resp := s.postForm("/requests", form("0001-01-01"))
	requireStatus(t, resp, http.StatusBadRequest)
	body := responseBody(t, resp)
	mustContain(t, "refused return date", body, `aria-describedby="error-expected-return"`, `value="0001-01-01"`)
	if !strings.Contains(strings.ToLower(body), "the expected return date must be between today and five years from today") {
		t.Fatalf("the refusal does not explain the range: %s", firstLines(body))
	}
	requireStatus(t, s.postForm("/requests", form(time.Now().AddDate(0, 6, 0).Format("2006-01-02"))), http.StatusSeeOther)
}
