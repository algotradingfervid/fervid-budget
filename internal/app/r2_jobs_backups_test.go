package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// r2JobsBuildServer builds cmd/server into a temporary folder and makes the
// Backups screen's restore command use it, as it would use the deployed
// binary.
func r2JobsBuildServer(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "fervid server")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "fervidbudget/cmd/server")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build server: %v\n%s", err, out)
	}
	previous := serverExecutable
	serverExecutable = func() (string, error) { return binary, nil }
	t.Cleanup(func() { serverExecutable = previous })
	return binary
}

// INT-09 (ruling R2-24): the restore command names the running server's
// binary, not "go run ./cmd/server", which needs a source tree and a Go
// toolchain that production does not have.
func TestR2JobsRestoreCommandUsesTheServerBinary(t *testing.T) {
	previous := serverExecutable
	serverExecutable = func() (string, error) { return "/opt/fervid-budget/server", nil }
	t.Cleanup(func() { serverExecutable = previous })
	a := &App{}
	a.cfg.DBPath, a.cfg.AttachmentDir, a.cfg.BackupDir = "/opt/fervid-budget/data/fervid.db", "/opt/fervid-budget/data/attachments", "/opt/fervid-budget/data/backups"
	got := a.backupRows([]string{"backup-20261128-090000"})[0].RestoreCommand
	want := "FERVID_DB='/opt/fervid-budget/data/fervid.db' FERVID_ATTACHMENT_DIR='/opt/fervid-budget/data/attachments' '/opt/fervid-budget/server' --restore '/opt/fervid-budget/data/backups/backup-20261128-090000'"
	if got != want {
		t.Fatalf("restore command:\n got %s\nwant %s", got, want)
	}
	if strings.Contains(got, "go run") {
		t.Fatal("the restore command still uses go run")
	}
}

// When the binary cannot be found the command says so instead of guessing a
// path that might be wrong.
func TestR2JobsRestoreCommandSaysWhenTheBinaryIsUnknown(t *testing.T) {
	previous := serverExecutable
	serverExecutable = func() (string, error) { return "", errors.New("no executable") }
	t.Cleanup(func() { serverExecutable = previous })
	a := &App{}
	got := a.backupRows([]string{"b"})[0].RestoreCommand
	if !strings.Contains(got, " '<binary path unknown>' --restore ") {
		t.Fatalf("restore command %q does not say the binary path is unknown", got)
	}
}

// Without a test override the command names this process's own executable.
func TestR2JobsRestoreCommandDefaultsToThisExecutable(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{}
	if got := a.backupRows([]string{"b"})[0].RestoreCommand; !strings.Contains(got, shellQuote(self)+" --restore ") {
		t.Fatalf("restore command %q does not run %s", got, self)
	}
}
