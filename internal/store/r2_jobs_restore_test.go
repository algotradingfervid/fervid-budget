package store

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// r2JobsRestoreFixture makes a backup holding one marker row, then a live
// database (open, returned) and attachment folder holding a different one.
func r2JobsRestoreFixture(t *testing.T) (backupPath, liveDB, liveAttachments string, live *Store) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	sourceDB := filepath.Join(root, "source.db")
	source, err := Open(sourceDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.DB().Exec(`CREATE TABLE r2jobs_marker (value TEXT); INSERT INTO r2jobs_marker VALUES ('backup')`); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := CreateBackup(ctx, BackupOptions{DBPath: sourceDB, AttachmentDir: filepath.Join(root, "none"), BackupDir: filepath.Join(root, "backups")})
	if err != nil {
		t.Fatal(err)
	}
	liveDB = filepath.Join(root, "live", "fervid.db")
	liveAttachments = filepath.Join(root, "live-attachments")
	if err := os.MkdirAll(liveAttachments, 0700); err != nil {
		t.Fatal(err)
	}
	live, err = Open(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = live.Close() })
	if _, err := live.DB().Exec(`CREATE TABLE r2jobs_marker (value TEXT); INSERT INTO r2jobs_marker VALUES ('live')`); err != nil {
		t.Fatal(err)
	}
	return info.Path, liveDB, liveAttachments, live
}

// JOB-03 (ruling R2-24): a restore while the server has the database open is
// refused, and nothing live is touched; the server keeps working on the same
// file.
func TestR2JobsRestoreRefusedWhileTheDatabaseIsOpen(t *testing.T) {
	ctx := context.Background()
	backupPath, liveDB, liveAttachments, live := r2JobsRestoreFixture(t)
	err := Restore(ctx, backupPath, liveDB, liveAttachments)
	if !errors.Is(err, ErrDatabaseInUse) {
		t.Fatalf("restore with the database open = %v, want ErrDatabaseInUse", err)
	}
	if _, err := live.DB().Exec(`INSERT INTO r2jobs_marker VALUES ('after')`); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var n int
	if err := reopened.DB().QueryRow(`SELECT COUNT(*) FROM r2jobs_marker WHERE value IN ('live','after')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("live rows after the refused restore = %d, %v; want 2", n, err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(liveDB), "*.restore-*"))
	if len(leftovers) != 0 {
		t.Fatalf("the refused restore left files behind: %v", leftovers)
	}
}

// Positive control: once the server has stopped, the same restore succeeds
// and the restored database opens in WAL mode again.
func TestR2JobsRestoreSucceedsOnceTheDatabaseIsClosed(t *testing.T) {
	ctx := context.Background()
	backupPath, liveDB, liveAttachments, live := r2JobsRestoreFixture(t)
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, backupPath, liveDB, liveAttachments); err != nil {
		t.Fatalf("restore with the database closed: %v", err)
	}
	reopened, err := Open(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var value, mode string
	if err := reopened.DB().QueryRow(`SELECT value FROM r2jobs_marker`).Scan(&value); err != nil || value != "backup" {
		t.Fatalf("restored marker = %q, %v; want backup", value, err)
	}
	if err := reopened.DB().QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode after restore = %q, %v; want wal", mode, err)
	}
}

// A live file that is not a SQLite database (damaged beyond reading) is still
// replaced: that is what a restore is for.
func TestR2JobsRestoreReplacesADamagedDatabase(t *testing.T) {
	ctx := context.Background()
	backupPath, liveDB, liveAttachments, live := r2JobsRestoreFixture(t)
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(liveDB + suffix)
	}
	junk := make([]byte, 8192)
	for i := range junk {
		junk[i] = byte('x' + i%3)
	}
	if err := os.WriteFile(liveDB, junk, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, backupPath, liveDB, liveAttachments); err != nil {
		t.Fatalf("restore over a damaged database: %v", err)
	}
	reopened, err := Open(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var value string
	if err := reopened.DB().QueryRow(`SELECT value FROM r2jobs_marker`).Scan(&value); err != nil || value != "backup" {
		t.Fatalf("restored marker = %q, %v; want backup", value, err)
	}
}

// r2JobsHoldEnv names the database TestR2JobsHelperHoldsTheDatabaseOpen holds.
const r2JobsHoldEnv = "R2JOBS_HOLD_DB"

// TestR2JobsHelperHoldsTheDatabaseOpen is not a test on its own: run as a
// child process with R2JOBS_HOLD_DB set, it opens that database, says
// "ready", and keeps it open until its stdin closes. SQLite shares lock state
// between connections in one process, so only another process shows what a
// running server does to the restore's lock.
func TestR2JobsHelperHoldsTheDatabaseOpen(t *testing.T) {
	path := os.Getenv(r2JobsHoldEnv)
	if path == "" {
		t.Skip("helper process only")
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var n int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM r2jobs_marker`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	_, _ = os.Stdout.WriteString("ready\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// r2JobsHoldInAnotherProcess keeps path open in a child process until the
// test ends.
func r2JobsHoldInAnotherProcess(t *testing.T, path string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestR2JobsHelperHoldsTheDatabaseOpen$")
	cmd.Env = append(os.Environ(), r2JobsHoldEnv+"="+path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("helper process: %q, %v", line, err)
	}
}

// A live database the restore cannot lock for any reason other than damage
// is refused, not replaced unlocked. Here another process (standing in for
// the server) has it open and the file is read-only, which makes the lock
// fail with an I/O error rather than SQLITE_BUSY.
func TestR2JobsRestoreRefusedWhenTheLockCannotBeTaken(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	ctx := context.Background()
	backupPath, liveDB, liveAttachments, live := r2JobsRestoreFixture(t)
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	r2JobsHoldInAnotherProcess(t, liveDB)
	if err := os.Chmod(liveDB, 0444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(liveDB, 0600) })
	err := Restore(ctx, backupPath, liveDB, liveAttachments)
	t.Logf("restore over a read-only database open elsewhere: %v", err)
	if err == nil {
		t.Fatal("restore went ahead over a database it could not lock")
	}
	ro, err := sql.Open("sqlite", liveDB+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	var value string
	if err := ro.QueryRow(`SELECT value FROM r2jobs_marker`).Scan(&value); err != nil || value != "live" {
		t.Fatalf("live marker after the refused restore = %q, %v; want live", value, err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(liveDB), "*.restore-*"))
	if len(leftovers) != 0 {
		t.Fatalf("the refused restore left files behind: %v", leftovers)
	}
}
