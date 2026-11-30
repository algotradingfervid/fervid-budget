package store

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// dailyBackupLockName is the lock file the daily backup holds in the backup
// folder while it checks for and makes the day's backup (ruling R4-14).
const dailyBackupLockName = ".daily-backup.lock"

// DailyBackup is the automated daily backup. The server runs it in
// serve mode beside the reminder scheduler, in its own goroutine: the backup
// is a VACUUM INTO read under WAL, so requests keep reading and writing while
// it runs.
type DailyBackup struct {
	DBPath        string
	AttachmentDir string
	BackupDir     string
	// Hour is the local hour (0-23) at or after which the day's backup is due.
	Hour       int
	KeepDays   int
	KeepMonths int
	Log        *slog.Logger
}

// RunIfDue makes today's backup once now has reached today's Hour, unless a
// backup stamped between that moment and now already exists — an earlier
// tick, the run before a restart, or an admin's Create Backup. That makes it
// safe to call as often as the scheduler likes: at most one automated backup
// a day. A backup stamped after now (a clock that ran ahead or jumped back,
// or a folder copied from a host whose time is ahead) is not today's: it is
// logged as a warning and kept (PruneBackups).
//
// The check and the backup run under a lock in the backup folder, so two
// server processes on one backup folder (two releases overlapping during a
// swap, say) make one backup between them: the second skips its tick, and
// its next tick finds the finished backup.
func (d DailyBackup) RunIfDue(ctx context.Context, now time.Time) (BackupInfo, bool, error) {
	due := time.Date(now.Year(), now.Month(), now.Day(), d.Hour, 0, 0, 0, now.Location())
	if now.Before(due) {
		return BackupInfo{}, false, nil
	}
	unlock, err := lockDailyBackup(d.BackupDir)
	if errors.Is(err, errDailyBackupLocked) {
		d.logger().InfoContext(ctx, "daily backup skipped: another process is making it", "backup_dir", d.BackupDir)
		return BackupInfo{}, false, nil
	}
	if err != nil {
		return BackupInfo{}, false, err
	}
	defer unlock()
	made, err := d.backupBetween(ctx, due, now)
	if err != nil || made {
		return BackupInfo{}, false, err
	}
	info, err := CreateBackup(ctx, BackupOptions{
		DBPath: d.DBPath, AttachmentDir: d.AttachmentDir, BackupDir: d.BackupDir,
		Now: func() time.Time { return now },
	})
	if err != nil {
		return BackupInfo{}, false, err
	}
	d.logger().InfoContext(ctx, "daily backup created", "backup_path", info.Path)
	if err := PruneBackups(d.BackupDir, d.KeepDays, d.KeepMonths, now); err != nil {
		d.logger().WarnContext(ctx, "daily backup created but pruning failed", "backup_path", info.Path, "error", err)
	}
	return info, true, nil
}

// errDailyBackupLocked says another process holds the daily-backup lock.
var errDailyBackupLocked = errors.New("the daily backup lock is held by another process")

// lockDailyBackup takes the daily-backup lock in backupDir, creating the
// folder and lock file if needed, and returns the function that lets go. It
// returns errDailyBackupLocked when another process holds it.
//
// The lock is flock(2) on the file, not the file's existence. The system lets
// go of it when its holder's file is closed, which happens however the
// process ends (a crash, SIGKILL, the out-of-memory killer), so a lock left
// by a process that died never blocks backups and needs no age or process-ID
// guess: a lock file on disk with no live holder is taken at once. The file
// itself stays, because removing it would let a process that opened the old
// file and one that creates a new one both hold "the" lock. The backup folder
// must be on a local file system, where flock is honoured. syscall.Flock does
// not build on Windows; accepted, since production is Linux and nothing builds
// for Windows.
func lockDailyBackup(backupDir string) (func(), error) {
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(backupDir, dailyBackupLockName), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errDailyBackupLocked
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

// backupBetween reports whether a finished backup stamped from start to end
// exists. When none does, each one stamped after end is logged as a warning.
func (d DailyBackup) backupBetween(ctx context.Context, start, end time.Time) (bool, error) {
	entries, err := os.ReadDir(d.BackupDir)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var future []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !IsBackupName(name) {
			continue
		}
		at, ok := backupTimeFromName(name, start.Location())
		switch {
		case !ok || at.Before(start):
		case at.After(end):
			future = append(future, name)
		default:
			return true, nil
		}
	}
	for _, name := range future {
		d.logger().WarnContext(ctx, "a backup folder is stamped after the current time, so it does not count as today's backup; check the server clock", "backup", name, "now", end)
	}
	return false, nil
}

// Scheduler checks once immediately, so a server started after the hour
// catches up on the day's backup, then on every interval tick, and returns
// when ctx is cancelled. A failed backup is logged and retried on the next
// tick. now is injected so the loop is deterministic under test.
func (d DailyBackup) Scheduler(ctx context.Context, interval time.Duration, now func() time.Time) {
	d.runLogged(ctx, now())
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.runLogged(ctx, now())
		}
	}
}

// runLogged runs RunIfDue and logs a failure, unless ctx was cancelled.
func (d DailyBackup) runLogged(ctx context.Context, now time.Time) {
	if _, _, err := d.RunIfDue(ctx, now); err != nil && ctx.Err() == nil {
		d.logger().ErrorContext(ctx, "daily backup failed", "error", err)
	}
}

// logger is d.Log, or the default logger when unset.
func (d DailyBackup) logger() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}
