package notify

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// failingFor is a mailer that refuses any message addressed to one of bad
// and records the rest.
type failingFor struct {
	fakeMailer
	bad []string
}

// SetUp is true: this fake stands in for a mail server that is set up.
func (*failingFor) SetUp(store.MailSettings) bool { return true }

func (f *failingFor) Send(ctx context.Context, m Message) error {
	for _, to := range slices.Concat(m.To, m.Cc) {
		if slices.Contains(f.bad, to) {
			return errors.New("SMTP recipient refused")
		}
	}
	return f.fakeMailer.Send(ctx, m)
}

// deliver runs the mail worker's pass once, as the server's background worker
// would, so a test can look at what reached the mailer. Email is queued on
// the real clock whatever time the reminder job was told it is, so the pass
// runs on the real clock too.
func deliver(t *testing.T, svc *Service) {
	t.Helper()
	_ = svc.DeliverQueuedMail(context.Background(), time.Now().UTC())
}

func reminderRows(t *testing.T, st *store.Store, userID int64, event string) int {
	t.Helper()
	return inAppCount(t, st, userID, event)
}

// JOB-01: one approver's refused address must not stop every other reminder,
// and an in-app reminder already written is recorded once, not re-sent each
// hourly run.
func TestR1MailOneFailedReminderEmailDoesNotBlockTheOthers(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j1-req@test", "Rhea", "data_entry")
	badMgr := mustUser(t, st, "j1-bad@test", "Bad Address", "admin")
	goodMgr := mustUser(t, st, "j1-good@test", "Good Address", "admin")
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	first := insertRequest(t, st, "PR-2026-001001", "pending", requester, badMgr, now.AddDate(0, 0, -5), nil)
	second := insertRequest(t, st, "PR-2026-001002", "pending", requester, goodMgr, now.AddDate(0, 0, -4), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})

	mailer := &failingFor{bad: []string{"j1-bad@test"}}
	svc := NewService(st, mailer)
	_ = svc.RunReminders(ctx, now)
	deliver(t, svc)
	_ = svc.RunReminders(ctx, now.Add(time.Hour))
	deliver(t, svc)

	if n := reminderRows(t, st, goodMgr, EventReminderPending); n != 1 {
		t.Fatalf("the other approver's in-app reminders = %d, want 1", n)
	}
	if n := reminderRows(t, st, badMgr, EventReminderPending); n != 1 {
		t.Fatalf("in-app reminders for the approver whose email failed = %d after two hourly runs, want 1", n)
	}
	msgs := mailer.messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0].Subject, "PR-2026-001002") {
		t.Fatalf("delivered emails = %+v, want the other approver's reminder", msgs)
	}
	for _, id := range []int64{first, second} {
		if !reminderLastSent(t, st, id).Valid {
			t.Fatalf("request %d not stamped as reminded", id)
		}
	}
}

func deactivate(t *testing.T, st *store.Store, ids ...int64) {
	t.Helper()
	for _, id := range ids {
		if _, err := st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
	}
}

// JOB-03 / R1-3: a pending reminder whose approver was deactivated goes to the
// other active approvers; it is not recorded as sent to nobody.
func TestR1MailReminderForADeactivatedApproverGoesToTheOtherApprovers(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st) // an admin, so an approver
	requester := mustUser(t, st, "j3-req@test", "Rhea", "data_entry")
	gone := mustUser(t, st, "j3-gone@test", "Gone Approver", "admin")
	other := mustUser(t, st, "j3-other@test", "Other Approver", "admin")
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	reqID := insertRequest(t, st, "PR-2026-001003", "pending", requester, gone, now.AddDate(0, 0, -4), nil)
	deactivate(t, st, gone)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})

	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)

	if reminderRows(t, st, other, EventReminderPending) != 1 || reminderRows(t, st, actor.ID, EventReminderPending) != 1 {
		t.Fatal("the other active approvers were not reminded in the deactivated approver's place")
	}
	if reminderRows(t, st, gone, EventReminderPending) != 0 || reminderRows(t, st, requester, EventReminderPending) != 0 {
		t.Fatal("the deactivated approver or the requester got the stand-in reminder")
	}
	msgs := mailer.messages()
	if len(msgs) != 1 || !slices.Contains(msgs[0].To, "j3-other@test") || slices.Contains(msgs[0].To, "j3-gone@test") {
		t.Fatalf("reminder email = %+v, want it addressed to the other approvers", msgs)
	}
	contains(t, remindSummary(t, st, reqID), "Other Approver")
}

// Positive control for R1-3: with the approver active, nobody stands in.
func TestR1MailReminderForAnActiveApproverGoesToThemAlone(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j3c-req@test", "Rhea", "data_entry")
	mgr := mustUser(t, st, "j3c-mgr@test", "Manav", "admin")
	other := mustUser(t, st, "j3c-other@test", "Other Approver", "admin")
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	insertRequest(t, st, "PR-2026-001004", "pending", requester, mgr, now.AddDate(0, 0, -4), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))
	if reminderRows(t, st, mgr, EventReminderPending) != 1 || reminderRows(t, st, other, EventReminderPending) != 0 {
		t.Fatal("an active approver's reminder reached someone else")
	}
}

// R1-3: when nobody at all may receive the reminder it is recorded as not
// delivered, never as sent.
func TestR1MailReminderNobodyCanReceiveIsRecordedUndelivered(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j3u-req@test", "Rhea", "data_entry")
	gone := mustUser(t, st, "j3u-gone@test", "Gone Approver", "admin")
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	reqID := insertRequest(t, st, "PR-2026-001005", "pending", requester, gone, now.AddDate(0, 0, -4), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	deactivate(t, st, gone, actor.ID)

	svc := NewService(st, &fakeMailer{})
	must(t, svc.RunReminders(ctx, now))
	if n := remindRowCount(t, st, reqID); n != 0 {
		t.Fatalf("a reminder nobody received was recorded as sent (%d rows)", n)
	}
	entries, err := st.Audit(ctx, "payment_request", reqID, 100)
	must(t, err)
	var undelivered int
	for _, e := range entries {
		if e.Action == "remind_undelivered" {
			undelivered++
			contains(t, e.Summary, "not delivered")
		}
	}
	if undelivered != 1 {
		t.Fatalf("undelivered rows = %d, want 1", undelivered)
	}
	// The cadence still applies, so the trail does not gain a row every hour.
	must(t, svc.RunReminders(ctx, now.Add(time.Hour)))
	entries, _ = st.Audit(ctx, "payment_request", reqID, 100)
	if n := len(entries); n != 1 {
		t.Fatalf("audit rows after a second hourly run = %d, want 1", n)
	}
}

// R1-3 for the stale-reservation reminder: a deactivated holder's reminder goes
// to the other active accountants.
func TestR1MailStaleReminderForADeactivatedHolderGoesToTheOtherAccountants(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j3s-req@test", "Rhea", "data_entry")
	mgr := mustUser(t, st, "j3s-mgr@test", "Manav", "admin")
	holder := mustUser(t, st, "j3s-holder@test", "Gone Holder", "data_entry")
	colleague := mustUser(t, st, "j3s-col@test", "Colleague", "data_entry")
	grantAccounts(t, st, holder, colleague)
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	taken := now.AddDate(0, 0, -3)
	reqID := insertRequest(t, st, "PR-2026-001006", "processing", requester, mgr, now.AddDate(0, 0, -6), &taken)
	_, err := st.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, holder, reqID)
	must(t, err)
	deactivate(t, st, holder)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderStaleReservation, IncludeAccounts: true,
		SubjectTemplate: "Still reserved: {{number}}", BodyTemplate: "b"})

	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))
	if reminderRows(t, st, colleague, EventReminderStaleReservation) != 1 {
		t.Fatal("the other accountants were not reminded in the deactivated holder's place")
	}
	contains(t, remindSummary(t, st, reqID), "Colleague")
}

// JOB-04: a hold pauses the payment, but the approver must still be reminded to
// record the verbal approval Accounts paid on.
func TestR1MailHoldDoesNotSilenceTheVerbalRecordReminder(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j4-req@test", "Rhea", "data_entry")
	mgr := mustUser(t, st, "j4-mgr@test", "Manav", "admin")
	acct := mustUser(t, st, "j4-acct@test", "Anil", "data_entry")
	grantAccounts(t, st, acct)
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	taken := now.AddDate(0, 0, -5)
	reqID := insertRequest(t, st, "PR-2026-001007", "approved", requester, mgr, now.AddDate(0, 0, -9), nil)
	// Paid in part on a verbal approval, then put on hold: an instalment sends
	// the request back to approved, and the approval is still unrecorded.
	_, err := st.DB().Exec(`UPDATE payment_requests SET urgent=1, paid_on_verbal=1, verbal_checked_by=?, on_hold=1,
		approved_amount=amount, approved_by=manager_id, approved_at=? WHERE id=?`, acct, taken.UTC(), reqID)
	must(t, err)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderApprovalToRecord, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})

	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))
	if reminderRows(t, st, mgr, EventReminderApprovalToRecord) != 1 {
		t.Fatal("a hold silenced the reminder to record the verbal approval")
	}
}

// Positive control for JOB-04: a pending request on hold is still not chased.
func TestR1MailHoldStillPausesThePendingApprovalReminder(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j4c-req@test", "Rhea", "data_entry")
	mgr := mustUser(t, st, "j4c-mgr@test", "Manav", "admin")
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	reqID := insertRequest(t, st, "PR-2026-001008", "pending", requester, mgr, now.AddDate(0, 0, -5), nil)
	_, err := st.DB().Exec(`UPDATE payment_requests SET on_hold=1 WHERE id=?`, reqID)
	must(t, err)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))
	if reminderRows(t, st, mgr, EventReminderPending) != 0 {
		t.Fatal("a pending request on hold was chased")
	}
}

// JOB-05 / R1-1: a request waiting in Accounts review is reminded, on the
// approval-reminder schedule, to the active Accounts Managers.
func TestR1MailAccountsReviewIsRemindedToTheAccountsManagers(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	approvedAt := now.AddDate(0, 0, -4)
	reqID := insertRequest(t, st, "PR-2026-001009", "accounts_review", c.requester, c.manager, now.AddDate(0, 0, -6), nil)
	fresh := insertRequest(t, st, "PR-2026-001010", "accounts_review", c.requester, c.manager, now.AddDate(0, 0, -6), nil)
	_, err := st.DB().Exec(`UPDATE payment_requests SET approved_amount=amount, approved_by=manager_id, approved_at=? WHERE id=?`, approvedAt.UTC(), reqID)
	must(t, err)
	_, err = st.DB().Exec(`UPDATE payment_requests SET approved_amount=amount, approved_by=manager_id, approved_at=? WHERE id=?`, now.Add(-time.Hour).UTC(), fresh)
	must(t, err)

	svc := NewService(st, &fakeMailer{})
	must(t, svc.RunReminders(ctx, now))
	count := func(uid, id int64) int {
		var n int
		must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND request_id=? AND event='reminder_accounts_review'`, uid, id).Scan(&n))
		return n
	}
	if count(c.am, reqID) != 1 {
		t.Fatal("the Accounts Manager was not reminded about a request waiting in Accounts review")
	}
	if count(c.am, fresh) != 0 {
		t.Fatal("a request that entered Accounts review an hour ago was reminded before the wait")
	}
	for _, uid := range []int64{c.payer, c.bystander, c.manager, c.requester} {
		if count(uid, reqID) != 0 {
			t.Fatalf("user %d got the Accounts review reminder", uid)
		}
	}
	contains(t, remindSummary(t, st, reqID), "Priya Nair")
	// The repeat cadence holds: the same day, nothing more; a day later, again.
	must(t, svc.RunReminders(ctx, now.Add(time.Hour)))
	if count(c.am, reqID) != 1 {
		t.Fatal("the Accounts review reminder repeated inside the cadence")
	}
	// Read, so the repeat adds a row rather than replacing an unread one (R4-6).
	must(t, st.MarkAllNotificationsRead(ctx, c.am, now))
	must(t, svc.RunReminders(ctx, now.AddDate(0, 0, 1)))
	if count(c.am, reqID) != 2 {
		t.Fatal("the Accounts review reminder did not repeat after the cadence")
	}
}

// accountsReviewRequest is a request that entered Accounts review four days
// before now, so its reminder is due.
func accountsReviewRequest(t *testing.T, st *store.Store, c accountsReviewCast, number string, now time.Time) int64 {
	t.Helper()
	id := insertRequest(t, st, number, "accounts_review", c.requester, c.manager, now.AddDate(0, 0, -6), nil)
	_, err := st.DB().Exec(`UPDATE payment_requests SET approved_amount=amount, approved_by=manager_id, approved_at=? WHERE id=?`, now.AddDate(0, 0, -4).UTC(), id)
	must(t, err)
	return id
}

// Control for R1-1: a request in Accounts review that is on hold is paused, so
// it is not reminded.
func TestR1MailAccountsReviewOnHoldIsNotReminded(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	id := accountsReviewRequest(t, st, c, "PR-2026-001011", now)
	_, err := st.DB().Exec(`UPDATE payment_requests SET on_hold=1 WHERE id=?`, id)
	must(t, err)
	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))
	if n := reminderRows(t, st, c.am, EventReminderAccountsReview); n != 0 {
		t.Fatalf("Accounts review reminders for a request on hold = %d, want 0", n)
	}
	if reminderLastSent(t, st, id).Valid {
		t.Fatal("a request on hold was stamped as reminded")
	}
}

// Control for R1-1 with R1-3: with every Accounts Manager deactivated, the
// Accounts review reminder is recorded as not delivered.
func TestR1MailAccountsReviewWithNoActiveManagerIsUndelivered(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	id := accountsReviewRequest(t, st, c, "PR-2026-001012", now)
	deactivate(t, st, c.am, c.actor.ID) // the admin holds accounts_review:approve too
	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))
	if n := remindRowCount(t, st, id); n != 0 {
		t.Fatalf("remind rows = %d, want 0", n)
	}
	entries, err := st.Audit(ctx, "payment_request", id, 100)
	must(t, err)
	if len(entries) != 1 || entries[0].Action != "remind_undelivered" {
		t.Fatalf("history = %+v, want one remind_undelivered row", entries)
	}
	contains(t, entries[0].Summary, "Accounts-review reminder not delivered")
}

// When nobody may receive the reminder in-app but the rule still emails its
// own addresses, the history says it was not delivered in-app and that the
// email went out; it must not say nobody received it.
func TestR1MailReminderEmailedButNotInAppIsWordedSo(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "j5-req@test", "Rhea", "data_entry")
	gone := mustUser(t, st, "j5-gone@test", "Gone Approver", "admin")
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	reqID := insertRequest(t, st, "PR-2026-001013", "pending", requester, gone, now.AddDate(0, 0, -4), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		ToRecipients: "boss@test", SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	deactivate(t, st, gone, actor.ID)

	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)
	if msgs := mailer.messages(); len(msgs) != 1 || msgs[0].To[0] != "boss@test" {
		t.Fatalf("emails = %+v, want the rule's own address", msgs)
	}
	entries, err := st.Audit(ctx, "payment_request", reqID, 100)
	must(t, err)
	if len(entries) != 1 {
		t.Fatalf("history rows = %d, want 1", len(entries))
	}
	contains(t, entries[0].Summary, "not delivered in-app")
	contains(t, entries[0].Summary, "emailed")
	if strings.Contains(entries[0].Summary, "nobody active may receive it") {
		t.Fatalf("history %q says nobody received a reminder that was emailed", entries[0].Summary)
	}
}
