// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entityread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

func openOnScripted(t *testing.T, d *scriptedDB, onFail func(string)) *sql.DB {
	t.Helper()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "3"}))
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(cfg, OpenOptions{
		Connector:        func(driver.Connector) driver.Connector { return d },
		OnConnectFailure: onFail,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return db
}

type scriptedDB struct {
	queries atomic.Int32
	err     error
	connErr error
}

func (d *scriptedDB) Connect(context.Context) (driver.Conn, error) {
	if d.connErr != nil {
		return nil, d.connErr
	}
	return scriptedConn{d}, nil
}
func (d *scriptedDB) Driver() driver.Driver { return scriptedDriver{} }

type scriptedDriver struct{}

func (scriptedDriver) Open(string) (driver.Conn, error) { return nil, errors.New("connector only") }

type scriptedConn struct{ d *scriptedDB }

func (scriptedConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (scriptedConn) Close() error                             { return nil }
func (scriptedConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (scriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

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

func TestOpenValidationAndConnectorNilRefusal(t *testing.T) {
	t.Parallel()
	if _, err := Open(Config{}, OpenOptions{}); err == nil {
		t.Fatal("Open(zero Config) succeeded, want error")
	}
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(cfg, OpenOptions{
		Connector: func(driver.Connector) driver.Connector { return nil },
	}); err == nil {
		t.Fatal("Open(nil Connector) succeeded, want error")
	}
}

func TestOpenEmitsOneReadSpanPerQueryAndAppliesMaxConns(t *testing.T) {
	t.Parallel()
	d := &scriptedDB{}
	db := openOnScripted(t, d, nil)
	t.Cleanup(func() { _ = db.Close() })
	if got := db.Stats().MaxOpenConnections; got != 3 {
		t.Fatalf("MaxOpenConnections = %d, want 3", got)
	}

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
	if spans[0].Name != ReadSpanName || spans[0].System != storespans.StoreSystemPostgreSQL || spans[0].Operation != storespans.StoreOpRead {
		t.Fatalf("span = %+v, want %q postgresql read", spans[0], ReadSpanName)
	}
	if d.queries.Load() != 1 {
		t.Fatalf("queries = %d, want 1", d.queries.Load())
	}
}

func TestOpenDoesNotDialOnBootAndRedactsConnectError(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: "postgres://user:pass@127.0.0.1:1/eshu?connect_timeout=1"}))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var reasons []string
	db, err := Open(cfg, OpenOptions{
		OnConnectFailure: func(r string) {
			mu.Lock()
			reasons = append(reasons, r)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("Open must be lazy and never dial on boot: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.PingContext(context.Background()); err == nil {
		t.Fatal("PingContext to closed port succeeded")
	} else {
		var ce *ConnectError
		if !errors.As(err, &ce) {
			t.Fatalf("error %T is not *ConnectError", err)
		}
		if ce.Reason() == "" || ce.Unwrap() == nil {
			t.Fatalf("ConnectError = (%q, unwrap=%v), want reason and cause", ce.Reason(), ce.Unwrap())
		}
		if !slices.Contains(ConnectReasons(), ce.Reason()) {
			t.Fatalf("reason %q not in ConnectReasons() %v", ce.Reason(), ConnectReasons())
		}
		if ce.SQLState() != "" {
			t.Fatalf("SQLState on TCP failure = %q, want empty", ce.SQLState())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reasons) == 0 {
		t.Fatal("OnConnectFailure was not called")
	}

	wrappedStandby := newConnectError(adminwrite.ErrNotPrimary)
	if !errors.Is(wrappedStandby, adminwrite.ErrNotPrimary) {
		t.Fatal("ConnectError must unwrap ErrNotPrimary")
	}
}
