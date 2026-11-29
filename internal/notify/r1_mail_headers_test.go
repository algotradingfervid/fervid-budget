package notify

import (
	"bufio"
	"net"
	"net/smtp"
	"slices"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// INT-03: a sender name holding a line break cannot add a header, whether it
// arrives through the saved settings (FromHeader) or straight into a Message
// (buildRFC822, which the test-email form also feeds).
func TestR1MailSenderNameCannotInjectAHeader(t *testing.T) {
	from := FromHeader(store.MailSettings{SMTPFromName: "Fervid\r\nBcc: spy@evil.test", SMTPFromAddr: "no@reply.test"})
	if strings.ContainsAny(from, "\r\n") {
		t.Fatalf("FromHeader = %q, want no line breaks", from)
	}
	if from != `"FervidBcc: spy@evil.test" <no@reply.test>` {
		t.Fatalf("FromHeader = %q", from)
	}
	if got := FromHeader(store.MailSettings{SMTPFromName: `Fervid "Budget" <x@y>`, SMTPFromAddr: "no@reply.test"}); got != `"Fervid Budget x@y" <no@reply.test>` {
		t.Fatalf("FromHeader with address delimiters = %q", got)
	}
	// Positive control: an ordinary name is written as net/mail quotes it
	// (ruling R4-7).
	if got := FromHeader(store.MailSettings{SMTPFromName: "Fervid Budget", SMTPFromAddr: "no@reply.test"}); got != `"Fervid Budget" <no@reply.test>` {
		t.Fatalf(`FromHeader = %q, want "Fervid Budget" <no@reply.test>`, got)
	}

	wire := buildRFC822(Message{From: "Fervid\r\nBcc: spy@evil.test <no@reply.test>", To: []string{"a@test\r\nBcc: spy2@evil.test"}, Subject: "s", Body: "b"}, time.Now(), "<t@x.test>")
	for _, line := range strings.Split(wire, "\r\n") {
		if strings.HasPrefix(line, "Bcc:") {
			t.Fatalf("an injected header reached the wire:\n%s", wire)
		}
	}
}

// INT-04: one malformed address on the management list (saved before the list
// was checked) is skipped; the approval email still goes to everyone else.
func TestR1MailInvalidManagementAddressIsSkippedNotFatal(t *testing.T) {
	cfg := store.NotificationSetting{Event: EventRequestApproved, IncludeRequester: true, IncludeAccounts: true}
	v := RequestView{Status: "approved", RequesterEmail: "req@test"}
	to, cc := resolveRecipients(EventRequestApproved, cfg, store.MailSettings{ManagementRecipients: "boss@test, not an address, cfo@test"}, v, []string{"acct@test"})
	if !slices.Equal(to, []string{"req@test", "acct@test"}) {
		t.Fatalf("To = %v", to)
	}
	if !slices.Equal(cc, []string{"boss@test", "cfo@test"}) {
		t.Fatalf("Cc = %v, want the two valid management addresses", cc)
	}
}

// fakeSMTPServer answers one SMTP session on conn, refusing RCPT for the
// addresses in refuse, and reports the recipients it accepted and whether the
// message data arrived.
func fakeSMTPServer(conn net.Conn, refuse []string, result chan<- []string) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	write := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
	write("220 fake ESMTP")
	var accepted []string
	inData := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			result <- accepted
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if inData {
			if line == "." {
				inData = false
				accepted = append(accepted, "DATA")
				write("250 queued")
			}
			continue
		}
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			write("250 fake")
		case strings.HasPrefix(cmd, "MAIL FROM"):
			write("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO"):
			addr := strings.Trim(line[len("RCPT TO:"):], "<> ")
			if slices.Contains(refuse, addr) {
				write("550 no such user")
				continue
			}
			accepted = append(accepted, addr)
			write("250 ok")
		case cmd == "DATA":
			inData = true
			write("354 go ahead")
		case cmd == "QUIT":
			write("221 bye")
			result <- accepted
			return
		default:
			write("500 unknown")
		}
	}
}

func deliverThroughFake(t *testing.T, refuse, to []string) (error, []string) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	result := make(chan []string, 1)
	go fakeSMTPServer(serverConn, refuse, result)
	client, err := smtp.NewClient(clientConn, "fake.test")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	err = deliverSMTP(t.Context(), client, nil, "no@reply.test", to, []byte("Subject: s\r\n\r\nb\r\n"))
	clientConn.Close()
	return err, <-result
}

// INT-04 at the transport: a recipient the server refuses is skipped and the
// message goes to the others; it fails only when every recipient is refused.
func TestR1MailRefusedRecipientIsSkippedAtTheServer(t *testing.T) {
	err, got := deliverThroughFake(t, []string{"gone@test"}, []string{"a@test", "gone@test", "b@test"})
	if err != nil {
		t.Fatalf("deliver = %v, want the message sent to the other recipients", err)
	}
	if !slices.Equal(got, []string{"a@test", "b@test", "DATA"}) {
		t.Fatalf("server saw %v, want a@test and b@test then the message", got)
	}
	err, got = deliverThroughFake(t, []string{"gone@test"}, []string{"gone@test"})
	if err == nil || slices.Contains(got, "DATA") {
		t.Fatalf("deliver with every recipient refused = %v (server saw %v), want an error and no message", err, got)
	}
}
