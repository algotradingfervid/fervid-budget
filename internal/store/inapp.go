package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The in-app notification centre.
//
// This is a real persisted channel, not a view over the work queues: every
// event writes one row per recipient and those rows always fire, whether or not
// email is enabled for the event.
//
// Two rules live here rather than in a handler:
//
//  1. Ownership is enforced in the query. Every read and every mutation is
//     scoped by user_id, so marking or listing another user's row is not a
//     permission check that could be forgotten — it simply matches nothing.
//  2. kind is derived once, at write time, from the event, so the filter strip
//     never re-derives it and the two can never disagree.

// Notification is one in-app notification row. RequestID is nil when the
// notification is not about a request; ReadAt is nil while unread.
type Notification struct {
	ID        int64
	UserID    int64
	Event     string
	Kind      string
	Title     string
	Body      string
	Href      string
	RequestID *int64
	ReadAt    *time.Time
	CreatedAt time.Time
	// SupersededAt is set when the action the notice asked of its reader no
	// longer applies to them (RetireNotices). The centre shows it greyed as
	// "No longer needs you", and it is never counted unread.
	SupersededAt *time.Time
	// StoredHref is the link as written. Href is what the reader may open
	// (notificationAccess) and may be ""; the centre still uses StoredHref
	// to take the address out of the body text.
	StoredHref string
}

// NotificationFilter scopes a read. Scope is "" / "all" | "unread" |
// "mentions" | "reminders", matching the .segmented strip on the centre screen.
type NotificationFilter struct {
	UserID int64
	Scope  string
	Limit  int
	// Offset is how many of the newest matching rows to skip. One past the
	// end shows the last page (see ListNotificationsPage).
	Offset int
}

// NotificationCounts are the numbers on the centre's filter strip.
type NotificationCounts struct {
	All       int
	Unread    int
	Mentions  int
	Reminders int
}

// notificationKind maps an event to the filter it belongs in: "reminder" for
// the scheduler's nudges; "mention" when someone wrote to the reader and is
// waiting on an answer (returned, on hold, a partial-payment concern) or ended
// their request against their wishes (rejected, cancelled); "activity" for
// everything else, which reports something already settled.
func notificationKind(event string) string {
	switch event {
	case "reminder_pending", "reminder_stale_reservation", "reminder_accounts_review", "reminder_approval_to_record":
		return "reminder"
	case "request_returned", "request_on_hold", "request_rejected", "payment_partial_concern", "request_cancelled",
		"request_hold_answered", // the requester answered Accounts, who must read it and lift the hold
		"approval_to_record",    // paid on the reader's verbal approval, waiting for them to record it
		"request_sent_back":     // the Accounts Manager's comment, like a return for correction (CR-03/05)
		return "mention"
	default:
		return "activity"
	}
}

// AddNotification stores a notification for in.UserID and returns its id. Kind
// is derived from the event unless in.Kind is set.
//
// A reminder about a request replaces the recipient's unread reminders of the
// same event about the same request (R4-6), in the same transaction, so a
// request that waits for weeks leaves one unread row, not one a day. A
// reminder they have read stays in their list. Each replaced row leaves a
// tombstone (notification_replaced), so a link to it on a page opened earlier
// can say it was replaced rather than answer 404.
func (s *Store) AddNotification(ctx context.Context, in Notification) (int64, error) {
	if in.UserID == 0 {
		return 0, fmt.Errorf("%w: a notification needs a recipient", ErrValidation)
	}
	if strings.TrimSpace(in.Title) == "" {
		return 0, fmt.Errorf("%w: a notification needs a title", ErrValidation)
	}
	kind := in.Kind
	if kind == "" {
		kind = notificationKind(in.Event)
	}
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO notifications(user_id,event,kind,request_id,title,body,href)
		VALUES(?,?,?,?,?,?,?)`, in.UserID, in.Event, kind, in.RequestID, in.Title, in.Body, in.Href)
	if err != nil {
		return 0, classify(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	// The new row is written first, so the twins deleted below are never the
	// newest row and their ids are not handed out again.
	if kind == "reminder" && in.RequestID != nil {
		const twins = ` FROM notifications WHERE request_id=? AND user_id=? AND event=? AND read_at IS NULL AND id<>?`
		args := []any{*in.RequestID, in.UserID, in.Event, id}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO notification_replaced(id,user_id) SELECT id,user_id`+twins, args...); err != nil {
			return 0, classify(err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE`+twins, args...); err != nil {
			return 0, classify(err)
		}
	}
	return id, tx.Commit()
}

// NotificationReplaced reports whether notification id was userID's and was
// replaced by a newer reminder. Another user's id answers false, as does an
// id that never existed, so the caller cannot tell them apart.
func (s *Store) NotificationReplaced(ctx context.Context, userID, id int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notification_replaced WHERE id=? AND user_id=?`, id, userID).Scan(&n)
	return n > 0, err
}

const (
	// notificationRetention is how long a read notification is kept (R4-6).
	// Unread ones are kept however old they are.
	notificationRetention = 180 * 24 * time.Hour
	// replacedRetention is how long a replaced reminder's tombstone is kept:
	// long enough for any page that still links to it.
	replacedRetention = 30 * 24 * time.Hour
	// pruneBatch is how many rows one cleanup transaction deletes, so the
	// write lock is never held for long.
	pruneBatch = 1000
)

// pruneReadNotificationsSQL and pruneReplacedSQL delete one batch each, read
// through idx_notifications_read_created and idx_notification_replaced_at.
const (
	pruneReadNotificationsSQL = `DELETE FROM notifications WHERE id IN
		(SELECT id FROM notifications WHERE read_at IS NOT NULL AND created_at < ? LIMIT ?)`
	pruneReplacedSQL = `DELETE FROM notification_replaced WHERE id IN
		(SELECT id FROM notification_replaced WHERE replaced_at < ? LIMIT ?)`
)

// PruneReadNotifications deletes the read notifications created more than
// notificationRetention before now, and the replaced-reminder tombstones
// older than replacedRetention, pruneBatch rows per transaction, and returns
// how many notifications it deleted. The daily cleanup job calls it. The
// timestamps are CURRENT_TIMESTAMP text, so the cutoffs are written the same
// way.
func (s *Store) PruneReadNotifications(ctx context.Context, now time.Time) (int64, error) {
	n, err := s.pruneInBatches(ctx, pruneReadNotificationsSQL, now.UTC().Add(-notificationRetention).Format(time.DateTime))
	if err != nil {
		return n, err
	}
	_, err = s.pruneInBatches(ctx, pruneReplacedSQL, now.UTC().Add(-replacedRetention).Format(time.DateTime))
	return n, err
}

// pruneInBatches runs the one-batch delete query, each in its own write
// transaction, until a batch deletes fewer than pruneBatch rows, and returns
// the total deleted.
func (s *Store) pruneInBatches(ctx context.Context, query, cutoff string) (int64, error) {
	var total int64
	for {
		tx, err := s.beginWriteTx(ctx)
		if err != nil {
			return total, err
		}
		res, err := tx.ExecContext(ctx, query, cutoff, pruneBatch)
		if err != nil {
			tx.Rollback()
			return total, classify(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			tx.Rollback()
			return total, err
		}
		if err := tx.Commit(); err != nil {
			return total, err
		}
		total += n
		if n < pruneBatch {
			return total, nil
		}
	}
}

// notificationSelect reads the columns scanNotification expects. href is the
// reader's link expression (notificationAccess), so a row never links to a
// page its reader cannot open.
func notificationSelect(href string) string {
	return `SELECT id,user_id,event,kind,request_id,title,body,` + href + `,read_at,created_at,superseded_at,href FROM notifications`
}

// notificationLive is what "unread" means everywhere: not read, and not
// retired. The bell, the Unread tab and its count all use it.
const notificationLive = `read_at IS NULL AND superseded_at IS NULL`

// defaultNotificationLimit is the cap applied when a filter names no number.
const defaultNotificationLimit = 100

// NotificationPage is a capped list of notifications that says what it left
// out. It has the same Total/Truncated shape as RequestPage.
type NotificationPage struct {
	Notifications []Notification
	// Total rows matching the same filter, ignoring Limit. For each scope this
	// is exactly the matching NotificationCounts field, so the number on the
	// filter strip and the rows beneath it cannot disagree.
	Total int
	// Limit and Offset as they were applied.
	Limit  int
	Offset int
	// Truncated reports that older rows matching the filter follow this page.
	Truncated bool
}

// notificationScopeWhere turns a filter scope into SQL. The rows query and the
// count share it, so they always select the same set.
func notificationScopeWhere(scope string) string {
	switch scope {
	case "unread":
		return ` AND ` + notificationLive
	case "mentions":
		return ` AND kind='mention'`
	case "reminders":
		return ` AND kind='reminder'`
	}
	return ""
}

// ListNotificationsPage returns up to f.Limit notifications for the filter
// (defaultNotificationLimit when unset), newest first, starting f.Offset rows
// in, plus the total that match, so the screen can say when the list is cut
// off. An offset at or past the end (a stale link after rows were read and
// pruned) shows the last page rather than an empty one (QUA-06).
func (s *Store) ListNotificationsPage(ctx context.Context, f NotificationFilter) (NotificationPage, error) {
	visible, visibleArgs, href, err := s.notificationAccess(ctx, f.UserID)
	if err != nil {
		return NotificationPage{}, err
	}
	where := ` WHERE user_id=?` + visible + notificationScopeWhere(f.Scope)
	args := append([]any{f.UserID}, visibleArgs...)

	var page NotificationPage
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications`+where, args...).Scan(&page.Total); err != nil {
		return NotificationPage{}, err
	}

	limit := f.Limit
	if limit <= 0 {
		limit = defaultNotificationLimit
	}
	page.Limit = limit
	page.Offset = PageOffset(f.Offset, page.Total, limit)

	// CURRENT_TIMESTAMP is second-resolution, so a burst written in one request
	// shares a timestamp; id is the tie-break that keeps the order stable.
	rows, err := s.db.QueryContext(ctx, notificationSelect(href)+where+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, append(args, limit, page.Offset)...)
	if err != nil {
		return NotificationPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return NotificationPage{}, err
		}
		page.Notifications = append(page.Notifications, n)
	}
	if err := rows.Err(); err != nil {
		return NotificationPage{}, err
	}
	page.Truncated = page.Offset+len(page.Notifications) < page.Total
	return page, nil
}

// ListNotifications returns the matching rows and nothing about what it left
// out. It is the shape the notify package's tests read the channel with, where
// the cap is never in play; a screen renders ListNotificationsPage instead, so
// it can say what it is not showing.
func (s *Store) ListNotifications(ctx context.Context, f NotificationFilter) ([]Notification, error) {
	page, err := s.ListNotificationsPage(ctx, f)
	if err != nil {
		return nil, err
	}
	return page.Notifications, nil
}

// Notification reads one row, scoped to its owner. Another user's id returns
// ErrNotFound rather than the row, so the caller cannot leak it by guessing.
func (s *Store) Notification(ctx context.Context, userID, id int64) (Notification, error) {
	visible, visibleArgs, href, err := s.notificationAccess(ctx, userID)
	if err != nil {
		return Notification{}, err
	}
	return scanNotification(s.db.QueryRowContext(ctx, notificationSelect(href)+` WHERE id=? AND user_id=?`+visible, append([]any{id, userID}, visibleArgs...)...))
}

// scanNotification reads one row selected by notificationSelect; sql.ErrNoRows
// becomes ErrNotFound.
func scanNotification(sc rowScanner) (Notification, error) {
	var n Notification
	err := sc.Scan(&n.ID, &n.UserID, &n.Event, &n.Kind, &n.RequestID, &n.Title, &n.Body, &n.Href, &n.ReadAt, &n.CreatedAt, &n.SupersededAt, &n.StoredHref)
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}

// NotificationCounts counts the user's visible notifications for each filter.
func (s *Store) NotificationCounts(ctx context.Context, userID int64) (NotificationCounts, error) {
	var c NotificationCounts
	visible, visibleArgs, _, err := s.notificationAccess(ctx, userID)
	if err != nil {
		return c, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN `+notificationLive+` THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN kind='mention' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN kind='reminder' THEN 1 ELSE 0 END),0)
		FROM notifications WHERE user_id=?`+visible, append([]any{userID}, visibleArgs...)...).
		Scan(&c.All, &c.Unread, &c.Mentions, &c.Reminders)
	return c, err
}

// UnreadNotificationCount counts the user's visible unread notifications (the
// number on the bell).
func (s *Store) UnreadNotificationCount(ctx context.Context, userID int64) (int, error) {
	var n int
	visible, visibleArgs, _, err := s.notificationAccess(ctx, userID)
	if err != nil {
		return 0, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id=? AND `+notificationLive+visible, append([]any{userID}, visibleArgs...)...).Scan(&n)
	return n, err
}

// MarkNotificationRead is scoped by user_id, so another user's row matches
// nothing and returns ErrNotFound rather than being marked by a guessed id.
func (s *Store) MarkNotificationRead(ctx context.Context, userID, id int64, now time.Time) error {
	visible, visibleArgs, _, err := s.notificationAccess(ctx, userID)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE notifications SET read_at=? WHERE id=? AND user_id=? AND read_at IS NULL`+visible,
		append([]any{now.UTC(), id, userID}, visibleArgs...)...)
	if err != nil {
		return classify(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		// Either it is not yours, it does not exist, or it was already read.
		// Distinguish the last case so a double click is not an error.
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE id=? AND user_id=?`+visible, append([]any{id, userID}, visibleArgs...)...).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}
	}
	return nil
}

// MarkAllNotificationsRead marks every visible unread notification of the user
// as read at now.
func (s *Store) MarkAllNotificationsRead(ctx context.Context, userID int64, now time.Time) error {
	visible, visibleArgs, _, err := s.notificationAccess(ctx, userID)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE notifications SET read_at=? WHERE user_id=? AND read_at IS NULL`+visible, append([]any{now.UTC(), userID}, visibleArgs...)...)
	return classify(err)
}

// notificationAccess is the WHERE fragment, with its arguments, that hides
// a notification about a request its owner may no longer see, and the
// expression for the link each row shows its owner. A notification
// was addressed to the person when the event happened; a reassignment, a role
// change or a deactivation since then must not leave them reading about a
// request whose page now answers 404. Notifications that name no request are
// visible to their owner, except a vendor's bank change, which is shown only
// while the owner may still see bank details (vendor_bank:view), and links
// to the vendor only while they may open its page (vendor:view); otherwise it
// has no link (d-L03). Both are read now, not when it was written, so a role
// change takes effect at once, on old rows too.
//
// The owner's current permissions are read once here and the row rule is the
// same requestScopeSQL every list uses, so the inbox can never disagree with
// the request screens about who may see what. An inactive owner holds no
// permissions at all, so they see only their request-less notifications.
func (s *Store) notificationAccess(ctx context.Context, userID int64) (where string, args []any, href string, err error) {
	ps, err := effectivePermissionsQ(ctx, s.db, userID)
	if err != nil {
		return "", nil, "", err
	}
	href = "href"
	if !ps.Can("vendor", "view") {
		href = `CASE WHEN event='` + vendorBankChangedEvent + `' THEN '' ELSE href END`
	}
	if !ps.Can("vendor_bank", "view") {
		where = ` AND event<>'` + vendorBankChangedEvent + `'`
	}
	if !ps.Can("request", "view") {
		return where + ` AND request_id IS NULL`, nil, href, nil
	}
	scopeSQL, args := requestScopeSQL("nr", ps.Scope("request"), userID)
	return where + ` AND (request_id IS NULL OR EXISTS (SELECT 1 FROM payment_requests nr WHERE nr.id=notifications.request_id AND ` + scopeSQL + `))`, args, href, nil
}

// VerbalNoticeHolders are the people told requestID "can be paid on a
// verbal approval" (request_verbal_approval) whose notice is still open (not
// resolved by ResolveVerbalNotices) and who hold payment:pay_verbal: those
// who were told they may pay it now. They are told when that verbal approval
// no longer stands (a-L06). The approver, also told, cannot pay it and is
// left out; their notice is resolved with the others.
func (s *Store) VerbalNoticeHolders(ctx context.Context, requestID int64) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT u.id,u.email,u.name,u.password_hash,u.role,u.active,u.created_at,u.updated_at,u.default_approver_id,u.session_version
		FROM notifications n JOIN users u ON u.id=n.user_id
		WHERE n.request_id=? AND n.event='request_verbal_approval' AND n.resolved_at IS NULL AND u.active=1
		AND EXISTS (SELECT 1 FROM user_roles ur JOIN role_permissions rp ON rp.role_id=ur.role_id
			WHERE ur.user_id=u.id AND rp.resource='payment' AND rp.action='pay_verbal')
		ORDER BY u.name`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// HasOpenVerbalNotice reports whether anyone holds an open "can be paid on a
// verbal approval" notice about requestID.
func (s *Store) HasOpenVerbalNotice(ctx context.Context, requestID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM notifications WHERE request_id=? AND event='request_verbal_approval' AND resolved_at IS NULL)`, requestID).Scan(&n)
	return n == 1, err
}

// ResolveVerbalNotices marks every open "can be paid on a verbal approval"
// notice about requestID resolved, and read: the verbal approval it
// announced no longer stands, and its follow-up has been sent. It is the one
// place those notices are resolved (RetireNotices may already have marked
// them superseded, never resolved, so the follow-up still goes); it stamps
// superseded_at as well, so the centre shows them as "No longer needs you"
// like every other retired notice, and for good (retired_for_reader 0).
func (s *Store) ResolveVerbalNotices(ctx context.Context, requestID int64) error {
	tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE notifications SET resolved_at=CURRENT_TIMESTAMP, read_at=COALESCE(read_at, CURRENT_TIMESTAMP),
		superseded_at=COALESCE(superseded_at, CURRENT_TIMESTAMP), retired_for_reader=0
		WHERE request_id=? AND event='request_verbal_approval' AND resolved_at IS NULL`, requestID); err != nil {
		return classify(err)
	}
	return tx.Commit()
}

// ListVerbalLapseCandidates lists the requests whose "can be paid on a
// verbal approval" notice is still open while they are pending and urgent:
// the ones switching urgency off may have stopped (d-L06). At most limit.
func (s *Store) ListVerbalLapseCandidates(ctx context.Context, limit int) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id FROM payment_requests r WHERE r.status='pending' AND r.urgent=1
		AND EXISTS (SELECT 1 FROM notifications n WHERE n.request_id=r.id AND n.event='request_verbal_approval' AND n.resolved_at IS NULL)
		ORDER BY r.id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// vendorBankChangedEvent is notify.EventVendorBankChanged, the one notice
// about a vendor rather than a request.
const vendorBankChangedEvent = "vendor_bank_changed"
