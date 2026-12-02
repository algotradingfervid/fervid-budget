package store

import (
	"database/sql"
	"strconv"
	"strings"
)

// MonthKey is the audit log's key for a month's plan and lock rows
// (budget_month and month_lock): "2027-03" is 202703. Month history filters
// the log by it. It is nil for a month that is not "YYYY-MM".
func MonthKey(month string) *int64 {
	if !validMonth(month) {
		return nil
	}
	n, err := strconv.ParseInt(strings.Replace(month, "-", "", 1), 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// upMonthsFix is migration v76 (round 2 fixes, months), safe to re-run.
//
//   - budgets, budget_lines, roles and recoverable_categories are rebuilt
//     with AUTOINCREMENT, so a deleted row's id is never handed out again
//     (decision 8, br1-B03, br1-U4): one id's audit history is one record.
//     Each sequence starts above the highest id the audit log names, so an
//     id deleted before this migration is not reused either. Every row keeps
//     its id.
//   - heads.live_at records when publishing made a Draft's new head live; a
//     head made live otherwise went live when it was created. A locked
//     month's grid keeps only the heads live when it was locked
//     (decision 6, r2c-L05). Heads published before now take the time of
//     their "made live" audit row.
//   - month plan and lock audit rows written before now take the month as
//     their entity id (MonthKey), as new ones do (r2c-U3).
//
// The rebuilds follow v8 (upPaymentsHeadNullable): PRAGMA foreign_keys stays
// on inside the migration's transaction, so a child table's rows are stashed
// and removed before its parent is dropped, then restored, ids included,
// once the rebuilt parent has its own name back. The financial-limit
// triggers on budgets and budget_lines go with the old tables; Open installs
// them again, with the running totals recounted, after migrating.
func upMonthsFix(tx *sql.Tx) error {
	if _, err := tx.Exec(`PRAGMA defer_foreign_keys = ON`); err != nil {
		return err
	}
	done, err := hasAutoincrement(tx, "recoverable_categories")
	if err != nil {
		return err
	}
	if !done {
		if _, err := tx.Exec(`
CREATE TABLE recoverable_categories_v76 (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  requires_project INTEGER NOT NULL DEFAULT 0,
  requires_counterparty INTEGER NOT NULL DEFAULT 0,
  active INTEGER NOT NULL DEFAULT 1,
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO recoverable_categories_v76(id,code,name,requires_project,requires_counterparty,active,sort_order,created_at)
  SELECT id,code,name,requires_project,requires_counterparty,active,sort_order,created_at FROM recoverable_categories;
DROP TABLE recoverable_categories;
ALTER TABLE recoverable_categories_v76 RENAME TO recoverable_categories;
CREATE UNIQUE INDEX IF NOT EXISTS idx_recoverable_categories_code ON recoverable_categories(code);
CREATE UNIQUE INDEX IF NOT EXISTS idx_recoverable_categories_name_nocase ON recoverable_categories(lower(name));`); err != nil {
			return err
		}
	}
	if done, err = hasAutoincrement(tx, "roles"); err != nil {
		return err
	}
	if !done {
		if _, err := tx.Exec(`
CREATE TABLE role_permissions_v76_stash AS SELECT role_id,resource,action FROM role_permissions;
CREATE TABLE role_data_scope_v76_stash AS SELECT role_id,resource,scope FROM role_data_scope;
CREATE TABLE user_roles_v76_stash AS SELECT user_id,role_id FROM user_roles;
DELETE FROM role_permissions;
DELETE FROM role_data_scope;
DELETE FROM user_roles;
CREATE TABLE roles_v76 (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  is_system INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO roles_v76(id,name,description,is_system,created_at,updated_at)
  SELECT id,name,description,is_system,created_at,updated_at FROM roles;
DROP TABLE roles;
ALTER TABLE roles_v76 RENAME TO roles;
CREATE UNIQUE INDEX IF NOT EXISTS idx_roles_name_nocase ON roles(lower(name));
INSERT INTO role_permissions(role_id,resource,action) SELECT role_id,resource,action FROM role_permissions_v76_stash;
INSERT INTO role_data_scope(role_id,resource,scope) SELECT role_id,resource,scope FROM role_data_scope_v76_stash;
INSERT INTO user_roles(user_id,role_id) SELECT user_id,role_id FROM user_roles_v76_stash;
DROP TABLE role_permissions_v76_stash;
DROP TABLE role_data_scope_v76_stash;
DROP TABLE user_roles_v76_stash;`); err != nil {
			return err
		}
	}
	if done, err = hasAutoincrement(tx, "budgets"); err != nil {
		return err
	}
	if !done {
		// budget_lines is the one child of budgets, and is rebuilt too: it is
		// dropped first, so dropping budgets meets no child row.
		if _, err := tx.Exec(`
CREATE TABLE budget_lines_v76_stash AS SELECT id,budget_id,description,amount,sort_order FROM budget_lines;
DROP TABLE budget_lines;
CREATE TABLE budgets_v76 (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  head_id INTEGER NOT NULL REFERENCES heads(id),
  month TEXT NOT NULL,
  amount INTEGER NOT NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE(head_id, month)
);
INSERT INTO budgets_v76(id,head_id,month,amount,created_at,updated_at)
  SELECT id,head_id,month,amount,created_at,updated_at FROM budgets;
DROP TABLE budgets;
ALTER TABLE budgets_v76 RENAME TO budgets;
CREATE INDEX IF NOT EXISTS idx_budgets_head_month ON budgets(head_id, month);
CREATE TABLE budget_lines (
 id INTEGER PRIMARY KEY AUTOINCREMENT, budget_id INTEGER NOT NULL REFERENCES budgets(id) ON DELETE CASCADE,
 description TEXT NOT NULL, amount INTEGER NOT NULL CHECK(amount>=0), sort_order INTEGER NOT NULL,
 UNIQUE(budget_id,sort_order));
INSERT INTO budget_lines(id,budget_id,description,amount,sort_order)
  SELECT id,budget_id,description,amount,sort_order FROM budget_lines_v76_stash;
DROP TABLE budget_lines_v76_stash;`); err != nil {
			return err
		}
	}
	// Each sequence starts at the highest id the table or the audit log has
	// used. sqlite_sequence has no row for a table that was empty.
	for _, seq := range [][2]string{{"budgets", "budget"}, {"roles", "role"}, {"recoverable_categories", "recoverable_category"}, {"budget_lines", ""}} {
		if _, err := tx.Exec(`INSERT INTO sqlite_sequence(name,seq) SELECT ?,0 WHERE NOT EXISTS(SELECT 1 FROM sqlite_sequence WHERE name=?)`, seq[0], seq[0]); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE sqlite_sequence SET seq=MAX(seq,
			COALESCE((SELECT MAX(id) FROM `+seq[0]+`),0),
			COALESCE((SELECT MAX(entity_id) FROM audit_log WHERE entity_type=?),0)) WHERE name=?`, seq[1], seq[0]); err != nil {
			return err
		}
	}
	if err := addColumnIfMissing(tx, "heads", "live_at", "DATETIME"); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE heads SET live_at=(SELECT MAX(a.created_at) FROM audit_log a
		WHERE a.entity_type='head' AND a.entity_id=heads.id AND a.action='update'
			AND json_valid(a.before_json) AND json_extract(a.before_json,'$.draft_month') IS NOT NULL)
		WHERE live_at IS NULL AND draft_plan IS NULL`); err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE audit_log SET entity_id=CAST(replace(m.month,'-','') AS INTEGER)
		FROM (SELECT id, COALESCE(
				CASE WHEN json_valid(after_json) THEN json_extract(after_json,'$.month') END,
				CASE WHEN json_valid(before_json) THEN json_extract(before_json,'$.month') END) AS month
			FROM audit_log WHERE entity_type IN ('budget_month','month_lock') AND entity_id IS NULL) m
		WHERE audit_log.id=m.id AND m.month GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]'`)
	return err
}

// hasAutoincrement reports whether table was created with AUTOINCREMENT: the
// re-run guard of v76's rebuilds.
func hasAutoincrement(tx *sql.Tx, table string) (bool, error) {
	var sqlText string
	if err := tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&sqlText); err != nil {
		return false, err
	}
	return strings.Contains(strings.ToUpper(sqlText), "AUTOINCREMENT"), nil
}
