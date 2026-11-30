package store

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// r4BackupLockEnv names the backup folder whose daily-backup lock the helper
// process takes.
const r4BackupLockEnv = "FERVID_R4_BACKUP_LOCK_DIR"

// r4BackupNow is a moment after the daily backup's hour (2) in the fixture.
var r4BackupNow = time.Date(2026, 11, 30, 3, 0, 0, 0, time.Local)

// r4BackupFinished lists the finished backup folders in dir.
func r4BackupFinished(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	for _, name := range backupNames(t, dir) {
		if IsBackupName(name) {
			names = append(names, name)
		}
	}
	return names
}

// JOB-03 (ruling R4-14): two servers on one database used to make their own
// "once a day" backup, because each saw only the other's unfinished .tmp
// folder. Four runs started together, standing in for those servers, make
// exactly one backup.
func TestR4BackupRunsStartedTogetherMakeOneBackup(t *testing.T) {
	ctx := context.Background()
	job, _ := dailyBackupFixture(t)
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, errs[i] = job.RunIfDue(ctx, r4BackupNow)
		}()
	}
	close(start)
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if got := r4BackupFinished(t, job.BackupDir); len(got) != 1 {
		t.Fatalf("backups made by four runs started together: %v, want one", got)
	}
}

// TestR4BackupHelperHoldsTheLock is not a test: run as a child process, it
// takes the daily-backup lock in the folder r4BackupLockEnv names the way a
// second server would, prints "ready", and holds it until its stdin closes or
// it is killed.
func TestR4BackupHelperHoldsTheLock(t *testing.T) {
	dir := os.Getenv(r4BackupLockEnv)
	if dir == "" {
		t.Skip("helper process only")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, dailyBackupLockName), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	_, _ = os.Stdout.WriteString("ready\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// r4BackupHoldLock starts the helper on dir and waits until it holds the
// lock. release closes its stdin, so it lets go and exits.
func r4BackupHoldLock(t *testing.T, dir string) (cmd *exec.Cmd, release func()) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(self, "-test.run=^TestR4BackupHelperHoldsTheLock$")
	cmd.Env = append(os.Environ(), r4BackupLockEnv+"="+dir)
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
	var once sync.Once
	release = func() { once.Do(func() { _ = stdin.Close(); _ = cmd.Wait() }) }
	t.Cleanup(func() { _ = cmd.Process.Kill(); release() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("helper process: %q, %v", line, err)
	}
	return cmd, release
}

// While another process (a second server) holds the lock, the daily backup
// makes nothing and says why. Positive control: once that process lets go,
// the next tick makes the day's backup.
func TestR4BackupLockHeldByAnotherProcessSkipsTheTick(t *testing.T) {
	ctx := context.Background()
	job, logs := dailyBackupFixture(t)
	_, release := r4BackupHoldLock(t, job.BackupDir)
	if _, made, err := job.RunIfDue(ctx, r4BackupNow); err != nil || made {
		t.Fatalf("with the lock held elsewhere: made=%v err=%v", made, err)
	}
	if got := r4BackupFinished(t, job.BackupDir); len(got) != 0 {
		t.Fatalf("a backup was made while another process held the lock: %v", got)
	}
	if !strings.Contains(logs.String(), "another process") {
		t.Fatalf("the skipped tick was not logged:\n%s", logs.String())
	}
	release()
	if _, made, err := job.RunIfDue(ctx, r4BackupNow); err != nil || !made {
		t.Fatalf("after the other process let go: made=%v err=%v", made, err)
	}
	if got := r4BackupFinished(t, job.BackupDir); len(got) != 1 {
		t.Fatalf("backups after the lock was released: %v, want one", got)
	}
}

// A lock left behind by a process that died (here killed outright, so it
// never cleaned up) does not block backups: the lock file is still there,
// but the system let go of the dead process's lock on it.
func TestR4BackupStaleLockFromADeadProcessDoesNotBlock(t *testing.T) {
	ctx := context.Background()
	job, _ := dailyBackupFixture(t)
	cmd, release := r4BackupHoldLock(t, job.BackupDir)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := os.Stat(filepath.Join(job.BackupDir, dailyBackupLockName)); err != nil {
		t.Fatalf("the dead process's lock file is missing, so the test proves nothing: %v", err)
	}
	if _, made, err := job.RunIfDue(ctx, r4BackupNow); err != nil || !made {
		t.Fatalf("with a stale lock file: made=%v err=%v", made, err)
	}
}

// A lock file that cannot be opened is not a held lock: the tick fails and
// is logged, rather than being skipped as if another server were at work.
func TestR4BackupUnopenableLockFails(t *testing.T) {
	ctx := context.Background()
	job, _ := dailyBackupFixture(t)
	if err := os.MkdirAll(filepath.Join(job.BackupDir, dailyBackupLockName), 0700); err != nil {
		t.Fatal(err)
	}
	if _, made, err := job.RunIfDue(ctx, r4BackupNow); err == nil || made {
		t.Fatalf("with a folder where the lock file belongs: made=%v err=%v", made, err)
	}
}

// r4BackupRestoreFixture makes a backup of a small database and returns its
// folder and a root folder for restore targets.
func r4BackupRestoreFixture(t *testing.T) (backupPath, root string) {
	t.Helper()
	root = t.TempDir()
	sourceDB := filepath.Join(root, "source.db")
	src, err := Open(sourceDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.DB().Exec(`CREATE TABLE r4backup_marker (value TEXT); INSERT INTO r4backup_marker VALUES ('backup')`); err != nil {
		t.Fatal(err)
	}
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := CreateBackup(context.Background(), BackupOptions{DBPath: sourceDB, AttachmentDir: filepath.Join(root, "none"), BackupDir: filepath.Join(root, "backups")})
	if err != nil {
		t.Fatal(err)
	}
	return info.Path, root
}

// INT-04 (ruling R4-14): a restore whose target database does not exist is
// refused, and creates nothing: run from the wrong folder, a relative
// FERVID_DB names a database that is not the live one.
func TestR4BackupRestoreRefusesAMissingTargetDatabase(t *testing.T) {
	backupPath, root := r4BackupRestoreFixture(t)
	for name, folder := range map[string]string{
		"missing folder":          filepath.Join(root, "elsewhere", "data"),
		"folder without database": filepath.Join(root, "empty"),
	} {
		t.Run(name, func(t *testing.T) {
			if name == "folder without database" {
				if err := os.Mkdir(folder, 0700); err != nil {
					t.Fatal(err)
				}
			}
			err := Restore(context.Background(), backupPath, filepath.Join(folder, "fervid.db"), filepath.Join(folder, "attachments"))
			var refused *RestoreRefusedError
			if !errors.As(err, &refused) || !strings.Contains(refused.Reason, filepath.Join(folder, "fervid.db")) {
				t.Fatalf("restore onto a missing database = %v, want a refusal naming it", err)
			}
			if name == "missing folder" {
				if _, err := os.Stat(filepath.Join(root, "elsewhere")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("the refused restore created folders: %v", err)
				}
				return
			}
			if left, _ := os.ReadDir(folder); len(left) != 0 {
				t.Fatalf("the refused restore left files behind: %v", left)
			}
		})
	}
}

// Positive control: the same restore onto an existing database goes ahead.
func TestR4BackupRestoreOntoAnExistingDatabase(t *testing.T) {
	backupPath, root := r4BackupRestoreFixture(t)
	liveDB := filepath.Join(root, "live", "fervid.db")
	live, err := Open(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Restore(context.Background(), backupPath, liveDB, filepath.Join(root, "live", "attachments")); err != nil {
		t.Fatal(err)
	}
	r4BackupRequireMarker(t, liveDB)
}

// A first restore onto a new server, with no database yet, says so with
// NewDatabase and goes ahead, creating the folders.
func TestR4BackupRestoreOntoANewServer(t *testing.T) {
	backupPath, root := r4BackupRestoreFixture(t)
	liveDB := filepath.Join(root, "new", "data", "fervid.db")
	if _, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backupPath, DBPath: liveDB, AttachmentDir: filepath.Join(root, "new", "data", "attachments"), NewDatabase: true}); err != nil {
		t.Fatal(err)
	}
	r4BackupRequireMarker(t, liveDB)
}

// NewDatabase is only for a server with no database: it is refused over an
// existing one, so it cannot be used to skip the check by habit.
func TestR4BackupRestoreNewDatabaseRefusesAnExistingOne(t *testing.T) {
	backupPath, root := r4BackupRestoreFixture(t)
	liveDB := filepath.Join(root, "live", "fervid.db")
	live, err := Open(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = RestoreBackup(context.Background(), RestoreOptions{BackupPath: backupPath, DBPath: liveDB, AttachmentDir: filepath.Join(root, "live", "attachments"), NewDatabase: true})
	var refused *RestoreRefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("a new-database restore over an existing database = %v, want a refusal", err)
	}
}

// r4BackupRequireMarker checks the database at path holds the backup's marker.
func r4BackupRequireMarker(t *testing.T, path string) {
	t.Helper()
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var value string
	if err := st.DB().QueryRow(`SELECT value FROM r4backup_marker`).Scan(&value); err != nil || value != "backup" {
		t.Fatalf("restored marker = %q, %v; want backup", value, err)
	}
}
