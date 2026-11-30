package app

import (
	"context"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fervidbudget/internal/store"
)

// r4BackupRelativeServer sets up, under a new working folder, a live database
// with one marker row and a backup holding a different one, and an App whose
// settings name them by relative paths, as the production unit does from
// /opt/fervid-budget. It returns the working folder and the backup's name.
func r4BackupRelativeServer(t *testing.T) (a *App, workdir, backupName string) {
	t.Helper()
	workdir = t.TempDir()
	t.Chdir(workdir)
	a = &App{}
	a.cfg.DBPath, a.cfg.AttachmentDir, a.cfg.BackupDir = "data/fervid.db", "data/attachments", "data/backups"
	if err := a.cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	live, err := store.Open(a.cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.DB().Exec(`CREATE TABLE r4backup_marker (value TEXT); INSERT INTO r4backup_marker VALUES ('backup')`); err != nil {
		t.Fatal(err)
	}
	info, err := store.Backup(t.Context(), a.cfg.DBPath, a.cfg.AttachmentDir, a.cfg.BackupDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.DB().Exec(`UPDATE r4backup_marker SET value = 'live'`); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	return a, workdir, filepath.Base(info.Path)
}

// r4BackupMarker reads the marker row of the database at path.
func r4BackupMarker(t *testing.T, path string) string {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var value string
	if err := st.DB().QueryRow(`SELECT value FROM r4backup_marker`).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

// JOB-05 and INT-04 (ruling R4-14): with relative settings, the Backups
// screen's restore command names every path absolutely.
func TestR4BackupRestoreCommandUsesAbsolutePaths(t *testing.T) {
	previous := serverExecutable
	serverExecutable = func() (string, error) { return "/opt/fervid-budget/server", nil }
	t.Cleanup(func() { serverExecutable = previous })
	a, workdir, name := r4BackupRelativeServer(t)
	got := a.backupRows([]string{name})[0].RestoreCommand
	cwd, err := os.Getwd() // workdir as the system names it (macOS adds /private)
	if err != nil {
		t.Fatal(err)
	}
	want := "FERVID_DB=" + shellQuote(filepath.Join(cwd, "data/fervid.db")) +
		" FERVID_ATTACHMENT_DIR=" + shellQuote(filepath.Join(cwd, "data/attachments")) +
		" '/opt/fervid-budget/server' --restore " + shellQuote(filepath.Join(cwd, "data/backups", name))
	if got != want {
		t.Fatalf("restore command from %s:\n got %s\nwant %s", workdir, got, want)
	}
}

// The Backups screen's restore steps name the database and attachments by
// the same absolute paths as the command (step 5), and the test restore
// says to add --new-database (step 3).
func TestR4BackupRestoreStepsUseAbsolutePathsAndNewDatabase(t *testing.T) {
	s := newAppTestServer(t)
	dir := filepath.Dir(s.cfg.DBPath)
	t.Chdir(dir)
	cwd, err := os.Getwd() // dir as the system names it (macOS adds /private)
	if err != nil {
		t.Fatal(err)
	}
	s.cfg.DBPath, s.cfg.AttachmentDir, s.cfg.BackupDir = "fervid.db", "attachments", "backups"
	srv, err := New(s.cfg, s.st)
	if err != nil {
		t.Fatal(err)
	}
	s.server.Close()
	s.server = httptest.NewServer(srv.Handler)
	s.loginAdmin()
	res := s.request(http.MethodGet, "/backups", nil, "")
	requireStatus(t, res, http.StatusOK)
	body := responseBody(t, res)
	wrap := `<code style="overflow-wrap:anywhere">`
	step5 := "The command targets database " + wrap + template.HTMLEscapeString(filepath.Join(cwd, "fervid.db")) + "</code> and attachments " + wrap + template.HTMLEscapeString(filepath.Join(cwd, "attachments")) + "</code>"
	if !strings.Contains(body, step5) {
		t.Fatalf("step 5 does not name the absolute paths %s and %s", filepath.Join(cwd, "fervid.db"), filepath.Join(cwd, "attachments"))
	}
	if !strings.Contains(body, "Test the restore into a separate database and attachment directory: in the command, point <code>FERVID_DB</code> and <code>FERVID_ATTACHMENT_DIR</code> at an empty test folder and add <code>--new-database</code>.") {
		t.Fatal("step 3 does not say to add --new-database")
	}
}

// --new-database without --restore is refused as a sentence, and the server
// neither starts nor creates anything. Bounded: without the check the server
// would create its folders and serve until killed.
func TestR4BackupNewDatabaseWithoutRestoreIsRefused(t *testing.T) {
	binary := r2JobsBuildServer(t)
	elsewhere := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--new-database")
	cmd.Dir = elsewhere
	cmd.Env = append(os.Environ(), "FERVID_SMTP_PASSWORD=", "FERVID_ADDR=127.0.0.1:0", "FERVID_ADMIN_PASSWORD="+testAdminPassword, "FERVID_SECURE_COOKIES=false", "FERVID_DB=data/fervid.db", "FERVID_ATTACHMENT_DIR=data/attachments", "FERVID_BACKUP_DIR=data/backups")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("the server started instead of refusing --new-database without --restore\n%s", out)
	}
	if err == nil || !strings.Contains(string(out), "Restore refused: --new-database only works with --restore <backup folder>. Nothing was started, created or changed.") {
		t.Fatalf("--new-database without --restore: %v\n%s", err, out)
	}
	if left, _ := os.ReadDir(elsewhere); len(left) != 0 {
		t.Fatalf("the refused command created files: %v", left)
	}
}

// The command, pasted into a shell in another folder, restores the live
// database: before, it failed there or "restored" into a new copy beside it.
func TestR4BackupRestoreCommandWorksFromAnotherFolder(t *testing.T) {
	r2JobsBuildServer(t)
	a, workdir, name := r4BackupRelativeServer(t)
	cmd := exec.CommandContext(t.Context(), "sh", "-c", a.backupRows([]string{name})[0].RestoreCommand)
	elsewhere := t.TempDir()
	cmd.Dir = elsewhere
	cmd.Env = append(os.Environ(), "FERVID_SMTP_PASSWORD=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("restore from another folder: %v\n%s", err, out)
	}
	if got := r4BackupMarker(t, filepath.Join(workdir, "data/fervid.db")); got != "backup" {
		t.Fatalf("live database after the restore holds %q, want backup\n%s", got, out)
	}
	if left, _ := os.ReadDir(elsewhere); len(left) != 0 {
		t.Fatalf("the restore created files in the folder it ran from: %v", left)
	}
}

// --restore with a FERVID_DB that names no database refuses, says so, and
// creates no folder (it used to create the data, attachment and backup
// folders first). Positive control: --new-database restores onto a new server.
func TestR4BackupRestoreCommandRefusesAMissingDatabase(t *testing.T) {
	binary := r2JobsBuildServer(t)
	_, workdir, name := r4BackupRelativeServer(t)
	backup := filepath.Join(workdir, "data/backups", name)
	elsewhere := t.TempDir()
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir = elsewhere
		cmd.Env = append(os.Environ(), "FERVID_SMTP_PASSWORD=", "FERVID_DB=data/fervid.db", "FERVID_ATTACHMENT_DIR=data/attachments", "FERVID_BACKUP_DIR=data/backups")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := run("--restore", backup)
	if err == nil || !strings.Contains(out, "Restore refused: there is no database at ") {
		t.Fatalf("restore onto a missing database: %v\n%s", err, out)
	}
	if left, _ := os.ReadDir(elsewhere); len(left) != 0 {
		t.Fatalf("the refused restore created folders: %v", left)
	}
	if got := r4BackupMarker(t, filepath.Join(workdir, "data/fervid.db")); got != "live" {
		t.Fatalf("the live database changed: %q", got)
	}
	if out, err := run("--restore", backup, "--new-database"); err != nil {
		t.Fatalf("restore onto a new server: %v\n%s", err, out)
	}
	if got := r4BackupMarker(t, filepath.Join(elsewhere, "data/fervid.db")); got != "backup" {
		t.Fatalf("the new server's database holds %q, want backup", got)
	}
}
