package notify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r4notifStaleAssigned is an assigned reservation, taken three days before
// now, held by the cast's payer and assigned by its Accounts Manager.
func r4notifStaleAssigned(t *testing.T, st *store.Store, c accountsReviewCast, number string, now time.Time) int64 {
	t.Helper()
	taken := now.AddDate(0, 0, -3)
	id := insertRequest(t, st, number, "processing", c.requester, c.manager, now.AddDate(0, 0, -6), &taken)
	_, err := st.DB().Exec(`UPDATE payment_requests SET processing_by=?, assigned_by=? WHERE id=?`, c.payer, c.am, id)
	must(t, err)
	return id
}

func r4notifCount(t *testing.T, st *store.Store, uid, reqID int64, event string) int {
	t.Helper()
	var n int
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND request_id=? AND event=?`, uid, reqID, event).Scan(&n))
	return n
}

// JOB-04 (R4-13): while Accounts holds an assigned reservation, the
// Accounts Managers are not copied on its stale-reservation reminder. Since
// R5-5 (JOB-03) a reservation on hold is not reminded at all, so the
// accountant holding it is not reminded either.
func TestR4NotifHeldAssignedReservationDoesNotCopyAMs(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	id := r4notifStaleAssigned(t, st, c, "PR-2026-000451", now)
	_, err := st.DB().Exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Waiting for the bank letter' WHERE id=?`, id)
	must(t, err)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventReminderStaleReservation, EmailEnabled: true, IncludeAccounts: true,
		SubjectTemplate: "Still reserved: {{number}}", BodyTemplate: "b"})
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)

	if n := r4notifCount(t, st, c.am, id, EventReminderStaleReservation); n != 0 {
		t.Fatalf("the Accounts Manager got %d reminders about a held request, want 0", n)
	}
	if n := r4notifCount(t, st, c.payer, id, EventReminderStaleReservation); n != 0 {
		t.Fatalf("the accountant holding it got %d reminders, want 0 (R5-5)", n)
	}
	if msgs := mailer.messages(); len(msgs) != 0 {
		t.Fatalf("emails = %+v, want none while on hold (R5-5)", msgs)
	}
}

// Positive control for JOB-04: once the hold is lifted, the Accounts Managers
// are copied again.
func TestR4NotifUnheldAssignedReservationCopiesAMs(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	id := r4notifStaleAssigned(t, st, c, "PR-2026-000452", now)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventReminderStaleReservation, IncludeAccounts: true,
		SubjectTemplate: "Still reserved: {{number}}", BodyTemplate: "b"})
	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))
	if r4notifCount(t, st, c.am, id, EventReminderStaleReservation) != 1 || r4notifCount(t, st, c.payer, id, EventReminderStaleReservation) != 1 {
		t.Fatal("an unheld assigned reservation did not remind both the holder and the Accounts Manager")
	}
}

// JOB-02 (R4-6): a new reminder to the same person about the same request
// replaces their unread earlier one, so the bell does not grow by one a day.
func TestR4NotifReminderReplacesUnreadEarlierOne(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "r4n-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "r4n-mgr@test", "Manav", "admin")
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	id := insertRequest(t, st, "PR-2026-000453", "pending", requester, manager, now.AddDate(0, 0, -5), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	svc := NewService(st, &fakeMailer{})
	for day := range 3 {
		must(t, svc.RunReminders(ctx, now.AddDate(0, 0, day)))
	}
	if n := r4notifCount(t, st, manager, id, EventReminderPending); n != 1 {
		t.Fatalf("after three daily passes the approver has %d reminder rows for one request, want 1", n)
	}
	if n, err := st.UnreadNotificationCount(ctx, manager); err != nil || n != 1 {
		t.Fatalf("bell = %d (%v), want 1", n, err)
	}
	// Three reminders still went out: the history records each.
	if n := len(remindEntries(t, st, id)); n != 3 {
		t.Fatalf("remind history rows = %d, want 3", n)
	}
}

// Positive control: a reminder the person has already read stays in their
// list, and the next one arrives as a new unread row.
func TestR4NotifReminderKeepsReadEarlierOne(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "r4n-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "r4n-mgr@test", "Manav", "admin")
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	id := insertRequest(t, st, "PR-2026-000454", "pending", requester, manager, now.AddDate(0, 0, -5), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	svc := NewService(st, &fakeMailer{})
	must(t, svc.RunReminders(ctx, now))
	must(t, st.MarkAllNotificationsRead(ctx, manager, now))
	must(t, svc.RunReminders(ctx, now.AddDate(0, 0, 1)))
	if n := r4notifCount(t, st, manager, id, EventReminderPending); n != 2 {
		t.Fatalf("rows = %d, want the read one kept and a new one", n)
	}
	if n, _ := st.UnreadNotificationCount(ctx, manager); n != 1 {
		t.Fatalf("bell = %d, want 1", n)
	}
}

// r4notifApproverQueue is one approver with n pending requests, all five days
// old, and the pending reminder emailed to them.
func r4notifApproverQueue(t *testing.T, st *store.Store, n int, now time.Time) (manager int64, ids []int64) {
	t.Helper()
	actor := testActor(t, st)
	requester := mustUser(t, st, "r4n-req@test", "Rhea", "data_entry")
	manager = mustUser(t, st, "r4n-mgr@test", "Manav", "admin")
	for i := range n {
		ids = append(ids, insertRequest(t, st, fmt.Sprintf("PR-2026-00046%d", i), "pending", requester, manager, now.AddDate(0, 0, -5), nil))
	}
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}} is still waiting on you", BodyTemplate: "{{number}} pending. {{link}}"})
	return manager, ids
}

// JOB-02 (R4-6): each recipient gets one email per pass listing their
// requests, not one email per request.
func TestR4NotifReminderEmailIsOneDigestPerRecipient(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().UTC()
	_, ids := r4notifApproverQueue(t, st, 3, now)
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)
	msgs := mailer.messages()
	if len(msgs) != 1 {
		t.Fatalf("emails = %d, want one digest", len(msgs))
	}
	m := msgs[0]
	if strings.Join(m.To, ",") != "r4n-mgr@test" || len(m.Cc) != 0 {
		t.Fatalf("digest To = %v Cc = %v, want the approver", m.To, m.Cc)
	}
	contains(t, m.Subject, "3 requests")
	for i, id := range ids {
		contains(t, m.Body, fmt.Sprintf("PR-2026-00046%d is still waiting on you", i))
		contains(t, m.Body, fmt.Sprintf("/requests/%d", id))
	}
	// The history of every request says its reminder was emailed.
	for _, id := range ids {
		if s := remindSummary(t, st, id); !strings.Contains(s, "Manav") {
			t.Fatalf("history %q does not name the approver", s)
		}
	}
}

// Positive control: one request for a recipient keeps its own email, worded by
// the rule's template.
func TestR4NotifSingleReminderKeepsItsOwnEmail(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().UTC()
	r4notifApproverQueue(t, st, 1, now)
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)
	msgs := mailer.messages()
	if len(msgs) != 1 || msgs[0].Subject != "Reminder: PR-2026-000460 is still waiting on you" {
		t.Fatalf("emails = %+v, want the rule's own email", msgs)
	}
}

// A digest is dropped unsent once every request on it has left the state it
// reminded about (R3-17), and sent while any is still waiting.
func TestR4NotifStaleDigestIsDropped(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().UTC()
	_, ids := r4notifApproverQueue(t, st, 2, now)
	must(t, NewService(st, &fakeMailer{err: errors.New("down")}).RunReminders(ctx, now))
	for _, id := range ids {
		_, err := st.DB().Exec(`UPDATE payment_requests SET status='approved', approved_amount=amount, approved_by=manager_id, approved_at=CURRENT_TIMESTAMP WHERE id=?`, id)
		must(t, err)
	}
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, now.Add(time.Minute)))
	if n := len(up.messages()); n != 0 {
		t.Fatalf("a digest about decided requests was sent (%d emails)", n)
	}
	statuses, reasons := r3mailqOutbox(t, st, mailEventReminderDigest)
	if len(statuses) != 1 || statuses[0] != "dropped" || !strings.Contains(reasons[0], "none of the 2 requests in this reminder digest") {
		t.Fatalf("digest outbox = %v %q, want one dropped row with a reason", statuses, reasons)
	}
}

// Positive control: a digest with one request still waiting is sent.
func TestR4NotifPartlyStaleDigestIsSent(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().UTC()
	_, ids := r4notifApproverQueue(t, st, 2, now)
	must(t, NewService(st, &fakeMailer{err: errors.New("down")}).RunReminders(ctx, now))
	_, err := st.DB().Exec(`UPDATE payment_requests SET status='approved', approved_amount=amount, approved_by=manager_id, approved_at=CURRENT_TIMESTAMP WHERE id=?`, ids[0])
	must(t, err)
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, now.Add(time.Minute)))
	msgs := up.messages()
	if len(msgs) != 1 {
		t.Fatalf("digest with a request still waiting: %d sent, want 1", len(msgs))
	}
	// Only the line still waiting goes out.
	m := msgs[0]
	if strings.Contains(m.Body, "PR-2026-000460") || !strings.Contains(m.Body, "PR-2026-000461 is still waiting on you") ||
		m.Subject != "Reminder: 1 request is waiting" {
		t.Fatalf("partly stale digest sent as %q / %q, want only PR-2026-000461", m.Subject, m.Body)
	}
}

// R4-6: the history rows are flushed every reminderBatchSize claimed
// requests, so a crash part way through a pass loses at most the batch in
// hand. Here the job dies on the 121st claim. Since R5-5 the emails are
// queued once, at the end of the pass, so a pass that dies queues none.
func TestR4NotifReminderPassFlushesInBatches(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "r4n-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "r4n-mgr@test", "Manav", "admin")
	now := time.Now().UTC()
	for i := range 150 {
		insertRequest(t, st, fmt.Sprintf("PR-2026-%06d", 470000+i), "pending", requester, manager, now.AddDate(0, 0, -5), nil)
	}
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	claims := 0
	afterReminderClaim = func() {
		if claims++; claims == 121 {
			panic("crash")
		}
	}
	t.Cleanup(func() { afterReminderClaim = nil })
	func() {
		defer func() { _ = recover() }()
		_ = NewService(st, &fakeMailer{}).RunReminders(ctx, now)
	}()
	var audits, digests int
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='remind'`).Scan(&audits))
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE event=?`, mailEventReminderDigest).Scan(&digests))
	if audits != reminderBatchSize || digests != 0 {
		t.Fatalf("after a crash on claim 121: history rows %d, digests %d; want %d and 0", audits, digests, reminderBatchSize)
	}
}

// Positive control: a whole pass of 150 records every request, and the
// approver gets one digest for the whole pass (R5-5).
func TestR4NotifReminderPassRecordsEveryBatch(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "r4n-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "r4n-mgr@test", "Manav", "admin")
	now := time.Now().UTC()
	for i := range 150 {
		insertRequest(t, st, fmt.Sprintf("PR-2026-%06d", 470000+i), "pending", requester, manager, now.AddDate(0, 0, -5), nil)
	}
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))
	var audits, digests int
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='remind'`).Scan(&audits))
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE event=?`, mailEventReminderDigest).Scan(&digests))
	if audits != 150 || digests != 1 {
		t.Fatalf("history rows %d, digests %d; want 150 and 1", audits, digests)
	}
}

// A recipient on two requests' emails gets the digest, while a recipient on
// only one of them keeps that request's own email: nobody gets two emails.
func TestR4NotifDigestSplitsSharedRecipients(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	r4notifStaleAssigned(t, st, c, "PR-2026-000471", now)
	b := r4notifStaleAssigned(t, st, c, "PR-2026-000472", now)
	// b is held by a second accountant, so only the Accounts Manager is on
	// both emails.
	_, err := st.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, c.bystander, b)
	must(t, err)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventReminderStaleReservation, EmailEnabled: true, IncludeAccounts: true,
		SubjectTemplate: "Still reserved: {{number}}", BodyTemplate: "b"})
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)
	got := map[string][]string{}
	for _, m := range mailer.messages() {
		for _, to := range slices.Concat(m.To, m.Cc) {
			got[to] = append(got[to], m.Subject)
		}
	}
	if len(got["priya@test"]) != 1 || !strings.Contains(got["priya@test"][0], "2 requests") {
		t.Fatalf("Accounts Manager got %q, want one digest of 2", got["priya@test"])
	}
	if strings.Join(got["lakshmi@test"], "|") != "Still reserved: PR-2026-000471" || strings.Join(got["anil@test"], "|") != "Still reserved: PR-2026-000472" {
		t.Fatalf("holders got %q and %q, want their own request's email", got["lakshmi@test"], got["anil@test"])
	}
}
