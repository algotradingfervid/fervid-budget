package notify

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// request_verbal_approval fires while the request is still pending, and it is
// addressed to Accounts as well as the approver: Accounts may pay on it now.
// The pending/approved split in audienceFor belongs to request_urgent only, so
// it must not drop Accounts here. The rule is read as seeded, so the seeded
// flags and the audience rule are checked together.
func TestVerbalApprovalOnAPendingRequestReachesTheApproverAndAccounts(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	cfg, err := st.NotificationSetting(ctx, EventRequestVerbalApproval)
	if err != nil {
		t.Fatalf("seeded %s rule: %v", EventRequestVerbalApproval, err)
	}
	req := store.Request{RequesterID: 1, ManagerID: 2, Status: "pending"}
	if got, want := resolveInAppUsers(EventRequestVerbalApproval, cfg, req, []int64{5, 6}), []int64{2, 5, 6}; !reflect.DeepEqual(got, want) {
		t.Fatalf("in-app recipients = %v, want the approver and the Accounts group %v", got, want)
	}
	v := RequestView{Status: "pending", RequesterEmail: "req@test", ManagerEmail: "mgr@test"}
	to, cc := resolveRecipients(EventRequestVerbalApproval, cfg, store.MailSettings{ManagementRecipients: "boss@test"}, v, []string{"acct@test"})
	if want := []string{"mgr@test", "acct@test"}; !reflect.DeepEqual(to, want) {
		t.Fatalf("email To = %v, want %v", to, want)
	}
	if len(cc) != 0 {
		t.Fatalf("email Cc = %v, want nobody copied", cc)
	}
}

// approval_to_record tells the approver, never the requester (V-req-27),
// once Accounts has acted on the verbal approval (the request is then
// processing).
func TestApprovalToRecordReachesTheApproverOnly(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	cfg, err := st.NotificationSetting(ctx, EventApprovalToRecord)
	if err != nil {
		t.Fatalf("seeded %s rule: %v", EventApprovalToRecord, err)
	}
	req := store.Request{RequesterID: 1, ManagerID: 2, Status: "processing"}
	if got, want := resolveInAppUsers(EventApprovalToRecord, cfg, req, []int64{5, 6}), []int64{2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("in-app recipients = %v, want the approver alone %v", got, want)
	}
}

// An unpaid reservation taken on a verbal approval is the holder's to chase:
// the record-approval reminder must not take it first and, by stamping
// reminder_last_sent, starve the stale-reservation reminder.
func TestRunRemindersChasesTheHolderOfAnUnpaidVerbalReservation(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "vr-req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "vr-mgr@test", "Manav", "admin")
	acct := mustUser(t, st, "vr-acct@test", "Anil", "data_entry")
	grantAccounts(t, st, acct)
	now := time.Date(2026, 7, 25, 9, 0, 0, 0, time.UTC)
	taken := now.AddDate(0, 0, -5)
	reqID := insertRequest(t, st, "PR-2026-000801", "processing", requester, manager, now.AddDate(0, 0, -9), &taken)
	if _, err := st.DB().ExecContext(ctx, `UPDATE payment_requests SET processing_by=?, urgent=1, paid_on_verbal=1, verbal_checked_by=?,
		approved_amount=amount, approved_by=manager_id, approved_at=? WHERE id=?`, acct, acct, taken.UTC(), reqID); err != nil {
		t.Fatal(err)
	}
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderApprovalToRecord, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "Reminder: {{number}}", BodyTemplate: "b"})
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventReminderStaleReservation, EmailEnabled: true, IncludeAccounts: true,
		SubjectTemplate: "Still reserved: {{number}}", BodyTemplate: "b"})

	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	must(t, svc.RunReminders(ctx, now))
	deliver(t, svc)

	msgs := mailer.messages()
	if len(msgs) != 1 || !strings.HasPrefix(msgs[0].Subject, "Still reserved") {
		subjects := []string{}
		for _, m := range msgs {
			subjects = append(subjects, m.Subject)
		}
		t.Fatalf("reminder emails = %q, want only the stale-reservation one", subjects)
	}
	if got := strings.Join(msgs[0].To, ","); got != "vr-acct@test" {
		t.Fatalf("stale-reservation reminder To = %q, want the holder", got)
	}
}
