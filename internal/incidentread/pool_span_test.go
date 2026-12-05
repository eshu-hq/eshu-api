// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package incidentread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

func openOnScripted(t *testing.T, d *scriptedDB) *sql.DB {
	t.Helper()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "3"}))
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(cfg, OpenOptions{
		Connector: func(driver.Connector) driver.Connector { return d },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return db
}

type scriptedDB struct {
	queries atomic.Int32
}

func (d *scriptedDB) Connect(context.Context) (driver.Conn, error) {
	return scriptedConn{d}, nil
}
func (d *scriptedDB) Driver() driver.Driver { return scriptedDriver{} }

type scriptedDriver struct{}

func (scriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type scriptedConn struct{ d *scriptedDB }

func (scriptedConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (scriptedConn) Close() error                             { return nil }
func (scriptedConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (scriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c scriptedConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	return &scriptedRows{}, nil
}

type scriptedRows struct{ done bool }

func (scriptedRows) Columns() []string { return []string{"x"} }
func (scriptedRows) Close() error      { return nil }
func (r *scriptedRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = int64(1)
	return nil
}

func TestOpenEmitsOneReadSpanPerQuery(t *testing.T) {
	t.Parallel()

	d := &scriptedDB{}
	db := openOnScripted(t, d)
	t.Cleanup(func() { _ = db.Close() })
	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)
	rows, err := db.QueryContext(ctx, "SELECT 1")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	for rows.Next() {
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	_ = rows.Close()
	spans := rec.Snapshot()
	if len(spans) != 1 {
		t.Fatalf("spans = %v, want 1", spans)
	}
	if spans[0].Name != readSpanName || spans[0].System != storespans.StoreSystemPostgreSQL || spans[0].Operation != storespans.StoreOpRead {
		t.Errorf("span = %+v, want the incident postgresql/read span", spans[0])
	}
}

func TestReadSpanName(t *testing.T) {
	if readSpanName != "incident read" {
		t.Fatalf("readSpanName = %q, want %q", readSpanName, "incident read")
	}
}
