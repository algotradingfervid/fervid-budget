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

// mail5ApprovedFixture is an approved request raised by a data-entry user and
// approved by an admin, with the request_approved email switched on for the
// requester, the approver and the typed addresses extra.
func mail5ApprovedFixture(t *testing.T, st *store.Store, extra string) (req store.Request, requester, manager int64) {
	t.Helper()
	actor := testActor(t, st)
	requester = mustUser(t, st, "m5-leaver@test", "Leela", "data_entry")
	manager = mustUser(t, st, "m5-mgr@test", "Mohan", "admin")
	id := insertRequest(t, st, "PR-2026-000951", "approved", requester, manager, time.Now().UTC().AddDate(0, 0, -2), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventRequestApproved, EmailEnabled: true,
		IncludeRequester: true, IncludeManager: true, ToRecipients: extra,
		SubjectTemplate: "{{number}} approved", BodyTemplate: "{{number}} was approved."})
	req, err := st.Request(context.Background(), id)
	must(t, err)
	return req, requester, manager
}

// mail5Deactivate deactivates user id, as an admin does when someone leaves.
func mail5Deactivate(t *testing.T, st *store.Store, id int64) {
	t.Helper()
	if _, err := st.DB().Exec(`UPDATE users SET active=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
}

// mail5Row is the status, recipients and last error of the one outbox row for
// event.
func mail5Row(t *testing.T, st *store.Store, event string) (status, to, reason string) {
	t.Helper()
	must(t, st.DB().QueryRow(`SELECT status, to_list, last_error FROM mail_outbox WHERE event=?`, event).Scan(&status, &to, &reason))
	return status, to, reason
}

// INT-02 (R5-4): an email queued while its requester was active is not sent
// to them once they are deactivated. The approver still gets it, and the
// sent row says who was left off and why.
func TestMAIL5DeactivatedRecipientIsLeftOffAtSend(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	req, requester, _ := mail5ApprovedFixture(t, st, "")
	must(t, NewService(st, &fakeMailer{}).Notify(ctx, EventRequestApproved, req))
	mail5Deactivate(t, st, requester)
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, time.Now().UTC()))
	sent := up.messages()
	if len(sent) != 1 || slices.Contains(sent[0].To, "m5-leaver@test") || !slices.Contains(sent[0].To, "m5-mgr@test") {
		t.Fatalf("sent %v, want one email to the approver only", sent)
	}
	status, to, reason := mail5Row(t, st, EventRequestApproved)
	if status != "sent" || to != "m5-mgr@test" || !strings.Contains(reason, "m5-leaver@test") {
		t.Fatalf("outbox row = %s to %q, reason %q; want sent to the approver, naming who was left off", status, to, reason)
	}
}

// INT-02: an email whose only recipient was deactivated is dropped unsent,
// with a reason, and Retry all does not bring it back.
func TestMAIL5EmailToADeactivatedPersonIsDropped(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	req, requester, manager := mail5ApprovedFixture(t, st, "")
	must(t, NewService(st, &fakeMailer{err: errors.New("down")}).Notify(ctx, EventRequestApproved, req))
	// Both people leave while SMTP is down and the email is given up on.
	if _, err := st.DB().Exec(`UPDATE mail_outbox SET status='failed', attempts=10, failed_at=CURRENT_TIMESTAMP`); err != nil {
		t.Fatal(err)
	}
	mail5Deactivate(t, st, requester)
	mail5Deactivate(t, st, manager)
	must(t, st.RetryAllFailedMail(ctx, testActorByEmail(t, st, "admin@notify.test"), time.Now()))
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, time.Now().UTC()))
	if n := len(up.messages()); n != 0 {
		t.Fatalf("an email to deactivated people was sent (%d emails)", n)
	}
	status, _, reason := mail5Row(t, st, EventRequestApproved)
	if status != "dropped" || !strings.Contains(strings.ToLower(reason), "deactivated") {
		t.Fatalf("outbox row = %s, reason %q; want dropped with a reason", status, reason)
	}
}

// Positive control: with everyone still active, the email goes to both, and
// an address typed on the rule goes out unchecked, as when it was queued,
// even when it is a user's who may not see the request.
func TestMAIL5ActiveAndTypedRecipientsAreKept(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	mustUser(t, st, "m5-clerk@test", "Kiran", "data_entry") // may not see someone else's request
	req, _, _ := mail5ApprovedFixture(t, st, "m5-clerk@test, auditor@outside.test")
	must(t, NewService(st, &fakeMailer{}).Notify(ctx, EventRequestApproved, req))
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, time.Now().UTC()))
	sent := up.messages()
	if len(sent) != 1 {
		t.Fatalf("sent %d emails, want 1", len(sent))
	}
	for _, want := range []string{"m5-leaver@test", "m5-mgr@test", "m5-clerk@test", "auditor@outside.test"} {
		if !slices.Contains(slices.Concat(sent[0].To, sent[0].Cc), want) {
			t.Fatalf("sent to %v %v, missing %s", sent[0].To, sent[0].Cc, want)
		}
	}
	if status, _, reason := mail5Row(t, st, EventRequestApproved); status != "sent" || reason != "" {
		t.Fatalf("outbox row = %s, reason %q; want sent with no note", status, reason)
	}
}

// A typed address that belongs to someone deactivated is dropped too
// (R5-4: mail to a deactivated person is dropped).
func TestMAIL5TypedAddressOfADeactivatedPersonIsDropped(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	clerk := mustUser(t, st, "m5-clerk@test", "Kiran", "data_entry")
	req, _, _ := mail5ApprovedFixture(t, st, "m5-clerk@test")
	must(t, NewService(st, &fakeMailer{}).Notify(ctx, EventRequestApproved, req))
	mail5Deactivate(t, st, clerk)
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, time.Now().UTC()))
	sent := up.messages()
	if len(sent) != 1 || slices.Contains(sent[0].To, "m5-clerk@test") {
		t.Fatalf("sent %v, want one email without the deactivated clerk", sent)
	}
}

// INT-02 for reminders: a reminder digest queued for an approver who is then
// deactivated is dropped, not sent to them.
func TestMAIL5ReminderToADeactivatedApproverIsDropped(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	r3mailqReminderFixture(t, st)
	now := time.Now().UTC()
	must(t, NewService(st, &fakeMailer{err: errors.New("down")}).RunReminders(ctx, now))
	mail5Deactivate(t, st, testActorByEmail(t, st, "r3q-mgr@test").ID)
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, now.Add(3*time.Hour)))
	for _, m := range up.messages() {
		if slices.Contains(m.To, "r3q-mgr@test") {
			t.Fatalf("a reminder went to the deactivated approver: %q", m.Subject)
		}
	}
	rows, err := st.DB().Query(`SELECT status, last_error FROM mail_outbox WHERE to_list LIKE '%r3q-mgr@test%'`)
	must(t, err)
	defer rows.Close()
	n := 0
	for rows.Next() {
		var status, reason string
		must(t, rows.Scan(&status, &reason))
		n++
		if status != "dropped" || !strings.Contains(strings.ToLower(reason), "deactivated") {
			t.Fatalf("reminder row = %s, reason %q; want dropped with a reason", status, reason)
		}
	}
	must(t, rows.Err())
	if n == 0 {
		t.Fatal("no reminder was queued for the approver")
	}
}

// mail5Demote takes away every grant of user id but data entry, so they may
// no longer see someone else's request, while staying active.
func mail5Demote(t *testing.T, st *store.Store, id int64) {
	t.Helper()
	if _, err := st.DB().Exec(`UPDATE users SET role='data_entry' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`DELETE FROM user_roles WHERE user_id=?`, id); err != nil {
		t.Fatal(err)
	}
}

// mail5Management saves the mail settings with list as the management copy
// list (and an allowlisted SMTP host).
func mail5Management(t *testing.T, st *store.Store, list string) {
	t.Helper()
	must(t, st.SetMailSettings(context.Background(), testActorByEmail(t, st, "admin@notify.test"), store.MailSettings{SMTPHost: "smtp.example.test",
		SMTPFromAddr: "noreply@example.test", ManagementRecipients: list}))
}

// INT-02 (review): an active approver who may no longer see the request is
// left off at send time, as deliver would leave them off at queueing.
func TestMAIL5ActiveButNoLongerAllowedIsLeftOff(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	req, _, manager := mail5ApprovedFixture(t, st, "")
	must(t, NewService(st, &fakeMailer{}).Notify(ctx, EventRequestApproved, req))
	mail5Demote(t, st, manager)
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, time.Now().UTC()))
	sent := up.messages()
	if len(sent) != 1 || slices.Contains(sent[0].To, "m5-mgr@test") || !slices.Contains(sent[0].To, "m5-leaver@test") {
		t.Fatalf("sent %v, want one email to the requester only", sent)
	}
}

// MINOR (review): the management list is a typed address only for an event
// that copies management. On request_submitted, which does not, an approver
// whose address is also on the management list, and who may no longer see
// the request, is left off at send time.
func TestMAIL5ManagementListIsTypedOnlyWhereItIsCopied(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "m5-req@test", "Ravi", "data_entry")
	manager := mustUser(t, st, "m5-mgr@test", "Mohan", "admin")
	id := insertRequest(t, st, "PR-2026-000952", "pending", requester, manager, time.Now().UTC(), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventRequestSubmitted, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "{{number}} submitted", BodyTemplate: "{{number}} was submitted."})
	mail5Management(t, st, "m5-mgr@test")
	req, err := st.Request(ctx, id)
	must(t, err)
	must(t, NewService(st, &fakeMailer{}).Notify(ctx, EventRequestSubmitted, req))
	mail5Demote(t, st, manager)
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, time.Now().UTC()))
	if sent := up.messages(); len(sent) != 0 {
		t.Fatalf("sent %v, want nothing: the approver may no longer see it and request_submitted does not copy management", sent)
	}
	if status, _, reason := mail5Row(t, st, EventRequestSubmitted); status != "dropped" || !strings.Contains(reason, "m5-mgr@test") {
		t.Fatalf("outbox row = %s, reason %q; want dropped naming the approver", status, reason)
	}
}

// Positive control: on request_approved, which copies management, a
// management address goes out unchecked, as at queueing, even when it is an
// active user's who may not see the request.
func TestMAIL5ManagementCopyStaysWhereItIsCopied(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	mustUser(t, st, "m5-clerk@test", "Kiran", "data_entry")
	req, _, _ := mail5ApprovedFixture(t, st, "")
	mail5Management(t, st, "m5-clerk@test")
	must(t, NewService(st, &fakeMailer{}).Notify(ctx, EventRequestApproved, req))
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, time.Now().UTC()))
	sent := up.messages()
	if len(sent) != 1 || !slices.Contains(sent[0].Cc, "m5-clerk@test") {
		t.Fatalf("sent %v, want the management copy to m5-clerk@test kept", sent)
	}
}
