// draft_masters.go keeps the projects and heads a Draft's planner creates
// inside the drafts until one of them is published.
//
// A master created by the budget planner for a Draft month is draft-only:
// draft_plan names the plan instance (draft_plans) it belongs to and active is
// 0, so every picker, request, payment and masters-screen rule that asks for
// an active head refuses it. The drafts' own screens (the planner and the
// Budgets sheet of a Draft) treat it as open (openMasterSQL). Publishing a
// Draft makes the draft-only masters it includes normal active ones. Deleting
// a Draft hands each master it owns to another Draft that still includes it,
// or else marks it removed: hidden everywhere, its name freed, its id never
// used again (no project or head row is ever deleted).

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// openMasterSQL is whether the project or head aliased m is open on a Draft's
// own screens: active, or draft-only. A draft-only master has budgets only in
// Drafts, so this is used only where a plan's own rows are read.
func openMasterSQL(m string) string {
	return `(` + m + `.active=1 OR ` + m + `.draft_plan IS NOT NULL)`
}

// draftMonthSQL is the month of the Draft that owns the master aliased m, or
// ” for a normal master.
func draftMonthSQL(m string) string {
	return `COALESCE((SELECT dp.month FROM draft_plans dp WHERE dp.id=` + m + `.draft_plan),'')`
}

// planInstanceTx returns month's plan instance id, giving the plan row one
// when it has none yet. Ids come from draft_plans (AUTOINCREMENT), so a later
// plan of the same month never shares one with a deleted Draft.
func planInstanceTx(ctx context.Context, tx *sql.Tx, month string) (int64, error) {
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(plan_id,0) FROM budget_months WHERE month=?`, month).Scan(&id); err != nil {
		return 0, err
	}
	if id != 0 {
		return id, nil
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO draft_plans(month) VALUES(?)`, month)
	if err != nil {
		return 0, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE budget_months SET plan_id=? WHERE month=?`, id, month)
	return id, err
}

// masterState is what the write paths need to know about one project or head.
type masterState struct {
	name       string
	draftMonth string // the owning Draft's month for a draft-only master
	removed    bool
}

// readMasterState reads project or head id ("projects" or "heads").
func readMasterState(ctx context.Context, q rowQuerier, table string, id int64) (masterState, error) {
	var m masterState
	err := q.QueryRowContext(ctx, `SELECT name, `+draftMonthSQL(table)+`, removed_at IS NOT NULL FROM `+table+` WHERE id=?`, id).
		Scan(&m.name, &m.draftMonth, &m.removed)
	return m, err
}

// refuseDraftMasterTx refuses a masters-screen write to project or head id
// when it is draft-only or removed. A missing id is left to the caller.
// nameOnly says the write changes nothing but the name: a draft-only master
// may be renamed (a typo needn't wait for the publish, r2c-L03), but not
// retired, reactivated, reordered or moved before its Draft is published.
func refuseDraftMasterTx(ctx context.Context, q rowQuerier, table string, id int64, nameOnly bool) error {
	// An active master is neither: the common case reads one column.
	var active bool
	err := q.QueryRowContext(ctx, `SELECT active FROM `+table+` WHERE id=?`, id).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && active) {
		return nil
	}
	if err != nil {
		return err
	}
	m, err := readMasterState(ctx, q, table, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	kind := "project"
	if table == "heads" {
		kind = "head"
	}
	switch {
	case m.removed:
		return fmt.Errorf("%w: That %s was removed with a deleted draft budget. Reload the page.", ErrValidation, kind)
	case m.draftMonth != "" && !nameOnly:
		return fmt.Errorf("%w: %s is only in the draft %s. Until that draft is published, only its name can change here.", ErrValidation, m.name, MonthName(m.draftMonth))
	}
	return nil
}

// nameClash is the existing project or head a new master's name matches.
type nameClash struct {
	found      bool
	active     bool
	removed    bool
	draftMonth string // the owning Draft's month for a draft-only master
}

// nameClashTx finds the project or head listed by query (which selects name,
// active, removed and the owning Draft's month) whose name has name's
// NameKey, the way nameTakenTx matches.
func nameClashTx(ctx context.Context, tx *sql.Tx, name, query string, args ...any) (nameClash, error) {
	key := NameKey(name)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nameClash{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var other string
		c := nameClash{found: true}
		if err := rows.Scan(&other, &c.active, &c.removed, &c.draftMonth); err != nil {
			return nameClash{}, err
		}
		if NameKey(other) == key {
			return c, nil
		}
	}
	return nameClash{}, rows.Err()
}

// clashSQL lists table's names for nameClashTx; where narrows it.
func clashSQL(table, where string) string {
	return `SELECT name, active, removed_at IS NOT NULL, ` + draftMonthSQL(table) + ` FROM ` + table + where
}

// refusal words the planner's refusal of a new kind ("project" or "head")
// called name in month's plan when c found one already: it names where that
// master is, so the way out is one the planner can see (r2c-L01).
func (c nameClash) refusal(kind, name, month string) error {
	screen := "Projects"
	if kind == "head" {
		screen = "Heads"
	}
	switch {
	case c.draftMonth == month:
		return fmt.Errorf("%w: %s %q already exists in this draft. Use that one, or choose another name.", ErrValidation, capitalize(kind), name)
	case c.draftMonth != "":
		return fmt.Errorf("%w: %s %q is new in the draft %s, and can't be used in another month until that draft is published. Publish %s first, or choose another name.",
			ErrValidation, capitalize(kind), name, MonthName(c.draftMonth), MonthName(c.draftMonth))
	case !c.active && !c.removed:
		return fmt.Errorf("%w: %s %q is retired. Reactivate it on %s first, or choose another name.", ErrValidation, capitalize(kind), name, screen)
	}
	return fmt.Errorf("%w: %s %q already exists; choose it from existing %ss", ErrValidation, kind, name, kind)
}

// capitalize upper-cases the first letter of an ASCII word.
func capitalize(word string) string {
	if word == "" {
		return word
	}
	return strings.ToUpper(word[:1]) + word[1:]
}

// GoingLive is one draft-only master that publishing a Draft makes live: a
// project (Head "") or a head, with the head's budget in the Draft.
type GoingLive struct {
	Project, Head string
	Amount        int64 // paise; a head's budget in the Draft, 0 for a project
}

// DraftGoingLive lists, in order, the draft-only projects and heads that
// publishing month's Draft makes live, as publishDraftMastersTx chooses them:
// those its plan owns and those it budgets. A ₹0 head is listed too: it goes
// live as a ₹0 line (decision 5).
func (s *Store) DraftGoingLive(ctx context.Context, month string) ([]GoingLive, error) {
	rows, err := s.db.QueryContext(ctx, `WITH plan(id) AS (SELECT COALESCE(plan_id,0) FROM budget_months WHERE month=?)
		SELECT p.name, '', 0, p.sort_order, 0, 0 FROM projects p
		WHERE p.draft_plan IS NOT NULL AND (p.draft_plan=(SELECT id FROM plan)
			OR p.id IN (SELECT h.project_id FROM heads h JOIN budgets b ON b.head_id=h.id WHERE b.month=?))
		UNION ALL
		SELECT p.name, h.name, COALESCE(b.amount,0), p.sort_order, 1, h.sort_order FROM heads h JOIN projects p ON p.id=h.project_id
		LEFT JOIN budgets b ON b.head_id=h.id AND b.month=?
		WHERE h.draft_plan IS NOT NULL AND (h.draft_plan=(SELECT id FROM plan) OR b.id IS NOT NULL)
		ORDER BY 4, 1, 5, 6, 2 LIMIT 500`, month, month, month)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GoingLive
	for rows.Next() {
		var g GoingLive
		var order, isHead, headOrder int
		if err := rows.Scan(&g.Project, &g.Head, &g.Amount, &order, &isHead, &headOrder); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// publishDraftMastersTx makes the draft-only masters of the Draft being
// published normal active ones: those it owns and those it includes.
func publishDraftMastersTx(ctx context.Context, tx *sql.Tx, actor User, month string) error {
	var planID int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(plan_id,0) FROM budget_months WHERE month=?`, month).Scan(&planID); err != nil {
		return err
	}
	for _, m := range []struct{ table, kind, included string }{
		{"projects", "project", `SELECT h.project_id FROM heads h JOIN budgets b ON b.head_id=h.id WHERE b.month=?`},
		{"heads", "head", `SELECT head_id FROM budgets WHERE month=?`},
	} {
		// A head made live here records when (live_at): a locked month's
		// grid keeps only the heads live when it was locked (gridRowRule).
		set := `active=1, draft_plan=NULL`
		if m.table == "heads" {
			set += `, live_at=CURRENT_TIMESTAMP`
		}
		rows, err := tx.QueryContext(ctx, `UPDATE `+m.table+` SET `+set+`
			WHERE draft_plan IS NOT NULL AND (draft_plan=? OR id IN (`+m.included+`)) RETURNING id, name`, planID, month)
		if err != nil {
			return err
		}
		type made struct {
			id   int64
			name string
		}
		var done []made
		for rows.Next() {
			var d made
			if err := rows.Scan(&d.id, &d.name); err != nil {
				rows.Close()
				return err
			}
			done = append(done, d)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, d := range done {
			id := d.id
			summary := fmt.Sprintf("Made %s %s live with the published %s budget", m.kind, d.name, MonthName(month))
			if err := recordAuditTx(ctx, tx, auditBy(actor, "update", m.kind, &id, summary).
				withChange(map[string]any{"active": 0, "draft_month": month}, map[string]any{"active": 1})); err != nil {
				return err
			}
		}
	}
	return nil
}

// draftMasterFate is what deleting a Draft does to one master it owns: move
// it to the Draft of month keep, or (keep "") remove it.
type draftMasterFate struct {
	table, kind   string
	id            int64
	name, project string
	projectID     int64
	keep          string
}

// draftMasterFates plans, before month's Draft is deleted, the fate of every
// master its plan instance owns: kept for the earliest other Draft that still
// budgets it (for a project, any of its heads), or removed.
func draftMasterFates(ctx context.Context, q querier, month string) ([]draftMasterFate, error) {
	var planID int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(plan_id,0) FROM budget_months WHERE month=?`, month).Scan(&planID)
	if errors.Is(err, sql.ErrNoRows) || planID == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []draftMasterFate
	read := func(kind, table, query string) error {
		rows, err := q.QueryContext(ctx, query, month, planID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			f := draftMasterFate{table: table, kind: kind}
			if err := rows.Scan(&f.id, &f.name, &f.project, &f.projectID, &f.keep); err != nil {
				return err
			}
			out = append(out, f)
		}
		return rows.Err()
	}
	if err := read("project", "projects", `SELECT p.id, p.name, p.name, p.id,
		COALESCE((SELECT MIN(b.month) FROM heads hh JOIN budgets b ON b.head_id=hh.id
			JOIN budget_months m ON m.month=b.month AND m.status='draft' WHERE hh.project_id=p.id AND b.month<>?),'')
		FROM projects p WHERE p.draft_plan=? ORDER BY p.sort_order, p.name, p.id`); err != nil {
		return nil, err
	}
	if err := read("head", "heads", `SELECT h.id, h.name, p.name, p.id,
		COALESCE((SELECT MIN(b.month) FROM budgets b JOIN budget_months m ON m.month=b.month AND m.status='draft'
			WHERE b.head_id=h.id AND b.month<>?),'')
		FROM heads h JOIN projects p ON p.id=h.project_id WHERE h.draft_plan=? ORDER BY p.sort_order, p.name, h.sort_order, h.name, h.id`); err != nil {
		return nil, err
	}
	return out, nil
}

// removalNames lists the masters fates removes, each project followed by its
// removed heads; a removed head of a kept project reads "Project / Head".
func removalNames(fates []draftMasterFate) []string {
	var names []string
	removedProject := map[int64]bool{}
	for _, f := range fates {
		if f.kind == "project" && f.keep == "" {
			removedProject[f.id] = true
		}
	}
	for _, p := range fates {
		if p.kind != "project" || p.keep != "" {
			continue
		}
		names = append(names, p.name)
		for _, h := range fates {
			if h.kind == "head" && h.keep == "" && h.projectID == p.id {
				names = append(names, h.name)
			}
		}
	}
	for _, h := range fates {
		if h.kind == "head" && h.keep == "" && !removedProject[h.projectID] {
			names = append(names, h.project+" / "+h.name)
		}
	}
	return names
}

// DraftRemovals lists, in order, the projects and heads that deleting month's
// Draft would remove, for the Delete draft sheet.
func (s *Store) DraftRemovals(ctx context.Context, month string) ([]string, error) {
	fates, err := draftMasterFates(ctx, s.db, month)
	if err != nil {
		return nil, err
	}
	return removalNames(fates), nil
}

// applyDraftMasterFatesTx carries out fates inside a Draft's delete. A removed
// master keeps its row (and id) with active 0, its name moved aside so it can
// be used again; each removal is audited.
func applyDraftMasterFatesTx(ctx context.Context, tx *sql.Tx, actor User, month string, fates []draftMasterFate) error {
	for _, f := range fates {
		if f.keep != "" {
			planID, err := planInstanceTx(ctx, tx, f.keep)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE `+f.table+` SET draft_plan=? WHERE id=?`, planID, f.id); err != nil {
				return err
			}
			continue
		}
		aside, err := movedAsideNameTx(ctx, tx, f)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE `+f.table+` SET active=0, draft_plan=NULL, removed_at=CURRENT_TIMESTAMP,
			name=? WHERE id=?`, aside, f.id); err != nil {
			return classify(err)
		}
		summary := fmt.Sprintf("Removed project %s, created for the deleted draft %s", f.name, MonthName(month))
		before := map[string]any{"name": f.name, "draft_month": month}
		if f.kind == "head" {
			summary = fmt.Sprintf("Removed head %s (%s), created for the deleted draft %s", f.name, f.project, MonthName(month))
			before["project_id"] = f.projectID
		}
		id := f.id
		if err := recordAuditTx(ctx, tx, auditBy(actor, "delete", f.kind, &id, summary).withChange(before, nil)); err != nil {
			return err
		}
	}
	return nil
}

// movedAsideNameTx is the name a removed master f takes so its own name is
// free again: "Goa Branch (removed 6)", or, when another project (or head of
// the same project) already has that name, "Goa Branch (removed 6, 2)" and so
// on, so the delete is never refused over it (r2c-U1). removedName reads the
// original name back.
func movedAsideNameTx(ctx context.Context, tx *sql.Tx, f draftMasterFate) (string, error) {
	taken := `SELECT EXISTS(SELECT 1 FROM projects WHERE lower(name)=lower(?) AND id<>?)`
	if f.table == "heads" {
		taken = `SELECT EXISTS(SELECT 1 FROM heads WHERE lower(name)=lower(?) AND id<>? AND project_id=(SELECT project_id FROM heads WHERE id=?))`
	}
	for n := 1; n <= 100; n++ {
		aside := fmt.Sprintf("%s (removed %d)", f.name, f.id)
		if n > 1 {
			aside = fmt.Sprintf("%s (removed %d, %d)", f.name, f.id, n)
		}
		args := []any{aside, f.id}
		if f.table == "heads" {
			args = append(args, f.id)
		}
		var used bool
		if err := tx.QueryRowContext(ctx, taken, args...).Scan(&used); err != nil {
			return "", err
		}
		if !used {
			return aside, nil
		}
	}
	return "", fmt.Errorf("%w: No free name was found to move %s aside. Rename the projects or heads named like it and try again.", ErrValidation, f.name)
}

// removedName is a removed master's name as it was before the delete moved
// it aside (movedAsideNameTx), followed by " (removed)", for the audit log
// (r2c-L06).
func removedName(name string, id int64) string {
	if i := strings.LastIndex(name, fmt.Sprintf(" (removed %d", id)); i >= 0 {
		name = name[:i]
	}
	return name + " (removed)"
}

// retiredDraftBudgetTx refuses publishing month while it has a budget above
// ₹0 on a retired head or project: it would go live where nobody can spend.
func retiredDraftBudgetTx(ctx context.Context, tx *sql.Tx, month string) error {
	var project, head string
	var projectRetired bool
	err := tx.QueryRowContext(ctx, `SELECT p.name, h.name, NOT `+openMasterSQL("p")+`
		FROM budgets b JOIN heads h ON h.id=b.head_id JOIN projects p ON p.id=h.project_id
		WHERE b.month=? AND b.amount>0 AND NOT (`+openMasterSQL("h")+` AND `+openMasterSQL("p")+`)
		ORDER BY p.sort_order, p.name, h.sort_order, h.name LIMIT 1`, month).Scan(&project, &head, &projectRetired)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	name := head
	if projectRetired {
		name = project
	}
	return fmt.Errorf("%w: %s is retired. Remove its budget or reactivate it before publishing.", ErrValidation, name)
}

// DraftBudget is one Draft month's budget on a head or project.
type DraftBudget struct {
	Month  string
	Amount int64 // paise
}

// DraftBudgetsOn lists the Draft months with a budget above ₹0 on head or
// project id (kind "head" or "project"), for the retire warning.
func (s *Store) DraftBudgetsOn(ctx context.Context, kind string, id int64) ([]DraftBudget, error) {
	match := `b.head_id=?`
	if kind == "project" {
		match = `b.head_id IN (SELECT id FROM heads WHERE project_id=?)`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b.month, SUM(b.amount) FROM budgets b
		JOIN budget_months m ON m.month=b.month AND m.status='draft'
		WHERE `+match+` AND b.amount>0 GROUP BY b.month ORDER BY b.month LIMIT 24`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DraftBudget
	for rows.Next() {
		var d DraftBudget
		if err := rows.Scan(&d.Month, &d.Amount); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DraftBudgetsText is "January 2027 (₹50,000.00) and February 2027
// (₹11,111.00)".
func DraftBudgetsText(list []DraftBudget, format func(int64) string) string {
	parts := make([]string, len(list))
	for i, d := range list {
		parts[i] = MonthName(d.Month) + " (" + format(d.Amount) + ")"
	}
	if len(parts) <= 1 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// upDraftMasters is migration v65. draft_plans numbers plan instances
// (AUTOINCREMENT, so a deleted Draft's number is never given to a later
// plan); budget_months.plan_id is the plan's number; projects and heads get
// draft_plan (the Draft that owns a draft-only master) and removed_at. Two
// triggers refuse deleting any project or head, so SQLite never hands a
// deleted row's id to a new one and a stale form can never name a different
// record.
func upDraftMasters(tx *sql.Tx) error {
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS draft_plans (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  month TEXT NOT NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
)`); err != nil {
		return err
	}
	for _, col := range [][3]string{
		{"budget_months", "plan_id", "INTEGER"},
		{"projects", "draft_plan", "INTEGER"},
		{"projects", "removed_at", "DATETIME"},
		{"heads", "draft_plan", "INTEGER"},
		{"heads", "removed_at", "DATETIME"},
	} {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, col[0], col[1]).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err := tx.Exec(`ALTER TABLE ` + col[0] + ` ADD COLUMN ` + col[1] + ` ` + col[2]); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`
CREATE TRIGGER IF NOT EXISTS projects_never_deleted BEFORE DELETE ON projects
BEGIN SELECT RAISE(ABORT, 'projects are never deleted; their ids must not be reused'); END;
CREATE TRIGGER IF NOT EXISTS heads_never_deleted BEFORE DELETE ON heads
BEGIN SELECT RAISE(ABORT, 'heads are never deleted; their ids must not be reused'); END;`)
	return err
}
