package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// r1PolishAOrderMessage is the refusal for an order that is not a whole
// number of 0 or more.
const r1PolishAOrderMessage = "Enter the order as a whole number, 0 or more."

// Follow-up: a project or head order that is not a whole number of 0 or more
// is refused on its field with the form kept, never saved as 0.
func TestR1PolishAMasterSortOrderIsRefusedOnItsField(t *testing.T) {
	s := newAppTestServer(t)
	_, headID := s.seedHead("Order")
	projectID := projectOf(t, s, headID)
	s.loginAdmin()
	for _, bad := range []string{"abc", "-1", "2.5"} {
		resp := s.postForm("/projects", url.Values{"name": {"Order Project " + bad}, "sort_order": {bad}, "active": {"on"}})
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, "refused project order "+bad, responseBody(t, resp),
			`value="Order Project `+bad+`"`, `value="`+bad+`"`, `id="project-new-order-error">`+r1PolishAOrderMessage, "Add Project")

		resp = s.postForm("/heads", url.Values{"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectID)},
			"name": {"Rent Order " + bad}, "due_day": {"9"}, "sort_order": {bad}, "active": {"on"}})
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, "refused head order "+bad, responseBody(t, resp),
			`value="Rent Order `+bad+`"`, `value="`+bad+`"`, fmt.Sprintf(`id="head-%d-order-error">`, headID)+r1PolishAOrderMessage)
	}
	var n int
	if err := s.st.DB().QueryRowContext(s.ctx, `SELECT count(*) FROM projects WHERE name LIKE 'Order Project %'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("refused projects were saved: %d (%v)", n, err)
	}

	// Positive controls: a whole number saves, and a blank order is 0.
	requireStatus(t, s.postForm("/projects", url.Values{"name": {"Order Project ok"}, "sort_order": {"4"}, "active": {"on"}}), http.StatusSeeOther)
	requireStatus(t, s.postForm("/heads", url.Values{"id": {fmt.Sprint(headID)}, "project_id": {fmt.Sprint(projectID)},
		"name": {"Rent Order ok"}, "due_day": {"9"}, "sort_order": {""}, "active": {"on"}}), http.StatusSeeOther)
	var order int
	if err := s.st.DB().QueryRowContext(s.ctx, `SELECT sort_order FROM projects WHERE name='Order Project ok'`).Scan(&order); err != nil || order != 4 {
		t.Fatalf("saved project order = %d (%v), want 4", order, err)
	}
}

// Follow-up: the statutory category save refuses a bad order rather than
// saving it as 0. The order is a hidden field, so the refusal is the page
// alert, and the category is left as it was.
func TestR1PolishAStatutoryCategorySortOrderIsRefused(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	epf, err := s.st.StatutoryCategoryByCode(s.ctx, "epf")
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/configuration/statutory-categories/%d", epf.ID)
	for _, bad := range []string{"abc", "-2"} {
		resp := s.postForm(path, url.Values{"name": {"Provident fund " + bad}, "active": {"on"}, "sort_order": {bad}})
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, "refused statutory order "+bad, responseBody(t, resp), r1PolishAOrderMessage, `id="statutory-categories"`)
	}
	if got, err := s.st.StatutoryCategoryByCode(s.ctx, "epf"); err != nil || got.Name != epf.Name || got.SortOrder != epf.SortOrder {
		t.Fatalf("refused save changed the category: %+v (%v)", got, err)
	}

	// Positive control: a whole number saves.
	requireStatus(t, s.postForm(path, url.Values{"name": {"Provident fund"}, "active": {"on"}, "sort_order": {"7"}}), http.StatusSeeOther)
	if got, err := s.st.StatutoryCategoryByCode(s.ctx, "epf"); err != nil || got.Name != "Provident fund" || got.SortOrder != 7 {
		t.Fatalf("saved category = %+v (%v), want Provident fund at order 7", got, err)
	}
}

// Follow-up: the recoverable category save refuses a bad order too, rather
// than saving it as 0. The order travels in a hidden field, so the refusal is
// the page alert.
func TestR1PolishACategorySortOrderIsRefused(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	for _, bad := range []string{"abc", "-3"} {
		resp := s.postForm("/configuration/recoverable-categories", url.Values{"name": {"Order Deposit " + bad}, "requires": {"none"}, "active": {"on"}, "sort_order": {bad}})
		requireStatus(t, resp, http.StatusBadRequest)
		mustContain(t, "refused category order "+bad, responseBody(t, resp), r1PolishAOrderMessage, `action="/configuration/recoverable-categories"`)
	}
	var n int
	if err := s.st.DB().QueryRowContext(s.ctx, `SELECT count(*) FROM recoverable_categories WHERE name LIKE 'Order Deposit %'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("refused categories were saved: %d (%v)", n, err)
	}
	// Positive controls: the add form sends no order, which is 0; a number saves.
	requireStatus(t, s.postForm("/configuration/recoverable-categories", url.Values{"name": {"Order Deposit new"}, "requires": {"none"}, "active": {"on"}}), http.StatusSeeOther)
	requireStatus(t, s.postForm("/configuration/recoverable-categories", url.Values{"name": {"Order Deposit five"}, "requires": {"none"}, "active": {"on"}, "sort_order": {"5"}}), http.StatusSeeOther)
}
