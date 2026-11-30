// backup.go creates, prunes and restores backups.
//
// A backup is a folder backup-YYYYMMDD-HHMMSS (with a -NN suffix if that name
// is taken, or another backup is still being built under it) holding
// fervid.db, a consistent copy of the database made with VACUUM INTO;
// attachments/, a copy of the attachment folder; and manifest.json, which
// records where the attachments originally lived. It is built in a ".tmp"
// folder and renamed when complete, so a crash never leaves a backup that
// looks finished. Every file and folder is created owner-only.
//
// Backups in one process run one at a time (the daily scheduler and "Back up
// now" share backupMu). Each claims its name by creating its ".tmp" folder,
// which fails if the folder exists, so a backup in another process (the
// --backup command) never shares a folder either. A ".tmp" folder untouched
// for staleTempAge is a crashed backup and is removed when the next starts.

package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	backupDBName       = "fervid.db"       // the database file inside a backup
	backupAttachDir    = "attachments"     // the attachment folder inside a backup
	backupManifestFile = "manifest.json"   // the manifest inside a backup
	backupStampLayout  = "20060102-150405" // the time in a backup-<stamp> folder name
	backupTempSuffix   = ".tmp"            // marks a backup folder still being built
	staleTempAge       = time.Hour         // a .tmp folder this old is a crashed backup
)

// backupMu makes backups in this process run one at a time.
var backupMu sync.Mutex

// IsBackupName reports whether a folder name is a finished backup: backup-*,
// but not a ".tmp" folder that is still being built or was left by a crash.
func IsBackupName(name string) bool {
	return strings.HasPrefix(name, "backup-") && !strings.HasSuffix(name, backupTempSuffix)
}

// BackupOptions says what to back up and where. Now overrides the clock that
// names the backup; nil means time.Now.
type BackupOptions struct {
	DBPath        string
	AttachmentDir string
	BackupDir     string
	Now           func() time.Time
}

// BackupInfo describes a finished backup: its folder, the database and
// attachment copies inside it, and the time it was stamped with.
type BackupInfo struct {
	Path          string
	DBPath        string
	AttachmentDir string
	CreatedAt     time.Time
}

// RestoreOptions names the backup folder to restore and the live database
// file and attachment folder it replaces.
type RestoreOptions struct {
	BackupPath    string
	DBPath        string
	AttachmentDir string
	// NewDatabase says the target has no database yet: a first restore onto
	// a new server. Its folders are then created. Without it a missing
	// database is refused and no folder is created (ruling R4-14).
	NewDatabase bool
}

// Backup is CreateBackup with positional arguments and the real clock.
func Backup(ctx context.Context, dbPath, attachmentDir, backupDir string) (BackupInfo, error) {
	return CreateBackup(ctx, BackupOptions{
		DBPath:        dbPath,
		AttachmentDir: attachmentDir,
		BackupDir:     backupDir,
	})
}

// CreateBackup writes a new backup folder under opts.BackupDir and returns its
// paths. A missing attachment folder is backed up as an empty one. On any
// failure the half-built ".tmp" folder is removed. It waits for any backup
// already running in this process, then removes stale ".tmp" folders.
func CreateBackup(ctx context.Context, opts BackupOptions) (BackupInfo, error) {
	if opts.DBPath == "" || opts.BackupDir == "" {
		return BackupInfo{}, fmt.Errorf("%w: database path and backup directory are required", ErrValidation)
	}
	if _, err := os.Stat(opts.DBPath); err != nil {
		return BackupInfo{}, err
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	createdAt := now()
	if err := os.MkdirAll(opts.BackupDir, 0700); err != nil {
		return BackupInfo{}, err
	}

	backupMu.Lock()
	defer backupMu.Unlock()
	removeStaleBackupTemps(ctx, opts.BackupDir, time.Now())
	finalPath, tempPath, err := claimBackupPath(opts.BackupDir, createdAt)
	if err != nil {
		return BackupInfo{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tempPath)
		}
	}()

	dbBackupPath := filepath.Join(tempPath, backupDBName)
	if err := backupSQLite(ctx, opts.DBPath, dbBackupPath); err != nil {
		return BackupInfo{}, err
	}
	attachmentBackupPath := filepath.Join(tempPath, backupAttachDir)
	if err := copyTree(ctx, opts.AttachmentDir, attachmentBackupPath); err != nil {
		return BackupInfo{}, err
	}
	sourceAttachmentAbs, err := filepath.Abs(opts.AttachmentDir)
	if err != nil {
		return BackupInfo{}, err
	}
	if err := writeBackupManifest(tempPath, backupManifest{
		CreatedAt:           createdAt.Format(time.RFC3339),
		DatabaseFile:        backupDBName,
		AttachmentDir:       backupAttachDir,
		SourceDBPath:        opts.DBPath,
		SourceAttachment:    opts.AttachmentDir,
		SourceAttachmentAbs: sourceAttachmentAbs,
	}); err != nil {
		return BackupInfo{}, err
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		return BackupInfo{}, err
	}
	cleanup = false

	return BackupInfo{
		Path:          finalPath,
		DBPath:        filepath.Join(finalPath, backupDBName),
		AttachmentDir: filepath.Join(finalPath, backupAttachDir),
		CreatedAt:     createdAt,
	}, nil
}

// Restore is RestoreBackup with positional arguments.
func Restore(ctx context.Context, backupPath, dbPath, attachmentDir string) error {
	_, err := RestoreBackup(ctx, RestoreOptions{
		BackupPath:    backupPath,
		DBPath:        dbPath,
		AttachmentDir: attachmentDir,
	})
	return err
}

// RestoreResult names, by absolute path, the copies a restore kept of what
// it replaced (ruling R5-13): the database, any -wal and -shm files beside
// it, and the attachment folder. A path is empty, and OldSidecars has no
// entry, when there was nothing there to replace.
type RestoreResult struct {
	OldDBPath        string
	OldSidecars      []string
	OldAttachmentDir string
}

// RestoreBackup replaces the live database and attachment folder with a
// backup's. Everything is first copied beside the live files (".restore-new-"),
// and attachment paths stored in the copied database are rewritten to the live
// attachment folder. Only then are the live files moved aside
// (".restore-old-<stamp>") and the copies moved in. If a step fails the
// originals are put back. On success the moved-aside originals are kept, so
// restoring the wrong backup loses nothing (ruling R5-13), and the result
// says where they are.
//
// A backup made by a newer build than this one is refused before anything is
// touched: the server would refuse to start on it (ruling R5-13).
//
// The application must be stopped while this runs. A server still running
// would keep writing to the replaced file, and every later write would be
// lost, so the restore is refused while the live database is open anywhere
// else (ruling R2-24), and the live database is locked until it is replaced.
func RestoreBackup(ctx context.Context, opts RestoreOptions) (RestoreResult, error) {
	if opts.BackupPath == "" || opts.DBPath == "" || opts.AttachmentDir == "" {
		return RestoreResult{}, fmt.Errorf("%w: backup path, database path, and attachment directory are required", ErrValidation)
	}
	backupDB := filepath.Join(opts.BackupPath, backupDBName)
	backupAttachments := filepath.Join(opts.BackupPath, backupAttachDir)
	if _, err := os.Stat(backupDB); err != nil {
		return RestoreResult{}, err
	}
	if info, err := os.Stat(backupAttachments); errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
		return RestoreResult{}, &RestoreRefusedError{Reason: fmt.Sprintf("the backup %s has no attachments folder, so restoring it would delete every attachment file. Nothing was changed. Copy the whole backup folder, including attachments, and run the restore again.", opts.BackupPath)}
	} else if err != nil {
		return RestoreResult{}, err
	}
	if err := checkBackupSchema(opts.BackupPath, backupDB); err != nil {
		return RestoreResult{}, err
	}
	if err := checkRestoreTarget(opts); err != nil {
		return RestoreResult{}, err
	}
	unlock, err := lockLiveDB(ctx, opts.DBPath)
	if err != nil {
		return RestoreResult{}, err
	}
	defer unlock()
	if opts.NewDatabase {
		if err := os.MkdirAll(filepath.Dir(opts.DBPath), 0700); err != nil {
			return RestoreResult{}, err
		}
		if err := os.MkdirAll(filepath.Dir(opts.AttachmentDir), 0700); err != nil {
			return RestoreResult{}, err
		}
	}

	stamp, err := freeRestoreStamp(opts, time.Now())
	if err != nil {
		return RestoreResult{}, err
	}
	newDB := opts.DBPath + ".restore-new-" + stamp
	newAttachments := opts.AttachmentDir + ".restore-new-" + stamp
	if err := os.RemoveAll(newDB); err != nil {
		return RestoreResult{}, err
	}
	if err := os.RemoveAll(newAttachments); err != nil {
		return RestoreResult{}, err
	}
	if err := copyFile(ctx, backupDB, newDB); err != nil {
		return RestoreResult{}, err
	}
	if err := copyTree(ctx, backupAttachments, newAttachments); err != nil {
		return RestoreResult{}, errors.Join(err, os.Remove(newDB))
	}

	// Relocation changes the directory serving files. Rewrite metadata only in
	// this private staging copy; the immutable backup and the live DB are untouched.
	if err := prepareRestoredDB(ctx, newDB, opts.BackupPath, newAttachments, opts.AttachmentDir); err != nil {
		return RestoreResult{}, errors.Join(err, os.Remove(newDB), os.RemoveAll(newAttachments))
	}

	// The -wal and -shm files belong to the database being replaced. Left beside
	// the restored file, SQLite would replay that WAL into it on the next open —
	// after an unclean stop the WAL holds most of the live data — so the restore
	// would silently serve the old database. They move aside with it and come
	// back with it on rollback.
	sidecarsOld, err := moveDBSidecars(opts.DBPath, opts.DBPath+".restore-old-"+stamp)
	if err != nil {
		_ = os.Remove(newDB)
		_ = os.RemoveAll(newAttachments)
		return RestoreResult{}, err
	}
	dbOld, err := replacePath(opts.DBPath, newDB, stamp)
	if err != nil {
		_ = os.Remove(newDB)
		_ = os.RemoveAll(newAttachments)
		return RestoreResult{}, errors.Join(err, restoreDBSidecars(opts.DBPath, sidecarsOld))
	}
	attachmentsOld, err := replacePath(opts.AttachmentDir, newAttachments, stamp)
	if err != nil {
		rollbackErr := rollbackReplace(opts.DBPath, dbOld)
		sidecarErr := restoreDBSidecars(opts.DBPath, sidecarsOld)
		cleanupErr := os.RemoveAll(newAttachments)
		return RestoreResult{}, errors.Join(err, rollbackErr, sidecarErr, cleanupErr)
	}
	var result RestoreResult
	if _, err := os.Lstat(dbOld); err == nil {
		result.OldDBPath = AbsOrSame(dbOld)
	}
	for _, suffix := range dbSidecarSuffixes {
		if old, ok := sidecarsOld[suffix]; ok {
			result.OldSidecars = append(result.OldSidecars, AbsOrSame(old))
		}
	}
	if _, err := os.Lstat(attachmentsOld); err == nil {
		result.OldAttachmentDir = AbsOrSame(attachmentsOld)
	}
	return result, nil
}

// checkBackupSchema refuses a backup whose database a newer build migrated
// past this build's newest migration (ruling R5-13): the server would refuse
// to start on it, as migrate does, and the live database would be gone. It
// also refuses one with no schema at all (version below 1): an empty file,
// or one that is not a SQLite database, would replace the live data with
// nothing. It reads the version from the file header and never opens the
// backup with SQLite, so it cannot write to the backup.
func checkBackupSchema(backupPath, backupDB string) error {
	version, err := sqliteUserVersion(backupDB)
	if err != nil {
		return fmt.Errorf("read the backup's schema version: %w", err)
	}
	if version < 1 {
		return &RestoreRefusedError{Reason: fmt.Sprintf("the backup %s has no Fervid Budget schema (its schema version is %d): its database is empty or is not a Fervid Budget database. Nothing was changed. Use a complete backup folder and run the restore again.", backupPath, version)}
	}
	if latest := migrations[len(migrations)-1].Version; version > latest {
		return &RestoreRefusedError{Reason: fmt.Sprintf("the backup %s was made by a newer build of Fervid Budget: its schema version is %d, and the newest this build knows is %d. Nothing was changed. Restore it with that newer build, or restore a backup taken before that build was deployed.", backupPath, version, latest)}
	}
	return nil
}

// sqliteUserVersion reads PRAGMA user_version from the header of the SQLite
// file at path: a big-endian 32-bit number at offset 60. A file too short to
// hold a header, or without SQLite's magic string, has version 0. The header
// is what a restore copies: a backup is a single file with no WAL beside it.
func sqliteUserVersion(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	header := make([]byte, 100)
	if _, err := io.ReadFull(f, header); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	if string(header[:16]) != "SQLite format 3\x00" {
		return 0, nil
	}
	return int(int32(binary.BigEndian.Uint32(header[60:64]))), nil
}

// freeRestoreStamp names this restore's ".restore-new-" and ".restore-old-"
// copies by the time now, adding -01, -02 ... while an earlier restore's kept
// copy has that name, so a kept copy is never removed to make room.
func freeRestoreStamp(opts RestoreOptions, now time.Time) (string, error) {
	base := now.Format(backupStampLayout)
	for i := 0; ; i++ {
		stamp := base
		if i > 0 {
			stamp = fmt.Sprintf("%s-%02d", base, i)
		}
		// The names replacePath and moveDBSidecars give the kept copies.
		oldDB := opts.DBPath + ".restore-old-" + stamp
		taken := false
		for _, path := range []string{oldDB, oldDB + dbSidecarSuffixes[0], oldDB + dbSidecarSuffixes[1], opts.AttachmentDir + ".restore-old-" + stamp} {
			if _, err := os.Lstat(path); err == nil {
				taken = true
			} else if !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
		}
		if !taken {
			return stamp, nil
		}
	}
}

// checkRestoreTarget refuses a restore whose target database does not exist,
// unless opts.NewDatabase says that is expected, and one with NewDatabase over
// a database that does exist (ruling R4-14). A FERVID_DB that names no
// database is most often a relative path read from the wrong folder: the
// restore would land beside it and leave the live database as it was.
func checkRestoreTarget(opts RestoreOptions) error {
	_, err := os.Stat(opts.DBPath)
	switch {
	case errors.Is(err, fs.ErrNotExist) && !opts.NewDatabase:
		return &RestoreRefusedError{Reason: fmt.Sprintf("there is no database at %s, so nothing was restored. Check FERVID_DB: a relative path is read from the folder the command runs in. If this is a new server with no database yet, add --new-database and run the restore again.", AbsOrSame(opts.DBPath))}
	case err == nil && opts.NewDatabase:
		return &RestoreRefusedError{Reason: fmt.Sprintf("--new-database is for a server with no database, but %s exists. Nothing was changed. Run the restore again without --new-database to replace it.", AbsOrSame(opts.DBPath))}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return nil
}

// AbsOrSame is path made absolute against the working folder, or path itself
// when that fails. The restore refusals and the Backups screen's restore
// command and steps use it, so the command works from any folder (ruling
// R4-14); a path it cannot make absolute is shown as configured, and the
// restore refuses a database it cannot find rather than restoring beside it.
func AbsOrSame(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// RestoreRefusedError refuses a restore because the backup is incomplete:
// restoring it would lose attachment files (ruling R3-2), or because its
// target is not the expected one (ruling R4-14). Nothing live has been
// changed when it is returned. Reason is a sentence for the operator.
type RestoreRefusedError struct{ Reason string }

func (e *RestoreRefusedError) Error() string { return "restore refused: " + e.Reason }

// ErrDatabaseInUse refuses a restore while the live database is open in
// another process, such as the running server.
var ErrDatabaseInUse = errors.New("the database is in use: stop the Fervid Budget server (and anything else using the database), then run the restore again")

// lockLiveDB takes an exclusive lock on the live database at dbPath and holds
// it until the returned function is called. It fails with ErrDatabaseInUse
// when any other connection has the database open: in WAL mode every open
// connection holds a shared lock, even when idle. Switching the database to
// rollback-journal mode first folds its WAL into the file, so no sidecar is
// left for a still-open connection to write to; the server's Open turns WAL
// back on. A database that does not exist yet needs no lock. A file SQLite
// reports as not a database or corrupt is not locked either, so a damaged
// database can still be replaced. Any other failure (an I/O or permission
// error, say) refuses the restore: going ahead unlocked could swap the file
// out from under a running server.
func lockLiveDB(ctx context.Context, dbPath string) (func(), error) {
	if _, err := os.Stat(dbPath); errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil
	} else if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(0)")
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	unlock := func() { conn.Close(); db.Close() }
	var mode string
	err = conn.QueryRowContext(ctx, `PRAGMA locking_mode=EXCLUSIVE`).Scan(&mode)
	if err == nil {
		err = conn.QueryRowContext(ctx, `PRAGMA journal_mode=DELETE`).Scan(&mode)
	}
	if err == nil {
		_, err = conn.ExecContext(ctx, `BEGIN EXCLUSIVE`)
	}
	if err == nil {
		// In exclusive locking mode the lock outlives the transaction.
		_, err = conn.ExecContext(ctx, `COMMIT`)
	}
	if err == nil {
		return unlock, nil
	}
	var sqliteErr *sqlite.Error
	code := -1
	if errors.As(err, &sqliteErr) {
		code = sqliteErr.Code() & 0xff // the primary result code
	}
	switch code {
	case sqlite3.SQLITE_NOTADB, sqlite3.SQLITE_CORRUPT:
		slog.WarnContext(ctx, "restore: the live database is damaged, so it is replaced without a lock", "error", err)
		return unlock, nil
	case sqlite3.SQLITE_BUSY:
		unlock()
		return nil, ErrDatabaseInUse
	default:
		unlock()
		return nil, fmt.Errorf("the live database could not be locked for the restore (%v), so nothing was changed: stop the Fervid Budget server and check the database file and its folder can be written, then run the restore again", err)
	}
}

// dbSidecarSuffixes are SQLite's write-ahead log and shared-memory files,
// which sit beside the database file.
var dbSidecarSuffixes = []string{"-wal", "-shm"}

// moveDBSidecars renames dbPath's -wal and -shm files to sit beside oldBase and
// returns the suffix → moved path of each one that existed.
func moveDBSidecars(dbPath, oldBase string) (map[string]string, error) {
	moved := map[string]string{}
	for _, suffix := range dbSidecarSuffixes {
		src := dbPath + suffix
		if _, err := os.Stat(src); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, errors.Join(err, restoreDBSidecars(dbPath, moved))
		}
		dst := oldBase + suffix
		if err := os.RemoveAll(dst); err != nil {
			return nil, errors.Join(err, restoreDBSidecars(dbPath, moved))
		}
		if err := os.Rename(src, dst); err != nil {
			return nil, errors.Join(err, restoreDBSidecars(dbPath, moved))
		}
		moved[suffix] = dst
	}
	return moved, nil
}

// restoreDBSidecars moves sidecars moved by moveDBSidecars back beside dbPath.
func restoreDBSidecars(dbPath string, moved map[string]string) error {
	var errs []error
	for suffix, old := range moved {
		errs = append(errs, os.Rename(old, dbPath+suffix))
	}
	return errors.Join(errs...)
}

// PruneBackups applies the retention policy: every backup younger than keepDays is
// kept, and so is the newest backup of each of the keepMonths calendar months
// before the current one. Every other finished backup is removed; ".tmp"
// folders are left to CreateBackup's stale clean-up. A backup stamped after
// now (a clock that ran ahead, a folder copied from a host whose time is
// ahead, or a clock that jumped back) is kept, because now itself may be the
// wrong time, but it is never a month's backup. A backup's
// age is the timestamp in its folder name (the time CreateBackup stamped on it),
// which survives a copy to another disk; a folder whose name carries no time
// falls back to its mtime and is never a month's backup.
func PruneBackups(backupDir string, keepDays, keepMonths int, now time.Time) error {
	if backupDir == "" || keepDays <= 0 {
		return nil
	}
	dayCutoff := now.AddDate(0, 0, -keepDays)
	firstMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -keepMonths, 0)
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return err
	}
	type candidate struct {
		name     string
		at       time.Time
		fromName bool
	}
	var backups []candidate
	newestOfMonth := map[string]candidate{}
	for _, entry := range entries {
		if !entry.IsDir() || !IsBackupName(entry.Name()) {
			continue
		}
		c := candidate{name: entry.Name()}
		c.at, c.fromName = backupTimeFromName(entry.Name(), now.Location())
		if !c.fromName {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			c.at = info.ModTime()
		}
		backups = append(backups, c)
		if c.fromName && keepMonths > 0 && !c.at.Before(firstMonth) && !c.at.After(now) {
			month := c.at.Format("2006-01")
			if cur, ok := newestOfMonth[month]; !ok || c.at.After(cur.at) || (c.at.Equal(cur.at) && c.name > cur.name) {
				newestOfMonth[month] = c
			}
		}
	}
	for _, c := range backups {
		if !c.at.Before(dayCutoff) {
			continue
		}
		if c.fromName && newestOfMonth[c.at.Format("2006-01")].name == c.name {
			continue
		}
		if err := os.RemoveAll(filepath.Join(backupDir, c.name)); err != nil {
			return err
		}
	}
	return nil
}

// backupTimeFromName reads the time from a folder named by claimBackupPath:
// backup-YYYYMMDD-HHMMSS, optionally followed by a -NN collision suffix.
func backupTimeFromName(name string, loc *time.Location) (time.Time, bool) {
	const layout = backupStampLayout
	rest := strings.TrimPrefix(name, "backup-")
	if len(rest) < len(layout) {
		return time.Time{}, false
	}
	if tail := rest[len(layout):]; tail != "" && !strings.HasPrefix(tail, "-") {
		return time.Time{}, false
	}
	at, err := time.ParseInLocation(layout, rest[:len(layout)], loc)
	if err != nil {
		return time.Time{}, false
	}
	return at, true
}

// backupManifest is manifest.json. SourceAttachment and SourceAttachmentAbs
// record where the attachments lived when the backup was taken, so a restore
// can rewrite stored attachment paths to the new location.
type backupManifest struct {
	CreatedAt           string `json:"created_at"`
	DatabaseFile        string `json:"database_file"`
	AttachmentDir       string `json:"attachment_dir"`
	SourceDBPath        string `json:"source_db_path"`
	SourceAttachment    string `json:"source_attachment_dir"`
	SourceAttachmentAbs string `json:"source_attachment_absolute,omitempty"`
}

// backupSQLite writes a consistent copy of the database at sourcePath to
// destPath, owner-only. A partial copy is removed on failure.
func backupSQLite(ctx context.Context, sourcePath, destPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0700); err != nil {
		return err
	}
	// VACUUM INTO asks SQLite to create a transactionally consistent database
	// image. A plain file copy can miss pages that are still in a WAL file.
	db, err := sql.Open("sqlite", sourcePath)
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.Remove(destPath)
		}
	}()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return err
	}
	_, execErr := db.ExecContext(ctx, "VACUUM INTO ?", destPath)
	closeErr := db.Close()
	if execErr != nil {
		return errors.Join(execErr, closeErr)
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Chmod(destPath, 0600); err != nil {
		return err
	}
	complete = true
	return nil
}

// writeBackupManifest writes manifest.json into dir; the file must not exist.
func writeBackupManifest(dir string, manifest backupManifest) error {
	path := filepath.Join(dir, backupManifestFile)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	encodeErr := enc.Encode(manifest)
	closeErr := f.Close()
	if encodeErr != nil || closeErr != nil {
		_ = os.Remove(path)
	}
	return errors.Join(encodeErr, closeErr)
}

// claimBackupPath names a new backup folder for time t, adding -01, -02 ...
// when a finished backup or another backup's ".tmp" folder has that name, and
// claims the name by creating its ".tmp" folder.
func claimBackupPath(backupDir string, t time.Time) (finalPath, tempPath string, err error) {
	base := filepath.Join(backupDir, "backup-"+t.Format(backupStampLayout))
	for i := 0; ; i++ {
		finalPath = base
		if i > 0 {
			finalPath = fmt.Sprintf("%s-%02d", base, i)
		}
		if _, err := os.Lstat(finalPath); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", "", err
		}
		tempPath = finalPath + backupTempSuffix
		if err := os.Mkdir(tempPath, 0700); errors.Is(err, fs.ErrExist) {
			continue
		} else if err != nil {
			return "", "", err
		}
		return finalPath, tempPath, nil
	}
}

// removeStaleBackupTemps removes the ".tmp" folders in backupDir last changed
// more than staleTempAge before now: backups that crashed part-way. Younger
// ones may belong to a backup still running in another process. It assumes a
// backup finishes within staleTempAge: the .tmp folder's mtime does not change
// while files are written deeper inside it. A failure is only logged, so
// clean-up never blocks the backup.
func removeStaleBackupTemps(ctx context.Context, backupDir string, now time.Time) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		slog.WarnContext(ctx, "stale backup clean-up could not list the backup folder", "backup_dir", backupDir, "error", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, "backup-") || !strings.HasSuffix(name, backupTempSuffix) {
			continue
		}
		path := filepath.Join(backupDir, name)
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			slog.WarnContext(ctx, "stale backup clean-up could not inspect a temp folder", "path", path, "error", err)
			continue
		}
		if now.Sub(info.ModTime()) > staleTempAge {
			if err := os.RemoveAll(path); err != nil {
				slog.WarnContext(ctx, "stale backup clean-up could not remove a temp folder", "path", path, "error", err)
			}
		}
	}
}

// copyTree copies the folder src to dst (which must not contain the files
// yet). An empty or missing src produces an empty dst. Links and special files
// are refused rather than followed.
func copyTree(ctx context.Context, src, dst string) error {
	if src == "" {
		return os.MkdirAll(dst, 0700)
	}
	info, err := os.Lstat(src)
	if os.IsNotExist(err) {
		return os.MkdirAll(dst, 0700)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: attachment source must be a directory", ErrValidation)
	}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: backups cannot include links or special files", ErrValidation)
		}
		return copyFile(ctx, path, target)
	})
}

// copyFile copies one regular file to dst, which must not exist, creating its
// parent folders. The copy is always owner-only (0600), whatever the source's
// permissions. A partial copy is removed on failure.
func copyFile(ctx context.Context, src, dst string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: backup source must be a regular file", ErrValidation)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return errors.Join(copyErr, closeErr)
	}
	if closeErr != nil {
		_ = os.Remove(dst)
	}
	return closeErr
}

// replacePath moves target aside to target.restore-old-<stamp> (if it exists)
// and moves replacement into its place. It returns where the old copy went; if
// the final move fails the old copy is put back.
func replacePath(target, replacement, stamp string) (string, error) {
	oldPath := target + ".restore-old-" + stamp
	if _, err := os.Stat(target); err == nil {
		if err := os.RemoveAll(oldPath); err != nil {
			return "", err
		}
		if err := os.Rename(target, oldPath); err != nil {
			return "", err
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Rename(replacement, target); err != nil {
		return oldPath, errors.Join(err, rollbackReplace(target, oldPath))
	}
	return oldPath, nil
}

// rollbackReplace undoes replacePath: it removes whatever is at target and
// moves the old copy back.
func rollbackReplace(target, oldPath string) error {
	if oldPath == "" {
		return nil
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if _, err := os.Stat(oldPath); err == nil {
		return os.Rename(oldPath, target)
	}
	return nil
}

// prepareRestoredDB readies the staged database copy at dbPath, in one
// transaction, before anything live is touched:
//   - Every stored attachment path is rewritten to point under targetDir,
//     keeping each file's path relative to the attachment folder recorded in
//     the backup's manifest. A path outside that folder is a validation error.
//   - Each of those files must be in the staged attachment copy
//     (stagedAttachments), or the restore is refused (ruling R3-2).
//   - Mail still queued or sending is marked failed (holdRestoredMailTx).
func prepareRestoredDB(ctx context.Context, dbPath, backupPath, stagedAttachments, targetDir string) error {
	contents, err := os.ReadFile(filepath.Join(backupPath, backupManifestFile))
	if err != nil {
		return fmt.Errorf("read restore manifest: %w", err)
	}
	var manifest backupManifest
	if err = json.Unmarshal(contents, &manifest); err != nil {
		return fmt.Errorf("read restore manifest: %w", err)
	}
	targetRoot, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	// Ensure rebased metadata is in the file that will be moved, not a WAL sidecar.
	if _, err = db.ExecContext(ctx, `PRAGMA journal_mode=DELETE`); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	missing, firstMissing := 0, ""
	for _, table := range []string{"payment_attachments", "request_attachments"} {
		var exists int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			continue
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,stored_path FROM `+table)
		if err != nil {
			return err
		}
		type update struct {
			id   int64
			path string
		}
		updates := []update{}
		for rows.Next() {
			var id int64
			var stored string
			if err = rows.Scan(&id, &stored); err != nil {
				rows.Close()
				return err
			}
			relative, matched := manifest.relativeToSourceRoot(stored)
			if !matched {
				rows.Close()
				return fmt.Errorf("%w: attachment %d in %s is outside the recorded backup attachment root", ErrValidation, id, table)
			}
			if info, err := os.Lstat(filepath.Join(stagedAttachments, relative)); err != nil || !info.Mode().IsRegular() {
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					rows.Close()
					return err
				}
				if missing++; firstMissing == "" {
					firstMissing = relative
				}
			}
			updates = append(updates, update{id, filepath.Join(targetRoot, relative)})
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, u := range updates {
			if _, err = tx.ExecContext(ctx, `UPDATE `+table+` SET stored_path=? WHERE id=?`, u.path, u.id); err != nil {
				return err
			}
		}
	}
	if missing > 0 {
		what := "a stored attachment has no file in the backup's attachments folder (" + firstMissing + ")"
		if missing > 1 {
			what = fmt.Sprintf("%d stored attachments have no file in the backup's attachments folder (the first is %s)", missing, firstMissing)
		}
		return &RestoreRefusedError{Reason: what + ", so restoring it would lose attachment files. Nothing was changed. Use a complete copy of the backup folder and run the restore again."}
	}
	if err = holdRestoredMailTx(ctx, tx, time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// MsgMailHeldByRestore is the last error of mail a restore held back.
const MsgMailHeldByRestore = "Held back by a restore: this email may already have been sent before the restore. Retry it only if it is still needed, or dismiss it."

// holdRestoredMailTx marks mail that was queued or sending in the backup as
// failed at now, so a restore never sends it again by itself: the admin
// retries or dismisses it on the Notifications screen (ruling R3-2). A held
// password-reset email drops its link, as one given up on does. A backup made
// before the outbox existed has nothing to hold.
func holdRestoredMailTx(ctx context.Context, tx *sql.Tx, now time.Time) error {
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='mail_outbox'`).Scan(&exists); err != nil || exists == 0 {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE mail_outbox SET status='failed', failed_at=?, last_error=?, claim_token='',
		body=CASE WHEN event=? THEN '' ELSE body END
		WHERE status IN ('queued','sending')`, now.UTC(), MsgMailHeldByRestore, MailEventPasswordReset)
	return err
}

// relativeToSourceRoot returns stored's path relative to the attachment folder
// recorded in the manifest (tried as written, then as an absolute path), or
// false if it lies outside that folder. It never guesses from a file name.
func (m backupManifest) relativeToSourceRoot(stored string) (string, bool) {
	for _, root := range []string{m.SourceAttachment, m.SourceAttachmentAbs} {
		if root == "" || filepath.IsAbs(root) != filepath.IsAbs(stored) {
			continue
		}
		rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(stored))
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel) {
			return rel, true
		}
	}
	return "", false
}
