// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeflowread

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

// scriptedDB is a connector whose statements return one row (or
// err) and count queries.
type scriptedDB struct {
	queries atomic.Int32
	err     error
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

func (scriptedConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (scriptedConn) Close() error                        { return nil }
func (scriptedConn) Begin() (driver.Tx, error)           { return nil, errors.New("no transactions") }

func (scriptedConn) CheckNamedValue(*driver.NamedValue) error {
	return nil
}

func (c scriptedConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.err != nil {
		return nil, c.d.err
	}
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

// TestWrapConnectorEmitsOneReadSpanPerQuery pins the connector-layer
// span: one postgresql/read span per statement that starts, none
// for a statement that fails to start.
func TestWrapConnectorEmitsOneReadSpanPerQuery(t *testing.T) {
	t.Parallel()

	d := &scriptedDB{}
	db := sql.OpenDB(WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)
	for range 2 {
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
	}
	spans := rec.Snapshot()
	if len(spans) != 2 {
		t.Fatalf("spans = %v, want 2", spans)
	}
	for _, span := range spans {
		if span != (storespans.StoreSpan{System: storespans.StoreSystemPostgreSQL, Operation: storespans.StoreOpRead, Name: readSpanName}) {
			t.Errorf("span = %+v", span)
		}
	}

	failing := &scriptedDB{err: errors.New("boom")}
	db2 := sql.OpenDB(WrapConnector(failing))
	t.Cleanup(func() { _ = db2.Close() })
	if _, err := db2.QueryContext(ctx, "SELECT 1"); err == nil {
		t.Fatal("failing query: err = nil")
	}
	if got := len(rec.Snapshot()); got != 2 {
		t.Errorf("spans after failure = %d, want 2 (no span for a failed start)", got)
	}
}

func TestWrapConnectorNilStaysNil(t *testing.T) {
	t.Parallel()
	if WrapConnector(nil) != nil {
		t.Error("WrapConnector(nil) must stay nil")
	}
}

func TestOpenRefusesAbsentConfig(t *testing.T) {
	t.Parallel()
	if db, err := Open(Config{}, OpenOptions{}); err == nil || db != nil {
		t.Errorf("Open(absent) = (%v, %v), want a refusal", db, err)
	}
}

// TestOpenBuildsLazyPool pins the lazy open: a valid config builds
// a pool at the configured ceiling without dialing.
func TestOpenBuildsLazyPool(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "3"}))
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(cfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if got := db.Stats().MaxOpenConnections; got != 3 {
		t.Errorf("MaxOpenConnections = %d, want 3", got)
	}
}

func TestConnectErrorIsFixedAndRedacted(t *testing.T) {
	t.Parallel()
	cause := errors.New("dial senthost:5432: connection refused (user=sentuser db=sentdb)")
	ce := newConnectError(cause)
	requireNoSentinel(t, "ConnectError", ce.Error())
	if !errors.Is(ce, cause) {
		t.Error("Unwrap must keep the driver cause")
	}
	if ce.Reason() == "" {
		t.Error("Reason must be a closed label")
	}
	if reasons := ConnectReasons(); len(reasons) == 0 {
		t.Error("ConnectReasons must list the closed set")
	}
}
