// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codecontentread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// connectorFor is the exact wrapper Open applies: codeflowread's
// span shape relabeled with the content span name.
func connectorFor(d *scriptedDB) driver.Connector {
	return codeflowread.WrapConnectorWithName(d, readSpanName)
}

// openOnScripted builds the content pool through Open itself, with
// the Connector hook swapping the pgx stdlib connector for a
// scripted one. Open's own WrapConnectorWithName call stays in the
// chain, so the spans below pin the production path.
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

// TestOpenEmitsOneReadSpanPerQuery pins the connector label through
// the real Open path: the content pool reuses codeflowread's span
// shape (connectorFor is the exact wrapper Open applies), but its
// spans read "code-content read", never the code-flow label.
// Removing Open's WrapConnectorWithName call leaves zero spans, so
// this test fails without it.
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
		t.Errorf("span = %+v, want the code-content postgresql/read span", spans[0])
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
