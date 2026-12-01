// form_revision.go fingerprints the admin records whose forms post the whole
// record back (ruling R4-3): users, roles, projects, heads and vendors. A
// form carries the revision of the record it was drawn from, and a save from
// a form older than the stored record is refused, so an old tab cannot undo a
// newer change such as a deactivation or a revoked role.
//
// A revision is a hash of exactly what the form shows and saves, read the
// same way on screen and inside the save's transaction. Any write path that
// changes those values moves it, with no column to keep in step.

package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
)

// formRevision hashes parts, each written with %#v, so a value's type and
// quoting are part of the hash and no two different sequences collide.
func formRevision(parts ...any) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%#v\x00", p)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// requireFormRevision refuses a save whose form was drawn at posted when the
// record is now at current; kind names the record in the refusal ("user",
// "role" …). A blank posted revision is a caller that drew no form (seeding,
// tests, a script) and is not checked; every form posts one.
func requireFormRevision(kind, posted, current string) error {
	if posted == "" || posted == current {
		return nil
	}
	return StaleRevisionError{Msg: "this " + kind + " changed since you opened it. Reload to see the change"}
}

// UserRevision is the revision of a user's edit sheet drawn from u and
// roleIDs, the user and roles the sheet shows: the name, active flag,
// default approver and roles it saves. The screen computes it from the very
// values it draws, so a save landing between its reads cannot give an old
// sheet a fresh revision.
func UserRevision(u User, roleIDs []int64) string {
	ids := slices.Clone(roleIDs)
	slices.Sort(ids)
	return formRevision(u.Name, u.Active, u.DefaultApproverID, ids)
}

// userRevisionQ computes UserRevision for user id as stored, through q.
func userRevisionQ(ctx context.Context, q querier, id int64) (string, error) {
	var u User
	err := q.QueryRowContext(ctx, `SELECT name,active,COALESCE(default_approver_id,0) FROM users WHERE id=?`, id).Scan(&u.Name, &u.Active, &u.DefaultApproverID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	roleIDs, err := userRoleIDs(ctx, q, id)
	if err != nil {
		return "", err
	}
	return UserRevision(u, roleIDs), nil
}

// RoleRevision is the revision of a role's form on the Roles screen: its name
// and description, and its grants and data scopes as RolePermissions lists
// them.
func RoleRevision(role Role, grants []Grant, scopes []ScopeGrant) string {
	return formRevision(role.Name, role.Description, grants, scopes)
}

// roleRevisionQ computes RoleRevision for role id through q.
func roleRevisionQ(ctx context.Context, q querier, id int64) (string, error) {
	role, err := scanRole(q.QueryRowContext(ctx, `SELECT id,name,description,is_system,created_at,updated_at FROM roles WHERE id=?`, id))
	if err != nil {
		return "", err
	}
	grants, scopes, err := roleGrants(ctx, q, id)
	if err != nil {
		return "", err
	}
	return RoleRevision(role, grants, scopes), nil
}

// projectRevision is the revision of a project's row on the Projects screen.
func projectRevision(p Project) string {
	return formRevision(p.Name, p.Active, p.SortOrder)
}

// projectRevisionQ computes projectRevision for project id through q.
func projectRevisionQ(ctx context.Context, q rowQuerier, id int64) (string, error) {
	var p Project
	if err := q.QueryRowContext(ctx, `SELECT name,active,sort_order FROM projects WHERE id=?`, id).Scan(&p.Name, &p.Active, &p.SortOrder); err != nil {
		return "", notFound(err)
	}
	return projectRevision(p), nil
}

// headRevision is the revision of a head's row on the Heads screen.
func headRevision(h Head) string {
	return formRevision(h.ProjectID, h.Name, h.DueDay, h.Active, h.SortOrder)
}

// headRevisionQ computes headRevision for head id through q.
func headRevisionQ(ctx context.Context, q rowQuerier, id int64) (string, error) {
	var h Head
	if err := q.QueryRowContext(ctx, `SELECT project_id,name,COALESCE(due_day,''),active,sort_order FROM heads WHERE id=?`, id).
		Scan(&h.ProjectID, &h.Name, &h.DueDay, &h.Active, &h.SortOrder); err != nil {
		return "", notFound(err)
	}
	return headRevision(h), nil
}

// vendorRevision is the revision of a vendor's form as one caller sees it:
// the profile, and the bank block only when v carries it (the caller may see
// it), so a caller never receives a hash of details withheld from them.
func vendorRevision(v Vendor) string {
	parts := []any{vendorAuditInput(v)}
	if v.Bank != nil {
		parts = append(parts, *v.Bank)
	}
	return formRevision(parts...)
}

// MasterFormIsCurrent reports whether a project's or head's form, drawn at
// posted, still matches the stored row (kind "project" or "head"). A blank
// posted revision counts as current, as requireFormRevision does. The
// retire confirmation asks it first, so a stale tab is told the row changed
// before it is asked to confirm anything (V-bud-24).
func (s *Store) MasterFormIsCurrent(ctx context.Context, kind string, id int64, posted string) (bool, error) {
	if posted == "" || id == 0 {
		return true, nil
	}
	var current string
	var err error
	switch kind {
	case "project":
		current, err = projectRevisionQ(ctx, s.db, id)
	case "head":
		current, err = headRevisionQ(ctx, s.db, id)
	default:
		return false, fmt.Errorf("%w: unknown record kind", ErrValidation)
	}
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return current == posted, err
}
