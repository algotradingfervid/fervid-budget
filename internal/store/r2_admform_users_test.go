package store

import (
	"testing"
)

// PERF-11: UserRoleSets reads every user's roles in one query and agrees with
// UserRoles for each user, including one who holds several roles and one who
// holds none.
func TestR2AdmformUserRoleSetsMatchesUserRoles(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	both := seedUser(t, s, "both@example.com", "Two Roles", "data_entry")
	giveRole(t, s, both.ID, "Manager")
	none := seedUser(t, s, "none@example.com", "No Roles", "data_entry")
	if _, err := s.DB().Exec(`DELETE FROM user_roles WHERE user_id=?`, none.ID); err != nil {
		t.Fatal(err)
	}

	sets, err := s.UserRoleSets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	users, err := s.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		roles, err := s.UserRoles(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(sets[u.ID]) != len(roles) {
			t.Fatalf("user %s: UserRoleSets has %v, UserRoles has %v", u.Email, sets[u.ID], roles)
		}
		for _, r := range roles {
			if !sets[u.ID][r.ID] {
				t.Fatalf("user %s: UserRoleSets lacks role %s", u.Email, r.Name)
			}
		}
	}
	if len(sets[both.ID]) != 2 || len(sets[none.ID]) != 0 {
		t.Fatalf("sets = %v, want two roles for %d and none for %d", sets, both.ID, none.ID)
	}
}
