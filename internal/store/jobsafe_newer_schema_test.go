package store

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// jobsafeStampedDB makes a fully migrated database file, then stamps its
// user_version to version and drops idx_payments_head, standing for a newer
// build that changed the base schema. It returns the file's path.
func jobsafeStampedDB(t *testing.T, version int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "newer.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP INDEX idx_payments_head`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// JOB-03: a database migrated by a newer build is refused, with both
// versions named, and Open writes no schema or row to it. The fixture is
// already in WAL mode, so the journal-mode switch leaves the bytes unchanged.
func TestJobsafeOpenRefusesNewerDatabaseAndWritesNothing(t *testing.T) {
	latest := migrations[len(migrations)-1].Version
	newer := latest + 2
	path := jobsafeStampedDB(t, newer)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err == nil {
		s.Close()
		t.Fatal("Open succeeded on a database newer than this build")
	}
	if !errors.Is(err, ErrDatabaseTooNew) {
		t.Fatalf("Open error = %v, want ErrDatabaseTooNew", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, fmt.Sprint(newer)) || !strings.Contains(msg, fmt.Sprint(latest)) {
		t.Fatalf("error %q does not name both versions %d and %d", msg, newer, latest)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("the refused Open changed the database file")
	}
	if info, err := os.Stat(path + "-wal"); err == nil && info.Size() > 0 {
		t.Fatalf("the refused Open left a %d-byte WAL", info.Size())
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var indexes int
	if err := raw.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='idx_payments_head'`).Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if indexes != 0 {
		t.Fatal("the refused Open recreated idx_payments_head")
	}
}

// Positive control: a database at exactly this build's newest version opens.
func TestJobsafeOpenAcceptsDatabaseAtLatestVersion(t *testing.T) {
	path := jobsafeStampedDB(t, migrations[len(migrations)-1].Version)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open at the latest version: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
