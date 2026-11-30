package store

import (
	"context"
	"fmt"
	"strings"
)

// auditNameSQL reads the display name of each kind of record an audit
// snapshot names by id, selecting id and name for the ids appended to it.
var auditNameSQL = map[string]string{
	"user":    `SELECT id,name FROM users WHERE id IN (`,
	"project": `SELECT id,name FROM projects WHERE id IN (`,
	"head":    `SELECT id,name FROM heads WHERE id IN (`,
	"vendor":  `SELECT id,name FROM vendors WHERE id IN (`,
	"role":    `SELECT id,name FROM roles WHERE id IN (`,
	"request": `SELECT id,number FROM payment_requests WHERE id IN (`,
}

// AuditNames reads the names behind the ids an audit page's snapshots hold,
// by kind ("user", "project", "head", "vendor", "role" or "request"): one
// WHERE id IN (…) query per kind for the whole page, never one per row. An id
// nobody has is left out of the result; an unknown kind is an error.
func (s *Store) AuditNames(ctx context.Context, ids map[string][]int64) (map[string]map[int64]string, error) {
	out := map[string]map[int64]string{}
	for kind, list := range ids {
		if len(list) == 0 {
			continue
		}
		query, ok := auditNameSQL[kind]
		if !ok {
			return nil, fmt.Errorf("audit names: unknown kind %q", kind)
		}
		args := make([]any, len(list))
		for i, id := range list {
			args[i] = id
		}
		rows, err := s.db.QueryContext(ctx, query+strings.TrimSuffix(strings.Repeat("?,", len(list)), ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		names := map[int64]string{}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return nil, err
			}
			names[id] = name
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		out[kind] = names
	}
	return out, nil
}
