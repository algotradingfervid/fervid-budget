package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// r5Backup5Live makes, under root, a live database and attachment folder and
// a backup of them; then, after the backup, it changes the live marker row to
// "after" and adds an attachment file, as a day's work would. It returns the
// live database, the live attachment folder and the backup.
func r5Backup5Live(t *testing.T, root string) (liveDB, liveAttachments string, backup BackupInfo) {
	t.Helper()
	liveDB = filepath.Join(root, "live", "fervid.db")
	liveAttachments = filepath.Join(root, "live", "attachments")
	if err := os.MkdirAll(liveAttachments, 0700); err != nil {
		t.Fatal(err)
	}
	live, err := Open(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.DB().Exec(`CREATE TABLE r5backup5_marker (value TEXT); INSERT INTO r5backup5_marker VALUES ('backup')`); err != nil {
		t.Fatal(err)
	}
	backup, err = CreateBackup(context.Background(), BackupOptions{DBPath: liveDB, AttachmentDir: liveAttachments, BackupDir: filepath.Join(root, "backups")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.DB().Exec(`UPDATE r5backup5_marker SET value = 'after'`); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(liveAttachments, "made-after-backup"), []byte("invoice"), 0600); err != nil {
		t.Fatal(err)
	}
	return liveDB, liveAttachments, backup
}

// r5Backup5Marker reads the marker row of the database file at path without
// migrating it.
func r5Backup5Marker(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRow(`SELECT value FROM r5backup5_marker`).Scan(&value); err != nil {
		t.Fatalf("read marker in %s: %v", path, err)
	}
	return value
}

// r5Backup5Entries lists the names in dir.
func r5Backup5Entries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// INT-03 (ruling R5-13): a restore keeps the database and attachments it
// replaced as .restore-old-<stamp> and says where. It used to delete them, so
// restoring the wrong (older) backup lost everything written since.
func TestR5Backup5RestoreKeepsTheReplacedDatabaseAndAttachments(t *testing.T) {
	root := t.TempDir()
	liveDB, liveAttachments, backup := r5Backup5Live(t, root)

	result, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backup.Path, DBPath: liveDB, AttachmentDir: liveAttachments})
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	if got := r5Backup5Marker(t, liveDB); got != "backup" {
		t.Fatalf("live database after the restore holds %q, want backup", got)
	}
	if result.OldDBPath == "" || result.OldAttachmentDir == "" {
		t.Fatalf("the restore does not say where the replaced files are: %+v (live folder now %v)", result, r5Backup5Entries(t, filepath.Dir(liveDB)))
	}
	if !strings.HasPrefix(result.OldDBPath, AbsOrSame(liveDB)+".restore-old-") || !strings.HasPrefix(result.OldAttachmentDir, AbsOrSame(liveAttachments)+".restore-old-") {
		t.Fatalf("kept copies are not named <live path>.restore-old-<stamp>: %+v", result)
	}
	if got := r5Backup5Marker(t, result.OldDBPath); got != "after" {
		t.Fatalf("the kept database holds %q, want the replaced live data (after)", got)
	}
	if body, err := os.ReadFile(filepath.Join(result.OldAttachmentDir, "made-after-backup")); err != nil || string(body) != "invoice" {
		t.Fatalf("the kept attachments lost the file made after the backup: %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(liveAttachments, "made-after-backup")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the live attachments still hold the file made after the backup: %v", err)
	}
}

// A restore onto a new server (--new-database) has nothing to keep, so it
// names no kept copy.
func TestR5Backup5RestoreOntoANewServerKeepsNothing(t *testing.T) {
	root := t.TempDir()
	_, _, backup := r5Backup5Live(t, root)
	newDB := filepath.Join(root, "new", "data", "fervid.db")
	result, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backup.Path, DBPath: newDB, AttachmentDir: filepath.Join(root, "new", "data", "attachments"), NewDatabase: true})
	if err != nil {
		t.Fatalf("RestoreBackup --new-database: %v", err)
	}
	if result.OldDBPath != "" || result.OldAttachmentDir != "" || len(result.OldSidecars) != 0 {
		t.Fatalf("a restore onto a new server names kept copies that do not exist: %+v", result)
	}
	if got := r5Backup5Marker(t, newDB); got != "backup" {
		t.Fatalf("new database holds %q, want backup", got)
	}
}

// A copy kept by an earlier restore is never overwritten by a later one in
// the same second: the later restore picks a free name instead. The test
// pre-creates kept copies for this second and the next few, which a restore
// would otherwise remove to make room for its own.
func TestR5Backup5RestoreNeverOverwritesAnEarlierKeptCopy(t *testing.T) {
	root := t.TempDir()
	liveDB, liveAttachments, backup := r5Backup5Live(t, root)
	now := time.Now()
	var earlier []string
	for i := range 5 {
		stamp := now.Add(time.Duration(i) * time.Second).Format(backupStampLayout)
		oldDB := liveDB + ".restore-old-" + stamp
		oldAttachments := liveAttachments + ".restore-old-" + stamp
		if err := os.WriteFile(oldDB, []byte("earlier kept database"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(oldAttachments, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(oldAttachments, "earlier"), []byte("earlier kept file"), 0600); err != nil {
			t.Fatal(err)
		}
		earlier = append(earlier, oldDB, filepath.Join(oldAttachments, "earlier"))
	}
	result, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backup.Path, DBPath: liveDB, AttachmentDir: liveAttachments})
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	for _, path := range earlier {
		body, err := os.ReadFile(path)
		if err != nil || !strings.HasPrefix(string(body), "earlier kept") {
			t.Fatalf("an earlier kept copy %s was overwritten: %q, %v", path, body, err)
		}
	}
	if got := r5Backup5Marker(t, result.OldDBPath); got != "after" {
		t.Fatalf("this restore's kept database holds %q, want after", got)
	}
}

// INT-04 = JOB-05 (ruling R5-13): a backup made by a newer build (a higher
// schema version than this build knows) is refused before anything live is
// touched. It used to replace the live database, and then the server refused
// to start on the restored one.
func TestR5Backup5RestoreRefusesABackupFromANewerBuild(t *testing.T) {
	root := t.TempDir()
	liveDB, liveAttachments, backup := r5Backup5Live(t, root)
	latest := migrations[len(migrations)-1].Version
	raw, err := sql.Open("sqlite", backup.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = ` + strconv.Itoa(latest+1)); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	liveBefore := r5Backup5Entries(t, filepath.Dir(liveDB))

	_, err = RestoreBackup(context.Background(), RestoreOptions{BackupPath: backup.Path, DBPath: liveDB, AttachmentDir: liveAttachments})
	var refused *RestoreRefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("restore of a newer-schema backup: %v, want a refusal (live folder now %v)", err, r5Backup5Entries(t, filepath.Dir(liveDB)))
	}
	want := "the backup " + backup.Path + " was made by a newer build of Fervid Budget: its schema version is " + strconv.Itoa(latest+1) + ", and the newest this build knows is " + strconv.Itoa(latest) + ". Nothing was changed."
	if !strings.Contains(refused.Reason, want) {
		t.Fatalf("refusal reason:\n got %s\nwant it to contain %s", refused.Reason, want)
	}
	if got := r5Backup5Marker(t, liveDB); got != "after" {
		t.Fatalf("the refused restore changed the live database: %q", got)
	}
	if got := r5Backup5Entries(t, filepath.Dir(liveDB)); !slices.Equal(got, liveBefore) {
		t.Fatalf("the refused restore touched the live folder: before %v, after %v", liveBefore, got)
	}
	if _, err := Open(liveDB); err != nil {
		t.Fatalf("the live database no longer opens after the refused restore: %v", err)
	}
}

// Positive control: a backup at this build's own schema version, and one
// stamped with an older version (the server migrates it forward when it
// starts), are not refused.
func TestR5Backup5RestoreAcceptsABackupAtThisOrAnOlderSchema(t *testing.T) {
	root := t.TempDir()
	liveDB, liveAttachments, backup := r5Backup5Live(t, root)
	if _, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backup.Path, DBPath: liveDB, AttachmentDir: liveAttachments}); err != nil {
		t.Fatalf("restore at this build's schema: %v", err)
	}
	raw, err := sql.Open("sqlite", backup.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backup.Path, DBPath: liveDB, AttachmentDir: liveAttachments}); err != nil {
		t.Fatalf("restore at an older schema: %v", err)
	}
	if got := r5Backup5Marker(t, liveDB); got != "backup" {
		t.Fatalf("live database holds %q, want backup", got)
	}
}

// A kept -wal from an earlier restore in the same second, with no kept
// database beside it, is never overwritten. moveDBSidecars names it
// fervid.db.restore-old-<stamp>-wal; the free-name check must look there.
// The live database is damaged (not a database), so the restore takes no
// lock and its -wal is moved aside as it stands.
func TestR5Backup5RestoreNeverOverwritesAnEarlierKeptWAL(t *testing.T) {
	root := t.TempDir()
	liveDB, liveAttachments, backup := r5Backup5Live(t, root)
	if err := os.WriteFile(liveDB, []byte(strings.Repeat("not a database ", 100)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(liveDB+"-wal", []byte("this restore's wal"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var earlier []string
	for i := range 5 {
		kept := liveDB + ".restore-old-" + now.Add(time.Duration(i)*time.Second).Format(backupStampLayout) + "-wal"
		if err := os.WriteFile(kept, []byte("earlier kept wal"), 0600); err != nil {
			t.Fatal(err)
		}
		earlier = append(earlier, kept)
	}
	result, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backup.Path, DBPath: liveDB, AttachmentDir: liveAttachments})
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	for _, path := range earlier {
		if body, err := os.ReadFile(path); err != nil || string(body) != "earlier kept wal" {
			t.Fatalf("an earlier kept -wal %s was overwritten: %q, %v", path, body, err)
		}
	}
	if len(result.OldSidecars) != 1 {
		t.Fatalf("kept sidecars = %v, want this restore's -wal", result.OldSidecars)
	}
	if body, err := os.ReadFile(result.OldSidecars[0]); err != nil || string(body) != "this restore's wal" {
		t.Fatalf("this restore's kept -wal %s holds %q, %v", result.OldSidecars[0], body, err)
	}
}

// A backup whose fervid.db is empty (zero bytes, schema version 0) is
// refused as a sentence before anything live is touched: it would replace
// the live data with nothing.
func TestR5Backup5RestoreRefusesAnEmptyBackupDatabase(t *testing.T) {
	root := t.TempDir()
	liveDB, liveAttachments, backup := r5Backup5Live(t, root)
	if err := os.Truncate(backup.DBPath, 0); err != nil {
		t.Fatal(err)
	}
	liveBefore := r5Backup5Entries(t, filepath.Dir(liveDB))
	_, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backup.Path, DBPath: liveDB, AttachmentDir: liveAttachments})
	var refused *RestoreRefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("restore of an empty backup database: %v, want a refusal", err)
	}
	want := "the backup " + backup.Path + " has no Fervid Budget schema (its schema version is 0): its database is empty or is not a Fervid Budget database. Nothing was changed."
	if !strings.Contains(refused.Reason, want) {
		t.Fatalf("refusal reason:\n got %s\nwant it to contain %s", refused.Reason, want)
	}
	if got := r5Backup5Marker(t, liveDB); got != "after" {
		t.Fatalf("the refused restore changed the live database: %q", got)
	}
	if got := r5Backup5Entries(t, filepath.Dir(liveDB)); !slices.Equal(got, liveBefore) {
		t.Fatalf("the refused restore touched the live folder: before %v, after %v", liveBefore, got)
	}
}

// The schema check only reads the backup: a WAL-mode backup in a read-only
// folder restores, and nothing (no -wal or -shm) is written beside it.
func TestR5Backup5RestoreReadsAWALBackupInAReadOnlyFolder(t *testing.T) {
	root := t.TempDir()
	liveDB, liveAttachments, backup := r5Backup5Live(t, root)
	raw, err := sql.Open("sqlite", backup.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	var mode string
	if err := raw.QueryRow(`PRAGMA journal_mode=WAL`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	before := r5Backup5Entries(t, backup.Path)
	if err := os.Chmod(backup.Path, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(backup.Path, 0700) })
	if _, err := RestoreBackup(context.Background(), RestoreOptions{BackupPath: backup.Path, DBPath: liveDB, AttachmentDir: liveAttachments}); err != nil {
		t.Fatalf("restore of a WAL-mode backup in a read-only folder: %v", err)
	}
	if got := r5Backup5Entries(t, backup.Path); !slices.Equal(got, before) {
		t.Fatalf("the restore wrote into the backup folder: before %v, after %v", before, got)
	}
	if got := r5Backup5Marker(t, liveDB); got != "backup" {
		t.Fatalf("live database holds %q, want backup", got)
	}
}
