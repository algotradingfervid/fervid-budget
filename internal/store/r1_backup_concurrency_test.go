package store

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// newBackupSource makes a closed live database to back up and returns its
// path, an attachment folder and the backup folder.
func newBackupSource(t *testing.T) (dbPath, attachments, backupDir string) {
	t.Helper()
	root := t.TempDir()
	dbPath = filepath.Join(root, "live.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	attachments = filepath.Join(root, "attachments")
	if err := os.MkdirAll(attachments, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attachments, "receipt.txt"), []byte("receipt"), 0600); err != nil {
		t.Fatal(err)
	}
	return dbPath, attachments, filepath.Join(root, "backups")
}

// JOB-02 / INT-06: a scheduled backup and a "Back up now" (or two admins)
// landing in the same second must both succeed, in distinct folders.
func TestR1BackupConcurrentSameSecondBackupsAllSucceed(t *testing.T) {
	dbPath, attachments, backupDir := newBackupSource(t)
	stamp := time.Date(2026, 11, 28, 2, 0, 0, 0, time.UTC)
	const n = 4
	var wg sync.WaitGroup
	infos := make([]BackupInfo, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			infos[i], errs[i] = CreateBackup(context.Background(), BackupOptions{
				DBPath: dbPath, AttachmentDir: attachments, BackupDir: backupDir,
				Now: func() time.Time { return stamp },
			})
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("backup %d failed: %v", i, errs[i])
		}
		if seen[infos[i].Path] {
			t.Fatalf("two backups share the folder %s", infos[i].Path)
		}
		seen[infos[i].Path] = true
		for _, part := range []string{infos[i].DBPath, filepath.Join(infos[i].Path, backupManifestFile), filepath.Join(infos[i].AttachmentDir, "receipt.txt")} {
			if _, err := os.Stat(part); err != nil {
				t.Fatalf("backup %d is incomplete: %v", i, err)
			}
		}
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != n {
		t.Fatalf("backup folder holds %d entries, want %d finished backups and no leftovers", len(entries), n)
	}
}

// A temp folder left by another process (or a crash) for the name a new
// backup would take is not touched; the new backup takes the next name.
func TestR1BackupSkipsNameWhoseTempFolderIsInUse(t *testing.T) {
	dbPath, attachments, backupDir := newBackupSource(t)
	stamp := time.Date(2026, 11, 28, 2, 0, 0, 0, time.UTC)
	busy := filepath.Join(backupDir, "backup-20261128-020000.tmp")
	if err := os.MkdirAll(busy, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(busy, "in-progress")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := CreateBackup(context.Background(), BackupOptions{DBPath: dbPath, AttachmentDir: attachments, BackupDir: backupDir, Now: func() time.Time { return stamp }})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := filepath.Base(info.Path), "backup-20261128-020000-01"; got != want {
		t.Fatalf("backup folder = %q, want %q", got, want)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("an in-progress temp folder was disturbed: %v", err)
	}
}

// INT-minor: a .tmp folder older than an hour is a crashed backup and is
// removed when the next backup starts; a fresh one may be a backup still
// running and is kept.
func TestR1BackupRemovesStaleTempFoldersOnly(t *testing.T) {
	dbPath, attachments, backupDir := newBackupSource(t)
	stale := filepath.Join(backupDir, "backup-20261127-020000.tmp")
	fresh := filepath.Join(backupDir, "backup-20261128-015959.tmp")
	for _, dir := range []string{stale, fresh} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	old := now.Add(-2 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateBackup(context.Background(), BackupOptions{DBPath: dbPath, AttachmentDir: attachments, BackupDir: backupDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale temp folder survived: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("fresh temp folder was removed: %v", err)
	}
}

// A stale .tmp folder that cannot be removed is only logged: clean-up never
// blocks the backup itself.
func TestR1BackupSucceedsWhenStaleTempFolderCannotBeRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove a read-only folder's contents")
	}
	dbPath, attachments, backupDir := newBackupSource(t)
	stale := filepath.Join(backupDir, "backup-20261127-020000.tmp")
	locked := filepath.Join(stale, "locked")
	if err := os.MkdirAll(locked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "fervid.db"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0700) })
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	info, err := CreateBackup(context.Background(), BackupOptions{DBPath: dbPath, AttachmentDir: attachments, BackupDir: backupDir})
	if err != nil {
		t.Fatalf("an unremovable stale temp folder blocked the backup: %v", err)
	}
	if _, err := os.Stat(info.DBPath); err != nil {
		t.Fatalf("backup is incomplete: %v", err)
	}
}

// Retention never counts a temp folder as a month's backup or deletes a
// finished one in its favour.
func TestR1BackupPruneIgnoresTempFolders(t *testing.T) {
	backupDir := t.TempDir()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	kept := filepath.Join(backupDir, "backup-20261010-020000")
	temp := filepath.Join(backupDir, "backup-20261020-020000-01.tmp")
	for _, dir := range []string{kept, temp} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := PruneBackups(backupDir, 7, 3, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("October's only finished backup was pruned: %v", err)
	}
}
