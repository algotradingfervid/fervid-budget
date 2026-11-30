package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// perfdbMmapBytes is the memory map R5-14 asks every connection to use.
const perfdbMmapBytes = 1 << 30

// perfdbPragma reads one integer or text pragma on conn.
func perfdbPragma(t *testing.T, ctx context.Context, conn *sql.Conn, name string) string {
	t.Helper()
	var v string
	if err := conn.QueryRowContext(ctx, "PRAGMA "+name).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", name, err)
	}
	return v
}

// R5-14 (PERF-01): every pooled connection memory-maps the database, so page
// reads no longer each cost a pread system call. Holding several connections
// at once forces the pool to open distinct ones.
func TestPERFDBEveryPooledConnectionMapsTheDatabase(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "fervid.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	const n = 6
	conns := make([]*sql.Conn, 0, n)
	for i := 0; i < n; i++ {
		c, err := st.DB().Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	t.Cleanup(func() {
		for _, c := range conns {
			_ = c.Close()
		}
	})
	if open := st.DB().Stats().OpenConnections; open < n {
		t.Fatalf("pool has %d connections open, want at least %d", open, n)
	}
	for i, c := range conns {
		if got := perfdbPragma(t, ctx, c, "mmap_size"); got != "1073741824" {
			t.Errorf("connection %d: mmap_size = %s, want 1073741824", i, got)
		}
		// The other DSN settings still apply alongside it.
		if got := perfdbPragma(t, ctx, c, "journal_mode"); got != "wal" {
			t.Errorf("connection %d: journal_mode = %s, want wal", i, got)
		}
		if got := perfdbPragma(t, ctx, c, "foreign_keys"); got != "1" {
			t.Errorf("connection %d: foreign_keys = %s, want 1", i, got)
		}
		if got := perfdbPragma(t, ctx, c, "busy_timeout"); got != "5000" {
			t.Errorf("connection %d: busy_timeout = %s, want 5000", i, got)
		}
	}
}

// With the file mapped, WAL still gives a reader its snapshot while a writer
// commits on another connection, and a later read sees the commit and the
// pages the write added past the end of the old file.
func TestPERFDBWALSnapshotsHoldWithMmapOn(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "fervid.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	db := st.DB()
	if _, err := db.Exec(`CREATE TABLE perfdb_rows (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO perfdb_rows(body) VALUES ('first')`); err != nil {
		t.Fatal(err)
	}
	// Fold the WAL into the main file, so the reader's pages come from the map.
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}

	reader, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback()
	var before int
	if err := reader.QueryRow(`SELECT count(*) FROM perfdb_rows`).Scan(&before); err != nil {
		t.Fatal(err)
	}

	// Grow the database well past its first mapping: about 4 MB of rows.
	if _, err := db.Exec(`INSERT INTO perfdb_rows(body)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 2000)
		SELECT printf('%.2000c', 'x') FROM n`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`); err != nil {
		t.Fatal(err)
	}

	var during int
	if err := reader.QueryRow(`SELECT count(*) FROM perfdb_rows`).Scan(&during); err != nil {
		t.Fatal(err)
	}
	if before != 1 || during != 1 {
		t.Fatalf("open reader saw %d then %d rows, want its snapshot of 1 both times", before, during)
	}
	_ = reader.Rollback()

	var after int
	var bytes int64
	if err := db.QueryRow(`SELECT count(*), sum(length(body)) FROM perfdb_rows`).Scan(&after, &bytes); err != nil {
		t.Fatal(err)
	}
	if after != 2001 || bytes != 5+2000*2000 {
		t.Fatalf("after commit: %d rows, %d body bytes; want 2001 rows, %d bytes", after, bytes, 5+2000*2000)
	}
	var check string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check = %q, %v", check, err)
	}
}

// The online backup (VACUUM INTO) of a live, mapped database copies a
// consistent snapshot, and the restore replaces the database and reopens with
// the map on again.
func TestPERFDBBackupAndRestoreRoundTripWithMmapOn(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbPath := filepath.Join(root, "live", "fervid.db")
	attachments := filepath.Join(root, "attachments")
	if err := os.MkdirAll(attachments, 0700); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	if _, err := db.Exec(`CREATE TABLE perfdb_rows (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO perfdb_rows(body)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 500)
		SELECT 'backed-up ' || printf('%.1000c', 'y') FROM n`); err != nil {
		t.Fatal(err)
	}
	// A reader holds the mapped file open on another connection throughout.
	reader, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := perfdbPragma(t, ctx, reader, "mmap_size"); got != "1073741824" {
		t.Fatalf("reader mmap_size = %s, want 1073741824", got)
	}
	var n int
	if err := reader.QueryRowContext(ctx, `SELECT count(*) FROM perfdb_rows`).Scan(&n); err != nil || n != 500 {
		t.Fatalf("reader count = %d, %v", n, err)
	}

	info, err := Backup(ctx, dbPath, attachments, filepath.Join(root, "backups"))
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	// Written after the backup, so the restore must drop it.
	if _, err := db.Exec(`INSERT INTO perfdb_rows(body) VALUES ('after the backup')`); err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	if err := Restore(ctx, info.Path, dbPath, attachments); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen after restore: %v", err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	// Hold several connections at once, so each is a distinct pooled one.
	conns := make([]*sql.Conn, 3)
	for i := range conns {
		c, err := st2.DB().Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns[i] = c
	}
	for i, c := range conns {
		if got := perfdbPragma(t, ctx, c, "mmap_size"); got != "1073741824" {
			t.Errorf("restored connection %d: mmap_size = %s, want 1073741824", i, got)
		}
	}
	conn := conns[0]
	if got := perfdbPragma(t, ctx, conn, "journal_mode"); got != "wal" {
		t.Errorf("restored journal_mode = %s, want wal", got)
	}
	var rows, late int
	if err := conn.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE body = 'after the backup') FROM perfdb_rows`).Scan(&rows, &late); err != nil {
		t.Fatal(err)
	}
	if rows != 500 || late != 0 {
		t.Fatalf("restored %d rows (%d written after the backup), want 500 and 0", rows, late)
	}
	if got := perfdbPragma(t, ctx, conn, "integrity_check"); !strings.EqualFold(got, "ok") {
		t.Fatalf("integrity_check = %q", got)
	}
}
