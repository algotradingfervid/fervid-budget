// settings.go reads and saves the runtime key/value settings shown on the
// Configuration screen.

package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
)

// AppSetting returns the value of a runtime setting, or "" if it is unset.
func (s *Store) AppSetting(ctx context.Context, key string) (string, error) {
	return appSetting(ctx, s.db, key)
}

// appSetting reads a setting through q (the database or a transaction).
func appSetting(ctx context.Context, q rowQuerier, key string) (string, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// AppSettings returns every runtime setting. The Configuration screen renders
// from this one map.
func (s *Store) AppSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key,value FROM app_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// SetAppSetting upserts a single runtime setting and records an audit row.
func (s *Store) SetAppSetting(ctx context.Context, actor User, key, value string) error {
	return s.SetAppSettings(ctx, actor, map[string]string{key: value})
}

// SetAppSettings upserts a batch of settings in one transaction with one audit
// row, so a Configuration save is all-or-nothing. Only the keys whose value
// changes are written and audited (an unset key reads as ""), so a save that
// changes nothing writes nothing.
func (s *Store) SetAppSettings(ctx context.Context, actor User, values map[string]string) error {
	return s.SetAppSettingsAtRevision(ctx, actor, values, nil, "")
}

// SetAppSettingsAtRevision is SetAppSettings from a form that showed the
// settings keys and was drawn at revision (SettingsRevision): when any of
// them has changed since, the save is refused with StaleRevisionError and
// nothing is written (ruling R4-3). A blank revision is not checked.
func (s *Store) SetAppSettingsAtRevision(ctx context.Context, actor User, values map[string]string, keys []string, revision string) error {
	if len(values) == 0 {
		return nil
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if revision != "" {
		current, err := settingsRevisionQ(ctx, tx, keys)
		if err != nil {
			return err
		}
		if err := requireFormRevision("configuration", revision, current); err != nil {
			return err
		}
	}
	if err := setAppSettingsTx(ctx, tx, actor, values); err != nil {
		return err
	}
	return tx.Commit()
}

// setAppSettingsTx is SetAppSettings inside the caller's transaction, which
// the caller commits.
func setAppSettingsTx(ctx context.Context, tx *sql.Tx, actor User, values map[string]string) error {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var changed []string
	before := map[string]any{}
	after := map[string]any{}
	for _, k := range keys {
		prev, err := appSetting(ctx, tx, k)
		if err != nil {
			return err
		}
		if prev == values[k] {
			continue
		}
		changed = append(changed, k)
		before[k] = prev
		after[k] = values[k]
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, values[k]); err != nil {
			return classify(err)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return recordAuditTx(ctx, tx, auditBy(actor, "settings", "app_setting", nil,
		"Updated configuration: "+strings.Join(changed, ", ")).withChange(before, after))
}
