// This file sends email. The SMTP mailer talks TLS only (port 587 with
// STARTTLS or port 465), and only to a host the operator has allowed and that
// resolves to a public address, because the SMTP password goes wherever the
// admin-editable host setting points.

package notify

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"fervidbudget/internal/store"
)

// Message is one email: a From header, To and Cc addresses, a subject and a
// plain-text body.
type Message struct {
	From    string
	To      []string
	Cc      []string
	Subject string
	Body    string
}

// Mailer sends one email. SMTPMailer is the real one; tests substitute fakes.
// SetUp reports whether it sends at all with the saved settings app
// (MailSetUp): while it does not, no email is queued.
type Mailer interface {
	Send(ctx context.Context, msg Message) error
	SetUp(app store.MailSettings) bool
}

// SMTPMailer is the real transport. Host, port, username and from-address are
// admin-editable data in app_settings; the password is not — it comes from the
// environment via config.SMTPPassword and is never persisted or logged.
type SMTPMailer struct {
	st           *store.Store
	password     string
	allowedHosts []string
	// sendMail is injectable so the message the transport would put on the wire
	// can be asserted without opening a socket.
	sendMail func(addr string, a smtp.Auth, from string, to []string, msg []byte) error
}

// NewSMTPMailer builds the SMTP transport. allowedHosts is the operator's
// FERVID_SMTP_ALLOWED_HOSTS list and is required: Send refuses any host not on
// it, so a mailer built without the list can never deliver anything.
func NewSMTPMailer(st *store.Store, password string, allowedHosts []string) *SMTPMailer {
	return &SMTPMailer{st: st, password: password, allowedHosts: allowedHosts}
}

// Send delivers msg using the SMTP settings currently saved by the admin. It
// fails when no host is set or the host is not on the operator's allowlist,
// does nothing when there are no recipients, uses port 587 when none is set,
// and signs in with the environment's SMTP password only when a username is
// set.
func (m *SMTPMailer) Send(ctx context.Context, msg Message) error {
	app, err := m.st.GetMailSettings(ctx)
	if err != nil {
		return err
	}
	if !m.SetUp(app) {
		if strings.TrimSpace(app.SMTPHost) == "" {
			return errors.New("smtp host is not configured")
		}
		return errors.New("SMTP host is not in the operator allowlist")
	}
	port := app.SMTPPort
	if port == 0 {
		port = 587
	}
	recipients := append(append([]string{}, msg.To...), msg.Cc...)
	if len(recipients) == 0 {
		return nil
	}
	var auth smtp.Auth
	if strings.TrimSpace(app.SMTPUsername) != "" {
		auth = smtp.PlainAuth("", app.SMTPUsername, m.password, app.SMTPHost)
	}
	addr := fmt.Sprintf("%s:%d", app.SMTPHost, port)
	from := envelopeAddr(app.SMTPFromAddr, msg.From)
	id, err := newMessageID(from)
	if err != nil {
		return err
	}
	wire := []byte(buildRFC822(msg, time.Now(), id))
	if m.sendMail != nil {
		return m.sendMail(addr, auth, from, recipients, wire)
	}
	return sendTLSMail(ctx, app.SMTPHost, port, auth, from, recipients, wire)
}

// newMessageID is a fresh, unique Message-ID in the sender's domain
// ("<hex@example.com>"), or in "localhost" when the sender has none.
func newMessageID(from string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	domain := "localhost"
	if _, d, ok := strings.Cut(from, "@"); ok && d != "" {
		domain = d
	}
	return "<" + hex.EncodeToString(b) + "@" + domain + ">", nil
}

// buildRFC822 writes the message headers and body in email wire format,
// dated date and identified by messageID; many receiving servers refuse or
// mark as spam a message with neither (INT-04).
//
// Line breaks are removed from every header value it writes, so no value —
// the admin's sender name, an address typed on the test-email form — can end
// its header and start another (INT-03). Long values are then folded at
// spaces, so no line goes over the 998-byte limit (INT-12).
func buildRFC822(msg Message, date time.Time, messageID string) string {
	var b strings.Builder
	writeHeader(&b, "Date", date.Format(time.RFC1123Z))
	writeHeader(&b, "Message-ID", messageID)
	writeHeader(&b, "From", encodeFromHeader(msg.From))
	writeHeader(&b, "To", strings.Join(msg.To, ", "))
	if len(msg.Cc) > 0 {
		writeHeader(&b, "Cc", strings.Join(msg.Cc, ", "))
	}
	// Header text must be ASCII unless the server negotiated SMTPUTF8, which
	// net/smtp does only when the server offers it — and every default subject
	// carries a ₹ or an em dash. An RFC 2047 encoded-word is readable by every
	// MTA and client; QEncoding leaves an all-ASCII subject untouched.
	writeHeader(&b, "Subject", mime.QEncoding.Encode("utf-8", msg.Subject))
	b.WriteString("MIME-Version: 1.0\r\n")
	// UTF-8 matters: every amount in this product carries a ₹.
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	// A body line can be thousands of bytes (a long purpose, in an Indian
	// script). Quoted-printable keeps every line within 76 bytes, far under
	// SMTP's 998, and any reader decodes it back (INT-06, ruling R3-17).
	b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
	qp := quotedprintable.NewWriter(&b)
	qp.Write([]byte(msg.Body)) // a strings.Builder never fails a write
	qp.Close()
	return b.String()
}

// oneLine removes carriage returns and line feeds from a header value.
func oneLine(v string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(v)
}

// foldWidth is the line length RFC 5322 recommends; a header is folded at
// the last space before it.
const foldWidth = 78

// writeHeader writes "name: value" on one line, or folded onto continuation
// lines (CRLF then a space) at spaces when it is longer than foldWidth. An
// encoded subject is a run of encoded-words of at most 75 bytes separated by
// spaces, so it always folds within the limit; a single word longer than a
// line is left whole. Runs of spaces count as one, so a continuation line is
// never only whitespace.
func writeHeader(b *strings.Builder, name, value string) {
	start := name + ":"
	line := start
	for _, word := range strings.Split(oneLine(value), " ") {
		if word == "" {
			continue
		}
		if len(line)+1+len(word) > foldWidth && line != start {
			b.WriteString(line + "\r\n")
			line = ""
		}
		line += " " + word
	}
	b.WriteString(line + "\r\n")
}

// encodeFromHeader encodes a non-ASCII display name ("Fervid Bügets <x@y>") as
// an RFC 2047 encoded-word, for the same reason the Subject is. An all-ASCII
// From, or one that does not parse as an address, is written as it was.
func encodeFromHeader(from string) string {
	ascii := true
	for i := 0; i < len(from); i++ {
		if from[i] > 0x7e {
			ascii = false
			break
		}
	}
	if ascii {
		return from
	}
	addr, err := mail.ParseAddress(from)
	if err != nil {
		return from
	}
	return addr.String() // net/mail Q-encodes a non-ASCII name
}

// envelopeAddr is the bare address the SMTP conversation uses, which is not the
// same as the display From header ("Fervid <noreply@x>").
func envelopeAddr(fromAddr, fromHeader string) string {
	if a := strings.TrimSpace(fromAddr); a != "" {
		return a
	}
	if i := strings.LastIndex(fromHeader, "<"); i >= 0 {
		if j := strings.Index(fromHeader[i:], ">"); j > 0 {
			return fromHeader[i+1 : i+j]
		}
	}
	return fromHeader
}

// MailSetUp is the one rule for whether the app sends email at all: the saved
// SMTP host is on the operator's allowlist (FERVID_SMTP_ALLOWED_HOSTS,
// AllowedSMTPHost). A blank host never is, and no host is while the list is
// empty, its default. While mail is not set up, nothing is queued: events and
// reminders notify in the app only, sign-in help offers no reset link, and the
// mail worker drops what was queued before (mailOffReason).
func MailSetUp(app store.MailSettings, allowed []string) bool {
	return AllowedSMTPHost(app.SMTPHost, allowed)
}

// SetUp reports MailSetUp for the saved settings app and this mailer's
// allowlist.
func (m *SMTPMailer) SetUp(app store.MailSettings) bool {
	return MailSetUp(app, m.allowedHosts)
}

// AllowedSMTPHost reports whether host is on the operator's allowlist
// (FERVID_SMTP_ALLOWED_HOSTS), ignoring case and surrounding spaces. A host
// containing a line break, slash, backslash, colon or "@" is always refused.
// Only the operator, not an admin in the app, may choose where the SMTP
// password is sent.
func AllowedSMTPHost(host string, allowed []string) bool {
	if strings.ContainsAny(host, "\r\n") {
		return false
	}
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || strings.ContainsAny(host, "/\\:@\r\n") {
		return false
	}
	for _, v := range allowed {
		if host == strings.ToLower(strings.TrimSpace(v)) {
			return true
		}
	}
	return false
}

// sendTLSMail delivers one message over a verified TLS connection within ten
// seconds. It refuses any port but 587 (STARTTLS) and 465 (TLS from the
// start), and any host that resolves to an address that is not public
// (private, loopback, link-local and the like). Each failure returns a fixed,
// short message that names the step that failed and nothing else.
func sendTLSMail(ctx context.Context, host string, port int, auth smtp.Auth, from string, to []string, msg []byte) error {
	if port != 587 && port != 465 {
		return errors.New("SMTP port must be 587 or 465")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return errors.New("SMTP resolution failed")
	}
	if len(ips) == 0 {
		return errors.New("SMTP resolution failed")
	}
	for _, ip := range ips {
		if !ip.IP.IsGlobalUnicast() || ip.IP.IsPrivate() || ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() {
			return errors.New("SMTP destination is not public")
		}
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(ips[0].IP.String(), fmt.Sprint(port)))
	if err != nil {
		return errors.New("SMTP connection failed")
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	rawConn := conn
	stop := context.AfterFunc(ctx, func() { rawConn.Close() })
	defer stop()
	tc := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if port == 465 {
		secured := tls.Client(conn, tc)
		if err := secured.HandshakeContext(ctx); err != nil {
			return errors.New("SMTP TLS failed")
		}
		conn = secured
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return errors.New("SMTP greeting failed")
	}
	defer client.Close()
	if port == 587 {
		if err := client.StartTLS(tc); err != nil {
			return errors.New("SMTP requires verified TLS")
		}
	}
	return deliverSMTP(ctx, client, auth, from, to, msg)
}

// deliverSMTP signs in (when auth is set) and sends one message over an
// established, secured SMTP session. A recipient the server refuses is skipped
// and the message still goes to the rest (INT-04); only when the server
// refuses every recipient does the send fail.
func deliverSMTP(ctx context.Context, client *smtp.Client, auth smtp.Auth, from string, to []string, msg []byte) error {
	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return errors.New("SMTP authentication failed")
		}
	}
	if err := client.Mail(from); err != nil {
		return errors.New("SMTP sender refused")
	}
	refused := 0
	for _, recipient := range to {
		if err := client.Rcpt(recipient); err != nil {
			refused++
		}
	}
	if refused == len(to) {
		return errors.New("SMTP recipient refused")
	}
	if refused > 0 {
		slog.WarnContext(ctx, "SMTP server refused some recipients; sent to the rest", "refused", refused, "recipients", len(to))
	}
	w, err := client.Data()
	if err != nil {
		return errors.New("SMTP data refused")
	}
	if _, err = w.Write(msg); err != nil {
		return errors.New("SMTP delivery failed")
	}
	if err = w.Close(); err != nil {
		return errors.New("SMTP delivery failed")
	}
	// The server has accepted the message (250 after DATA): it is sent. A
	// failed QUIT changes nothing for the recipient, and reporting it as a
	// failure would send the email again (JOB-02).
	if err := client.Quit(); err != nil {
		slog.WarnContext(ctx, "SMTP QUIT failed after the message was accepted; counted as sent", "error", err)
	}
	return nil
}
