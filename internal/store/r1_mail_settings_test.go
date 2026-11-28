package store

import (
	"context"
	"errors"
	"testing"
)

// INT-03, INT-04, INT-05: the mail settings are checked on save. Each refused
// case has an accepted control beside it.
func TestR1MailSettingsRefuseUnsafeValues(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	actor, _ := seedActorAndHead(t, s)
	ok := MailSettings{SMTPHost: "smtp.test", SMTPPort: 587, SMTPFromName: "Fervid Budget", SMTPFromAddr: "no@reply.test",
		ManagementRecipients: "boss@test, cfo@test", BaseURL: "https://budget.fervid.test"}
	if err := s.SetMailSettings(ctx, actor, ok); err != nil {
		t.Fatalf("valid settings refused: %v", err)
	}
	refused := map[string]func(m *MailSettings){
		"CRLF in the sender name (INT-03)":     func(m *MailSettings) { m.SMTPFromName = "Fervid\r\nBcc: spy@evil.test" },
		"LF in the sender name (INT-03)":       func(m *MailSettings) { m.SMTPFromName = "Fervid\nX: y" },
		"control char in sender name (INT-03)": func(m *MailSettings) { m.SMTPFromName = "Fer\x00vid" },
		"angle bracket in sender name":         func(m *MailSettings) { m.SMTPFromName = "Fervid <boss@test>" },
		"bad sender address":                   func(m *MailSettings) { m.SMTPFromAddr = "no reply" },
		"bad management address (INT-04)":      func(m *MailSettings) { m.ManagementRecipients = "boss@test, not-an-address" },
		"base URL without a scheme (INT-05)":   func(m *MailSettings) { m.BaseURL = "budget.fervid.test" },
		"base URL with another scheme":         func(m *MailSettings) { m.BaseURL = "javascript:alert(1)" },
		"base URL with a path":                 func(m *MailSettings) { m.BaseURL = "https://budget.fervid.test/requests/1" },
		"base URL with a query":                func(m *MailSettings) { m.BaseURL = "https://budget.fervid.test?x=1" },
		"base URL with a fragment":             func(m *MailSettings) { m.BaseURL = "https://budget.fervid.test#top" },
		"base URL with user info":              func(m *MailSettings) { m.BaseURL = "https://user:pw@budget.fervid.test" },
		"base URL with no host":                func(m *MailSettings) { m.BaseURL = "https://" },
	}
	for name, mutate := range refused {
		in := ok
		mutate(&in)
		if err := s.SetMailSettings(ctx, actor, in); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: SetMailSettings = %v, want ErrValidation", name, err)
		}
	}
	got, err := s.GetMailSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != ok {
		t.Fatalf("a refused save changed the settings: %#v", got)
	}
	accepted := []MailSettings{
		{BaseURL: "http://localhost:8080"},
		{BaseURL: "https://budget.fervid.test/"},
		{SMTPFromName: "Fervid Bügets", SMTPFromAddr: "no@reply.test"},
		{}, // everything blank is a not-yet-configured install
	}
	for _, in := range accepted {
		if err := s.SetMailSettings(ctx, actor, in); err != nil {
			t.Errorf("SetMailSettings(%#v) = %v, want it accepted", in, err)
		}
	}
}
