// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package correlationsread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const unreachableDSN = "postgres://sentuser:sentpass@/sentdb?sslmode=disable&host=/nonexistent-senthost-dir"

type refusingConnector struct {
	inner driver.Connector
	cause error
}

func (c refusingConnector) Connect(context.Context) (driver.Conn, error) { return nil, c.cause }
func (c refusingConnector) Driver() driver.Driver                        { return c.inner.Driver() }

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

func (*scriptedRows) Columns() []string { return []string{"x"} }
func (*scriptedRows) Close() error      { return nil }
func (r *scriptedRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = int64(1)
	return nil
}

func loadedConfig(t *testing.T, dsn string) Config {
	t.Helper()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: dsn, MaxConnsEnv: "3"}))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func connectOnce(t *testing.T, cfg Config, opts OpenOptions) error {
	t.Helper()
	db, err := Open(cfg, opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err == nil {
		_ = conn.Close()
	}
	return err
}

func TestOpenRefusesAbsentConfig(t *testing.T) {
	t.Parallel()
	if db, err := Open(Config{}, OpenOptions{}); err == nil || db != nil {
		t.Fatalf("Open(absent) = (%v, %v), want a refusal", db, err)
	}
}

func TestOpenIsLazySizedAndHooked(t *testing.T) {
	t.Parallel()
	var seen driver.Connector
	db, err := Open(loadedConfig(t, unreachableDSN), OpenOptions{Connector: func(inner driver.Connector) driver.Connector {
		seen = inner
		return inner
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, ok := seen.Driver().(*stdlib.Driver); !ok {
		t.Fatalf("hook got %T, want the pgx stdlib connector", seen)
	}
	if st := db.Stats(); st.MaxOpenConnections != 3 || st.OpenConnections != 0 {
		t.Fatalf("stats = %+v, want ceiling 3 and no connection at open", st)
	}
}

func TestOpenRefusesHookWithoutConnector(t *testing.T) {
	t.Parallel()
	if db, err := Open(loadedConfig(t, unreachableDSN), OpenOptions{Connector: func(driver.Connector) driver.Connector { return nil }}); err == nil || db != nil {
		t.Fatalf("Open(nil connector) = (%v, %v), want a refusal", db, err)
	}
}

func TestOpenEmitsOneReadSpanPerQuery(t *testing.T) {
	t.Parallel()
	db, err := Open(loadedConfig(t, secretDSN), OpenOptions{
		Connector: func(driver.Connector) driver.Connector { return &scriptedDB{} },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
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
		t.Errorf("span = %+v, want correlations postgresql/read span", spans[0])
	}
}

func TestConnectFailuresAreRedactedAndCounted(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		cause      error
		reason     string
		sqlState   string
		notPrimary bool
	}{
		"unreachable": {nil, adminwrite.ReasonUnavailable, "", false},
		"standby":     {fmt.Errorf("pin: %w", adminwrite.ErrNotPrimary), adminwrite.ReasonNotPrimary, "", true},
		"login":       {&pgconn.PgError{Code: "28P01", Message: "password authentication failed for user sentuser"}, adminwrite.ReasonAuth, "28P01", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var counted []string
			opts := OpenOptions{OnConnectFailure: func(reason string) {
				mu.Lock()
				defer mu.Unlock()
				counted = append(counted, reason)
			}}
			if tc.cause != nil {
				opts.Connector = func(inner driver.Connector) driver.Connector {
					return refusingConnector{inner: inner, cause: tc.cause}
				}
			}
			err := connectOnce(t, loadedConfig(t, unreachableDSN), opts)
			var ce *ConnectError
			if !errors.As(err, &ce) || ce.Reason() != tc.reason || ce.SQLState() != tc.sqlState {
				t.Fatalf("err = %v, want ConnectError reason=%s sqlstate=%q", err, tc.reason, tc.sqlState)
			}
			requireNoSentinel(t, "connect error", err.Error())
			if want := "correlationsread: reader connect failed (reason=" + tc.reason + ")"; err.Error() != want {
				t.Fatalf("text = %q, want %q", err.Error(), want)
			}
			if errors.Is(err, adminwrite.ErrNotPrimary) != tc.notPrimary || ce.Unwrap() == nil {
				t.Fatalf("cause visibility wrong for %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(counted, []string{tc.reason}) {
				t.Fatalf("counted = %v, want one %s", counted, tc.reason)
			}
		})
	}
}

func TestConnectReasonsAreTheClosedSet(t *testing.T) {
	t.Parallel()
	got := ConnectReasons()
	if !slices.Equal(got, adminwrite.ConnectReasons()) || !slices.Contains(got, adminwrite.ReasonNotPrimary) {
		t.Fatalf("ConnectReasons = %v", got)
	}
	got[0] = "mutated"
	if ConnectReasons()[0] == "mutated" {
		t.Fatal("ConnectReasons must return a copy")
	}
}

var _ *sql.DB
