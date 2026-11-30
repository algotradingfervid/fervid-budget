package app

import (
	"strings"
	"testing"
)

// The Backups screen has no download, so it says in one line how to get a
// copy: through the operator, as the operations guide describes.
func TestNotifBackupsScreenSaysHowToGetACopy(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	body := s.get("/backups")
	want := "To get a copy, ask the operator"
	if !strings.Contains(body, want) {
		t.Fatalf("the Backups screen does not say how to get a copy; want %q", want)
	}
	if !strings.Contains(body, "Copying a backup off the server") {
		t.Fatal("the Backups screen does not point to the operations guide section")
	}
}
