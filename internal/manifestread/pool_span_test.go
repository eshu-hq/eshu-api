// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package manifestread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

type scriptedDB struct{}

func (d *scriptedDB) Connect(context.Context) (driver.Conn, error) { return scriptedConn{}, nil }
func (d *scriptedDB) Driver() driver.Driver                        { return scriptedDriver{} }

type scriptedDriver struct{}

func (scriptedDriver) Open(string) (driver.Conn, error) { return nil, errors.New("connector only") }

type scriptedConn struct{}

func (scriptedConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (scriptedConn) Close() error                             { return nil }
func (scriptedConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (scriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (scriptedConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	return &scriptedRows{}, nil
}

type scriptedRows struct{ done bool }

func (r *scriptedRows) Columns() []string { return []string{"x"} }
func (r *scriptedRows) Close() error      { return nil }
func (r *scriptedRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = int64(1)
	return nil
}

func openOnScripted(t *testing.T, d *scriptedDB) *sql.DB {
	t.Helper()
	db, err := Open(loadedConfig(t, secretDSN), OpenOptions{
		Connector: func(driver.Connector) driver.Connector { return d },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return db
}

// TestOpenEmitsOneReadSpanPerQuery pins that statements on the manifest
// reader pool emit a "manifest read" postgresql/read span.
func TestOpenEmitsOneReadSpanPerQuery(t *testing.T) {
	t.Parallel()

	db := openOnScripted(t, &scriptedDB{})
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
		t.Errorf("span = %+v, want manifest postgresql/read span", spans[0])
	}
}
