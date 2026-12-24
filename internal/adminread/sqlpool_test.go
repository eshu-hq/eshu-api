// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// scriptedConnector is a minimal database/sql connector returning
// staged rows or a staged query error.
type scriptedConnector struct {
	rows    [][]driver.Value
	err     error
	rowsErr error
}

func (c *scriptedConnector) Connect(context.Context) (driver.Conn, error) {
	return scriptedConn{c: c}, nil
}

func (c *scriptedConnector) Driver() driver.Driver { return scriptedDriver{} }

type scriptedDriver struct{}

func (scriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use the connector")
}

type scriptedConn struct{ c *scriptedConnector }

func (scriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (scriptedConn) Close() error              { return nil }
func (scriptedConn) Begin() (driver.Tx, error) { return nil, errors.New("no tx") }

func (c scriptedConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	if c.c.err != nil {
		return nil, c.c.err
	}
	return &scriptedRows{rows: c.c.rows, err: c.c.rowsErr}, nil
}

type scriptedRows struct {
	rows [][]driver.Value
	err  error
	i    int
}

func (r *scriptedRows) Columns() []string { return []string{"a"} }
func (r *scriptedRows) Close() error      { return nil }
func (r *scriptedRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		if r.err != nil {
			return r.err
		}
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

func TestNewStoreFromSQLDB_NilAndQueryPaths(t *testing.T) {
	t.Parallel()
	if NewStoreFromSQLDB(nil) != nil {
		t.Fatal("NewStoreFromSQLDB(nil) != nil")
	}
	conn := &scriptedConnector{rows: [][]driver.Value{{"w1", "s1", "g1", "build", "d", "failed", int64(1), int64(0), "", "", nil, nil, nil, ""}}}
	_ = conn
	db := sql.OpenDB(&scriptedConnector{err: &pgconn.PgError{Code: "42P01"}})
	defer func() { _ = db.Close() }()
	store := NewStoreFromSQLDB(db)
	if store == nil {
		t.Fatal("NewStoreFromSQLDB(db) = nil")
	}
	_, err := store.ListWorkItems(context.Background(), apilibadmin.WorkItemFilter{})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42P01" {
		t.Fatalf("ListWorkItems err = %v, want wrapped PgError 42P01", err)
	}
	// Close must not close the shared *sql.DB: a second query still runs.
	store.Close()
	if _, err := store.ListWorkItems(context.Background(), apilibadmin.WorkItemFilter{}); err == nil {
		t.Fatal("second ListWorkItems = nil, want the staged PgError again")
	}
}

func TestSQLDBPoolCloseIsNoOp(t *testing.T) {
	t.Parallel()
	db := sql.OpenDB(&scriptedConnector{})
	defer func() { _ = db.Close() }()
	pool := sqlDBPool{db: db}
	pool.Close()
	store := NewStoreFromSQLDB(db)
	store.Close()
}

func TestSQLDBPool_RowsAdapter(t *testing.T) {
	t.Parallel()
	db := sql.OpenDB(&scriptedConnector{rows: [][]driver.Value{{int64(7)}}, rowsErr: errors.New("boom")})
	defer func() { _ = db.Close() }()
	pool := sqlDBPool{db: db}
	rows, err := pool.Query(context.Background(), "SELECT 7")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("Next = false, want one row")
	}
	var n int64
	if err := rows.Scan(&n); err != nil || n != 7 {
		t.Fatalf("Scan = %d, %v; want 7", n, err)
	}
	for rows.Next() {
	}
	if rows.Err() == nil {
		t.Fatal("Err = nil, want staged rows error")
	}
}
