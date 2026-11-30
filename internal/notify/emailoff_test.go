package notify

import (
	"context"
	"fmt"
	"net/smtp"
	"sync"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// emailOffCase is one way mail can be not set up, or (on) set up: the saved
// SMTP host and the operator's FERVID_SMTP_ALLOWED_HOSTS.
type emailOffCase struct {
	name    string
	host    string
	allowed []string
	on      bool
}

var emailOffCases = []emailOffCase{
	{name: "blank host", host: "", allowed: []string{"smtp.example.test"}},
	{name: "host saved, empty allowlist", host: "smtp.example.test", allowed: nil},
	{name: "host not on the allowlist", host: "smtp.other.test", allowed: []string{"smtp.example.test"}},
	{name: "allowlisted host (positive control)", host: "smtp.example.test", allowed: []string{"smtp.example.test"}, on: true},
}

// emailOffMailer is the real SMTP mailer for c, with the wire replaced by a
// recorder.
func emailOffMailer(st *store.Store, c emailOffCase) (*SMTPMailer, *[]string) {
	var mu sync.Mutex
	var sent []string
	m := NewSMTPMailer(st, "", c.allowed)
	m.sendMail = func(_ string, _ smtp.Auth, _ string, to []string, _ []byte) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, to...)
		return nil
	}
	return m, &sent
}

func emailOffSettings(t *testing.T, st *store.Store, host string) {
	t.Helper()
	actor, err := st.UserByEmail(context.Background(), "admin@notify.test")
	if err != nil {
		actor = testActor(t, st)
	}
	must(t, st.SetMailSettings(context.Background(), actor, store.MailSettings{
		SMTPHost: host, SMTPPort: 587, SMTPFromName: "Fervid", SMTPFromAddr: "noreply@example.test",
	}))
}

func emailOffOutbox(t *testing.T, st *store.Store) int {
	t.Helper()
	var n int
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox`).Scan(&n))
	return n
}

// While mail is not set up, an event whose rule emails queues nothing; the
// in-app notification is written as always.
func TestEmailOffEventQueuesNoMail(t *testing.T) {
	for _, c := range emailOffCases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			st, req, mgr := submittedFixture(t)
			emailOffSettings(t, st, c.host)
			mailer, _ := emailOffMailer(st, c)
			must(t, NewService(st, mailer).Notify(ctx, EventRequestSubmitted, req))
			if n := inAppCount(t, st, mgr, EventRequestSubmitted); n != 1 {
				t.Fatalf("in-app notifications = %d, want 1", n)
			}
			want := 0
			if c.on {
				want = 1
			}
			if n := emailOffOutbox(t, st); n != want {
				t.Fatalf("emails queued = %d, want %d", n, want)
			}
		})
	}
}

// While mail is not set up, the reminder job queues no email and no digest,
// still writes the in-app reminders and their history, records them as not
// emailed, and keeps each claim, so the next hourly pass does not repeat them.
func TestEmailOffReminderQueuesNoMailAndRecordsNotEmailed(t *testing.T) {
	for _, requests := range []int{1, 2} { // one reminder email; a digest of two
		for _, c := range emailOffCases {
			t.Run(fmt.Sprintf("%d requests, %s", requests, c.name), func(t *testing.T) {
				ctx := context.Background()
				st, reqID, now := reminderSMTPFixture(t)
				if requests == 2 {
					var requester, manager int64
					must(t, st.DB().QueryRow(`SELECT requester_id, manager_id FROM payment_requests WHERE id=?`, reqID).Scan(&requester, &manager))
					insertRequest(t, st, "PR-2026-000702", "pending", requester, manager, now.AddDate(0, 0, -4), nil)
				}
				emailOffSettings(t, st, c.host)
				mailer, sent := emailOffMailer(st, c)
				svc := NewService(st, mailer)
				must(t, svc.RunReminders(ctx, now))
				deliver(t, svc)
				must(t, svc.RunReminders(ctx, now.Add(time.Hour)))
				deliver(t, svc)

				var history, emailed, inApp int
				must(t, st.DB().QueryRow(`SELECT COUNT(*), COALESCE(SUM(json_extract(after_json,'$.emailed')),0) FROM audit_log WHERE action='remind'`).Scan(&history, &emailed))
				must(t, st.DB().QueryRow(`SELECT COUNT(*) FROM notifications WHERE event=?`, EventReminderPending).Scan(&inApp))
				if history != requests || inApp != requests {
					t.Fatalf("history rows %d, in-app reminders %d; want %d each (once per request, not again next pass)", history, inApp, requests)
				}
				if got := reminderLastSent(t, st, reqID); !got.Valid {
					t.Fatal("the reminder's claim was not kept")
				}
				wantMail, wantEmailed := 0, 0
				if c.on {
					wantMail, wantEmailed = 1, requests
				}
				if n := emailOffOutbox(t, st); n != wantMail {
					t.Fatalf("emails queued = %d, want %d", n, wantMail)
				}
				if emailed != wantEmailed {
					t.Fatalf("history rows marked emailed = %d, want %d", emailed, wantEmailed)
				}
				if len(*sent) != wantMail {
					t.Fatalf("emails sent = %d, want %d", len(*sent), wantMail)
				}
			})
		}
	}
}

// Mail already in the outbox while mail is not set up (queued before this
// rule, or just before the host was cleared) is dropped with a reason,
// including mail waiting for a retry: none of it joins the Failed list, and
// none of it goes out in a burst once mail is set up later.
func TestEmailOffWorkerDropsQueuedMail(t *testing.T) {
	for _, c := range emailOffCases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			st := openTestStore(t)
			emailOffSettings(t, st, c.host)
			now := time.Now().UTC()
			must(t, st.EnqueueMail(ctx, store.OutboxMail{From: "f@example.test", To: []string{"a@example.test"}, Subject: "s", Body: "b", Event: "request_approved"}, now))
			must(t, st.EnqueueMail(ctx, store.OutboxMail{From: "f@example.test", To: []string{"b@example.test"}, Subject: "s", Body: "b", Event: "request_approved"}, now.Add(30*time.Minute))) // waiting for a retry
			mailer, sent := emailOffMailer(st, c)
			svc := NewService(st, mailer)
			if err := svc.DeliverQueuedMail(ctx, now); err != nil {
				t.Fatalf("worker pass: %v", err)
			}
			counts := map[string]int{}
			rows, err := st.DB().Query(`SELECT status, last_error FROM mail_outbox`)
			must(t, err)
			defer rows.Close()
			for rows.Next() {
				var status, reason string
				must(t, rows.Scan(&status, &reason))
				counts[status]++
				if status == "dropped" && reason != mailOffReason {
					t.Fatalf("dropped with reason %q, want %q", reason, mailOffReason)
				}
			}
			if c.on {
				if counts["sent"] != 1 || counts["queued"] != 1 || len(*sent) != 1 {
					t.Fatalf("set up: statuses %v, sent %d; want the due one sent and the retry left queued", counts, len(*sent))
				}
				return
			}
			if counts["dropped"] != 2 || len(counts) != 1 || len(*sent) != 0 {
				t.Fatalf("not set up: statuses %v, sent %d; want both dropped, none sent", counts, len(*sent))
			}
			// Set up later: nothing old is left to go out.
			emailOffSettings(t, st, "smtp.example.test")
			later, laterSent := emailOffMailer(st, emailOffCase{allowed: []string{"smtp.example.test"}})
			must(t, NewService(st, later).DeliverQueuedMail(ctx, now.Add(2*time.Hour)))
			if len(*laterSent) != 0 {
				t.Fatalf("after mail was set up, %d old emails went out", len(*laterSent))
			}
		})
	}
}

// emailOffMidPassMailer is the real mailer, except that the first time the
// worker asks whether mail is set up (at the start of a pass, while it is
// not), an admin sets up an allowed host and an email is queued: mail is set
// up mid-pass.
type emailOffMidPassMailer struct {
	*SMTPMailer
	t     *testing.T
	calls int
}

func (m *emailOffMidPassMailer) SetUp(app store.MailSettings) bool {
	on := m.SMTPMailer.SetUp(app)
	m.calls++
	if m.calls == 1 {
		emailOffSettings(m.t, m.st, "smtp.example.test")
		must(m.t, m.st.EnqueueMail(context.Background(), store.OutboxMail{From: "f@example.test", To: []string{"new@example.test"},
			Subject: "s", Body: "b", Event: "request_approved"}, time.Now().UTC()))
	}
	return on
}

// A pass that starts while mail is off drops nothing once mail is set up
// mid-pass: the email it claims then, and the one queued just after the set
// up, stay queued for the next pass to send.
func TestEmailOffSetUpMidPassDropsNothing(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	emailOffSettings(t, st, "")
	now := time.Now().UTC()
	must(t, st.EnqueueMail(ctx, store.OutboxMail{From: "f@example.test", To: []string{"old@example.test"}, Subject: "s", Body: "b", Event: "request_approved"}, now))
	mailer, sent := emailOffMailer(st, emailOffCase{allowed: []string{"smtp.example.test"}})
	svc := NewService(st, &emailOffMidPassMailer{SMTPMailer: mailer, t: t})
	must(t, svc.DeliverQueuedMail(ctx, now))
	var queued, dropped int
	must(t, st.DB().QueryRow(`SELECT COUNT(*) FILTER (WHERE status='queued'), COUNT(*) FILTER (WHERE status='dropped') FROM mail_outbox`).Scan(&queued, &dropped))
	if dropped != 0 || queued != 2 {
		t.Fatalf("after mail was set up mid-pass: %d queued, %d dropped; want 2 queued, 0 dropped", queued, dropped)
	}
	// The next pass sends both.
	must(t, svc.DeliverQueuedMail(ctx, time.Now().UTC()))
	if len(*sent) != 2 {
		t.Fatalf("next pass sent %d emails, want 2", len(*sent))
	}
}

// emailOffWrapped is a mailer wrapped by another type, as a logging or
// metrics wrapper would be. It gets the gate from the Mailer it embeds.
type emailOffWrapped struct{ Mailer }

// A mailer wrapped in another type keeps the gate: with no host saved, an
// event queues no email through it (positive control: an allowlisted host).
func TestEmailOffWrappedMailerKeepsTheGate(t *testing.T) {
	for _, c := range []emailOffCase{emailOffCases[0], emailOffCases[3]} {
		t.Run(c.name, func(t *testing.T) {
			st, req, _ := submittedFixture(t)
			emailOffSettings(t, st, c.host)
			mailer, _ := emailOffMailer(st, c)
			must(t, NewService(st, emailOffWrapped{mailer}).Notify(context.Background(), EventRequestSubmitted, req))
			want := 0
			if c.on {
				want = 1
			}
			if n := emailOffOutbox(t, st); n != want {
				t.Fatalf("emails queued = %d, want %d", n, want)
			}
		})
	}
}
