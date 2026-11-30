package store

import (
	"errors"
	"strings"
	"testing"
)

// admin5AuditRows counts the audit rows written for one record.
func admin5AuditRows(t *testing.T, s *Store, entityType string, id int64) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type=? AND entity_id=?`, entityType, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// admin5StoredName is users.name for id, as stored.
func admin5StoredName(t *testing.T, s *Store, table string, id int64) string {
	t.Helper()
	var name string
	if err := s.DB().QueryRow(`SELECT name FROM `+table+` WHERE id=?`, id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}

// admin5Save is the edit-sheet save of u with name, keeping their roles.
func admin5Save(t *testing.T, s *Store, u User, name string) UserSaveInput {
	t.Helper()
	ids, err := userRoleIDs(t.Context(), s.DB(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return UserSaveInput{ID: u.ID, Name: name, Role: u.Role, Active: true, RoleIDs: ids}
}

// ADM-03 (R5-11): a new user whose name is another user's, once case, spacing
// and invisible characters are ignored, is refused.
func TestAdmin5UserNameTwinRefusedOnCreate(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	manager := roleIDByName(t, s, "Manager")
	if _, err := s.CreateManagedUser(ctx, admin, "priya.sharma@example.com", "Priya Sharma", "hash", true, []int64{manager}); err != nil {
		t.Fatal(err)
	}
	for i, twin := range []string{"Priya Sharma", "priya  SHARMA", "Priya Sharma​"} {
		email := "priya.twin" + string(rune('a'+i)) + "@example.com"
		_, err := s.CreateManagedUser(ctx, admin, email, twin, "hash", true, []int64{manager})
		if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "already has this name") {
			t.Fatalf("twin %q: err = %v, want a name refusal", twin, err)
		}
	}
	// Positive control: a name that tells the two apart is accepted.
	if _, err := s.CreateManagedUser(ctx, admin, "priya.sharma2@example.com", "Priya Sharma K", "hash", true, []int64{manager}); err != nil {
		t.Fatalf("a distinct name was refused: %v", err)
	}
}

// ADM-03 (R5-11): renaming a user to another user's name is refused; a stored
// pair of twins can still each be saved while neither is renamed.
func TestAdmin5UserNameTwinRefusedOnRename(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	seedUser(t, s, "ravi@example.com", "Ravi Kumar", "data_entry")
	other := seedUser(t, s, "anil@example.com", "Anil Rao", "data_entry")
	err := s.SaveUser(ctx, admin, admin5Save(t, s, other, "ravi kumar"))
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "already has this name") {
		t.Fatalf("rename onto a twin: err = %v, want a name refusal", err)
	}
	if got := admin5StoredName(t, s, "users", other.ID); got != "Anil Rao" {
		t.Fatalf("the refused rename saved %q", got)
	}
	// Positive control: a rename to a free name saves.
	if err := s.SaveUser(ctx, admin, admin5Save(t, s, other, "Anil K Rao")); err != nil {
		t.Fatalf("a free rename was refused: %v", err)
	}
	// Twins stored before the rule (seeding has no check) still save when
	// neither is renamed: here one gains a role.
	twin := seedUser(t, s, "ravi2@example.com", "Ravi Kumar", "data_entry")
	in := admin5Save(t, s, twin, "Ravi Kumar")
	in.RoleIDs = append(in.RoleIDs, roleIDByName(t, s, "Manager"))
	if err := s.SaveUser(ctx, admin, in); err != nil {
		t.Fatalf("a stored twin could not be saved unrenamed: %v", err)
	}
}

// INP-03 / ADM-05 (R5-11): user, role and category names and role
// descriptions lose control, format and bidi characters and keep ZWJ/ZWNJ.
func TestAdmin5AdminTextIsCleanLined(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	requester := roleIDByName(t, s, "Requester")
	const malayalam = "പ്രൊഫഷണൽ‌ ടാക്സ്"         // ZWNJ
	const authority = "തദ്ദേശ സ്വയം‍ഭരണ സ്ഥാപനം" // ZWJ

	id, err := s.CreateManagedUser(ctx, admin, "evil@example.com", "Ravi‮Kumar\nBcc\x00\x07", "hash", true, []int64{requester})
	if err != nil {
		t.Fatal(err)
	}
	if got := admin5StoredName(t, s, "users", id); got != "RaviKumar Bcc" {
		t.Fatalf("created user name stored as %q", got)
	}
	u, err := s.UserByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveUser(ctx, admin, admin5Save(t, s, u, "Tab\tName‮ "+malayalam)); err != nil {
		t.Fatal(err)
	}
	if got := admin5StoredName(t, s, "users", id); got != "Tab Name "+malayalam {
		t.Fatalf("saved user name stored as %q", got)
	}

	roleID, err := s.CreateRole(ctx, admin, "Aud‮tior", "line1\x00\x07 "+malayalam)
	if err != nil {
		t.Fatal(err)
	}
	role, err := s.Role(ctx, roleID)
	if err != nil {
		t.Fatal(err)
	}
	if role.Name != "Audtior" || role.Description != "line1 "+malayalam {
		t.Fatalf("created role stored as %q / %q", role.Name, role.Description)
	}
	if err := s.SaveRole(ctx, admin, roleID, "Pay\x00er", "Line‮evil\x01", nil, nil); err != nil {
		t.Fatal(err)
	}
	if role, err = s.Role(ctx, roleID); err != nil || role.Name != "Payer" || role.Description != "Lineevil" {
		t.Fatalf("saved role stored as %q / %q (%v)", role.Name, role.Description, err)
	}
	copyID, err := s.CopyRole(ctx, admin, roleID, "Clerk\x07‮")
	if err != nil {
		t.Fatal(err)
	}
	if got := admin5StoredName(t, s, "roles", copyID); got != "Clerk" {
		t.Fatalf("copied role name stored as %q", got)
	}

	catID, err := s.UpsertRecoverableCategory(ctx, admin, 0, "Rent‮deposit "+malayalam, false, false, true, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := admin5StoredName(t, s, "recoverable_categories", catID); got != "Rentdeposit "+malayalam {
		t.Fatalf("recoverable category stored as %q", got)
	}

	cats, err := s.ListStatutoryCategories(ctx, false)
	if err != nil || len(cats) == 0 {
		t.Fatalf("statutory categories: %v %v", cats, err)
	}
	if _, err := s.UpsertStatutoryCategory(ctx, admin, cats[0].ID, malayalam+"‮", authority+"\x00", true, cats[0].SortOrder); err != nil {
		t.Fatal(err)
	}
	var name, auth string
	if err := s.DB().QueryRow(`SELECT name, default_authority FROM statutory_categories WHERE id=?`, cats[0].ID).Scan(&name, &auth); err != nil {
		t.Fatal(err)
	}
	if name != malayalam || auth != authority {
		t.Fatalf("statutory category stored as %q / %q, want the joiners kept", name, auth)
	}
}

// ADM-06 (R5-11): a save that changes nothing writes no audit row, for a
// user, a role's permissions, a recoverable category, a project, a head and a
// vendor. Each also has a positive control: a real change writes one row.
func TestAdmin5UnchangedSavesWriteNoAuditRow(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)

	t.Run("user", func(t *testing.T) {
		u := seedUser(t, s, "divya@example.com", "Divya Varma", "data_entry")
		in := admin5Save(t, s, u, u.Name)
		if err := s.SaveUser(ctx, admin, in); err != nil {
			t.Fatal(err)
		}
		if n := admin5AuditRows(t, s, "user", u.ID); n != 0 {
			t.Fatalf("an unchanged user save wrote %d audit rows", n)
		}
		in.PasswordHash = "newhash"
		if err := s.SaveUser(ctx, admin, in); err != nil {
			t.Fatal(err)
		}
		if n := admin5AuditRows(t, s, "user", u.ID); n != 1 {
			t.Fatalf("a password change wrote %d audit rows, want 1", n)
		}
	})

	t.Run("role permissions", func(t *testing.T) {
		id := roleIDByName(t, s, "Accounts")
		role, err := s.Role(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		grants, scopes, err := s.RolePermissions(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SaveRole(ctx, admin, id, role.Name, role.Description, grants, scopes); err != nil {
			t.Fatal(err)
		}
		if n := admin5AuditRows(t, s, "role", id); n != 0 {
			t.Fatalf("an unchanged role save wrote %d audit rows", n)
		}
		if err := s.SaveRole(ctx, admin, id, role.Name, role.Description, grants[1:], scopes); err != nil {
			t.Fatal(err)
		}
		if n := admin5AuditRows(t, s, "role", id); n != 1 {
			t.Fatalf("a permission change wrote %d audit rows, want 1", n)
		}
	})

	t.Run("recoverable category", func(t *testing.T) {
		id := recoverableCategoryID(t, s, "emd")
		cats, err := s.ListRecoverableCategories(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		var c RecoverableCategory
		for _, cat := range cats {
			if cat.ID == id {
				c = cat
			}
		}
		if _, err := s.UpsertRecoverableCategory(ctx, admin, id, c.Name, c.RequiresProject, c.RequiresCounterparty, c.Active, c.SortOrder); err != nil {
			t.Fatal(err)
		}
		if n := admin5AuditRows(t, s, "recoverable_category", id); n != 0 {
			t.Fatalf("an unchanged category save wrote %d audit rows", n)
		}
		if _, err := s.UpsertRecoverableCategory(ctx, admin, id, c.Name, c.RequiresProject, c.RequiresCounterparty, c.Active, c.SortOrder+1); err != nil {
			t.Fatal(err)
		}
		if n := admin5AuditRows(t, s, "recoverable_category", id); n != 1 {
			t.Fatalf("a category change wrote %d audit rows, want 1", n)
		}
	})

	t.Run("project and head", func(t *testing.T) {
		pid, err := s.UpsertProject(ctx, 0, "Aurora P01", true, 1, admin)
		if err != nil {
			t.Fatal(err)
		}
		hid, err := s.UpsertHead(ctx, 0, pid, "Civil works", "5", true, 1, admin)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpsertProject(ctx, pid, "Aurora P01", true, 1, admin); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpsertHead(ctx, hid, pid, "Civil works", "5", true, 1, admin); err != nil {
			t.Fatal(err)
		}
		if p, h := admin5AuditRows(t, s, "project", pid), admin5AuditRows(t, s, "head", hid); p != 1 || h != 1 {
			t.Fatalf("unchanged saves left %d project and %d head rows, want only the create rows", p, h)
		}
		if _, err := s.UpsertProject(ctx, pid, "Aurora P01", true, 2, admin); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpsertHead(ctx, hid, pid, "Civil works", "6", true, 1, admin); err != nil {
			t.Fatal(err)
		}
		if p, h := admin5AuditRows(t, s, "project", pid), admin5AuditRows(t, s, "head", hid); p != 2 || h != 2 {
			t.Fatalf("real changes left %d project and %d head rows, want 2 each", p, h)
		}
	})

	t.Run("vendor", func(t *testing.T) {
		perms := NewPermissionSet([]Grant{{"vendor", "edit"}, {"vendor_bank", "edit"}, {"vendor_bank", "view"}}, nil)
		in := validVendorInput()
		in.Bank = &VendorBank{AccountNumber: "770077007700", IFSC: "SBIN0001234"}
		id, err := s.CreateVendor(ctx, admin, in)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.UpdateVendor(ctx, admin, id, in, perms); err != nil {
			t.Fatal(err)
		}
		if n := admin5AuditRows(t, s, "vendor", id); n != 1 {
			t.Fatalf("an unchanged vendor save left %d rows, want only the create row", n)
		}
		in.Bank.IFSC = "HDFC0000521"
		if err := s.UpdateVendor(ctx, admin, id, in, perms); err != nil {
			t.Fatal(err)
		}
		if n := admin5AuditRows(t, s, "vendor", id); n != 2 {
			t.Fatalf("a bank change left %d rows, want 2", n)
		}
	})
}

// ADM-07 (R5-11): saving or deleting a role that does not exist is "not
// found", not an invalid-input refusal.
func TestAdmin5UnknownRoleIsNotFound(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	if err := s.DeleteRole(ctx, admin, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteRole(999) = %v, want ErrNotFound", err)
	}
	if err := s.SaveRole(ctx, admin, 999, "Ghost", "", nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SaveRole(999) = %v, want ErrNotFound", err)
	}
	// Positive control: an unheld custom role still deletes.
	id, err := s.CreateRole(ctx, admin, "Temp", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRole(ctx, admin, id); err != nil {
		t.Fatalf("an unheld custom role could not be deleted: %v", err)
	}
}

// QUA-05 (R5-11): a TDS section the form does not offer is refused on that
// field; a stored one is kept until a save, which refuses it rather than
// clearing it.
func TestAdmin5VendorTDSSectionOutsideTheListIsRefusedNotCleared(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := vendorActor(t, s)
	perms := NewPermissionSet([]Grant{{"vendor", "edit"}}, nil)

	in := validVendorInput()
	in.TDSSection = "194I"
	_, err := s.CreateVendor(ctx, admin, in)
	var fields VendorFieldErrors
	if !errors.As(err, &fields) || fields["tds_section"] == "" {
		t.Fatalf("CreateVendor with 194I = %v, want a tds_section field refusal", err)
	}

	in.TDSSection = "194C" // positive control
	id, err := s.CreateVendor(ctx, admin, in)
	if err != nil {
		t.Fatalf("194C was refused: %v", err)
	}
	if _, err := s.DB().Exec(`UPDATE vendors SET tds_section='194I' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	edit := in
	edit.TDSSection = "194I" // as the form posts the stored section back
	edit.Phone = "9876543210"
	err = s.UpdateVendor(ctx, admin, id, edit, perms)
	if !errors.As(err, &fields) || fields["tds_section"] == "" {
		t.Fatalf("UpdateVendor keeping 194I = %v, want a tds_section field refusal", err)
	}
	var section, phone string
	if err := s.DB().QueryRow(`SELECT tds_section, phone FROM vendors WHERE id=?`, id).Scan(&section, &phone); err != nil {
		t.Fatal(err)
	}
	if section != "194I" || phone != "" {
		t.Fatalf("the refused save stored section %q, phone %q", section, phone)
	}
	edit.TDSSection = "194J"
	if err := s.UpdateVendor(ctx, admin, id, edit, perms); err != nil {
		t.Fatalf("choosing an offered section was refused: %v", err)
	}
}

// ADM-03 (R5-11): migration v50 lists each stored user name twin once in the
// audit log, changes no user row, and is safe to re-run; a user with no twin
// is not listed.
func TestAdmin5MigrationV50ListsUserNameTwins(t *testing.T) {
	s := newTestStore(t)
	a := seedUser(t, s, "priya.sharma@example.com", "Priya Sharma", "data_entry")
	b := seedUser(t, s, "priya.sharma2@example.com", "priya SHARMA​", "data_entry")
	solo := seedUser(t, s, "ravi@example.com", "Ravi Kumar", "data_entry")
	snapshot := func() string {
		var out string
		if err := s.DB().QueryRow(`SELECT group_concat(id||'|'||name||'|'||email||'|'||updated_at, ';') FROM (SELECT * FROM users ORDER BY id)`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := snapshot()
	for range 2 {
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upUserNameTwins(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	clashes := func(id int64) int {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE entity_type='user' AND entity_id=? AND action='name_clash'`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if clashes(a.ID) != 1 || clashes(b.ID) != 1 {
		t.Fatalf("twins listed %d and %d times, want once each", clashes(a.ID), clashes(b.ID))
	}
	if clashes(solo.ID) != 0 {
		t.Fatal("a user with no twin was listed")
	}
	if after := snapshot(); after != before {
		t.Fatalf("v50 changed user rows:\n%s\n%s", before, after)
	}
}

// ADM-03 review: when the only twin is a deactivated user the refusal says
// so; with an active twin it keeps the active wording (positive control).
func TestAdmin5DuplicateNameRefusalNamesADeactivatedTwin(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	admin := newRoleActor(t, s)
	manager := roleIDByName(t, s, "Manager")
	leaver := seedUser(t, s, "meera@example.com", "Meera Nair", "data_entry")
	if err := s.UpdateUser(ctx, leaver.ID, leaver.Name, leaver.Role, false, ""); err != nil {
		t.Fatal(err)
	}
	_, err := s.CreateManagedUser(ctx, admin, "meera2@example.com", "meera  NAIR", "hash", true, []int64{manager})
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "a deactivated user already has this name. Reactivate them") {
		t.Fatalf("twin of a deactivated user: err = %v, want the deactivated wording", err)
	}
	seedUser(t, s, "arjun@example.com", "Arjun Rao", "data_entry")
	_, err = s.CreateManagedUser(ctx, admin, "arjun2@example.com", "Arjun Rao", "hash", true, []int64{manager})
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "another user already has this name") || strings.Contains(err.Error(), "deactivated") {
		t.Fatalf("twin of an active user: err = %v, want the active wording", err)
	}
}

// ADM-03 review: v50 on a database already holding stored twins (one
// deactivated, one differing only by case and a joiner) lists each twin
// exactly once, changes no user row, and adds nothing when run again.
func TestAdmin5MigrationV50OnStoredTwins(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	a := seedUser(t, s, "kavya@example.com", "Kavya Reddy", "data_entry")
	b := seedUser(t, s, "kavya2@example.com", "KAVYA‍  reddy", "data_entry")
	c := seedUser(t, s, "kavya3@example.com", "Kavya Reddy", "data_entry")
	if err := s.UpdateUser(ctx, c.ID, c.Name, c.Role, false, ""); err != nil {
		t.Fatal(err)
	}
	solo := seedUser(t, s, "sanjay@example.com", "Sanjay Iyer", "data_entry")
	snapshot := func() string {
		var out string
		if err := s.DB().QueryRow(`SELECT group_concat(id||'|'||hex(name)||'|'||email||'|'||active||'|'||role||'|'||password_hash||'|'||updated_at||'|'||session_version, ';') FROM (SELECT * FROM users ORDER BY id)`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	clashRows := func(id int64) int {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='name_clash' AND entity_type='user' AND entity_id=?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := func() {
		tx, err := s.DB().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := upUserNameTwins(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshot()
	for pass := 1; pass <= 2; pass++ {
		run()
		for _, id := range []int64{a.ID, b.ID, c.ID} {
			if n := clashRows(id); n != 1 {
				t.Fatalf("run %d: twin %d listed %d times, want exactly once", pass, id, n)
			}
		}
		if n := clashRows(solo.ID); n != 0 {
			t.Fatalf("run %d: a user with no twin was listed %d times", pass, n)
		}
		if after := snapshot(); after != before {
			t.Fatalf("run %d changed user rows:\n%s\n%s", pass, before, after)
		}
	}
}
