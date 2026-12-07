// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicecatalogread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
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
	return []string{"schema_name", "table_name", "column_name", "expect_jsonb", "has_schema_usage", "rel_exists", "table_ok", "col_ok", "is_jsonb", "excess_name", "excess_held"}
}
func (*shortRows) Close() error { return nil }
func (r *shortRows) Next(dest []driver.Value) error {
	if r.emitted {
		return io.EOF
	}
	r.emitted = true
	copy(dest, []driver.Value{"public", "", "", false, true, false, false, false, false, "", false})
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

	scanDB := sql.OpenDB(customRowsConnector{newRows: func() driver.Rows { return &badScanRows{} }})
	defer func() { _ = scanDB.Close() }()
	if _, err := Probe(context.Background(), scanDB); err == nil || !strings.Contains(err.Error(), "census probe scan") {
		t.Fatalf("Probe with bad scan type = %v, want census probe scan error", err)
	}

	iterSentinel := errors.New("row stream broken")
	iterDB := sql.OpenDB(customRowsConnector{newRows: func() driver.Rows { return &iterErrRows{err: iterSentinel} }})
	defer func() { _ = iterDB.Close() }()
	if _, err := Probe(context.Background(), iterDB); !errors.Is(err, iterSentinel) {
		t.Fatalf("Probe with rows.Err = %v, want wrapped %v", err, iterSentinel)
	}
}

type customRowsConnector struct{ newRows func() driver.Rows }

func (c customRowsConnector) Connect(context.Context) (driver.Conn, error) {
	return customRowsConn(c), nil
}
func (customRowsConnector) Driver() driver.Driver { return scriptedDriver{} }

type customRowsConn struct{ newRows func() driver.Rows }

func (customRowsConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("unused") }
func (customRowsConn) Close() error                             { return nil }
func (customRowsConn) Begin() (driver.Tx, error)                { return nil, errors.New("unused") }
func (customRowsConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (c customRowsConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return c.newRows(), nil
}

type badScanRows struct{ emitted bool }

func (*badScanRows) Columns() []string {
	return []string{"schema_name", "table_name", "column_name", "expect_jsonb", "has_schema_usage", "rel_exists", "table_ok", "col_ok", "is_jsonb", "excess_name", "excess_held"}
}
func (*badScanRows) Close() error { return nil }
func (r *badScanRows) Next(dest []driver.Value) error {
	if r.emitted {
		return io.EOF
	}
	r.emitted = true
	copy(dest, []driver.Value{"public", "", "", "not-a-bool", true, false, false, false, false, "", false})
	return nil
}

type iterErrRows struct {
	emitted bool
	err     error
}

func (*iterErrRows) Columns() []string {
	return []string{"schema_name", "table_name", "column_name", "expect_jsonb", "has_schema_usage", "rel_exists", "table_ok", "col_ok", "is_jsonb", "excess_name", "excess_held"}
}
func (*iterErrRows) Close() error { return nil }
func (r *iterErrRows) Next(dest []driver.Value) error {
	if r.emitted {
		return r.err
	}
	r.emitted = true
	copy(dest, []driver.Value{"public", "", "", false, true, false, false, false, false, "", false})
	return nil
}
