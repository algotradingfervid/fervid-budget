package notify

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// giveAccountsManager puts users on the seeded "Accounts Manager" role, which
// holds accounts_review:approve.
func giveAccountsManager(t *testing.T, st *store.Store, userIDs ...int64) {
	t.Helper()
	for _, uid := range userIDs {
		if _, err := st.DB().Exec(`INSERT INTO user_roles(user_id,role_id)
			SELECT ?,id FROM roles WHERE name='Accounts Manager'`, uid); err != nil {
			t.Fatal(err)
		}
	}
}

// inAppCount is how many notifications userID has for event.
func inAppCount(t *testing.T, st *store.Store, userID int64, event string) int {
	t.Helper()
	var n int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND event=?`, userID, event).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// switchEmailOn turns email on for a seeded rule, keeping its recipient flags.
func switchEmailOn(t *testing.T, st *store.Store, actor store.User, event string) {
	t.Helper()
	cfg, err := st.NotificationSetting(context.Background(), event)
	if err != nil {
		t.Fatalf("seeded %s rule: %v", event, err)
	}
	cfg.EmailEnabled = true
	enableEvent(t, st, actor, cfg)
}

// accountsReviewCast is the people every test here needs: a requester, an
// approver, an Accounts Manager, two plain accountants (one to be assigned)
// and the admin actor.
type accountsReviewCast struct {
	actor                                    store.User
	requester, manager, am, payer, bystander int64
}

func newAccountsReviewCast(t *testing.T, st *store.Store) accountsReviewCast {
	t.Helper()
	c := accountsReviewCast{actor: testActor(t, st)}
	c.requester = mustUser(t, st, "rhea@test", "Rhea", "data_entry")
	c.manager = mustUser(t, st, "kumar@test", "R. Kumar", "data_entry")
	c.am = mustUser(t, st, "priya@test", "Priya Nair", "data_entry")
	c.payer = mustUser(t, st, "lakshmi@test", "Lakshmi Iyer", "data_entry")
	c.bystander = mustUser(t, st, "anil@test", "Anil", "data_entry")
	grantAccounts(t, st, c.payer, c.bystander)
	giveAccountsManager(t, st, c.am)
	return c
}

// accounts_review_needed goes to the people who can review (holders of
// accounts_review:approve), not to everyone who can process a payment.
func TestNotifyAccountsReviewNeededGoesToAMs(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Now().UTC()
	id := insertRequest(t, st, "PR-2026-000141", "accounts_review", c.requester, c.manager, now, nil)
	req, err := st.Request(ctx, id)
	must(t, err)
	switchEmailOn(t, st, c.actor, EventAccountsReviewNeeded)

	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.Notify(ctx, EventAccountsReviewNeeded, req))
	deliver(t, svc)

	if inAppCount(t, st, c.am, EventAccountsReviewNeeded) != 1 {
		t.Fatal("the Accounts Manager was not told")
	}
	for _, uid := range []int64{c.payer, c.bystander, c.requester} {
		if n := inAppCount(t, st, uid, EventAccountsReviewNeeded); n != 0 {
			t.Fatalf("user %d got %d review-needed rows, want none", uid, n)
		}
	}
	msgs := mailer.messages()
	if len(msgs) != 1 {
		t.Fatalf("emails = %d, want 1", len(msgs))
	}
	if !slices.Contains(msgs[0].To, "priya@test") || slices.Contains(msgs[0].To, "anil@test") || slices.Contains(msgs[0].To, "lakshmi@test") {
		t.Fatalf("email To = %v, want the Accounts Managers and no plain accountant", msgs[0].To)
	}
}

// request_assigned goes to the assignee alone, and to nobody (never the whole
// group) when the request has no assignee.
func TestNotifyRequestAssignedGoesToAssignee(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Now().UTC()
	id := insertRequest(t, st, "PR-2026-000141", "processing", c.requester, c.manager, now, &now)
	_, err := st.DB().Exec(`UPDATE payment_requests SET processing_by=?, assigned_by=? WHERE id=?`, c.payer, c.am, id)
	must(t, err)
	req, err := st.Request(ctx, id)
	must(t, err)
	switchEmailOn(t, st, c.actor, EventRequestAssigned)

	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.Notify(ctx, EventRequestAssigned, req))
	deliver(t, svc)

	if inAppCount(t, st, c.payer, EventRequestAssigned) != 1 {
		t.Fatal("the assignee was not told")
	}
	for _, uid := range []int64{c.bystander, c.am, c.requester, c.manager, c.actor.ID} {
		if n := inAppCount(t, st, uid, EventRequestAssigned); n != 0 {
			t.Fatalf("user %d got %d assignment rows, want none", uid, n)
		}
	}
	msgs := mailer.messages()
	if len(msgs) != 1 || strings.Join(msgs[0].To, ",") != "lakshmi@test" || len(msgs[0].Cc) != 0 {
		t.Fatalf("emails = %+v, want one to lakshmi@test only", msgs)
	}

	// Without an assignee nobody is told, rather than the whole Accounts group.
	req.ProcessingBy = nil
	must(t, svc.Notify(ctx, EventRequestAssigned, req))
	deliver(t, svc)
	if n := inAppCount(t, st, c.bystander, EventRequestAssigned); n != 0 {
		t.Fatalf("an unassigned request told a bystander accountant (%d rows)", n)
	}
	if n := len(mailer.messages()); n != 1 {
		t.Fatalf("emails after the unassigned notify = %d, want still 1", n)
	}
}

// request_sent_back goes to the approver and the requester, not Accounts.
func TestNotifyRequestSentBackGoesToApproverAndRequester(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Now().UTC()
	id := insertRequest(t, st, "PR-2026-000141", "pending", c.requester, c.manager, now, nil)
	req, err := st.Request(ctx, id)
	must(t, err)

	must(t, NewService(st, &fakeMailer{}).Notify(ctx, EventRequestSentBack, req))
	for _, uid := range []int64{c.requester, c.manager} {
		if inAppCount(t, st, uid, EventRequestSentBack) != 1 {
			t.Fatalf("user %d was not told", uid)
		}
	}
	for _, uid := range []int64{c.am, c.payer, c.bystander} {
		if n := inAppCount(t, st, uid, EventRequestSentBack); n != 0 {
			t.Fatalf("user %d got %d sent-back rows, want none", uid, n)
		}
	}
}

// The stale reminder for an assigned request goes to the assignee and copies
// the Accounts Managers, who reassign it; a self-reserved one stays the
// holder's alone.
func TestStaleAssignedReminderCopiesAMs(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	c := newAccountsReviewCast(t, st)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	taken := now.AddDate(0, 0, -3)
	assigned := insertRequest(t, st, "PR-2026-000141", "processing", c.requester, c.manager, now.AddDate(0, 0, -6), &taken)
	selfTaken := insertRequest(t, st, "PR-2026-000142", "processing", c.requester, c.manager, now.AddDate(0, 0, -6), &taken)
	_, err := st.DB().Exec(`UPDATE payment_requests SET processing_by=?, assigned_by=? WHERE id=?`, c.payer, c.am, assigned)
	must(t, err)
	_, err = st.DB().Exec(`UPDATE payment_requests SET processing_by=? WHERE id=?`, c.bystander, selfTaken)
	must(t, err)
	enableEvent(t, st, c.actor, store.NotificationSetting{Event: EventReminderStaleReservation, EmailEnabled: true, IncludeAccounts: true,
		SubjectTemplate: "Still reserved: {{number}}", BodyTemplate: "b"})

	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)

	count := func(uid, reqID int64) int {
		var n int
		must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND request_id=? AND event=?`,
			uid, reqID, EventReminderStaleReservation).Scan(&n))
		return n
	}
	if count(c.payer, assigned) != 1 || count(c.am, assigned) != 1 {
		t.Fatalf("assigned reminder: assignee %d, Accounts Manager %d; want 1 each", count(c.payer, assigned), count(c.am, assigned))
	}
	if count(c.bystander, assigned) != 0 {
		t.Fatal("a bystander accountant was copied on someone else's assignment")
	}
	if count(c.bystander, selfTaken) != 1 || count(c.am, selfTaken) != 0 {
		t.Fatalf("self-reserved reminder: holder %d, Accounts Manager %d; want 1 and 0", count(c.bystander, selfTaken), count(c.am, selfTaken))
	}

	var assignedMail, selfMail *Message
	for i, m := range mailer.messages() {
		switch {
		case strings.Contains(m.Subject, "PR-2026-000141"):
			assignedMail = &mailer.messages()[i]
		case strings.Contains(m.Subject, "PR-2026-000142"):
			selfMail = &mailer.messages()[i]
		}
	}
	if assignedMail == nil || !slices.Contains(assignedMail.To, "lakshmi@test") || !slices.Contains(assignedMail.To, "priya@test") ||
		slices.Contains(assignedMail.To, "anil@test") {
		t.Fatalf("assigned reminder email = %+v, want the assignee and the Accounts Managers", assignedMail)
	}
	if selfMail == nil || strings.Join(selfMail.To, ",") != "anil@test" {
		t.Fatalf("self-reserved reminder email = %+v, want only the holder", selfMail)
	}
	// The history names everyone told, the copied Accounts Manager included.
	if s := remindSummary(t, st, assigned); !strings.Contains(s, "Lakshmi Iyer") || !strings.Contains(s, "Priya Nair") {
		t.Fatalf("reminder history %q does not name the assignee and the Accounts Manager", s)
	}
}
