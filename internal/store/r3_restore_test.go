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

// r3RestoreFixture makes a backup of a database whose request_attachments
// row points at one file in the attachment folder, and a live database and
// attachment folder (closed) holding a different marker and file.
func r3RestoreFixture(t *testing.T) (backupPath, liveDB, liveAttachments string) {
	t.Helper()
	root := t.TempDir()
	sourceDB := filepath.Join(root, "source.db")
	attachments := filepath.Join(root, "attachments")
	if err := os.MkdirAll(attachments, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attachments, "invoice.pdf"), []byte("invoice"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", sourceDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE request_attachments (id INTEGER PRIMARY KEY, stored_path TEXT);
		INSERT INTO request_attachments(stored_path) VALUES (?);
		CREATE TABLE r3restore_marker (value TEXT); INSERT INTO r3restore_marker VALUES ('backup');
		PRAGMA user_version = 1`, // a backup always has a schema; version 0 is refused (R5-13)
		filepath.Join(attachments, "invoice.pdf")); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := CreateBackup(context.Background(), BackupOptions{DBPath: sourceDB, AttachmentDir: attachments, BackupDir: filepath.Join(root, "backups")})
	if err != nil {
		t.Fatal(err)
	}
	liveDB = filepath.Join(root, "live", "fervid.db")
	live, err := Open(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.DB().Exec(`CREATE TABLE r3restore_marker (value TEXT); INSERT INTO r3restore_marker VALUES ('live')`); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	liveAttachments = filepath.Join(root, "live-attachments")
	if err := os.MkdirAll(liveAttachments, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(liveAttachments, "live.pdf"), []byte("live file"), 0600); err != nil {
		t.Fatal(err)
	}
	return info.Path, liveDB, liveAttachments
}

// r3RestoreAssertLiveUntouched checks a refused restore left the live
// database, the live attachment and no staging or old copies behind.
func r3RestoreAssertLiveUntouched(t *testing.T, liveDB, liveAttachments string) {
	t.Helper()
	db, err := sql.Open("sqlite", liveDB)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRow(`SELECT value FROM r3restore_marker`).Scan(&value); err != nil || value != "live" {
		t.Fatalf("live database after the refused restore = %q, %v; want live", value, err)
	}
	if got, err := os.ReadFile(filepath.Join(liveAttachments, "live.pdf")); err != nil || string(got) != "live file" {
		t.Fatalf("live attachment after the refused restore = %q, %v", got, err)
	}
	for _, dir := range []string{filepath.Dir(liveDB), filepath.Dir(liveAttachments)} {
		if left, _ := filepath.Glob(filepath.Join(dir, "*.restore-*")); len(left) != 0 {
			t.Fatalf("the refused restore left files behind: %v", left)
		}
	}
}

// INT-01 (ruling R3-2): a backup folder with no attachments/ (a partial copy
// to protected storage) is refused before anything live is touched, with a
// sentence that says why.
func TestR3RestoreRefusesABackupWithNoAttachmentsFolder(t *testing.T) {
	backupPath, liveDB, liveAttachments := r3RestoreFixture(t)
	if err := os.RemoveAll(filepath.Join(backupPath, "attachments")); err != nil {
		t.Fatal(err)
	}
	err := Restore(context.Background(), backupPath, liveDB, liveAttachments)
	if refused := (*RestoreRefusedError)(nil); !errors.As(err, &refused) {
		t.Fatalf("restore of a backup with no attachments folder = %v, want a RestoreRefusedError", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "no attachments folder") {
		t.Fatalf("refusal does not say why: %v", err)
	}
	r3RestoreAssertLiveUntouched(t, liveDB, liveAttachments)
}

// INT-01: a stored attachment whose file is missing from the backup's copy is
// refused, naming the file, and the live files stay.
func TestR3RestoreRefusesWhenAStoredAttachmentHasNoFile(t *testing.T) {
	backupPath, liveDB, liveAttachments := r3RestoreFixture(t)
	if err := os.Remove(filepath.Join(backupPath, "attachments", "invoice.pdf")); err != nil {
		t.Fatal(err)
	}
	err := Restore(context.Background(), backupPath, liveDB, liveAttachments)
	if refused := (*RestoreRefusedError)(nil); !errors.As(err, &refused) {
		t.Fatalf("restore with a missing attachment file = %v, want a RestoreRefusedError", err)
	}
	if !strings.Contains(err.Error(), "invoice.pdf") {
		t.Fatalf("refusal does not name the missing file: %v", err)
	}
	r3RestoreAssertLiveUntouched(t, liveDB, liveAttachments)
}

// INT-01: a payment attachment whose file is missing from the backup's copy
// is refused the same way as a request attachment.
func TestR3RestoreRefusesWhenAPaymentAttachmentHasNoFile(t *testing.T) {
	backupPath, liveDB, liveAttachments := r3RestoreFixture(t)
	db, err := sql.Open("sqlite", filepath.Join(backupPath, "fervid.db"))
	if err != nil {
		t.Fatal(err)
	}
	var source string
	if err := db.QueryRow(`SELECT stored_path FROM request_attachments`).Scan(&source); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE payment_attachments (id INTEGER PRIMARY KEY, stored_path TEXT);
		INSERT INTO payment_attachments(stored_path) VALUES (?)`, filepath.Join(filepath.Dir(source), "receipt.pdf")); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	err = Restore(context.Background(), backupPath, liveDB, liveAttachments)
	if refused := (*RestoreRefusedError)(nil); !errors.As(err, &refused) {
		t.Fatalf("restore with a missing payment attachment file = %v, want a RestoreRefusedError", err)
	}
	if !strings.Contains(err.Error(), "receipt.pdf") {
		t.Fatalf("refusal does not name the missing file: %v", err)
	}
	r3RestoreAssertLiveUntouched(t, liveDB, liveAttachments)
}

// Positive control: the same backup with its attachment file restores, and
// the stored path points at the file in the live folder.
func TestR3RestoreSucceedsWhenEveryAttachmentFileIsPresent(t *testing.T) {
	backupPath, liveDB, liveAttachments := r3RestoreFixture(t)
	if err := Restore(context.Background(), backupPath, liveDB, liveAttachments); err != nil {
		t.Fatalf("restore of a complete backup: %v", err)
	}
	db, err := sql.Open("sqlite", liveDB)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var stored string
	if err := db.QueryRow(`SELECT stored_path FROM request_attachments`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(stored); err != nil || string(got) != "invoice" {
		t.Fatalf("restored attachment at %s = %q, %v", stored, got, err)
	}
}

// INT-05 (ruling R3-2): mail that was queued or being sent when the backup was
// taken is marked failed by the restore, so nothing is sent again by itself.
// Sent and already-failed mail is left as it was.
func TestR3RestoreMarksQueuedAndSendingMailFailed(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbPath := filepath.Join(root, "fervid.db")
	attachments := filepath.Join(root, "attachments")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	admin, _ := seedActorAndHead(t, s)
	at := time.Now().Add(-time.Hour)
	queue := func(subject string) {
		t.Helper()
		if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: subject, Event: "request_approved"}, at); err != nil {
			t.Fatal(err)
		}
	}
	claim := func() OutboxMail {
		t.Helper()
		m, ok, err := s.ClaimNextMail(ctx, at, at)
		if err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
		return m
	}
	queue("sent")
	if err := s.MarkMailSent(ctx, claim(), at); err != nil {
		t.Fatal(err)
	}
	queue("sending")
	claim()
	queue("queued")
	if err := s.EnqueueMail(ctx, OutboxMail{To: []string{"x@test"}, Subject: "reset", Body: "one-time link", Event: MailEventPasswordReset}, at); err != nil {
		t.Fatal(err)
	}
	info, err := Backup(ctx, dbPath, attachments, filepath.Join(root, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, info.Path, dbPath, attachments); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if m, ok, err := s.ClaimNextMail(ctx, time.Now().Add(24*time.Hour), time.Now()); err != nil || ok {
		t.Fatalf("after the restore the worker could claim %q (%v, %v); want nothing", m.Subject, ok, err)
	}
	if err := s.RequeueStaleMail(ctx, time.Now().Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ClaimNextMail(ctx, time.Now().Add(24*time.Hour), time.Now()); err != nil || ok {
		t.Fatalf("a stale-claim requeue after the restore made mail sendable (%v, %v)", ok, err)
	}
	total, failed, err := s.FailedMail(ctx, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("failed mail after the restore = %d, want 3 (sending, queued, reset)", total)
	}
	for _, m := range failed {
		if !strings.Contains(strings.ToLower(m.LastError), "restore") {
			t.Fatalf("failed mail %q does not say it was held back by the restore: %q", m.Subject, m.LastError)
		}
	}
	var sent int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM mail_outbox WHERE status='sent'`).Scan(&sent); err != nil || sent != 1 {
		t.Fatalf("sent mail after the restore = %d, %v; want 1", sent, err)
	}
	var resetBody string
	if err := s.DB().QueryRow(`SELECT body FROM mail_outbox WHERE event=?`, MailEventPasswordReset).Scan(&resetBody); err != nil || resetBody != "" {
		t.Fatalf("a held-back reset email kept its link: %q, %v", resetBody, err)
	}
	// Positive control: the admin's retry on the Notifications screen queues
	// the held-back mail again.
	if err := s.RetryAllFailedMail(ctx, admin, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ClaimNextMail(ctx, time.Now().Add(time.Minute), time.Now()); err != nil || !ok {
		t.Fatalf("the admin's retry did not queue the mail again (%v, %v)", ok, err)
	}
}

// JOB-05: a backup folder stamped in the future (a clock that ran ahead, or a
// folder copied from a host whose time is ahead) is not today's backup. It is
// logged as a warning, the daily backup still runs, and pruning keeps it:
// the clock may be what is wrong.
func TestR3RestoreFutureStampedBackupDoesNotStopDailyBackups(t *testing.T) {
	ctx := context.Background()
	job, logs := dailyBackupFixture(t)
	ahead := time.Date(2027, 11, 29, 3, 0, 0, 0, time.Local)
	if _, err := CreateBackup(ctx, BackupOptions{DBPath: job.DBPath, AttachmentDir: job.AttachmentDir, BackupDir: job.BackupDir, Now: func() time.Time { return ahead }}); err != nil {
		t.Fatal(err)
	}
	made := 0
	for day := 0; day < 60; day++ {
		now := time.Date(2026, 11, 30, 2, 30, 0, 0, time.Local).AddDate(0, 0, day)
		_, ok, err := job.RunIfDue(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			made++
		}
	}
	if made != 60 {
		t.Fatalf("daily backups made over 60 days after the clock slip: %d, want 60; folders %v", made, backupNames(t, job.BackupDir))
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "backup-20271129-030000") {
		t.Fatalf("the future-stamped folder was not logged as a warning:\n%s", logs.String())
	}
	kept := false
	for _, name := range backupNames(t, job.BackupDir) {
		kept = kept || name == "backup-20271129-030000"
	}
	if !kept {
		t.Fatal("pruning removed the future-stamped folder")
	}
}

// A clock that jumps back years makes every good backup look stamped in the
// future. The next backups, daily or manual, must not prune any of them.
func TestR3RestoreClockJumpedBackKeepsEveryBackup(t *testing.T) {
	ctx := context.Background()
	job, logs := dailyBackupFixture(t)
	start := time.Date(2026, 9, 1, 3, 0, 0, 0, time.Local)
	for day := 0; day < 40; day++ {
		if _, made, err := job.RunIfDue(ctx, start.AddDate(0, 0, day)); err != nil || !made {
			t.Fatalf("day %d: made=%v err=%v", day, made, err)
		}
	}
	good := backupNames(t, job.BackupDir)
	if len(good) != 31 {
		t.Fatalf("fixture: %d backups before the jump, want 31 (30 days + August's newest)", len(good))
	}
	behind := time.Date(2023, 1, 15, 3, 0, 0, 0, time.Local)
	if _, made, err := job.RunIfDue(ctx, behind); err != nil || !made {
		t.Fatalf("daily backup with the clock behind: made=%v err=%v", made, err)
	}
	if _, err := CreateBackup(ctx, BackupOptions{DBPath: job.DBPath, AttachmentDir: job.AttachmentDir, BackupDir: job.BackupDir, Now: func() time.Time { return behind.Add(time.Hour) }}); err != nil {
		t.Fatal(err)
	}
	if err := PruneBackups(job.BackupDir, job.KeepDays, job.KeepMonths, behind.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	after := map[string]bool{}
	for _, name := range backupNames(t, job.BackupDir) {
		after[name] = true
	}
	for _, name := range good {
		if !after[name] {
			t.Fatalf("backup %s was pruned after the clock jumped back; left %d folders", name, len(after))
		}
	}
	if len(after) != len(good)+2 {
		t.Fatalf("folders after the jump = %d, want %d", len(after), len(good)+2)
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Fatal("the clock jump was not logged as a warning")
	}
}

// Positive control: a backup stamped between the hour and now is still
// today's backup, so a second run the same day makes nothing.
func TestR3RestoreBackupStampedAfterTheHourStillCountsAsToday(t *testing.T) {
	ctx := context.Background()
	job, _ := dailyBackupFixture(t)
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.Local)
	if _, made, err := job.RunIfDue(ctx, now); err != nil || !made {
		t.Fatalf("first run: made=%v err=%v", made, err)
	}
	if _, made, err := job.RunIfDue(ctx, now.Add(time.Hour)); err != nil || made {
		t.Fatalf("second run the same day: made=%v err=%v", made, err)
	}
}
