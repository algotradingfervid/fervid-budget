package store

import (
	"context"
	"time"
)

// recentRequestUploadsSQL adds up the request documents a user uploaded since
// a time. A re-raise copies its source's attachment rows, pointing at the same
// stored files, so a row with an earlier row for the same file is a copy, not
// an upload, and is left out.
const recentRequestUploadsSQL = `SELECT COALESCE(SUM(ra.size_bytes),0) FROM request_attachments ra
 WHERE ra.uploaded_by=? AND ra.created_at>=?
   AND NOT EXISTS(SELECT 1 FROM request_attachments o WHERE o.stored_path=ra.stored_path AND o.id<ra.id)`

// recentPaymentUploadsSQL adds up the payment documents a user uploaded since
// a time.
const recentPaymentUploadsSQL = `SELECT COALESCE(SUM(size_bytes),0) FROM payment_attachments WHERE uploaded_by=? AND created_at>=?`

// RecentUploadBytes is how many bytes of attachments user id has uploaded in
// the last 24 hours, to requests and to payments. The per-user upload cap
// (R2-12) is checked against it.
func (s *Store) RecentUploadBytes(ctx context.Context, id int64) (int64, error) {
	since := time.Now().UTC().Add(-24 * time.Hour).Format(time.DateTime)
	var total int64
	for _, query := range []string{recentRequestUploadsSQL, recentPaymentUploadsSQL} {
		var n int64
		if err := s.db.QueryRowContext(ctx, query, id, since).Scan(&n); err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}
