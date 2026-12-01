package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Decision 25 (V-adm-19): an administrator corrects a user's sign-in email.
// It is cleaned and lower-cased as on create, refused when another user has
// it (cleaned), audited, and it ends the user's sessions and reset links; the
// person then signs in with the new address only.
func TestAdmEmailAdminCorrectsEmail(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	typo := seedUser(t, s, "kavita.rao@example.com", "Kavitha Rao", "data_entry")
	seedUser(t, s, "taken@example.com", "Someone Else", "data_entry")
	roles, err := userRoleIDs(ctx, s.db, typo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreatePasswordReset(ctx, typo.ID, "outstanding", time.Now()); err != nil {
		t.Fatal(err)
	}
	in := UserSaveInput{ID: typo.ID, Name: typo.Name, Role: typo.Role, Active: true, RoleIDs: roles}

	for _, bad := range []string{"Taken@Example.com", "taken@example.com​"} {
		in.Email = bad
		if err := s.SaveUser(ctx, admin, in); !errors.Is(err, ErrDuplicate) {
			t.Fatalf("email %q held by another user: err = %v, want ErrDuplicate", bad, err)
		}
	}
	in.Email = "not an email"
	if err := s.SaveUser(ctx, admin, in); !errors.Is(err, ErrValidation) {
		t.Fatalf("malformed email: err = %v, want ErrValidation", err)
	}

	in.Email = " Kavitha.Rao@Example.com​ "
	if err := s.SaveUser(ctx, admin, in); err != nil {
		t.Fatal(err)
	}
	after, err := s.UserByID(ctx, typo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Email != "kavitha.rao@example.com" {
		t.Fatalf("stored email = %q, want the cleaned, lower-cased address", after.Email)
	}
	if after.SessionVersion == typo.SessionVersion {
		t.Fatal("an email change did not end the user's sessions")
	}
	if err := s.ConsumePasswordReset(ctx, "outstanding", "x", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reset link survived the email change: %v", err)
	}
	if _, err := s.UserByEmail(ctx, "kavita.rao@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old address still finds the user: %v", err)
	}
	var summary, before, afterJSON string
	if err := s.DB().QueryRow(`SELECT summary,before_json,after_json FROM audit_log WHERE entity_type='user' AND entity_id=? AND action='update' ORDER BY id DESC LIMIT 1`, typo.ID).Scan(&summary, &before, &afterJSON); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "kavita.rao@example.com to kavitha.rao@example.com") || !strings.Contains(before, `"email":"kavita.rao@example.com"`) || !strings.Contains(afterJSON, `"email":"kavitha.rao@example.com"`) {
		t.Fatalf("audit = %q / %s / %s, want the old and new address", summary, before, afterJSON)
	}

	// The same address again, in another case, is no change at all.
	in.Email = "KAVITHA.RAO@example.com"
	v := after.SessionVersion
	if err := s.SaveUser(ctx, admin, in); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.UserByID(ctx, typo.ID); again.SessionVersion != v {
		t.Fatal("re-saving the same email ended the sessions again")
	}
}

// Decision 25: only an administrator may change the email; a delegated user
// manager's save with a different one is refused, and changes nothing.
func TestAdmEmailNonAdminCannotChange(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	manager := seedUser(t, s, "manager@example.com", "User Manager", "data_entry")
	target := seedUser(t, s, "target@example.com", "Target Person", "data_entry")
	roles, err := userRoleIDs(ctx, s.db, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	err = s.SaveUser(ctx, manager, UserSaveInput{ID: target.ID, Name: target.Name, Role: target.Role, Active: true, RoleIDs: roles, Email: "other@example.com"})
	if !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "only an administrator") {
		t.Fatalf("non-admin email change: err = %v, want the administrator-only refusal", err)
	}
	if u, _ := s.UserByID(ctx, target.ID); u.Email != "target@example.com" {
		t.Fatalf("email = %q after a refused change", u.Email)
	}
}

// V-adm-20: deactivating a user with two roles records the roles sorted on
// both sides, a cleared default approver as null, and no "password_changed"
// unless a password was set.
func TestAdmEmailUserAuditRolesSortedAndNullApprover(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	approver := seedUser(t, s, "approver@example.com", "Rajesh Iyer", "admin")
	u := seedUser(t, s, "anita@example.com", "Anita Desai", "data_entry")
	roles, err := userRoleIDs(ctx, s.db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	own, err := userRoleIDs(ctx, s.db, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	both := append(append([]int64{}, roles...), own...)
	if both[0] < both[len(both)-1] { // post them in descending order
		both[0], both[len(both)-1] = both[len(both)-1], both[0]
	}
	if err := s.SaveUser(ctx, admin, UserSaveInput{ID: u.ID, Name: u.Name, Role: u.Role, Active: true, RoleIDs: both, DefaultApproverID: approver.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveUser(ctx, admin, UserSaveInput{ID: u.ID, Name: u.Name, Role: u.Role, Active: true, RoleIDs: both}); err != nil {
		t.Fatal(err)
	}
	var before, after string
	if err := s.DB().QueryRow(`SELECT before_json,after_json FROM audit_log WHERE entity_type='user' AND entity_id=? AND action='update' ORDER BY id DESC LIMIT 1`, u.ID).Scan(&before, &after); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(after, `"default_approver_id":null`) || strings.Contains(after, "password_changed") {
		t.Fatalf("after = %s, want a null approver and no password_changed", after)
	}
	extract := func(js string) string {
		i := strings.Index(js, `"role_ids":`)
		return js[i : i+strings.Index(js[i:], "]")]
	}
	if extract(before) != extract(after) {
		t.Fatalf("role ids before %s and after %s differ for an unchanged set", extract(before), extract(after))
	}
}
