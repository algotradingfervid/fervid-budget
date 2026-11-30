// Package store is the only code that talks to the SQLite database. Every read
// and write of budgets, payments, requests, users and settings goes through a
// *Store method, and every change is written together with its audit row.
//
// store.go opens the database and holds the small helpers every other file
// shares. The other files each cover one area: users.go, catalog.go (projects
// and heads), budgets.go (budgets, month plans, month locks), grid.go, payments.go,
// accounts_queue.go (the Accounts reservation queue), audit.go, requests*.go and
// so on. schema.go plus migrations.go define the tables.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"fervidbudget/internal/money"

	_ "modernc.org/sqlite"
)

// Store is an open database. It is safe for concurrent use.
type Store struct {
	db *sql.DB
	// badges memoises nav badge counts per user (see BadgeCounts).
	badges badgeMemo
	// createLimit is how many requests one person may raise in
	// requestCreateWindow (see requireRequestCreateRate). It is atomic
	// because a test may change it while handlers read it.
	createLimit atomic.Int64
	// heavyReads holds a token for each large read running (see heavyRead).
	heavyReads chan struct{}
	// now is the store's clock (time.Now); tests set it to cross a month.
	now func() time.Time
}

// heavyReadSlots is how many large reads may run at once (R4-8, PERF-02).
// modernc's SQLite keeps one page cache for the whole process behind one
// mutex, so past a few concurrent large reads each one only waits on that
// lock: ten searches at once finished fewer per second than four did.
// Queueing the rest keeps throughput up and leaves the lock free for writes
// and small reads. On the 150,000-request seed two slots kept the most
// searches a second from 4 to 20 at once; four slots or none fell away.
const heavyReadSlots = 2

// heavyRead waits for a large-read slot, or for ctx to end, and returns the
// function that frees it.
func (s *Store) heavyRead(ctx context.Context) (func(), error) {
	select {
	case s.heavyReads <- struct{}{}:
		return func() { <-s.heavyReads }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Open opens (or creates) the SQLite database at path with owner-only file
// permissions, creates the baseline tables, runs the migrations and installs the
// financial-limit triggers. ":memory:" opens a private in-memory database.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if path != ":memory:" {
		info, err := os.Lstat(path)
		if err == nil && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("database must be a regular file")
		}
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		err = f.Chmod(0600)
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	// Connection settings ride on the DSN so that every pooled connection gets
	// them, not just the one that happened to run a db.Exec("PRAGMA ...").
	//
	// _txlock=immediate is the store's one transaction rule: every write
	// transaction takes the write lock at BEGIN and waits on busy_timeout for it,
	// so two writers queue instead of the second failing with SQLITE_BUSY. A
	// transaction that only reads must say so (beginReadTx), or it would take the
	// write lock too.
	//
	// journal_mode(WAL) lets readers and the writer run side by side. In the
	// default rollback-journal mode a COMMIT that gave up waiting for readers left
	// its transaction open on a pooled connection and the whole app stopped
	// writing until a restart.
	//
	// mmap_size(1 GiB) memory-maps the database file (R5-14, PERF-01). Without
	// it every page past each connection's 2 MB cache was read with its own
	// pread system call, which was 60% of server CPU at 40 users.
	db, err := sql.Open("sqlite", path+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=mmap_size(1073741824)")
	if err != nil {
		return nil, err
	}
	// Should a connection ever be left holding a transaction again, retiring it
	// after a while bounds the damage. Closing a connection rolls its transaction
	// back.
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := installFinancialLimits(db); err != nil {
		db.Close()
		return nil, err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Chmod(path+suffix, 0600); err != nil && !os.IsNotExist(err) {
			db.Close()
			return nil, err
		}
	}
	s := &Store{db: db, heavyReads: make(chan struct{}, heavyReadSlots), now: time.Now}
	s.createLimit.Store(requestCreateLimit)
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB returns the underlying handle, for backups and tests.
func (s *Store) DB() *sql.DB { return s.db }

// rowScanner is what *sql.Row and *sql.Rows have in common, so one scan
// function can read a single-row lookup and a list alike.
type rowScanner interface {
	Scan(dest ...any) error
}

// rowQuerier is the read surface *sql.DB and *sql.Tx have in common, so a
// validation helper can run inside its caller's transaction. A writer must not
// read on a second pooled connection while it holds the write lock: that read
// can wait out the busy timeout behind the writer's own lock.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// querier is rowQuerier plus multi-row queries: what *sql.DB and *sql.Tx
// have in common, so the budget-plan and permission readers can run inside
// the caller's transaction or on their own.
type querier interface {
	rowQuerier
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// validDate reports whether s is a "YYYY-MM-DD" date.
func validDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// validMonth reports whether s is a "YYYY-MM" month. The app package checks
// form input with its own validMonthInput, which is the same test; each
// package keeps its copy so neither has to import the other for one line.
func validMonth(s string) bool {
	_, err := time.Parse("2006-01", s)
	return err == nil
}

// boolInt stores a bool as SQLite's 0/1.
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// classify turns SQLite constraint failures into the store's sentinel errors so
// handlers answer 400 (with the user's form kept) instead of 500: a tripped
// financial-limit trigger, a request-number clash and a foreign-key failure
// become ErrValidation with a sentence saying what to do, any other UNIQUE
// failure ErrDuplicate. Other errors pass through unchanged.
func classify(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), financialLimitRow) {
		return fmt.Errorf("%w: an amount can be at most %s. Enter a smaller amount", ErrValidation, money.FormatPaise(money.MaxAmount))
	}
	if strings.Contains(err.Error(), "financial limit") {
		return fmt.Errorf("%w: the app's running total for these records has reached its safety limit, so this was not saved. Ask an administrator to contact support", ErrValidation)
	}
	if strings.Contains(err.Error(), "UNIQUE constraint failed: payment_requests.number") {
		return fmt.Errorf("%w: the next request number is already in use (a request-number clash), so the request was not saved. Ask an administrator to check the request numbering on Configuration", ErrValidation)
	}
	if strings.Contains(err.Error(), "UNIQUE") {
		return fmt.Errorf("%w: %v", ErrDuplicate, err)
	}
	// A FOREIGN KEY failure means a submitted id names a row that does not
	// exist: a client error. The driver text is not echoed. SQLite's message is
	// stable: "constraint failed: FOREIGN KEY constraint failed (787)".
	if strings.Contains(err.Error(), "FOREIGN KEY") {
		return fmt.Errorf("%w: a referenced record does not exist", ErrValidation)
	}
	return err
}

// nullJSON stores marshalled JSON, turning the JSON "null" into SQL NULL.
func nullJSON(b []byte) any {
	if string(b) == "null" {
		return nil
	}
	return string(b)
}
