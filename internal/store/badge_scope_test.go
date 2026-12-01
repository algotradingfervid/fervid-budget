package store

import (
	"fmt"
	"testing"
)

// The Accounts review badge counts exactly the rows the review list shows the
// same person: AccountsReviewList narrowed by their request data scope.
func TestAccountsReviewBadgeFollowsRequestScope(t *testing.T) {
	s := newTestStore(t)
	viewer := seedUser(t, s, "am@example.test", "Accounts Manager", "data_entry")
	other := seedUser(t, s, "other@example.test", "Someone Else", "admin")
	headID := seedHead(t, s, "Operations", "Rent")
	seq := 0
	plant := func(status string, requester, manager int64, verbal bool) {
		t.Helper()
		seq++
		row := requestRow{
			"number": fmt.Sprintf("PR-2026-%06d", 700+seq), "status": status, "treatment": "budget", "type": "vendor_invoice",
			"project_id": projectOfHead(t, s, headID), "head_id": headID, "amount": 1000, "purpose": "Rent",
			"vendor_payee": "Landlord", "requester_id": requester, "manager_id": manager, "submitted_at": sqlNow,
		}
		if verbal {
			row["urgent"], row["verbal_on"] = 1, "2026-11-20"
		} else {
			row["approved_amount"], row["approved_by"], row["approved_at"] = 1000, manager, sqlNow
		}
		insertRequestRow(t, s, row)
	}
	plant("accounts_review", viewer.ID, other.ID, false) // the viewer raised it
	plant("accounts_review", other.ID, viewer.ID, false) // routed to the viewer
	plant("accounts_review", other.ID, other.ID, false)  // neither
	plant("pending", other.ID, other.ID, true)           // a verbal approval, neither
	plant("approved", viewer.ID, other.ID, false)        // not waiting for review

	// With Accounts review on, the verbal approval is the Accounts Manager's
	// (V-req-11).
	setSetting(t, s, SettingAccountsReview, "1")
	all, err := s.AccountsReviewList(t.Context(), AccountsReviewOptions{Scope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		scope string
		want  int
	}{
		{ScopeAll, 4}, // positive control: an unrestricted scope counts the whole queue
		{ScopeAssigned, 2},
		{ScopeOwn, 1},
		{"", 0},
	} {
		t.Run("scope "+c.scope, func(t *testing.T) {
			var scopes []ScopeGrant
			if c.scope != "" {
				scopes = []ScopeGrant{{Resource: "request", Scope: c.scope}}
			}
			perms := NewPermissionSet([]Grant{{Resource: "accounts_review", Action: "approve"}}, scopes)
			listed := 0
			for _, r := range all.Requests {
				if RequestInScope(perms.Scope("request"), viewer.ID, r) {
					listed++
				}
			}
			// USR-11: the badge is counted fresh, by AccountsReviewBadge.
			badge, err := s.AccountsReviewBadge(t.Context(), viewer.ID, perms.Scope("request"))
			if err != nil {
				t.Fatal(err)
			}
			if badge != listed || listed != c.want {
				t.Fatalf("badge %d, list %d, want both %d", badge, listed, c.want)
			}
		})
	}
}
