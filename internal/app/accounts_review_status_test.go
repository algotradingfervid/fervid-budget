package app

import (
	"testing"

	"fervidbudget/internal/store"
)

// CR-03/05: the accounts_review status reads "Accounts review", and a request
// the Accounts Manager assigned names both people; a self-reserved one still
// reads "taken by".
func TestAccountsReviewStatusLabelAndPill(t *testing.T) {
	id := func(v int64) *int64 { return &v }
	cases := []struct {
		name string
		req  store.Request
		want Pill
	}{
		{"in review", store.Request{Status: "accounts_review"}, Pill{Class: "processing", Text: "Accounts review"}},
		{"assigned", store.Request{Status: "processing", ProcessingBy: id(5), ProcessingByName: "Lakshmi Iyer", AssignedBy: id(7), AssignedByName: "Priya Nair"},
			Pill{Class: "processing", Text: "With Accounts — assigned to Lakshmi Iyer by Priya Nair"}},
		{"assigned to the viewer", store.Request{Status: "processing", ProcessingBy: id(1), ProcessingByName: "Lakshmi Iyer", AssignedBy: id(7), AssignedByName: "Priya Nair"},
			Pill{Class: "processing", Text: "With Accounts — assigned to you by Priya Nair"}},
		{"self-assigned by the viewer", store.Request{Status: "processing", ProcessingBy: id(1), ProcessingByName: "Priya Nair", AssignedBy: id(1), AssignedByName: "Priya Nair"},
			Pill{Class: "processing", Text: "With Accounts — assigned to you by you"}},
		{"taken", store.Request{Status: "processing", ProcessingBy: id(5), ProcessingByName: "Lakshmi Iyer"},
			Pill{Class: "processing", Text: "With Accounts — taken by Lakshmi Iyer"}},
	}
	for _, tc := range cases {
		if got := statusPill(tc.req, 1); got != tc.want {
			t.Errorf("%s: statusPill = %+v, want %+v", tc.name, got, tc.want)
		}
	}
	if got := requestStatusText("accounts_review"); got != "Accounts review" {
		t.Fatalf("requestStatusText(accounts_review) = %q", got)
	}
	if got := waitingOn(store.Request{Status: "accounts_review"}, 1); got.Text != "Waiting on Accounts review" {
		t.Fatalf("waitingOn(accounts_review) = %+v", got)
	}
}
