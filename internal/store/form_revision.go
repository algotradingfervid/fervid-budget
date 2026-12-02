// form_revision.go fingerprints the admin records whose forms post the whole
// record back (ruling R4-3): users, roles, projects, heads and vendors, and
// the month's budgets, the Configuration and Email delivery settings, each
// notification rule and each recoverable and statutory category. A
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
	"strings"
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

// AuditMark is the newest audit row's id. A form with a revision also
// carries the mark it was drawn at (its "seen" field), read before the values
// it shows, so a save refused as stale can say who changed what since
// (ChangesSince).
func (s *Store) AuditMark(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM audit_log`).Scan(&id)
	return id, err
}

// staleChangesShown bounds the audit rows ChangesSince reads: a refusal
// names a few changes, not a history.
const staleChangesShown = 50

// ChangesSince lists, oldest first, the audit rows after seen about the
// given entity types (and only row entityID of them when it is above 0): the
// changes a stale form missed. A form with no mark (seen 0) gets none.
func (s *Store) ChangesSince(ctx context.Context, seen, entityID int64, entityTypes ...string) ([]AuditEntry, error) {
	if seen <= 0 || len(entityTypes) == 0 {
		return nil, nil
	}
	q := auditSelectSQL + ` WHERE id>? AND entity_type IN (?` + strings.Repeat(",?", len(entityTypes)-1) + `)`
	args := []any{seen}
	for _, t := range entityTypes {
		args = append(args, t)
	}
	if entityID > 0 {
		q += ` AND entity_id=?`
		args = append(args, entityID)
	}
	q += ` ORDER BY id LIMIT ?`
	args = append(args, staleChangesShown)
	return s.queryAudit(ctx, q, args...)
}

// budgetRevisionRow is one head's budget as the Budgets screen draws it.
type budgetRevisionRow struct {
	HeadID, Amount int64
	Active, Lines  bool
}

// BudgetsRevision is the revision of the Budgets screen for month: every
// head with a budget that month, its amount, whether it and its project are
// active (a retired head's box is disabled) and whether it has detailed
// lines (its box is then the planner's). A head with no budget reads as ₹0
// and saving it at ₹0 writes nothing, so adding one does not move it.
func (s *Store) BudgetsRevision(ctx context.Context, month string) (string, error) {
	return budgetsRevisionQ(ctx, s.db, month)
}

// budgetsRevisionQ computes BudgetsRevision through q.
func budgetsRevisionQ(ctx context.Context, q querier, month string) (string, error) {
	rows, err := q.QueryContext(ctx, `SELECT b.head_id,b.amount,`+openMasterSQL("h")+` AND `+openMasterSQL("p")+`,
		EXISTS(SELECT 1 FROM budget_lines l WHERE l.budget_id=b.id)
		FROM budgets b JOIN heads h ON h.id=b.head_id JOIN projects p ON p.id=h.project_id
		WHERE b.month=? ORDER BY b.head_id`, month)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var out []budgetRevisionRow
	for rows.Next() {
		var r budgetRevisionRow
		if err := rows.Scan(&r.HeadID, &r.Amount, &r.Active, &r.Lines); err != nil {
			return "", err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return formRevision(month, out), nil
}

// SettingsRevision is the revision of a form that shows the settings keys
// (Configuration, Email delivery): each key and its stored value, an unset
// key reading as "".
func (s *Store) SettingsRevision(ctx context.Context, keys []string) (string, error) {
	return settingsRevisionQ(ctx, s.db, keys)
}

// settingsRevisionQ computes SettingsRevision through q.
func settingsRevisionQ(ctx context.Context, q rowQuerier, keys []string) (string, error) {
	sorted := slices.Clone(keys)
	slices.Sort(sorted)
	values := make([]string, len(sorted))
	for i, k := range sorted {
		v, err := appSetting(ctx, q, k)
		if err != nil {
			return "", err
		}
		values[i] = v
	}
	return formRevision(sorted, values), nil
}

// notificationRuleRevision is the revision of an event's rule sheet: the
// fields it shows and saves.
func notificationRuleRevision(n NotificationSetting) string {
	return formRevision(n.EmailEnabled, n.ToRecipients, n.CcRecipients,
		n.IncludeRequester, n.IncludeManager, n.IncludeAccounts, n.SubjectTemplate, n.BodyTemplate)
}

// recoverableCategoryRevision is the revision of a category's row on the
// Configuration screen.
func recoverableCategoryRevision(c RecoverableCategory) string {
	return formRevision(c.Name, c.RequiresProject, c.RequiresCounterparty, c.Active, c.SortOrder)
}

// statutoryCategoryRevision is the revision of a statutory category's row on
// the Configuration screen.
func statutoryCategoryRevision(c StatutoryCategory) string {
	return formRevision(c.Name, c.DefaultAuthority, c.Active, c.SortOrder)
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
