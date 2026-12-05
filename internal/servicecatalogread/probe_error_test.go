// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicecatalogread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"
)

type failingConnector struct {
	err error
}

func (f failingConnector) Connect(context.Context) (driver.Conn, error) { return failingConn(f), nil }
func (failingConnector) Driver() driver.Driver                          { return scriptedDriver{} }

type failingConn struct{ err error }

func (failingConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("unused") }
func (failingConn) Close() error                             { return nil }
func (failingConn) Begin() (driver.Tx, error)                { return nil, errors.New("unused") }
func (failingConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (c failingConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return nil, c.err
}

type shortRowsConnector struct{}

func (shortRowsConnector) Connect(context.Context) (driver.Conn, error) { return shortRowsConn{}, nil }
func (shortRowsConnector) Driver() driver.Driver                        { return scriptedDriver{} }

type shortRowsConn struct{}

func (shortRowsConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("unused") }
func (shortRowsConn) Close() error                             { return nil }
func (shortRowsConn) Begin() (driver.Tx, error)                { return nil, errors.New("unused") }
func (shortRowsConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (shortRowsConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return &shortRows{}, nil
}

type shortRows struct{ emitted bool }

func (*shortRows) Columns() []string {
	return []string{"schema_name", "table_name", "column_name", "expect_jsonb", "has_schema_usage", "rel_exists", "table_ok", "col_ok", "is_jsonb"}
}
func (*shortRows) Close() error { return nil }
func (r *shortRows) Next(dest []driver.Value) error {
	if r.emitted {
		return io.EOF
	}
	r.emitted = true
	copy(dest, []driver.Value{"public", "", "", false, true, false, false, false, false})
	return nil
}

func TestProbe_NilAndErrorPaths(t *testing.T) {
	t.Parallel()

	if _, err := Probe(context.Background(), nil); err == nil {
		t.Fatal("Probe(nil) = nil, want error")
	}

	sentinel := errors.New("boom")
	db := sql.OpenDB(failingConnector{err: sentinel})
	defer func() { _ = db.Close() }()
	_, err := Probe(context.Background(), db)
	if !errors.Is(err, sentinel) {
		t.Fatalf("Probe error = %v, want wrapped %v", err, sentinel)
	}

	shortDB := sql.OpenDB(shortRowsConnector{})
	defer func() { _ = shortDB.Close() }()
	if _, err := Probe(context.Background(), shortDB); err == nil {
		t.Fatal("Probe with short row count succeeded, want error")
	}
}
