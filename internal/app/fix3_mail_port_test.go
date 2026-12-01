package app

import (
	"net/url"
	"regexp"
	"testing"
)

// FIX3: with no port saved, Email delivery shows the Port box blank (the
// form's "blank means 587"), not 0; a saved port still shows, and saving the
// blank box stores what it always did.
func TestFix3MailPortShowsBlankWhenUnset(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	portInput := regexp.MustCompile(`<input id="smtp_port"[^>]*>`)
	value := regexp.MustCompile(`value="([^"]*)"`)
	port := func() string {
		t.Helper()
		input := portInput.FindString(s.get("/admin/notifications"))
		m := value.FindStringSubmatch(input)
		if m == nil {
			t.Fatalf("no port value in %q", input)
		}
		return m[1]
	}
	if got := port(); got != "" {
		t.Fatalf("unsaved port shows %q, want blank", got)
	}
	before, err := s.st.AppSetting(s.ctx, "smtp_port")
	if err != nil {
		t.Fatal(err)
	}
	s.postForm("/admin/notifications/smtp", url.Values{"smtp_port": {""}})
	after, err := s.st.AppSetting(s.ctx, "smtp_port")
	if err != nil {
		t.Fatal(err)
	}
	if got := port(); got != "" {
		t.Fatalf("port after a blank save shows %q, want blank", got)
	}
	if before != "" && before != after {
		t.Fatalf("stored port changed from %q to %q", before, after)
	}
	s.postForm("/admin/notifications/smtp", url.Values{"smtp_host": {"smtp.example.test"}, "smtp_port": {"465"}})
	if got := port(); got != "465" {
		t.Fatalf("saved port shows %q, want 465", got)
	}
}
