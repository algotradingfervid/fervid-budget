package notify

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r4mailMailer records the subject of every email it sends, in order, and
// runs onFirst once, during the first send, so a test can queue an email
// while the worker's pass is under way.
type r4mailMailer struct {
	mu       sync.Mutex
	subjects []string
	onFirst  func()
}

// SetUp is true: this fake stands in for a mail server that is set up.
func (*r4mailMailer) SetUp(store.MailSettings) bool { return true }

func (m *r4mailMailer) Send(_ context.Context, msg Message) error {
	m.mu.Lock()
	first := len(m.subjects) == 0
	m.subjects = append(m.subjects, msg.Subject)
	m.mu.Unlock()
	if first && m.onFirst != nil {
		m.onFirst()
	}
	return nil
}

// r4mailQueue queues n emails about no request for event, due at due, with
// subjects prefix-0, prefix-1 and so on.
func r4mailQueue(t *testing.T, st *store.Store, event, prefix string, n int, due time.Time) {
	t.Helper()
	for i := range n {
		must(t, st.EnqueueMail(t.Context(), store.OutboxMail{From: "no@reply.test", To: []string{"x@test"},
			Subject: prefix + "-" + itoa(int64(i)), Body: "b", Event: event}, due))
	}
}

// r4mailReset creates a live reset token for a new user and queues its email
// with subject "RESET".
func r4mailReset(t *testing.T, st *store.Store, svc *Service, email string) {
	t.Helper()
	uid := mustUser(t, st, email, "Resetting User", "data_entry")
	hash := "r4mail-" + email
	must(t, st.CreatePasswordReset(t.Context(), uid, hash, time.Now()))
	must(t, svc.QueueResetMail(t.Context(), hash, Message{From: "no@reply.test", To: []string{email}, Subject: "RESET", Body: "link"}))
}

// JOB-01 (R4-6): a password reset asked for while the worker drains a
// reminder burst goes out within the next 100 sends, in the same pass, not
// after the whole burst.
func TestR4MailResetQueuedMidBurstIsSentWithinAHundred(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	start := time.Now().UTC()
	r4mailQueue(t, st, EventReminderPending, "REMIND", 250, start)
	m := &r4mailMailer{}
	svc := NewService(st, m)
	m.onFirst = func() { r4mailReset(t, st, svc, "reset-burst@test") }
	must(t, svc.DeliverQueuedMail(ctx, start))
	at := -1
	for i, s := range m.subjects {
		if s == "RESET" {
			at = i
		}
	}
	if at < 0 || at > mailPassBatch {
		t.Fatalf("reset email sent at position %d of %d, want within the first %d+1 sends", at, len(m.subjects), mailPassBatch)
	}
	if len(m.subjects) != 251 {
		t.Fatalf("pass sent %d emails, want all 251", len(m.subjects))
	}
	// Positive control: the burst itself still goes out first in, first out.
	var burst []string
	for _, s := range m.subjects {
		if s != "RESET" {
			burst = append(burst, s)
		}
	}
	for i, s := range burst {
		if s != "REMIND-"+itoa(int64(i)) {
			t.Fatalf("burst order broken at %d: %q", i, s)
		}
	}
}

// JOB-01 (R4-6): among emails already due, password resets and urgent-request
// mail are claimed ahead of the rest, even when queued after them.
func TestR4MailResetAndUrgentGoAheadOfTheQueue(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	start := time.Now().UTC()
	r4mailQueue(t, st, EventRequestApproved, "NORMAL", 3, start.Add(-time.Minute))
	r4mailQueue(t, st, EventRequestUrgent, "URGENT", 1, start.Add(-time.Second))
	m := &r4mailMailer{}
	svc := NewService(st, m)
	r4mailReset(t, st, svc, "reset-ahead@test")
	must(t, svc.DeliverQueuedMail(ctx, time.Now().UTC().Add(time.Second)))
	want := "URGENT-0,RESET,NORMAL-0,NORMAL-1,NORMAL-2"
	if got := strings.Join(m.subjects, ","); got != want {
		t.Fatalf("send order = %s, want %s", got, want)
	}
}

// JOB-01 (R4-6): a flood of urgent mail does not hold normal mail back for
// ever: one claim in five takes the oldest normal email.
func TestR4MailUrgentFloodDoesNotStarveNormalMail(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	start := time.Now().UTC()
	r4mailQueue(t, st, EventRequestApproved, "NORMAL", 3, start)
	for i := range 40 { // 40 requests marked urgent, one email each
		must(t, st.EnqueueMail(ctx, store.OutboxMail{To: []string{"x@test"}, Subject: "URGENT-" + itoa(int64(i)),
			Event: EventRequestUrgent, RequestID: int64(1000 + i)}, start))
	}
	m := &r4mailMailer{}
	must(t, NewService(st, m).DeliverQueuedMail(ctx, start))
	var normalAt []int
	for i, s := range m.subjects {
		if strings.HasPrefix(s, "NORMAL-") {
			normalAt = append(normalAt, i)
		}
	}
	if len(normalAt) != 3 || normalAt[0] != normalMailEvery-1 || normalAt[1] != 2*normalMailEvery-1 || normalAt[2] != 3*normalMailEvery-1 {
		t.Fatalf("normal emails sent at %v of %d, want every %dth claim", normalAt, len(m.subjects), normalMailEvery)
	}
	// Positive control: priority mail still takes the other claims.
	for i := range normalMailEvery - 1 {
		if !strings.HasPrefix(m.subjects[i], "URGENT-") {
			t.Fatalf("claim %d sent %q, want urgent mail first", i+1, m.subjects[i])
		}
	}
}

// INT-02 (R4-7): request links use the operator's FERVID_BASE_URL when it is
// set, whatever base URL is saved; without it they use the saved one.
func TestR4MailLinksUseTheOperatorBaseURL(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "mgr@test", "Manav", "admin")
	id := insertRequest(t, st, "PR-2026-000401", "pending", requester, manager, time.Now().UTC(), nil)
	req, err := st.Request(ctx, id)
	must(t, err)
	link := func(saved, operator string) string {
		t.Helper()
		must(t, st.SetMailSettings(ctx, actor, store.MailSettings{SMTPHost: "smtp.test", SMTPFromAddr: "no@reply.test", BaseURL: saved}))
		app, err := st.GetMailSettings(ctx)
		must(t, err)
		svc := NewService(st, &fakeMailer{})
		svc.SetLinkBase(operator)
		v, err := svc.newRequestView(ctx, req, app)
		must(t, err)
		return v.Link
	}
	path := "/requests/" + itoa(id)
	if got := link("", "https://budget.example.test"); got != "https://budget.example.test"+path {
		t.Fatalf("blank saved base with FERVID_BASE_URL: link %q", got)
	}
	if got := link("https://stored.example.test", "https://budget.example.test"); got != "https://budget.example.test"+path {
		t.Fatalf("FERVID_BASE_URL set: link %q, want the operator's", got)
	}
	// Positive control: without FERVID_BASE_URL the saved base is used.
	if got := link("https://stored.example.test", ""); got != "https://stored.example.test"+path {
		t.Fatalf("no FERVID_BASE_URL: link %q, want the saved base", got)
	}
}

// INT-03 (R4-7): a From name with RFC 5322 specials (a comma, a colon) or in
// another script is quoted or encoded, so the header parses as one mailbox
// with the sender's name and address, on the stored email and on the wire.
func TestR4MailFromNameWithSpecialsParsesAsOneMailbox(t *testing.T) {
	for _, name := range []string{"Fervid Budget, Finance", "Accounts: Fervid", "फ़र्विड बजट, वित्त", "Fervid (Budget); team@x"} {
		from := FromHeader(store.MailSettings{SMTPFromName: name, SMTPFromAddr: "noreply@example.com"})
		for _, header := range []string{from, r4mailWireFrom(t, from)} {
			addr, err := mail.ParseAddress(header)
			if err != nil {
				t.Fatalf("From name %q: header %q does not parse: %v", name, header, err)
			}
			if addr.Name != name || addr.Address != "noreply@example.com" {
				t.Fatalf("From name %q: header %q parses as %q <%s>", name, header, addr.Name, addr.Address)
			}
		}
	}
	// Positive control: with no name the header is the bare address.
	if got := FromHeader(store.MailSettings{SMTPFromAddr: "noreply@example.com"}); got != "noreply@example.com" {
		t.Fatalf("From without a name = %q", got)
	}
}

// r4mailWireFrom is the From header buildRFC822 writes for from, unfolded.
func r4mailWireFrom(t *testing.T, from string) string {
	t.Helper()
	wire := buildRFC822(Message{From: from, To: []string{"a@test"}, Subject: "s", Body: "b"}, time.Now(), "<t@x.test>")
	msg, err := mail.ReadMessage(strings.NewReader(wire))
	must(t, err)
	return msg.Header.Get("From")
}

// JOB-01 (R4-6): when a long pass looks again for new mail, an email that
// failed earlier in the pass is not due yet: its retry wait runs from the
// failure, not from the pass's start.
func TestR4MailLongPassDoesNotRetryWhatItJustFailed(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	// The pass's clock is two hours behind the wall clock, as a pass that has
	// been sending for two hours would be when it looks again.
	start := time.Now().UTC().Add(-2 * time.Hour)
	r4mailQueue(t, st, EventRequestApproved, "DOWN", mailPassBatch+20, start)
	svc := NewService(st, &fakeMailer{err: errors.New("smtp down")})
	if err := svc.DeliverQueuedMail(ctx, start); err == nil {
		t.Fatal("failed sends were not reported")
	}
	var tried, retried int
	must(t, st.DB().QueryRow(`SELECT COUNT(*), COUNT(*) FILTER (WHERE attempts<>1) FROM mail_outbox`).Scan(&tried, &retried))
	if tried != mailPassBatch+20 || retried != 0 {
		t.Fatalf("%d emails, %d of them tried more than once in one pass; want each tried once", tried, retried)
	}
}
