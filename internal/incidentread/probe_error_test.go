// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package incidentread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"
)

type probeNextErrDriver struct {
	rows    [][]driver.Value
	nextErr error
}

func (d probeNextErrDriver) Open(string) (driver.Conn, error) { return probeNextErrConn{d: d}, nil }

type probeNextErrConnector struct{ d probeNextErrDriver }

func (c probeNextErrConnector) Connect(context.Context) (driver.Conn, error) {
	return probeNextErrConn(c), nil
}
func (c probeNextErrConnector) Driver() driver.Driver { return c.d }

type probeNextErrConn probeNextErrConnector

func (probeNextErrConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (probeNextErrConn) Close() error                             { return nil }
func (probeNextErrConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (probeNextErrConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c probeNextErrConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	return &probeNextErrRows{rows: c.d.rows, err: c.d.nextErr}, nil
}

type probeNextErrRows struct {
	rows [][]driver.Value
	next int
	err  error
}

func (probeNextErrRows) Columns() []string {
	return []string{"kind", "name", "present", "granted", "shaped"}
}
func (probeNextErrRows) Close() error { return nil }

func (r *probeNextErrRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return r.err
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

func probeNextErrDB(t *testing.T, rows [][]driver.Value, nextErr error) *sql.DB {
	t.Helper()
	db := sql.OpenDB(probeNextErrConnector{probeNextErrDriver{rows: rows, nextErr: nextErr}})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestProbeScanFailurePropagates(t *testing.T) {
	badRows := [][]driver.Value{{"schema", "public", "not-a-bool", true, true}}
	if _, err := Probe(context.Background(), probeNextErrDB(t, badRows, io.EOF)); err == nil {
		t.Fatal("Probe must fail when rows.Scan returns an error")
	}
}

func TestProbeRowsErrorPropagates(t *testing.T) {
	boom := errors.New("stream reset")
	if _, err := Probe(context.Background(), probeNextErrDB(t, fullCensusRows(), boom)); !errors.Is(err, boom) {
		t.Fatalf("Probe err = %v, want %v from rows.Err", err, boom)
	}
}
