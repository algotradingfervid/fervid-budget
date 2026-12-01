package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// notif5Outbox counts the queued emails per To address, and how many of them
// are digests.
func notif5Outbox(t *testing.T, st *store.Store) (perTo map[string]int, digests map[string]int) {
	t.Helper()
	perTo, digests = map[string]int{}, map[string]int{}
	rows, err := st.DB().Query(`SELECT to_list, event FROM mail_outbox`)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var to, event string
		must(t, rows.Scan(&to, &event))
		perTo[to]++
		if event == mailEventReminderDigest {
			digests[to]++
		}
	}
	must(t, rows.Err())
	return perTo, digests
}

// JOB-02 (R5-5): one digest per address per reminder pass, whatever the
// batch size. Manav waits on 250 requests (three batches), and Kiran on two
// that fall in different batches; Lina on one keeps that request's own email.
func TestNOTIF5ReminderPassSendsOneEmailPerAddress(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "n5-req@test", "Rhea", "data_entry")
	manav := mustUser(t, st, "n5-manav@test", "Manav", "admin")
	kiran := mustUser(t, st, "n5-kiran@test", "Kiran", "admin")
	lina := mustUser(t, st, "n5-lina@test", "Lina", "admin")
	now := time.Now().UTC()
	// The due list is in submitted order, so the seconds place each request
	// in its batch: Kiran's first is in batch 1, her second in batch 3.
	at := func(i int) time.Time { return now.AddDate(0, 0, -5).Add(time.Duration(i) * time.Second) }
	for i := range 250 {
		manager := manav
		switch i {
		case 10, 210:
			manager = kiran
		case 120:
			manager = lina
		}
		insertRequest(t, st, fmt.Sprintf("PR-2026-%06d", 500000+i), "pending", requester, manager, at(i), nil)
	}
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "{{number}} {{link}}"})
	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))

	perTo, digests := notif5Outbox(t, st)
	if perTo["n5-manav@test"] != 1 || digests["n5-manav@test"] != 1 {
		t.Fatalf("Manav got %d emails (%d digests) in one pass, want one digest", perTo["n5-manav@test"], digests["n5-manav@test"])
	}
	if perTo["n5-kiran@test"] != 1 || digests["n5-kiran@test"] != 1 {
		t.Fatalf("Kiran got %d emails (%d digests) in one pass, want one digest of her two requests", perTo["n5-kiran@test"], digests["n5-kiran@test"])
	}
	if perTo["n5-lina@test"] != 1 || digests["n5-lina@test"] != 0 {
		t.Fatalf("Lina got %d emails (%d digests), want her one request's own email", perTo["n5-lina@test"], digests["n5-lina@test"])
	}
	var subject string
	must(t, st.DB().QueryRow(`SELECT subject FROM mail_outbox WHERE to_list='n5-manav@test'`).Scan(&subject))
	if subject != "Reminder: 247 requests are waiting" {
		t.Fatalf("Manav's digest reads %q, want all 247 of his requests", subject)
	}
	must(t, st.DB().QueryRow(`SELECT subject FROM mail_outbox WHERE to_list='n5-kiran@test'`).Scan(&subject))
	if subject != "Reminder: 2 requests are waiting" {
		t.Fatalf("Kiran's digest reads %q, want both her requests", subject)
	}
	// Every request's history still records its reminder, emailed.
	var audits, emailed int
	must(t, st.DB().QueryRow(`SELECT COUNT(*), COALESCE(SUM(json_extract(after_json,'$.emailed')),0) FROM audit_log WHERE action='remind'`).Scan(&audits, &emailed))
	if audits != 250 || emailed != 250 {
		t.Fatalf("history rows %d (emailed %d), want 250 and 250", audits, emailed)
	}
}

// JOB-03 (R5-5): a reservation on hold is not reminded, neither to the
// accountant holding it nor to anyone else.
func TestNOTIF5HeldReservationIsNotReminded(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	id := r4notifStaleAssigned(t, st, c, "PR-2026-000551", now)
	_, err := st.DB().Exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Please send the corrected invoice' WHERE id=?`, id)
	must(t, err)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventReminderStaleReservation, EmailEnabled: true, IncludeAccounts: true,
		SubjectTemplate: "Still reserved: {{number}}", BodyTemplate: "b"})
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)
	if n := r4notifCount(t, st, c.payer, id, EventReminderStaleReservation); n != 0 {
		t.Fatalf("the accountant holding a held reservation got %d stale reminders, want 0", n)
	}
	if msgs := mailer.messages(); len(msgs) != 0 {
		t.Fatalf("a held reservation was emailed as stale: %+v", msgs)
	}
	var stamped bool
	must(t, st.DB().QueryRow(`SELECT reminder_last_sent IS NOT NULL FROM payment_requests WHERE id=?`, id).Scan(&stamped))
	if stamped {
		t.Fatal("a held reservation was stamped as reminded")
	}
}

// Positive control for JOB-03: once the hold is lifted, the reservation is
// reminded again, to its holder.
func TestNOTIF5UnheldReservationIsRemindedAgain(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	id := r4notifStaleAssigned(t, st, c, "PR-2026-000552", now)
	_, err := st.DB().Exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Please send the corrected invoice' WHERE id=?`, id)
	must(t, err)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventReminderStaleReservation, IncludeAccounts: true,
		SubjectTemplate: "Still reserved: {{number}}", BodyTemplate: "b"})
	svc := NewService(st, &fakeMailer{})
	must(t, svc.RunReminders(ctx, now))
	_, err = st.DB().Exec(`UPDATE payment_requests SET on_hold=0, hold_reason='' WHERE id=?`, id)
	must(t, err)
	must(t, svc.RunReminders(ctx, now.Add(time.Hour)))
	if n := r4notifCount(t, st, c.payer, id, EventReminderStaleReservation); n != 1 {
		t.Fatalf("the holder got %d reminders once the hold was lifted, want 1", n)
	}
}

// INT-06 (R5-5): {{status}} is the status as the screens show it, in the
// in-app body and in the email, never the stored code.
func TestNOTIF5StatusTokenIsTheLabel(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	id := insertRequest(t, st, "PR-2026-000553", "accounts_review", c.requester, c.manager, time.Now().UTC(), nil)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventRequestApproved, EmailEnabled: true, IncludeRequester: true,
		SubjectTemplate: "{{number}}: {{status}}", BodyTemplate: "{{number}} is now {{status}}."})
	req, err := st.Request(ctx, id)
	must(t, err)
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.Notify(ctx, EventRequestApproved, req))
	deliver(t, svc)
	var body string
	must(t, st.DB().QueryRow(`SELECT body FROM notifications WHERE user_id=? AND request_id=?`, c.requester, id).Scan(&body))
	if body != "PR-2026-000553 is now Accounts review." {
		t.Fatalf("in-app body = %q, want the status label", body)
	}
	msgs := mailer.messages()
	if len(msgs) != 1 || msgs[0].Subject != "PR-2026-000553: Accounts review" || !strings.Contains(msgs[0].Body, "is now Accounts review.") {
		t.Fatalf("email = %+v, want the status label in subject and body", msgs)
	}
}

// Positive control for INT-06: the audience still follows the stored status
// code. The urgent flag on a pending request goes to the approver, and only
// to the approver.
func TestNOTIF5StatusCodeStillRoutesTheAudience(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	id := insertRequest(t, st, "PR-2026-000554", "pending", c.requester, c.manager, time.Now().UTC(), nil)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventRequestUrgent, EmailEnabled: true, IncludeManager: true, IncludeAccounts: true,
		SubjectTemplate: "Urgent {{number}} ({{status}})", BodyTemplate: "b"})
	req, err := st.Request(ctx, id)
	must(t, err)
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.Notify(ctx, EventRequestUrgent, req))
	deliver(t, svc)
	msgs := mailer.messages()
	if len(msgs) != 1 || strings.Join(msgs[0].To, ",") != "kumar@test" || msgs[0].Subject != "Urgent PR-2026-000554 (Awaiting approval)" {
		t.Fatalf("urgent email = %+v, want one to the approver reading Awaiting approval", msgs)
	}
}

// INT-05 (R5-5): "Goes to" is built from the rule's audience switches, with
// the event's own name for the Accounts side.
func TestNOTIF5AudienceTextFollowsTheSwitches(t *testing.T) {
	for _, tc := range []struct {
		cfg  store.NotificationSetting
		want string
	}{
		{store.NotificationSetting{Event: EventRequestApproved, IncludeRequester: true, IncludeAccounts: true}, "Requester + Accounts group"},
		{store.NotificationSetting{Event: EventRequestApproved, IncludeAccounts: true}, "Accounts group"},
		{store.NotificationSetting{Event: EventRequestApproved, IncludeRequester: true, IncludeManager: true, IncludeAccounts: true}, "Requester + approver + Accounts group"},
		{store.NotificationSetting{Event: EventRequestSubmitted, IncludeManager: true}, "Approver"},
		{store.NotificationSetting{Event: EventCancellationRequested, IncludeManager: true, IncludeAccounts: true}, "Approver + the accountant holding it (all of Accounts if nobody holds it)"},
		{store.NotificationSetting{Event: EventReminderStaleReservation, IncludeAccounts: true}, "Assigned accountant"},
		{store.NotificationSetting{Event: EventRequestAssigned, IncludeAccounts: true}, "Assigned accountant"},
		{store.NotificationSetting{Event: EventAccountsReviewNeeded, IncludeAccounts: true}, "Accounts Managers"},
		{store.NotificationSetting{Event: EventReminderAccountsReview, IncludeAccounts: true}, "Accounts Managers"},
		{store.NotificationSetting{Event: EventRequestUrgent, IncludeManager: true, IncludeAccounts: true}, "Approver while pending + Accounts group once approved"},
		{store.NotificationSetting{Event: EventRequestUrgent, IncludeAccounts: true}, "Accounts group once approved"},
		{store.NotificationSetting{Event: EventRequestApproved}, "Nobody"},
		{store.NotificationSetting{Event: EventRequestSubmitted, EmailEnabled: true, ToRecipients: "ops@example.test"}, "Only the fixed addresses"},
		{store.NotificationSetting{Event: EventRequestSubmitted, EmailEnabled: true, CcRecipients: "ops@example.test"}, "Only the fixed addresses"},
	} {
		if got := AudienceText(tc.cfg); got != tc.want {
			t.Errorf("AudienceText(%s, requester %t, approver %t, accounts %t, to %q) = %q, want %q", tc.cfg.Event,
				tc.cfg.IncludeRequester, tc.cfg.IncludeManager, tc.cfg.IncludeAccounts, tc.cfg.ToRecipients, got, tc.want)
		}
	}
}

// JOB-02 (R5-5): a history row never says emailed before its email is
// queued. A pass that dies on its 121st claim has written 100 history rows and
// queued no email, so every one of them reads as not emailed.
func TestNOTIF5CrashedPassLeavesEmailedFalse(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "n5-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "n5-mgr@test", "Manav", "admin")
	now := time.Now().UTC()
	for i := range 150 {
		insertRequest(t, st, fmt.Sprintf("PR-2026-%06d", 520000+i), "pending", requester, manager, now.AddDate(0, 0, -5), nil)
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
	var audits, emailed, queued int
	must(t, st.DB().QueryRow(`SELECT COUNT(*), COALESCE(SUM(json_extract(after_json,'$.emailed')),0) FROM audit_log WHERE action='remind'`).Scan(&audits, &emailed))
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox`).Scan(&queued))
	if audits != reminderBatchSize || emailed != 0 || queued != 0 {
		t.Fatalf("after a crash: history rows %d, marked emailed %d, emails queued %d; want %d, 0, 0", audits, emailed, queued, reminderBatchSize)
	}
}

// notif5HeldAfterQueue queues the stale-reservation email for a reservation,
// optionally puts it on hold, and returns what the mail worker then sends.
func notif5HeldAfterQueue(t *testing.T, hold bool) []Message {
	t.Helper()
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Now().UTC()
	id := r4notifStaleAssigned(t, st, c, "PR-2026-000555", now)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventReminderStaleReservation, EmailEnabled: true, IncludeAccounts: true,
		SubjectTemplate: "Still reserved: {{number}}", BodyTemplate: "b"})
	must(t, NewService(st, &fakeMailer{err: errors.New("down")}).RunReminders(ctx, now))
	if hold {
		_, err := st.DB().Exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Please send the corrected invoice' WHERE id=?`, id)
		must(t, err)
	}
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, now.Add(time.Minute)))
	return up.messages()
}

// JOB-03 (R5-5): a stale-reservation email queued before a hold is not sent
// once the reservation is on hold.
func TestNOTIF5StaleEmailQueuedBeforeAHoldIsNotSent(t *testing.T) {
	if msgs := notif5HeldAfterQueue(t, true); len(msgs) != 0 {
		t.Fatalf("a stale-reservation email went out after the hold: %+v", msgs)
	}
}

// Positive control: with no hold placed, the queued email is sent.
func TestNOTIF5StaleEmailQueuedWithoutAHoldIsSent(t *testing.T) {
	if msgs := notif5HeldAfterQueue(t, false); len(msgs) != 1 {
		t.Fatalf("a queued stale-reservation email was sent %d times, want once", len(msgs))
	}
}

// notif5EmailOnlyQueue is 150 pending requests whose pending reminder reaches
// nobody in-app: the rule ticks no audience and emails a fixed address.
func notif5EmailOnlyQueue(t *testing.T, st *store.Store, now time.Time) {
	t.Helper()
	actor := testActor(t, st)
	requester := mustUser(t, st, "n5-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "n5-mgr@test", "Manav", "admin")
	for i := range 150 {
		insertRequest(t, st, fmt.Sprintf("PR-2026-%06d", 530000+i), "pending", requester, manager, now.AddDate(0, 0, -5), nil)
	}
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, ToRecipients: "ops@notify.test",
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
}

// notif5ReminderRows counts the reminder history rows, and those marked emailed.
func notif5ReminderRows(t *testing.T, st *store.Store) (rows, emailed int) {
	t.Helper()
	must(t, st.DB().QueryRow(`SELECT COUNT(*), COALESCE(SUM(json_extract(after_json,'$.emailed')),0) FROM audit_log
		WHERE action IN ('remind','remind_undelivered')`).Scan(&rows, &emailed))
	return rows, emailed
}

// JOB-02 (R5-5, lead's ruling): an email-only reminder (nobody told in-app)
// gets its history row at the batch flush too, as not emailed, so a crash on
// claim 121 loses at most one batch of history, as on main.
func TestNOTIF5EmailOnlyCrashKeepsABatchOfHistory(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().UTC()
	notif5EmailOnlyQueue(t, st, now)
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
	if rows, emailed := notif5ReminderRows(t, st); rows != reminderBatchSize || emailed != 0 {
		t.Fatalf("after a crash on claim 121: history rows %d (emailed %d), want %d not emailed", rows, emailed, reminderBatchSize)
	}
}

// Positive control: a whole email-only pass records every reminder as
// emailed, worded as emailed and not delivered in-app, one row each.
func TestNOTIF5EmailOnlyPassIsRecordedEmailed(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().UTC()
	notif5EmailOnlyQueue(t, st, now)
	must(t, NewService(st, &fakeMailer{}).RunReminders(ctx, now))
	if rows, emailed := notif5ReminderRows(t, st); rows != 150 || emailed != 150 {
		t.Fatalf("history rows %d (emailed %d), want 150 emailed", rows, emailed)
	}
	var worded int
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='remind'
		AND summary='Pending-approval reminder not delivered in-app: no active user may see the request; emailed to the rule''s addresses'`).Scan(&worded))
	if worded != 150 {
		t.Fatalf("%d of 150 history rows say emailed to the rule's addresses", worded)
	}
}

// JOB-02 (R5-5): when an email-only reminder's email cannot be queued, its
// claim is released for the next pass and its history row stays not emailed.
func TestNOTIF5EmailOnlyQueueFailureStaysNotEmailed(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().UTC()
	notif5EmailOnlyQueue(t, st, now)
	_, err := st.DB().Exec(`CREATE TRIGGER notif5_no_mail BEFORE INSERT ON mail_outbox BEGIN SELECT RAISE(ABORT,'outbox down'); END`)
	must(t, err)
	if err := NewService(st, &fakeMailer{}).RunReminders(ctx, now); err == nil {
		t.Fatal("a pass whose emails could not be queued reported no error")
	}
	var stamped int
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM payment_requests WHERE reminder_last_sent IS NOT NULL`).Scan(&stamped))
	if rows, emailed := notif5ReminderRows(t, st); rows != 150 || emailed != 0 || stamped != 0 {
		t.Fatalf("history rows %d (emailed %d), requests still claimed %d; want 150 not emailed and every claim released", rows, emailed, stamped)
	}
}

// INT-05 (R5-5): with email off, the rule's fixed addresses are not told,
// so a rule with no audience ticked goes to nobody.
func TestNOTIF5AudienceTextFixedAddressesNeedEmail(t *testing.T) {
	cfg := store.NotificationSetting{Event: EventRequestSubmitted, ToRecipients: "ops@example.test", CcRecipients: "cfo@example.test"}
	if got := AudienceText(cfg); got != "Nobody" {
		t.Fatalf("fixed addresses with email off = %q, want Nobody", got)
	}
	cfg.EmailEnabled = true
	if got := AudienceText(cfg); got != "Only the fixed addresses" {
		t.Fatalf("fixed addresses with email on = %q, want Only the fixed addresses", got)
	}
}

// INT-05 (R5-5): on a verbal approval the Accounts side is those who may
// pay on it (store.VerbalPayers), not the whole Accounts group.
func TestNOTIF5AudienceTextNamesVerbalPayers(t *testing.T) {
	cfg := store.NotificationSetting{Event: EventRequestVerbalApproval, IncludeManager: true, IncludeAccounts: true}
	if got := AudienceText(cfg); got != "Approver + those who may pay on a verbal approval" {
		t.Fatalf("verbal approval Goes to = %q", got)
	}
}

// INT-05 (R5-5): an approval, and an urgent request once approved, always copy
// the management list on the email (audienceFor), whatever the switches say,
// so "Goes to" says so and never reads Nobody while email is on.
func TestNOTIF5AudienceTextNamesTheManagementCopy(t *testing.T) {
	for _, tc := range []struct {
		cfg  store.NotificationSetting
		want string
	}{
		{store.NotificationSetting{Event: EventRequestApproved, EmailEnabled: true}, "Management copied on the email"},
		{store.NotificationSetting{Event: EventRequestApproved, EmailEnabled: true, IncludeRequester: true, IncludeAccounts: true},
			"Requester + Accounts group + management copied on the email"},
		{store.NotificationSetting{Event: EventRequestUrgent, EmailEnabled: true, IncludeManager: true},
			"Approver while pending + management copied on the email once approved"},
		{store.NotificationSetting{Event: EventRequestApproved, ToRecipients: "ops@example.test", EmailEnabled: true}, "Management copied on the email"},
		// With email off nobody is copied.
		{store.NotificationSetting{Event: EventRequestApproved, IncludeRequester: true}, "Requester"},
	} {
		if got := AudienceText(tc.cfg); got != tc.want {
			t.Errorf("AudienceText(%+v) = %q, want %q", tc.cfg, got, tc.want)
		}
	}
}

// Positive control: an event without the management copy is unchanged with
// email on, and still reads Nobody with no audience and no fixed address.
func TestNOTIF5AudienceTextNoManagementCopyElsewhere(t *testing.T) {
	if got := AudienceText(store.NotificationSetting{Event: EventRequestSubmitted, EmailEnabled: true, IncludeManager: true}); got != "Approver" {
		t.Fatalf("request_submitted = %q, want Approver", got)
	}
	if got := AudienceText(store.NotificationSetting{Event: EventRequestSubmitted, EmailEnabled: true}); got != "Nobody" {
		t.Fatalf("request_submitted with no audience = %q, want Nobody", got)
	}
}

// INT-06 (R5-5): {{status}} on a held request reads "On hold", as the lists
// do.
func TestNOTIF5StatusTokenSaysOnHold(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	id := insertRequest(t, st, "PR-2026-000556", "approved", c.requester, c.manager, time.Now().UTC(), nil)
	_, err := st.DB().Exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Please send the corrected invoice' WHERE id=?`, id)
	must(t, err)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventRequestOnHold, IncludeRequester: true,
		SubjectTemplate: "{{number}}", BodyTemplate: "{{number}} is now {{status}}."})
	req, err := st.Request(ctx, id)
	must(t, err)
	must(t, NewService(st, &fakeMailer{}).Notify(ctx, EventRequestOnHold, req))
	var body string
	must(t, st.DB().QueryRow(`SELECT body FROM notifications WHERE user_id=? AND request_id=?`, c.requester, id).Scan(&body))
	if body != "PR-2026-000556 is now On hold." {
		t.Fatalf("in-app body = %q, want On hold", body)
	}
}

// notif5LegacyStaleMail queues a stale-reservation email whose state was
// stored before R5-5 (no hold in it), optionally holds the request, and
// returns what the mail worker sends.
func notif5LegacyStaleMail(t *testing.T, hold bool) []Message {
	t.Helper()
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Now().UTC()
	id := r4notifStaleAssigned(t, st, c, "PR-2026-000557", now)
	req, err := st.Request(ctx, id)
	must(t, err)
	legacy := fmt.Sprintf("status %s, held by %d, since %s", req.Status, *req.ProcessingBy, stamp(req.ProcessingAt))
	svc := NewService(st, &fakeMailer{})
	must(t, svc.queue(ctx, store.OutboxMail{To: []string{"lakshmi@test"}, Subject: "Still reserved", Body: "b",
		Event: EventReminderStaleReservation, RequestID: id, RequestState: legacy}))
	if hold {
		_, err := st.DB().Exec(`UPDATE payment_requests SET on_hold=1, hold_reason='Please send the corrected invoice' WHERE id=?`, id)
		must(t, err)
	}
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, now.Add(time.Minute)))
	return up.messages()
}

// A stale-reservation email queued before the upgrade, with no hold in its
// stored state, still goes out while the request is not on hold.
func TestNOTIF5LegacyStaleEmailStillSends(t *testing.T) {
	if msgs := notif5LegacyStaleMail(t, false); len(msgs) != 1 {
		t.Fatalf("a legacy stale-reservation email was sent %d times, want once", len(msgs))
	}
}

// Positive control: the same legacy email is not sent once the request is
// on hold.
func TestNOTIF5LegacyStaleEmailHeldIsDropped(t *testing.T) {
	if msgs := notif5LegacyStaleMail(t, true); len(msgs) != 0 {
		t.Fatalf("a legacy stale-reservation email went out after the hold: %+v", msgs)
	}
}
