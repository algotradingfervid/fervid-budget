package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// auditNamesCountingDriver counts every query its connections run.
type auditNamesCountingDriver struct {
	inner   driver.Driver
	queries *atomic.Int64
}

func (d auditNamesCountingDriver) Open(name string) (driver.Conn, error) {
	c, err := d.inner.Open(name)
	if err != nil {
		return nil, err
	}
	return auditNamesCountingConn{c, d.queries}, nil
}

type auditNamesCountingConn struct {
	driver.Conn
	queries *atomic.Int64
}

func (c auditNamesCountingConn) Prepare(query string) (driver.Stmt, error) {
	c.queries.Add(1)
	return c.Conn.Prepare(query)
}

func (c auditNamesCountingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.queries.Add(1)
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

// The audit page's names come from one query per kind of record however many
// rows and ids the page has, never one per row (AUDIT).
func TestAuditNamesRunsOneQueryPerKind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "names.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ids := map[string][]int64{}
	for i := 0; i < 60; i++ {
		res, err := s.db.Exec(`INSERT INTO users(email,name,password_hash,role,active) VALUES(?,?,?,?,1)`, fmt.Sprintf("names%d@example.test", i), fmt.Sprintf("Person %d", i), "x", "data_entry")
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		ids["user"] = append(ids["user"], id)
	}
	pid, err := s.UpsertProject(context.Background(), 0, "Names Project", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	ids["project"] = []int64{pid, 999999}

	var queries atomic.Int64
	counted := sql.OpenDB(auditNamesConnector{auditNamesCountingDriver{s.db.Driver(), &queries}, path})
	defer counted.Close()
	real := s.db
	s.db = counted
	defer func() { s.db = real }()

	names, err := s.AuditNames(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if got := queries.Load(); got != 2 {
		t.Fatalf("AuditNames ran %d queries for 2 kinds and 62 ids, want 2", got)
	}
	if len(names["user"]) != 60 || names["project"][pid] != "Names Project" {
		t.Fatalf("names = %v", names)
	}
	if _, ok := names["project"][999999]; ok {
		t.Fatal("an id nobody has was given a name")
	}
	if _, err := s.AuditNames(context.Background(), map[string][]int64{"nonsense": {1}}); err == nil {
		t.Fatal("an unknown kind was not refused")
	}
}

// auditNamesConnector opens path through the counting driver.
type auditNamesConnector struct {
	d    auditNamesCountingDriver
	path string
}

func (c auditNamesConnector) Connect(context.Context) (driver.Conn, error) { return c.d.Open(c.path) }
func (c auditNamesConnector) Driver() driver.Driver                        { return c.d }
