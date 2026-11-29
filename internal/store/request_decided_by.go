package store

import (
	"context"
	"database/sql"
	"errors"
)

// LastRequestActorName names, from the audit trail, who last did action
// ("return", "concern") on payment request id, or "" when nobody has. The
// request page's sent-back and concern banners use it (DAT-03): the
// request's approver may have changed since. It reads one row through
// idx_audit_entity; the id breaks a tie inside one second.
func (s *Store) LastRequestActorName(ctx context.Context, id int64, action string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(actor_name,'') FROM audit_log
 WHERE entity_type='payment_request' AND entity_id=? AND action=? ORDER BY created_at DESC, id DESC LIMIT 1`, id, action).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}
