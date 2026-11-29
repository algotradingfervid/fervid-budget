package store

import (
	"errors"
	"slices"
	"testing"
)

// Round 4, task STALE (review): the Users screen takes a sheet's revision
// from the user and roles it draws. A save that lands after those values were
// read, even one that lands before the revision is worked out, leaves the
// sheet with the revision of what it shows, and its save is refused.
func TestR4StaleUserRevisionFollowsTheDrawnValues(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	actor := newRoleActor(t, s)
	accounts, requester := roleIDNamed(t, s, "Accounts"), roleIDNamed(t, s, "Requester")
	id, err := s.CreateUserWithRoles(ctx, "drawn@example.invalid", "Drawn User", "hash", "data_entry", true, []int64{accounts})
	if err != nil {
		t.Fatal(err)
	}
	// The sheet's reads: the user and their roles.
	drawn, err := s.UserByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	drawnRoles := []int64{accounts}

	// A racing save lands before the revision is worked out.
	if err := s.SaveUser(ctx, actor, UserSaveInput{ID: id, Name: "Drawn User", Active: true, RoleIDs: []int64{requester}}); err != nil {
		t.Fatal(err)
	}
	revision := UserRevision(drawn, drawnRoles)

	err = s.SaveUser(ctx, actor, UserSaveInput{ID: id, Name: "Drawn User (Finance)", Active: true, RoleIDs: drawnRoles, Revision: revision})
	var stale StaleRevisionError
	if !errors.As(err, &stale) {
		t.Fatalf("a sheet drawn before the racing save was not refused: %v", err)
	}
	roles, err := userRoleIDs(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(roles, []int64{requester}) {
		t.Fatalf("the old sheet changed the roles to %v", roles)
	}

	// Positive control: a sheet drawn after the save carries the stored revision.
	fresh, err := s.UserByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := userRevisionQ(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := UserRevision(fresh, []int64{requester}); got != stored {
		t.Fatalf("a sheet drawn from the stored values has revision %s, the store %s", got, stored)
	}
	if err := s.SaveUser(ctx, actor, UserSaveInput{ID: id, Name: "Drawn User (Finance)", Active: true, RoleIDs: []int64{requester}, Revision: stored}); err != nil {
		t.Fatalf("a fresh sheet was refused: %v", err)
	}
}
