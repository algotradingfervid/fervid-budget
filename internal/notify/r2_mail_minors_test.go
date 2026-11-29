package notify

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Folding never leaves a continuation line that is only whitespace, even
// for a value with runs of spaces after a word longer than a line.
func TestR2MailFoldingSkipsEmptyWords(t *testing.T) {
	wire := buildRFC822(Message{From: "noreply@fervid.example", To: []string{"a@x.test"},
		Subject: strings.Repeat("x", 90) + "   ", Body: "b"}, time.Now(), "<t@x.test>")
	head, _, _ := strings.Cut(wire, "\r\n\r\n")
	for _, line := range strings.Split(head, "\r\n") {
		if strings.TrimSpace(line) == "" {
			t.Fatalf("whitespace-only header line in:\n%s", head)
		}
	}
	if !strings.Contains(head, "\r\nSubject: "+strings.Repeat("x", 90)+"\r\n") {
		t.Fatalf("long subject word changed:\n%s", head)
	}
	// Control: every word of a long subject survives, in order.
	words := strings.Repeat("word ", 40)
	wire = buildRFC822(Message{From: "noreply@fervid.example", To: []string{"a@x.test"}, Subject: words, Body: "b"}, time.Now(), "<t@x.test>")
	head, _, _ = strings.Cut(wire, "\r\n\r\n")
	if !strings.Contains(strings.ReplaceAll(head, "\r\n ", " "), "Subject: "+strings.TrimSpace(words)+"\r\n") {
		t.Fatalf("subject words lost:\n%s", head)
	}
}

// A stored port that is not a number is refused by the mailer, not sent on
// 587. The refusal comes before any network access.
func TestR2MailStoredNonNumericPortIsRefusedByTheMailer(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	actor := testActor(t, st)
	must(t, st.SetAppSettings(ctx, actor, map[string]string{"smtp_host": "smtp.example.test", "smtp_port": "25abc", "smtp_from_addr": "noreply@example.test"}))
	m := NewSMTPMailer(st, "", []string{"smtp.example.test"})
	err := m.Send(ctx, Message{To: []string{"a@x.test"}, Subject: "s", Body: "b"})
	if err == nil || !strings.Contains(err.Error(), "587 or 465") {
		t.Fatalf("send with stored port 25abc = %v, want the port refusal", err)
	}
}
