package store

import (
	"context"
	"strings"
	"testing"
)

// grantsV53Count is how many times a role holds one grant, so a re-run that
// duplicated a row would show.
func grantsV53Count(t *testing.T, s *Store, roleID int64, g Grant) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM role_permissions WHERE role_id=? AND resource=? AND action=?`,
		roleID, g.Resource, g.Action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A database at v52 whose Accounts and Accounts Manager roles were seeded
// before the read grants existed gets them from v53, once each, and nothing
// that edits; a re-run changes nothing.
func TestGrantsMigrationV53AddsReadGrantsToExistingRoles(t *testing.T) {
	saved := migrations
	at := -1
	for i, m := range saved {
		if m.Version == 53 {
			at = i
		}
	}
	if at < 0 {
		t.Fatal("migration v53 not found")
	}
	// Stop at v52, before v53 and anything later.
	migrations = saved[:at]
	t.Cleanup(func() { migrations = saved })
	s := newTestStore(t)

	acc := roleIDByName(t, s, "Accounts")
	am := roleIDByName(t, s, "Accounts Manager")
	// An administrator renamed the Accounts Manager role before upgrading.
	if _, err := s.DB().Exec(`UPDATE roles SET name='Finance Controller' WHERE id=?`, am); err != nil {
		t.Fatal(err)
	}
	// The Accounts role is a system role, which cannot be renamed.
	admin := seedUser(t, s, "grants.admin@example.com", "Grants Admin", "admin")
	if err := s.UpdateRole(context.Background(), admin, acc, "Payments Team", ""); err == nil ||
		!strings.Contains(err.Error(), "system roles cannot be renamed") {
		t.Fatalf("renaming the system Accounts role: %v; v53 relies on it keeping its name", err)
	}
	// The roles as an older seed left them.
	for _, del := range []struct {
		role int64
		g    Grant
	}{
		{acc, Grant{"vendor_bank", "view"}},
		{am, Grant{"vendor_bank", "view"}}, {am, Grant{"month", "view"}}, {am, Grant{"budget", "view"}},
	} {
		if _, err := s.DB().Exec(`DELETE FROM role_permissions WHERE role_id=? AND resource=? AND action=?`,
			del.role, del.g.Resource, del.g.Action); err != nil {
			t.Fatal(err)
		}
	}
	// An administrator's own role that does not review is not touched.
	var custom int64
	res, err := s.DB().Exec(`INSERT INTO roles(name,description,is_system) VALUES('Accounts Helpers','',0)`)
	if err != nil {
		t.Fatal(err)
	}
	custom, _ = res.LastInsertId()

	migrations = saved
	for run := 0; run < 2; run++ {
		if _, err := s.DB().Exec(`PRAGMA user_version = 52`); err != nil {
			t.Fatal(err)
		}
		if err := migrate(s.DB()); err != nil {
			t.Fatalf("v52 -> v53 (run %d): %v", run, err)
		}
		for _, want := range []struct {
			name string
			role int64
			g    Grant
		}{
			{"Accounts", acc, Grant{"vendor_bank", "view"}},
			{"renamed Accounts Manager", am, Grant{"vendor_bank", "view"}},
			{"renamed Accounts Manager", am, Grant{"month", "view"}},
			{"renamed Accounts Manager", am, Grant{"budget", "view"}},
		} {
			if n := grantsV53Count(t, s, want.role, want.g); n != 1 {
				t.Fatalf("run %d: %s holds %s:%s %d times, want 1", run, want.name, want.g.Resource, want.g.Action, n)
			}
		}
		for _, role := range []int64{acc, am} {
			grants, _, err := s.RolePermissions(context.Background(), role)
			if err != nil {
				t.Fatal(err)
			}
			for _, never := range []Grant{
				{"vendor_bank", "edit"}, {"vendor", "view"}, {"vendor", "edit"},
				{"budget", "edit"}, {"month", "create"}, {"month", "lock"},
			} {
				if hasGrant(grants, never) {
					t.Fatalf("run %d: role %d was given %s:%s", run, role, never.Resource, never.Action)
				}
			}
		}
		if grants, _, err := s.RolePermissions(context.Background(), custom); err != nil || len(grants) != 0 {
			t.Fatalf("run %d: an unrelated role was given %v (%v)", run, grants, err)
		}
	}
	// The plain Accounts role does not get the Accounts Manager's plan grants.
	if grantsV53Count(t, s, acc, Grant{"month", "view"}) != 0 || grantsV53Count(t, s, acc, Grant{"budget", "view"}) != 0 {
		t.Fatal("v53 gave the Accounts role month:view or budget:view")
	}
}

// A fresh database seeds the same grants without v53's help.
func TestGrantsSeededRolesHoldReadGrants(t *testing.T) {
	s := newTestStore(t)
	acc := roleIDByName(t, s, "Accounts")
	am := roleIDByName(t, s, "Accounts Manager")
	for _, want := range []struct {
		role int64
		g    Grant
	}{
		{acc, Grant{"vendor_bank", "view"}},
		{am, Grant{"vendor_bank", "view"}}, {am, Grant{"month", "view"}}, {am, Grant{"budget", "view"}},
	} {
		if grantsV53Count(t, s, want.role, want.g) != 1 {
			t.Fatalf("role %d lacks %s:%s on a fresh database", want.role, want.g.Resource, want.g.Action)
		}
	}
}
