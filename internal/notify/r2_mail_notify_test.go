package notify

import (
	"bufio"
	"context"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r2MailWire sends msg through an SMTPMailer whose transport is replaced, and
// returns the bytes it would have put on the wire.
func r2MailWire(t *testing.T, msg Message) string {
	t.Helper()
	ctx := context.Background()
	st := openTestStore(t)
	must(t, st.SetMailSettings(ctx, testActor(t, st), store.MailSettings{SMTPHost: "smtp.example.test", SMTPPort: 587, SMTPFromAddr: "noreply@fervid.example"}))
	m := NewSMTPMailer(st, "", []string{"smtp.example.test"})
	var wire []byte
	m.sendMail = func(_ string, _ smtp.Auth, _ string, _ []string, b []byte) error {
		wire = b
		return nil
	}
	must(t, m.Send(ctx, msg))
	return string(wire)
}

// r2MailHeaders unfolds the header block of a wire message into name: value.
func r2MailHeaders(t *testing.T, wire string) (map[string]string, []string) {
	t.Helper()
	head, _, ok := strings.Cut(wire, "\r\n\r\n")
	if !ok {
		t.Fatalf("no header/body separator:\n%s", wire)
	}
	lines := strings.Split(head, "\r\n")
	msg, err := mail.ReadMessage(strings.NewReader(wire))
	if err != nil {
		t.Fatalf("message does not parse: %v\n%s", err, wire)
	}
	out := map[string]string{}
	for k := range msg.Header {
		out[k] = msg.Header.Get(k)
	}
	return out, lines
}

// INT-04: every email carries a Date and a unique Message-ID, which many
// receiving servers require before they accept or trust a message.
func TestR2MailHasDateAndMessageID(t *testing.T) {
	before := time.Now().Add(-time.Second)
	wire := r2MailWire(t, Message{From: "Fervid <noreply@fervid.example>", To: []string{"a@x.test"}, Subject: "Hi", Body: "b"})
	h, _ := r2MailHeaders(t, wire)
	date, err := mail.ParseDate(h["Date"])
	if err != nil {
		t.Fatalf("Date %q does not parse: %v\n%s", h["Date"], err, wire)
	}
	if date.Before(before.Truncate(time.Second)) || date.After(time.Now().Add(time.Second)) {
		t.Fatalf("Date = %v, want about now", date)
	}
	id := h["Message-Id"]
	if !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, "@fervid.example>") {
		t.Fatalf("Message-ID = %q, want <...@fervid.example>", id)
	}
	again, _ := r2MailHeaders(t, r2MailWire(t, Message{From: "noreply@fervid.example", To: []string{"a@x.test"}, Subject: "Hi"}))
	if again["Message-Id"] == id {
		t.Fatalf("two emails share Message-ID %q", id)
	}
}

// INT-12: a long subject (a Hindi payee name Q-encodes to several times its
// length) is folded, so no header line goes over the 998-byte limit, and it
// still decodes to the same text. A long To list is folded too.
func TestR2MailLongHeadersAreFolded(t *testing.T) {
	subject := "PR-2026-000123 needs your approval — ₹12,34,567.00 to " + strings.Repeat("श्री गणेश ट्रेडर्स प्राइवेट लिमिटेड ", 12)
	var to []string
	for i := 0; i < 60; i++ {
		to = append(to, "accounts.person"+strings.Repeat("x", i%7)+"@example.test")
	}
	wire := r2MailWire(t, Message{From: "noreply@fervid.example", To: to, Subject: subject, Body: "b"})
	h, lines := r2MailHeaders(t, wire)
	for _, line := range lines {
		if len(line) > 998 {
			t.Fatalf("header line of %d bytes: %.80q...", len(line), line)
		}
		// An encoded-word is up to 75 bytes; with "Subject: " that is 84.
		if len(line) > 90 {
			t.Fatalf("header line of %d bytes not folded: %q", len(line), line)
		}
	}
	got, err := new(mime.WordDecoder).DecodeHeader(h["Subject"])
	if err != nil || got != subject {
		t.Fatalf("decoded Subject = %q (%v), want %q", got, err, subject)
	}
	addrs, err := mail.ParseAddressList(h["To"])
	if err != nil || len(addrs) != len(to) {
		t.Fatalf("To parses to %d addresses (%v), want %d", len(addrs), err, len(to))
	}
	// Positive control: a short header stays on one line, exactly as before.
	short := r2MailWire(t, Message{From: "noreply@fervid.example", To: []string{"a@x.test"}, Subject: "Hi there", Body: "b"})
	if !strings.Contains(short, "\r\nSubject: Hi there\r\n") || !strings.Contains(short, "\r\nTo: a@x.test\r\n") {
		t.Fatalf("short headers changed:\n%s", short)
	}
}

// r2MailQuitServer answers one SMTP session that accepts the message and then
// hangs up on QUIT without a reply, or, with refuseData set, refuses DATA.
func r2MailQuitServer(conn net.Conn, refuseData bool) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	write := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
	write("220 fake ESMTP")
	inData := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if inData {
			if line == "." {
				inData = false
				write("250 queued as 1")
			}
			continue
		}
		switch cmd := strings.ToUpper(line); {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			write("250 fake")
		case strings.HasPrefix(cmd, "MAIL FROM"), strings.HasPrefix(cmd, "RCPT TO"):
			write("250 ok")
		case cmd == "DATA" && refuseData:
			write("554 no")
		case cmd == "DATA":
			inData = true
			write("354 go ahead")
		case cmd == "QUIT":
			return // hang up: the client reads EOF
		default:
			write("500 unknown")
		}
	}
}

// JOB-02: once the server has accepted the message (250 after DATA), the
// email is sent; a QUIT that fails afterwards is logged, not a failed send,
// so the worker does not send it again.
func TestR2MailQuitFailureAfterAcceptanceIsSent(t *testing.T) {
	run := func(refuseData bool) error {
		clientConn, serverConn := net.Pipe()
		go r2MailQuitServer(serverConn, refuseData)
		client, err := smtp.NewClient(clientConn, "fake.test")
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		return deliverSMTP(t.Context(), client, nil, "no@reply.test", []string{"a@test"}, []byte("Subject: s\r\n\r\nb\r\n"))
	}
	if err := run(false); err != nil {
		t.Fatalf("deliver with QUIT failing after 250 = %v, want sent", err)
	}
	// Control: a refused DATA is still a failed send.
	if err := run(true); err == nil {
		t.Fatal("deliver with DATA refused = nil, want an error")
	}
}

// QUA-10: {{submitted_on}} and {{processing_on}} are the local day the
// screens show, not the UTC day.
func TestR2MailDatesUseLocalTime(t *testing.T) {
	saved := time.Local
	time.Local = time.FixedZone("IST", 5*60*60+30*60)
	t.Cleanup(func() { time.Local = saved })
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	requester := mustUser(t, st, "req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "mgr@test", "Manav", "admin")
	// 01:30 IST on 28 November is 20:00 UTC on 27 November.
	submitted := time.Date(2026, 11, 27, 20, 0, 0, 0, time.UTC)
	processing := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) // 17:30 IST, same day either way
	id := insertRequest(t, st, "PR-2026-000001", "processing", requester, manager, submitted, &processing)
	enableEvent(t, st, actor, store.NotificationSetting{Event: EventRequestSubmitted, EmailEnabled: true, IncludeManager: true,
		SubjectTemplate: "{{number}}", BodyTemplate: "submitted on {{submitted_on}}, processing on {{processing_on}}"})
	mailer := &fakeMailer{}
	svc := NewService(st, mailer)
	req, err := st.Request(ctx, id)
	must(t, err)
	must(t, svc.Notify(ctx, EventRequestSubmitted, req))
	deliver(t, svc)
	msgs := mailer.messages()
	if len(msgs) != 1 {
		t.Fatalf("emails = %d, want 1", len(msgs))
	}
	if want := "submitted on 2026-11-28, processing on 2026-11-28"; msgs[0].Body != want {
		t.Fatalf("body = %q, want %q", msgs[0].Body, want)
	}
}

// USR-14 / R2-16: the paid notification gives the gross, what was
// transferred to the bank and what was deducted, not the gross alone.
func TestR2MailPaidNotificationShowsBankAndDeductions(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	requester := mustUser(t, st, "req@test", "Rhea", "data_entry")
	manager := mustUser(t, st, "mgr@test", "Manav", "admin")
	accountant := mustUser(t, st, "acc@test", "Asha", "admin")
	acc, err := st.UserByID(ctx, accountant)
	must(t, err)
	reqID := insertRequest(t, st, "PR-2026-000003", "approved", requester, manager, time.Now().UTC(), nil)
	_, err = st.DB().ExecContext(ctx, `UPDATE payment_requests SET amount=10000000, approved_amount=10000000, approved_by=?, approved_at=CURRENT_TIMESTAMP,
		treatment='recoverable', type='employee_advance', recoverable_category='other' WHERE id=?`, manager, reqID)
	must(t, err)
	must(t, st.ReserveRequest(ctx, acc, reqID))
	payID, err := historicalSettlement(ctx, st, acc, reqID, store.PaymentInput{PaidOn: "2026-07-20", Amount: 10000000, VendorPayee: "Acme", PaymentMode: "bank_transfer", ReferenceNo: "R2-MAIL-TDS"}, "settled", "", nil)
	must(t, err)
	_, err = st.DB().ExecContext(ctx, `INSERT INTO payment_deductions(payment_id,kind,section,rate,amount) VALUES(?,'tds','194C','2',200000)`, payID)
	must(t, err)
	_, err = st.DB().ExecContext(ctx, `UPDATE payments SET deductions_total=200000 WHERE id=?`, payID)
	must(t, err)

	svc := NewService(st, &fakeMailer{})
	req, err := st.Request(ctx, reqID)
	must(t, err)
	must(t, svc.Notify(ctx, EventPaymentSettled, req))
	rows, err := st.ListNotifications(ctx, store.NotificationFilter{UserID: requester})
	must(t, err)
	if len(rows) != 1 {
		t.Fatalf("requester notifications = %d, want 1", len(rows))
	}
	body := rows[0].Body
	for _, want := range []string{"₹1,00,000.00", "Transferred to the bank: ₹98,000.00", "Deducted: ₹2,000.00 TDS"} {
		if !strings.Contains(body, want) {
			t.Fatalf("paid notification missing %q:\n%s", want, body)
		}
	}
	// With no deductions the email says so plainly.
	out, err := renderTemplate("{{bank_amount}} / {{deductions}}", RequestView{PaidAmount: 500000, BankAmount: 500000})
	must(t, err)
	if out != "₹5,000.00 / none" {
		t.Fatalf("render with no deductions = %q", out)
	}
}
