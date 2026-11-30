package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCreateBackupUsesConsistentSQLiteSnapshotAndCopiesAttachments(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbPath := filepath.Join(root, "live", "fervid.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.DB().Exec(`PRAGMA journal_mode=WAL; CREATE TABLE snapshot_check (value TEXT); INSERT INTO snapshot_check(value) VALUES ('committed');`); err != nil {
		t.Fatalf("seed WAL database: %v", err)
	}
	attachments := filepath.Join(root, "attachments")
	if err := os.MkdirAll(filepath.Join(attachments, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attachments, "nested", "receipt.txt"), []byte("receipt bytes"), 0640); err != nil {
		t.Fatal(err)
	}

	createdAt := time.Date(2026, 7, 23, 10, 11, 12, 0, time.UTC)
	info, err := CreateBackup(ctx, BackupOptions{
		DBPath: dbPath, AttachmentDir: attachments, BackupDir: filepath.Join(root, "backups"), Now: func() time.Time { return createdAt },
	})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if got, want := filepath.Base(info.Path), "backup-20260723-101112"; got != want {
		t.Fatalf("backup directory = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(info.Path, "manifest.json")); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}
	gotAttachment, err := os.ReadFile(filepath.Join(info.AttachmentDir, "nested", "receipt.txt"))
	if err != nil || string(gotAttachment) != "receipt bytes" {
		t.Fatalf("backup attachment = %q, %v", gotAttachment, err)
	}

	backupDB, err := sql.Open("sqlite", info.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer backupDB.Close()
	var integrity, value string
	if err := backupDB.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("backup integrity = %q, %v", integrity, err)
	}
	if err := backupDB.QueryRow(`SELECT value FROM snapshot_check`).Scan(&value); err != nil || value != "committed" {
		t.Fatalf("snapshot value = %q, %v", value, err)
	}
}

func TestCreateBackupCleansTemporaryDirectoryOnFailureAndCancellation(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "live.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(root, "backups")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = CreateBackup(ctx, BackupOptions{DBPath: dbPath, BackupDir: backupDir, Now: func() time.Time { return time.Date(2026, 7, 23, 1, 2, 3, 0, time.UTC) }})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled backup error = %v", err)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp") || strings.HasPrefix(entry.Name(), "backup-") {
			t.Fatalf("partial backup left behind: %s", entry.Name())
		}
	}
}

func TestRestoreBackupStagesAndReplacesDatabaseAndAttachments(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sourceDB := filepath.Join(root, "source.db")
	source, err := Open(sourceDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.DB().Exec(`CREATE TABLE restored_check (value TEXT); INSERT INTO restored_check(value) VALUES ('from backup');`); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	sourceAttachments := filepath.Join(root, "source-attachments")
	if err := os.MkdirAll(sourceAttachments, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceAttachments, "proof.txt"), []byte("backup proof"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := CreateBackup(ctx, BackupOptions{DBPath: sourceDB, AttachmentDir: sourceAttachments, BackupDir: filepath.Join(root, "backups")})
	if err != nil {
		t.Fatal(err)
	}

	liveDB := filepath.Join(root, "live", "fervid.db")
	live, err := Open(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.DB().Exec(`CREATE TABLE old_check (value TEXT); INSERT INTO old_check(value) VALUES ('old');`); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	liveAttachments := filepath.Join(root, "live-attachments")
	if err := os.MkdirAll(liveAttachments, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(liveAttachments, "old.txt"), []byte("old proof"), 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := RestoreBackup(ctx, RestoreOptions{BackupPath: info.Path, DBPath: liveDB, AttachmentDir: liveAttachments}); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	restored, err := sql.Open("sqlite", liveDB)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var value string
	if err := restored.QueryRow(`SELECT value FROM restored_check`).Scan(&value); err != nil || value != "from backup" {
		t.Fatalf("restored database = %q, %v", value, err)
	}
	var oldTable int
	if err := restored.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='old_check'`).Scan(&oldTable); err != nil || oldTable != 0 {
		t.Fatalf("old database survived restore: %d, %v", oldTable, err)
	}
	proof, err := os.ReadFile(filepath.Join(liveAttachments, "proof.txt"))
	if err != nil || string(proof) != "backup proof" {
		t.Fatalf("restored attachment = %q, %v", proof, err)
	}
	if _, err := os.Stat(filepath.Join(liveAttachments, "old.txt")); !os.IsNotExist(err) {
		t.Fatalf("old attachment should be replaced, err=%v", err)
	}
}

func TestRestoreBackupFailureLeavesLivePathsUntouched(t *testing.T) {
	root := t.TempDir()
	liveDB := filepath.Join(root, "live.db")
	if err := os.WriteFile(liveDB, []byte("live database marker"), 0600); err != nil {
		t.Fatal(err)
	}
	liveAttachments := filepath.Join(root, "attachments")
	if err := os.MkdirAll(liveAttachments, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(liveAttachments, "live.txt"), []byte("live attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(root, "broken-backup")
	if err := os.MkdirAll(backupPath, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backupPath, DBPath: liveDB, AttachmentDir: liveAttachments}); err == nil {
		t.Fatal("RestoreBackup succeeded with missing backup database")
	}
	gotDB, err := os.ReadFile(liveDB)
	if err != nil || string(gotDB) != "live database marker" {
		t.Fatalf("live DB changed on failed restore: %q, %v", gotDB, err)
	}
	gotAttachment, err := os.ReadFile(filepath.Join(liveAttachments, "live.txt"))
	if err != nil || string(gotAttachment) != "live attachment" {
		t.Fatalf("live attachment changed on failed restore: %q, %v", gotAttachment, err)
	}
}

// An unclean stop leaves most committed pages in <db>-wal. Restoring over that
// database must deal with the WAL too; swapping only the main file would let
// SQLite replay the stale WAL on the next open, so the "restored" database would
// still hold live data the backup never had.
func TestRestoreBackupOverDatabaseWithLiveWALServesTheBackup(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sourceDB := filepath.Join(root, "source.db")
	source, err := Open(sourceDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.DB().Exec(`CREATE TABLE wal_check (value TEXT); INSERT INTO wal_check(value) VALUES ('from backup');`); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := CreateBackup(ctx, BackupOptions{DBPath: sourceDB, BackupDir: filepath.Join(root, "backups")})
	if err != nil {
		t.Fatal(err)
	}

	// Build a live database whose recent commits sit only in the WAL, then copy
	// the three files while it is still open: that is what kill -9 leaves.
	runningDB := filepath.Join(root, "running", "fervid.db")
	running, err := Open(runningDB)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := running.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA wal_autocheckpoint=0; CREATE TABLE wal_check (value TEXT); INSERT INTO wal_check(value) VALUES ('live only in wal');`); err != nil {
		t.Fatal(err)
	}
	crashedDB := filepath.Join(root, "crashed", "fervid.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := copyFile(ctx, runningDB+suffix, crashedDB+suffix); err != nil {
			t.Fatalf("copy %q: %v", suffix, err)
		}
	}
	walInfo, err := os.Stat(crashedDB + "-wal")
	if err != nil || walInfo.Size() == 0 {
		t.Fatalf("test setup needs a non-empty WAL beside the target: %v", err)
	}
	_ = conn.Close()
	_ = running.Close()

	if _, err := RestoreBackup(ctx, RestoreOptions{BackupPath: info.Path, DBPath: crashedDB, AttachmentDir: filepath.Join(root, "crashed", "attachments")}); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(crashedDB + suffix); !os.IsNotExist(err) {
			t.Fatalf("stale %s left beside the restored database (err=%v)", suffix, err)
		}
	}
	restored, err := Open(crashedDB)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	rows, err := restored.DB().Query(`SELECT value FROM wal_check ORDER BY value`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		values = append(values, v)
	}
	if strings.Join(values, ",") != "from backup" {
		t.Fatalf("restored database rows = %v, want only the backup's row", values)
	}
	// The replaced database is kept as .restore-old-<stamp> (ruling R5-13);
	// no staging copy may be left.
	leftovers, err := filepath.Glob(crashedDB + ".restore-new-*")
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("restore left staging files behind: %v, %v", leftovers, err)
	}
}

// Restoring a backup re-points request and payment attachment paths at the
// restored attachment folder (absolute or legacy relative), and refuses a path
// that points outside it.
func TestRestoreRebasesBothAttachmentTablesAndRejectsTraversal(t *testing.T) {
	for _, mode := range []string{"absolute", "legacy relative", "outside root"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			sourceDB := filepath.Join(root, "source.db")
			attachments := filepath.Join(root, "attachments")
			if err := os.MkdirAll(filepath.Join(attachments, "nested"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(attachments, "nested", "proof.txt"), []byte("proof"), 0600); err != nil {
				t.Fatal(err)
			}
			original := filepath.Join(attachments, "nested", "proof.txt")
			if mode == "legacy relative" {
				original = "attachments/nested/proof.txt"
			}
			if mode == "outside root" {
				original = filepath.Join(root, "outside.txt")
			}
			db, err := sql.Open("sqlite", sourceDB)
			if err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"payment_attachments", "request_attachments"} {
				if _, err = db.Exec(`CREATE TABLE `+table+` (id INTEGER PRIMARY KEY,stored_path TEXT); INSERT INTO `+table+`(stored_path) VALUES(?)`, original); err != nil {
					t.Fatal(err)
				}
			}
			// A backup always has a schema; version 0 is refused (R5-13).
			if _, err = db.Exec(`PRAGMA user_version = 1`); err != nil {
				t.Fatal(err)
			}
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			info, err := CreateBackup(t.Context(), BackupOptions{DBPath: sourceDB, AttachmentDir: attachments, BackupDir: filepath.Join(root, "backups")})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "legacy relative" {
				if err = os.Remove(filepath.Join(info.Path, "manifest.json")); err != nil {
					t.Fatal(err)
				}
				if err = writeBackupManifest(info.Path, backupManifest{SourceAttachment: "attachments", DatabaseFile: "fervid.db", AttachmentDir: "attachments"}); err != nil {
					t.Fatal(err)
				}
			}
			targetDB := filepath.Join(root, "target.db")
			targetAttachments := filepath.Join(root, "target-attachments")
			if err = os.WriteFile(targetDB, []byte("live database unchanged on failure"), 0600); err != nil {
				t.Fatal(err)
			}
			if err = os.MkdirAll(targetAttachments, 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(targetAttachments, "keep.txt"), []byte("live file"), 0600); err != nil {
				t.Fatal(err)
			}
			err = Restore(t.Context(), info.Path, targetDB, targetAttachments)
			if mode == "outside root" {
				if !errors.Is(err, ErrValidation) {
					t.Fatalf("unsafe attachment accepted: %v", err)
				}
				data, e := os.ReadFile(targetDB)
				if e != nil || string(data) != "live database unchanged on failure" {
					t.Fatal("unsafe restore changed live DB")
				}
				if _, e = os.Stat(filepath.Join(targetAttachments, "keep.txt")); e != nil {
					t.Fatal("unsafe restore changed live attachments")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			target, err := sql.Open("sqlite", targetDB)
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			originalDB, err := sql.Open("sqlite", info.DBPath)
			if err != nil {
				t.Fatal(err)
			}
			defer originalDB.Close()
			for _, table := range []string{"payment_attachments", "request_attachments"} {
				var stored, untouched string
				if err = target.QueryRow(`SELECT stored_path FROM ` + table + ` WHERE id=1`).Scan(&stored); err != nil {
					t.Fatal(err)
				}
				if stored != filepath.Join(targetAttachments, "nested", "proof.txt") {
					t.Fatalf("%s rebase=%q", table, stored)
				}
				if err = originalDB.QueryRow(`SELECT stored_path FROM ` + table + ` WHERE id=1`).Scan(&untouched); err != nil {
					t.Fatal(err)
				}
				if untouched != original {
					t.Fatal("immutable backup modified")
				}
			}
		})
	}
}
