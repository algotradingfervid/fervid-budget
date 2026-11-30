package app

import (
	"context"
	"database/sql"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// INT-08 (ruling R5-13): the Backups screen names the backup folder by its
// absolute path, as it already names the database and attachments.
func TestR5Backup5ScreenShowsTheBackupFolderAbsolutely(t *testing.T) {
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
	want := "Stored on the application server: <code>" + template.HTMLEscapeString(filepath.Join(cwd, "backups")) + "</code>"
	if !strings.Contains(body, want) {
		t.Fatalf("the Backups screen does not name the backup folder as %s", filepath.Join(cwd, "backups"))
	}
}

// INT-03 (ruling R5-13): the restore command says where it kept the
// database and attachments it replaced, by absolute paths, and they hold the
// replaced data.
func TestR5Backup5RestoreCommandPrintsWhereTheReplacedFilesAre(t *testing.T) {
	r2JobsBuildServer(t)
	a, workdir, name := r4BackupRelativeServer(t)
	cmd := exec.CommandContext(t.Context(), "sh", "-c", a.backupRows([]string{name})[0].RestoreCommand)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "FERVID_SMTP_PASSWORD=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	cwd := filepath.Clean(workdir) // the command names the live files under it
	if !strings.Contains(string(out), "The replaced database and attachments were kept, in case this was the wrong backup:") {
		t.Fatalf("the restore does not say it kept the replaced files:\n%s", out)
	}
	var keptDB, keptAttachments string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, filepath.Join(cwd, "data/fervid.db.restore-old-")):
			keptDB = line
		case strings.HasPrefix(line, filepath.Join(cwd, "data/attachments.restore-old-")):
			keptAttachments = line
		}
	}
	if keptDB == "" || keptAttachments == "" {
		t.Fatalf("the restore output does not name both kept copies by absolute path under %s:\n%s", cwd, out)
	}
	if got := r4BackupMarker(t, filepath.Join(workdir, "data/fervid.db")); got != "backup" {
		t.Fatalf("live database holds %q, want backup", got)
	}
	raw, err := sql.Open("sqlite", keptDB)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var value string
	if err := raw.QueryRow(`SELECT value FROM r4backup_marker`).Scan(&value); err != nil || value != "live" {
		t.Fatalf("the kept database holds %q, %v; want the replaced live data", value, err)
	}
	if info, err := os.Stat(keptAttachments); err != nil || !info.IsDir() {
		t.Fatalf("the kept attachments folder %s: %v", keptAttachments, err)
	}
}

// INT-04 = JOB-05 (ruling R5-13): --restore of a backup made by a newer build
// is refused in the usual "Restore refused: …" form, with nothing changed.
func TestR5Backup5RestoreCommandRefusesABackupFromANewerBuild(t *testing.T) {
	r2JobsBuildServer(t)
	a, workdir, name := r4BackupRelativeServer(t)
	raw, err := sql.Open("sqlite", filepath.Join(workdir, "data/backups", name, "fervid.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 99999`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-c", a.backupRows([]string{name})[0].RestoreCommand)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "FERVID_SMTP_PASSWORD=")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "Restore refused: the backup ") || !strings.Contains(string(out), "was made by a newer build of Fervid Budget: its schema version is 99999") {
		t.Fatalf("restore of a newer-schema backup: %v\n%s", err, out)
	}
	if got := r4BackupMarker(t, filepath.Join(workdir, "data/fervid.db")); got != "live" {
		t.Fatalf("the refused restore changed the live database: %q", got)
	}
}

// JOB-04 (ruling R5-13): the server refuses to start with its backup folder
// inside its attachment folder, naming both settings. Bounded: without the
// check it would serve until killed. Positive control: separate folders
// start (the server is then stopped).
func TestR5Backup5ServerRefusesNestedBackupAndAttachmentFolders(t *testing.T) {
	binary := r2JobsBuildServer(t)
	start := func(backupDir string) (string, bool) {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "FERVID_SMTP_PASSWORD=", "FERVID_ADDR=127.0.0.1:0", "FERVID_ADMIN_PASSWORD="+testAdminPassword, "FERVID_SECURE_COOKIES=false",
			"FERVID_DB=data/fervid.db", "FERVID_ATTACHMENT_DIR=data/attachments", "FERVID_BACKUP_DIR="+backupDir)
		out, _ := cmd.CombinedOutput()
		return string(out), ctx.Err() != nil
	}
	out, timedOut := start("data/attachments/backups")
	if timedOut {
		t.Fatalf("the server started with its backup folder inside its attachment folder\n%s", out)
	}
	if !strings.Contains(out, "FERVID_BACKUP_DIR") || !strings.Contains(out, "FERVID_ATTACHMENT_DIR") || !strings.Contains(out, "Use two separate folders.") {
		t.Fatalf("the start-up refusal does not name both settings:\n%s", out)
	}
	if out, timedOut := start("data/backups"); !timedOut || !strings.Contains(out, "server started") {
		t.Fatalf("the server did not start with separate folders\n%s", out)
	}
}
