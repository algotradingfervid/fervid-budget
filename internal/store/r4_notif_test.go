package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// r4notifRequests inserts n pending requests raised by requesterID and
// returns their ids.
func r4notifRequests(t *testing.T, s *Store, requesterID int64, n int) []int64 {
	t.Helper()
	var ids []int64
	for i := range n {
		res, err := s.DB().Exec(`INSERT INTO payment_requests(number,status,treatment,type,amount,purpose,vendor_payee,requester_id,manager_id,submitted_at,urgent)
			VALUES(?,'pending','budget','vendor_invoice',500000,'Rent','Acme',?,?,CURRENT_TIMESTAMP,0)`,
			fmt.Sprintf("PR-2026-%06d", 450000+i), requesterID, requesterID)
		if err != nil {
			t.Fatal(err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

func r4notifRows(t *testing.T, s *Store, userID int64, where string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND `+where, append([]any{userID}, args...)...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// R4-6: a reminder replaces the same person's unread reminder of the same
// event about the same request. Another event, another request, another
// person, and a read row are all left alone, and a non-reminder event never
// replaces anything.
func TestR4NotifReminderReplacesOnlyItsOwnUnreadTwin(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	me := seedUser(t, s, "r4n-me@test", "Me", "admin")
	other := seedUser(t, s, "r4n-other@test", "Other", "admin")
	ids := r4notifRequests(t, s, me.ID, 2)
	add := func(uid int64, event string, req int64) int64 {
		t.Helper()
		id, err := s.AddNotification(ctx, Notification{UserID: uid, Event: event, RequestID: &req, Title: event, Href: "/requests"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	read := add(me.ID, "reminder_pending", ids[0])
	if err := s.MarkNotificationRead(ctx, me.ID, read, time.Now()); err != nil {
		t.Fatal(err)
	}
	add(me.ID, "reminder_pending", ids[0])           // unread twin, to be replaced
	add(me.ID, "reminder_stale_reservation", ids[0]) // another event
	add(me.ID, "reminder_pending", ids[1])           // another request
	add(other.ID, "reminder_pending", ids[0])        // another person
	add(me.ID, "request_approved", ids[0])           // not a reminder
	add(me.ID, "request_approved", ids[0])           // not a reminder: both kept
	newest := add(me.ID, "reminder_pending", ids[0]) // the new reminder

	if n := r4notifRows(t, s, me.ID, `event='reminder_pending' AND request_id=? AND read_at IS NULL`, ids[0]); n != 1 {
		t.Fatalf("unread reminder_pending rows for the request = %d, want 1", n)
	}
	if n := r4notifRows(t, s, me.ID, `id=?`, newest); n != 1 {
		t.Fatal("the new reminder was not kept")
	}
	if n := r4notifRows(t, s, me.ID, `id=?`, read); n != 1 {
		t.Fatal("a read reminder was deleted")
	}
	for _, c := range []struct {
		uid   int64
		where string
		arg   int64
		want  int
	}{
		{me.ID, `event='reminder_stale_reservation' AND request_id=?`, ids[0], 1},
		{me.ID, `event='reminder_pending' AND request_id=?`, ids[1], 1},
		{other.ID, `event='reminder_pending' AND request_id=?`, ids[0], 1},
		{me.ID, `event='request_approved' AND request_id=?`, ids[0], 2},
	} {
		if n := r4notifRows(t, s, c.uid, c.where, c.arg); n != c.want {
			t.Fatalf("%s (%d): %d rows, want %d", c.where, c.arg, n, c.want)
		}
	}
}

// R4-6: the daily cleanup deletes read notifications older than 180 days,
// and keeps unread ones however old, and recent read ones.
func TestR4NotifPruneDeletesOnlyOldReadRows(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	me := seedUser(t, s, "r4n-me@test", "Me", "admin")
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	seed := func(title string, age time.Duration, read bool) {
		t.Helper()
		created := now.Add(-age).Format(time.DateTime)
		var readAt any
		if read {
			readAt = created
		}
		if _, err := s.DB().Exec(`INSERT INTO notifications(user_id,event,kind,title,body,href,created_at,read_at) VALUES(?,?,?,?,?,?,?,?)`,
			me.ID, "request_approved", "activity", title, "", "/requests", created, readAt); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	seed("old read", 181*day, true)
	seed("old unread", 400*day, false)
	seed("recent read", 179*day, true)
	n, err := s.PruneReadNotifications(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("pruned %d, want 1", n)
	}
	for title, want := range map[string]int{"old read": 0, "old unread": 1, "recent read": 1} {
		if got := r4notifRows(t, s, me.ID, `title=?`, title); got != want {
			t.Fatalf("%q rows = %d, want %d", title, got, want)
		}
	}
}

// QUA-06: an offset past the end shows the last page; a page in range is
// unchanged.
func TestR4NotifPageOffsetIsClamped(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	me := seedUser(t, s, "r4n-me@test", "Me", "admin")
	if _, err := s.DB().Exec(`WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM k WHERE i<250)
		INSERT INTO notifications(user_id,event,kind,title,body,href) SELECT ?, 'request_approved', 'activity', 'n'||i, '', '/requests' FROM k`, me.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		offset, wantOffset, wantRows int
		truncated                    bool
	}{
		{0, 0, 100, true},
		{100, 100, 100, true},
		{200, 200, 50, false},
		{250, 200, 50, false},
		{9000, 200, 50, false},
		{-5, 0, 100, true},
	} {
		page, err := s.ListNotificationsPage(ctx, NotificationFilter{UserID: me.ID, Limit: 100, Offset: c.offset})
		if err != nil {
			t.Fatal(err)
		}
		if page.Offset != c.wantOffset || len(page.Notifications) != c.wantRows || page.Truncated != c.truncated || page.Total != 250 {
			t.Fatalf("offset %d: got offset %d, %d rows, truncated %v, total %d; want %d, %d, %v, 250",
				c.offset, page.Offset, len(page.Notifications), page.Truncated, page.Total, c.wantOffset, c.wantRows, c.truncated)
		}
	}
}

// R4-6: the bell count stays under 20 ms for a user with 1,000 unread
// notifications about requests they may see. The best of five runs is
// timed, so a busy machine does not fail it.
func TestR4NotifBellCountIsQuickAtAThousandUnread(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	me := seedUser(t, s, "r4n-me@test", "Me", "data_entry")
	ids := r4notifRequests(t, s, me.ID, 1000)
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if _, err := tx.Exec(`INSERT INTO notifications(user_id,event,kind,request_id,title,body,href) VALUES(?,?,?,?,?,?,?)`,
			me.ID, "request_approved", "activity", id, "t", "", "/requests"); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	best := time.Hour
	for range 5 {
		start := time.Now()
		n, err := s.UnreadNotificationCount(ctx, me.ID)
		if err != nil {
			t.Fatal(err)
		}
		if n != 1000 {
			t.Fatalf("bell = %d, want 1000", n)
		}
		best = min(best, time.Since(start))
	}
	t.Logf("bell count with 1,000 unread: %v", best)
	if best > 20*time.Millisecond {
		t.Fatalf("bell count took %v, want under 20ms", best)
	}
}

// r4notifRunTidy runs migration v45 on its own, as on a database that is
// being upgraded.
func r4notifRunTidy(t *testing.T, s *Store) {
	t.Helper()
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := upNotificationTidy(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func r4notifCancelBody(t *testing.T, s *Store) string {
	t.Helper()
	var body string
	if err := s.DB().QueryRow(`SELECT body_template FROM notification_settings WHERE event='request_cancellation_requested'`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

// USR-09: v45 rewords the cancellation-requested notice still holding the v7
// text, so the accountant copied on it reads that the approver decides.
func TestR4NotifV45RewordsTheCancellationNotice(t *testing.T) {
	s := newTestStore(t)
	old := v7CancellationRequestedTemplate["request_cancellation_requested"]
	if _, err := s.DB().Exec(`UPDATE notification_settings SET subject_template=?, body_template=? WHERE event='request_cancellation_requested'`, old.Subject, old.Body); err != nil {
		t.Fatal(err)
	}
	r4notifRunTidy(t, s)
	body := r4notifCancelBody(t, s)
	if strings.Contains(body, "until you accept") || !strings.Contains(body, "Its approver, {{approver}}, accepts or declines") {
		t.Fatalf("body after v45 = %q", body)
	}
}

// Positive control: an administrator's own wording is left as it is.
func TestR4NotifV45KeepsAnEditedCancellationNotice(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.DB().Exec(`UPDATE notification_settings SET body_template='Our own words. {{link}}' WHERE event='request_cancellation_requested'`); err != nil {
		t.Fatal(err)
	}
	r4notifRunTidy(t, s)
	if body := r4notifCancelBody(t, s); body != "Our own words. {{link}}" {
		t.Fatalf("an edited body was rewritten: %q", body)
	}
}

// R4-6: v45 leaves one unread reminder per person, request and event, the
// newest, and keeps read rows and other events.
func TestR4NotifV45CollapsesUnreadReminderTwins(t *testing.T) {
	s := newTestStore(t)
	me := seedUser(t, s, "r4n-me@test", "Me", "admin")
	ids := r4notifRequests(t, s, me.ID, 2)
	ins := func(event, kind string, req int64, read bool) {
		t.Helper()
		var readAt any
		if read {
			readAt = "2026-11-01 09:00:00"
		}
		if _, err := s.DB().Exec(`INSERT INTO notifications(user_id,event,kind,request_id,title,body,href,read_at) VALUES(?,?,?,?,?,?,?,?)`,
			me.ID, event, kind, req, event, "", "/requests", readAt); err != nil {
			t.Fatal(err)
		}
	}
	for range 5 {
		ins("reminder_pending", "reminder", ids[0], false)
	}
	ins("reminder_pending", "reminder", ids[0], true)
	ins("reminder_pending", "reminder", ids[1], false)
	ins("request_approved", "activity", ids[0], false)
	ins("request_approved", "activity", ids[0], false)
	var newest int64
	if err := s.DB().QueryRow(`SELECT MAX(id) FROM notifications WHERE event='reminder_pending' AND request_id=? AND read_at IS NULL`, ids[0]).Scan(&newest); err != nil {
		t.Fatal(err)
	}
	r4notifRunTidy(t, s)
	r4notifRunTidy(t, s) // safe to re-run
	for _, c := range []struct {
		where string
		args  []any
		want  int
	}{
		{`event='reminder_pending' AND request_id=? AND read_at IS NULL`, []any{ids[0]}, 1},
		{`id=?`, []any{newest}, 1},
		{`event='reminder_pending' AND request_id=? AND read_at IS NOT NULL`, []any{ids[0]}, 1},
		{`event='reminder_pending' AND request_id=?`, []any{ids[1]}, 1},
		{`event='request_approved'`, nil, 2},
	} {
		if n := r4notifRows(t, s, me.ID, c.where, c.args...); n != c.want {
			t.Fatalf("%s %v: %d rows, want %d", c.where, c.args, n, c.want)
		}
	}
}

// r4notifFailedDigest queues a reminder digest to addr listing requestIDs and
// marks it given up on, as the worker does after its last failed attempt.
func r4notifFailedDigest(t *testing.T, s *Store, addr, subject string, at time.Time, requestIDs ...int64) {
	t.Helper()
	var lines []string
	for _, id := range requestIDs {
		lines = append(lines, fmt.Sprintf(`{"id":%d,"event":"reminder_pending","state":"x","line":"- r"}`, id))
	}
	if err := s.EnqueueMail(context.Background(), OutboxMail{To: []string{addr}, Subject: subject, Body: "b",
		Event: MailEventReminderDigest, RequestState: "[" + strings.Join(lines, ",") + "]"}, at); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE mail_outbox SET status='failed', failed_at=?, last_error='SMTP connection failed' WHERE subject=?`, at.UTC(), subject); err != nil {
		t.Fatal(err)
	}
}

func r4notifDigestStatuses(t *testing.T, s *Store) string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT subject, status FROM mail_outbox WHERE event=? ORDER BY id`, MailEventReminderDigest)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var subject, status string
		if err := rows.Scan(&subject, &status); err != nil {
			t.Fatal(err)
		}
		out = append(out, subject+"="+status)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, ",")
}

// r4notifRetryAll seeds the digests, runs Retry all and returns the statuses.
func r4notifRetryAll(t *testing.T, seed func(s *Store, now time.Time)) (string, *Store) {
	t.Helper()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	seed(s, now)
	if err := s.RetryAllFailedMail(context.Background(), actor, now.Add(72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	return r4notifDigestStatuses(t, s), s
}

// R3-17 for digests: Retry all drops an older failed digest whose every
// request is on a newer one to the same address, so an outage of several
// days sends one digest, not one a day.
func TestR4NotifRetryAllQueuesOneDigestPerAddress(t *testing.T) {
	got, s := r4notifRetryAll(t, func(s *Store, now time.Time) {
		r4notifFailedDigest(t, s, "mgr@test", "day1", now, 1, 2)
		r4notifFailedDigest(t, s, "mgr@test", "day2", now.Add(24*time.Hour), 1, 2, 3)
	})
	if got != "day1=dropped,day2=queued" {
		t.Fatalf("digests after Retry all = %s, want the older dropped and the newest queued", got)
	}
	var reason string
	if err := s.DB().QueryRow(`SELECT last_error FROM mail_outbox WHERE subject='day1'`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reason, "one reminder digest per address") {
		t.Fatalf("dropped digest reason = %q", reason)
	}
}

// Positive control: digests to two different addresses are both re-queued.
func TestR4NotifRetryAllKeepsDigestsToDifferentAddresses(t *testing.T) {
	got, _ := r4notifRetryAll(t, func(s *Store, now time.Time) {
		r4notifFailedDigest(t, s, "mgr@test", "to-mgr", now, 1)
		r4notifFailedDigest(t, s, "acct@test", "to-acct", now, 1)
	})
	if got != "to-mgr=queued,to-acct=queued" {
		t.Fatalf("digests after Retry all = %s, want both queued", got)
	}
}

// Positive control: an older digest listing a request the newer one does not
// is kept, so that request is still reminded about.
func TestR4NotifRetryAllKeepsADigestWithOtherRequests(t *testing.T) {
	got, _ := r4notifRetryAll(t, func(s *Store, now time.Time) {
		r4notifFailedDigest(t, s, "mgr@test", "day1", now, 1, 2)
		r4notifFailedDigest(t, s, "mgr@test", "day2", now.Add(24*time.Hour), 2, 3)
	})
	if got != "day1=queued,day2=queued" {
		t.Fatalf("digests after Retry all = %s, want both queued", got)
	}
}

// r4notifPlan returns the query plan of query.
func r4notifPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.DB().Query(`EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plan, "\n")
}

// Retry all's digest check reads the (request_id, event) index rather than
// scanning the outbox once per failed digest.
func TestR4NotifRetryAllDigestCheckUsesIndex(t *testing.T) {
	s := newTestStore(t)
	plan := r4notifPlan(t, s, dropDigestCopiesSQL, time.Now(), "x", MailEventReminderDigest)
	t.Logf("plan:\n%s", plan)
	if strings.Contains(plan, "SCAN mail_outbox") || strings.Count(plan, "idx_mail_outbox_request_event") != 2 {
		t.Fatalf("digest copy check scans the outbox:\n%s", plan)
	}
}

// The cleanup's batch deletes read the partial indexes v45 adds, not the
// whole table.
func TestR4NotifPruneBatchesUseIndexes(t *testing.T) {
	s := newTestStore(t)
	for query, index := range map[string]string{
		pruneReadNotificationsSQL: "idx_notifications_read_created",
		pruneReplacedSQL:          "idx_notification_replaced_at",
	} {
		plan := r4notifPlan(t, s, query, "2026-01-01 00:00:00", pruneBatch)
		t.Logf("plan:\n%s", plan)
		if !strings.Contains(plan, index) || strings.Contains(plan, "SCAN notifications") || strings.Contains(plan, "SCAN notification_replaced") {
			t.Fatalf("prune batch does not read %s:\n%s", index, plan)
		}
	}
}

// R4-6: the cleanup deletes in batches of pruneBatch until none are left.
func TestR4NotifPruneDeletesEveryBatch(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	me := seedUser(t, s, "r4n-me@test", "Me", "admin")
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	old := now.Add(-200 * 24 * time.Hour).Format(time.DateTime)
	if _, err := s.DB().Exec(`WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM k WHERE i<2500)
		INSERT INTO notifications(user_id,event,kind,title,body,href,created_at,read_at)
		SELECT ?, 'request_approved', 'activity', 'n'||i, '', '/requests', ?, ? FROM k`, me.ID, old, old); err != nil {
		t.Fatal(err)
	}
	n, err := s.PruneReadNotifications(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2500 || r4notifRows(t, s, me.ID, `1`) != 0 {
		t.Fatalf("pruned %d, left %d; want 2500 and 0", n, r4notifRows(t, s, me.ID, `1`))
	}
}

// A replaced reminder leaves a tombstone for its owner only, and tombstones
// past replacedRetention are pruned.
func TestR4NotifReplacedReminderLeavesATombstone(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	me := seedUser(t, s, "r4n-me@test", "Me", "admin")
	other := seedUser(t, s, "r4n-other@test", "Other", "admin")
	ids := r4notifRequests(t, s, me.ID, 1)
	add := func() int64 {
		t.Helper()
		id, err := s.AddNotification(ctx, Notification{UserID: me.ID, Event: "reminder_pending", RequestID: &ids[0], Title: "r", Href: "/requests"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := add()
	second := add()
	for _, c := range []struct {
		user, id int64
		want     bool
	}{{me.ID, first, true}, {me.ID, second, false}, {other.ID, first, false}, {me.ID, 999999, false}} {
		got, err := s.NotificationReplaced(ctx, c.user, c.id)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Fatalf("NotificationReplaced(user %d, id %d) = %v, want %v", c.user, c.id, got, c.want)
		}
	}
	if _, err := s.PruneReadNotifications(ctx, time.Now().Add(31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.NotificationReplaced(ctx, me.ID, first); got {
		t.Fatal("a tombstone older than 30 days was kept")
	}
}
