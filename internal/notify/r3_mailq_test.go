package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime/quotedprintable"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r3mailqOutbox returns the status and last error of every outbox row for
// event, oldest first.
func r3mailqOutbox(t *testing.T, st *store.Store, event string) (statuses, reasons []string) {
	t.Helper()
	rows, err := st.DB().Query(`SELECT status, last_error FROM mail_outbox WHERE event=? ORDER BY id`, event)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var s, r string
		must(t, rows.Scan(&s, &r))
		statuses, reasons = append(statuses, s), append(reasons, r)
	}
	must(t, rows.Err())
	return statuses, reasons
}

// r3mailqReminderFixture is a pending request five days old with the
// pending-approval reminder emailed to its approver.
func r3mailqReminderFixture(t *testing.T, st *store.Store) (id int64) {
	t.Helper()
	actor := testActor(t, st)
	requester := mustUser(t, st, "r3q-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "r3q-mgr@test", "Manav", "admin")
	id = insertRequest(t, st, "PR-2026-000903", "pending", requester, manager, time.Now().UTC().AddDate(0, 0, -5), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderPending, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}} is still waiting on you", BodyTemplate: "{{number}} has been pending since {{submitted_on}}."})
	return id
}

// JOB-02: a reminder queued while the request was pending is dropped at send
// time once the request has been decided, with a reason, and never sent.
func TestR3MailqStaleReminderIsDroppedAtSend(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	id := r3mailqReminderFixture(t, st)
	now := time.Now().UTC()
	must(t, NewService(st, &fakeMailer{err: errors.New("down")}).RunReminders(ctx, now))
	if _, err := st.DB().Exec(`UPDATE payment_requests SET status='approved', approved_amount=amount, approved_by=manager_id, approved_at=CURRENT_TIMESTAMP WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, now.Add(time.Minute)))
	if n := len(up.messages()); n != 0 {
		t.Fatalf("a reminder for a decided request was sent (%d emails)", n)
	}
	statuses, reasons := r3mailqOutbox(t, st, EventReminderPending)
	if len(statuses) != 1 || statuses[0] != "dropped" || !strings.Contains(strings.ToLower(reasons[0]), "no longer") {
		t.Fatalf("outbox after the pass = %v %q, want one dropped row with a reason", statuses, reasons)
	}
	// A dropped email is neither retried by Retry all nor sent by a later pass.
	must(t, st.RetryAllFailedMail(ctx, testActorByEmail(t, st, "admin@notify.test"), now))
	must(t, NewService(st, up).DeliverQueuedMail(ctx, now.Add(time.Hour)))
	if n := len(up.messages()); n != 0 {
		t.Fatalf("a dropped email went out later (%d emails)", n)
	}
}

// Positive control: a reminder for a request still waiting is sent.
func TestR3MailqCurrentReminderIsSent(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	r3mailqReminderFixture(t, st)
	now := time.Now().UTC()
	must(t, NewService(st, &fakeMailer{err: errors.New("down")}).RunReminders(ctx, now))
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, now.Add(time.Minute)))
	if n := len(up.messages()); n != 1 {
		t.Fatalf("reminder for a still-pending request: %d sent, want 1", n)
	}
}

func testActorByEmail(t *testing.T, st *store.Store, email string) store.User {
	t.Helper()
	u, err := st.UserByEmail(context.Background(), email)
	must(t, err)
	return u
}

// JOB-02: the "needs your approval" email is dropped once the request has
// left the approver (decided, or routed to another approver). An email that
// reports something that happened (rejected) still goes out whatever the
// request does next.
func TestR3MailqNeedsApprovalEmailDroppedOnceDecidedOrReassigned(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "r3q-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "r3q-mgr@test", "Manav", "admin")
	other := mustUser(t, st, "r3q-mgr2@test", "Mira", "admin")
	for _, ev := range []string{EventRequestSubmitted, EventRequestRejected} {
		enableEvent(t, st, actor, store.NotificationSetting{Event: ev, EmailEnabled: true, IncludeManager: true, IncludeRequester: true,
			SubjectTemplate: ev + " {{number}}", BodyTemplate: "b"})
	}
	decided := insertRequest(t, st, "PR-2026-000910", "pending", requester, manager, time.Now(), nil)
	moved := insertRequest(t, st, "PR-2026-000911", "pending", requester, manager, time.Now(), nil)
	waiting := insertRequest(t, st, "PR-2026-000912", "pending", requester, manager, time.Now(), nil)
	svc := NewService(st, &fakeMailer{})
	for _, id := range []int64{decided, moved, waiting} {
		req, err := st.Request(ctx, id)
		must(t, err)
		must(t, svc.Notify(ctx, EventRequestSubmitted, req))
	}
	if _, err := st.DB().Exec(`UPDATE payment_requests SET status='rejected' WHERE id=?`, decided); err != nil {
		t.Fatal(err)
	}
	req, err := st.Request(ctx, decided)
	must(t, err)
	must(t, svc.Notify(ctx, EventRequestRejected, req))
	if _, err := st.DB().Exec(`UPDATE payment_requests SET manager_id=? WHERE id=?`, other, moved); err != nil {
		t.Fatal(err)
	}
	// The rejected request is then re-raised and closed: the rejection email
	// stays true and is still sent.
	if _, err := st.DB().Exec(`UPDATE payment_requests SET status='cancelled' WHERE id=?`, decided); err != nil {
		t.Fatal(err)
	}
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, time.Now().UTC().Add(time.Minute)))
	var subjects []string
	for _, m := range up.messages() {
		subjects = append(subjects, m.Subject)
	}
	want := []string{EventRequestSubmitted + " PR-2026-000912", EventRequestRejected + " PR-2026-000910"}
	if strings.Join(subjects, "|") != strings.Join(want, "|") {
		t.Fatalf("sent %q, want %q", subjects, want)
	}
	statuses, _ := r3mailqOutbox(t, st, EventRequestSubmitted)
	if strings.Join(statuses, ",") != "dropped,dropped,sent" {
		t.Fatalf("needs-approval emails = %v, want dropped, dropped, sent", statuses)
	}
}

// r3mailqFailReminders queues the reminder on days separate days while SMTP is
// down, and runs the worker until each is given up; it returns the clock.
func r3mailqFailReminders(t *testing.T, st *store.Store, days int) time.Time {
	t.Helper()
	ctx := context.Background()
	svc := NewService(st, &fakeMailer{err: errors.New("SMTP connection failed")})
	now := time.Now().UTC()
	clock := now
	for day := 0; day < days; day++ {
		must(t, svc.RunReminders(ctx, now.AddDate(0, 0, day)))
		for i := 0; i < 12; i++ {
			_ = svc.DeliverQueuedMail(ctx, clock)
			clock = clock.Add(2 * time.Hour)
		}
	}
	if n, _, err := st.FailedMail(ctx, nil, 10); err != nil || n != days {
		t.Fatalf("fixture: failed reminders = %d (%v), want %d", n, err, days)
	}
	return clock
}

// JOB-02, the hunter's repro (TestR3JobRetryAllSendsStaleReminders): three
// reminders given up during an outage, the request then paid, then Retry all.
// Nothing is sent.
func TestR3MailqRetryAllSendsNoStaleReminder(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	id := r3mailqReminderFixture(t, st)
	clock := r3mailqFailReminders(t, st, 3)
	if _, err := st.DB().Exec(`UPDATE payment_requests SET status='completed', approved_amount=amount, approved_by=manager_id, approved_at=CURRENT_TIMESTAMP WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	must(t, st.RetryAllFailedMail(ctx, testActorByEmail(t, st, "admin@notify.test"), clock))
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, clock.Add(time.Minute)))
	if n := len(up.messages()); n != 0 {
		t.Fatalf("Retry all sent %d reminders for a paid request", n)
	}
}

// JOB-02: Retry all re-queues one copy per request and event, so a request
// still waiting gets one reminder, not one per outage day.
func TestR3MailqRetryAllQueuesOneCopyPerRequestAndEvent(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	r3mailqReminderFixture(t, st)
	clock := r3mailqFailReminders(t, st, 3)
	must(t, st.RetryAllFailedMail(ctx, testActorByEmail(t, st, "admin@notify.test"), clock))
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(ctx, clock.Add(time.Minute)))
	if n := len(up.messages()); n != 1 {
		t.Fatalf("Retry all sent %d copies of the reminder, want 1", n)
	}
	statuses, reasons := r3mailqOutbox(t, st, EventReminderPending)
	if strings.Join(statuses, ",") != "dropped,dropped,sent" || !strings.Contains(reasons[0], "another copy") {
		t.Fatalf("reminders after Retry all = %v %q, want the two older dropped as copies and the newest sent", statuses, reasons)
	}
	if n, _, _ := st.FailedMail(ctx, nil, 10); n != 0 {
		t.Fatalf("failed list after Retry all = %d, want 0", n)
	}
}

func r3mailqHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// r3mailqReset creates a reset token for the user at at and queues its email.
func r3mailqReset(t *testing.T, st *store.Store, svc *Service, userID int64, raw string, at time.Time) {
	t.Helper()
	ctx := context.Background()
	must(t, st.CreatePasswordReset(ctx, userID, r3mailqHash(raw), at))
	must(t, svc.QueueResetMail(ctx, r3mailqHash(raw), Message{To: []string{"r3q-user@test"}, Subject: "Reset " + raw, Body: "token=" + raw}))
}

// JOB-08 = INT-04: a reset email whose link expired during an outage is
// dropped rather than sent, and its link is cleared.
func TestR3MailqExpiredResetEmailIsDropped(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	user := mustUser(t, st, "r3q-user@test", "Uma", "data_entry")
	down := &fakeMailer{err: errors.New("SMTP connection failed")}
	svc := NewService(st, down)
	t0 := time.Now().UTC()
	r3mailqReset(t, st, svc, user, "expired", t0)
	// The worker retries at 1, 2, 4, 8 and 16 minutes, then SMTP comes back
	// 32 minutes later: the 30-minute link is dead by then.
	at := t0
	for _, step := range []time.Duration{0, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute} {
		at = at.Add(step)
		_ = svc.DeliverQueuedMail(ctx, at)
	}
	down.err = nil
	must(t, svc.DeliverQueuedMail(ctx, at.Add(32*time.Minute)))
	if n := len(down.messages()); n != 0 {
		t.Fatalf("an expired reset link was emailed (%d)", n)
	}
	statuses, reasons := r3mailqOutbox(t, st, store.MailEventPasswordReset)
	if len(statuses) != 1 || statuses[0] != "dropped" || !strings.Contains(reasons[0], "expired") {
		t.Fatalf("reset email = %v %q, want dropped as expired", statuses, reasons)
	}
	var body string
	must(t, st.DB().QueryRow(`SELECT body FROM mail_outbox WHERE event=?`, store.MailEventPasswordReset).Scan(&body))
	if body != "" {
		t.Fatalf("a dropped reset email kept its link: %q", body)
	}
}

// JOB-08: a newer reset request replaces the older link, so the older email
// is dropped; the newer one (positive control) is sent.
func TestR3MailqReplacedResetEmailIsDropped(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	user := mustUser(t, st, "r3q-user@test", "Uma", "data_entry")
	up := &fakeMailer{}
	svc := NewService(st, up)
	now := time.Now().UTC()
	r3mailqReset(t, st, svc, user, "first", now)
	r3mailqReset(t, st, svc, user, "second", now.Add(time.Second))
	must(t, svc.DeliverQueuedMail(ctx, now.Add(2*time.Second)))
	sent := up.messages()
	if len(sent) != 1 || sent[0].Subject != "Reset second" {
		t.Fatalf("sent %+v, want only the newer reset link", sent)
	}
	statuses, reasons := r3mailqOutbox(t, st, store.MailEventPasswordReset)
	if strings.Join(statuses, ",") != "dropped,sent" || !strings.Contains(reasons[0], "replaced") {
		t.Fatalf("reset emails = %v %q, want the older dropped and the newer sent", statuses, reasons)
	}
}

// INT-06: a 3,960-rune Kannada purpose on one line goes out as
// quoted-printable, declared, with every line within the 998-byte limit, and
// decodes back to the body as written.
func TestR3MailqLongBodyLineIsQuotedPrintable(t *testing.T) {
	body := "Purpose: " + strings.Repeat("ಕನ್ನಡ ", 660) + "\nAmount: ₹5,000.00\n"
	wire := buildRFC822(Message{From: "noreply@fervid.example", To: []string{"a@x.test"}, Subject: "s", Body: body}, time.Now(), "<t@x.test>")
	head, encoded, ok := strings.Cut(wire, "\r\n\r\n")
	if !ok {
		t.Fatalf("no header/body separator:\n%s", wire)
	}
	if !strings.Contains(head+"\r\n", "\r\nContent-Transfer-Encoding: quoted-printable\r\n") {
		t.Fatalf("no quoted-printable header:\n%s", head)
	}
	for _, line := range strings.Split(wire, "\r\n") {
		if len(line) > 998 {
			t.Fatalf("a %d-byte line went on the wire", len(line))
		}
	}
	decoded, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(encoded)))
	must(t, err)
	if got := strings.ReplaceAll(string(decoded), "\r\n", "\n"); got != body {
		t.Fatalf("decoded body differs from the body written:\n%q", got)
	}
}

// r3mailqRoundTrip is a request with its requester and approver as users,
// and the rule for event emailed to both.
func r3mailqRoundTrip(t *testing.T, st *store.Store, event, status string) (id int64, requester, manager store.User) {
	t.Helper()
	actor := testActor(t, st)
	reqID := mustUser(t, st, "r3q-req@test", "Rhea", "data_entry")
	mgrID := mustUser(t, st, "r3q-mgr@test", "Manav", "admin")
	id = insertRequest(t, st, "PR-2026-000920", status, reqID, mgrID, time.Now().Add(-time.Hour), nil)
	enableEvent(t, st, actor, store.NotificationSetting{Event: event, EmailEnabled: true, IncludeManager: true, IncludeRequester: true,
		SubjectTemplate: event + " {{number}}", BodyTemplate: "b"})
	requester, err := st.UserByID(context.Background(), reqID)
	must(t, err)
	manager, err = st.UserByID(context.Background(), mgrID)
	must(t, err)
	return id, requester, manager
}

// r3mailqNotify queues the email for event on request id as it is now.
func r3mailqNotify(t *testing.T, st *store.Store, event string, id int64) {
	t.Helper()
	req, err := st.Request(context.Background(), id)
	must(t, err)
	must(t, NewService(st, &fakeMailer{}).Notify(context.Background(), event, req))
}

// r3mailqDeliver runs one worker pass and returns the subjects sent.
func r3mailqDeliver(t *testing.T, st *store.Store) []string {
	t.Helper()
	up := &fakeMailer{}
	must(t, NewService(st, up).DeliverQueuedMail(context.Background(), time.Now().UTC().Add(time.Minute)))
	var out []string
	for _, m := range up.messages() {
		out = append(out, m.Subject)
	}
	return out
}

// A request returned and resubmitted is pending with the same approver
// again, but the "needs your approval" email queued before the return is
// about the old submission: it is dropped. The new submission's email goes.
func TestR3MailqResubmittedRequestDropsOldSubmittedEmail(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	id, requester, manager := r3mailqRoundTrip(t, st, EventRequestSubmitted, "pending")
	r3mailqNotify(t, st, EventRequestSubmitted, id)
	must(t, st.ReturnRequest(ctx, manager, id, "Please attach the invoice"))
	must(t, st.SubmitRequest(ctx, requester, id))
	r3mailqNotify(t, st, EventRequestSubmitted, id)
	if sent := r3mailqDeliver(t, st); len(sent) != 1 {
		t.Fatalf("sent %q, want only the email for the new submission", sent)
	}
	statuses, _ := r3mailqOutbox(t, st, EventRequestSubmitted)
	if strings.Join(statuses, ",") != "dropped,sent" {
		t.Fatalf("needs-approval emails = %v, want the old one dropped and the new one sent", statuses)
	}
}

// Positive control: a comment on the pending request is not a change of
// state, so the "needs your approval" email still goes.
func TestR3MailqCommentKeepsSubmittedEmail(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	id, requester, _ := r3mailqRoundTrip(t, st, EventRequestSubmitted, "pending")
	r3mailqNotify(t, st, EventRequestSubmitted, id)
	if _, err := st.AddRequestComment(ctx, requester, id, "Vendor called about this"); err != nil {
		t.Fatal(err)
	}
	if sent := r3mailqDeliver(t, st); len(sent) != 1 {
		t.Fatalf("sent %q after a comment, want the needs-approval email", sent)
	}
}

// A hold lifted and placed again is a new hold: the email about the first
// one is dropped, the email about the second goes.
func TestR3MailqReheldRequestDropsOldHoldEmail(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	id, _, _ := r3mailqRoundTrip(t, st, EventRequestOnHold, "approved")
	admin := testActorByEmail(t, st, "admin@notify.test")
	must(t, st.HoldRequest(ctx, admin, id, "GSTIN does not match"))
	r3mailqNotify(t, st, EventRequestOnHold, id)
	must(t, st.UnholdRequest(ctx, admin, id))
	must(t, st.HoldRequest(ctx, admin, id, "Bank details missing"))
	r3mailqNotify(t, st, EventRequestOnHold, id)
	if sent := r3mailqDeliver(t, st); len(sent) != 1 {
		t.Fatalf("sent %q, want only the email about the second hold", sent)
	}
	statuses, _ := r3mailqOutbox(t, st, EventRequestOnHold)
	if strings.Join(statuses, ",") != "dropped,sent" {
		t.Fatalf("hold emails = %v, want the first dropped and the second sent", statuses)
	}
}

// Positive control: a comment during the hold leaves the hold email alone.
func TestR3MailqCommentKeepsHoldEmail(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	id, _, _ := r3mailqRoundTrip(t, st, EventRequestOnHold, "approved")
	admin := testActorByEmail(t, st, "admin@notify.test")
	must(t, st.HoldRequest(ctx, admin, id, "GSTIN does not match"))
	r3mailqNotify(t, st, EventRequestOnHold, id)
	if _, err := st.AddRequestComment(ctx, admin, id, "Asked the vendor"); err != nil {
		t.Fatal(err)
	}
	if sent := r3mailqDeliver(t, st); len(sent) != 1 {
		t.Fatalf("sent %q after a comment, want the hold email", sent)
	}
}
