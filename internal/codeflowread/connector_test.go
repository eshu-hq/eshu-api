// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeflowread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// fullDB is a scripted connector whose connection offers every
// optional interface the span wrapper forwards: context prepare,
// context query/exec, ping, BeginTx, session reset, and validity.
// It counts each entry so tests can prove the wrapper forwarded to
// the inner connection instead of answering itself.
type fullDB struct {
	prepares  atomic.Int32
	queries   atomic.Int32
	execs     atomic.Int32
	pings     atomic.Int32
	begins    atomic.Int32
	resets    atomic.Int32
	commits   atomic.Int32
	rollbacks atomic.Int32
	pingErr   error
}

func (d *fullDB) Connect(context.Context) (driver.Conn, error) { return &fullConn{d}, nil }
func (d *fullDB) Driver() driver.Driver                        { return scriptedDriver{} }

type fullConn struct{ d *fullDB }

func (c *fullConn) Prepare(string) (driver.Stmt, error) {
	c.d.prepares.Add(1)
	return &fullStmt{d: c.d}, nil
}

func (c *fullConn) PrepareContext(_ context.Context, _ string) (driver.Stmt, error) {
	c.d.prepares.Add(1)
	return &fullStmt{d: c.d}, nil
}

func (c *fullConn) Close() error { return nil }
func (c *fullConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *fullConn) BeginTx(_ context.Context, _ driver.TxOptions) (driver.Tx, error) {
	c.d.begins.Add(1)
	return fullTx{d: c.d}, nil
}

func (c *fullConn) Ping(context.Context) error {
	c.d.pings.Add(1)
	return c.d.pingErr
}

func (c *fullConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *fullConn) ResetSession(context.Context) error {
	c.d.resets.Add(1)
	return nil
}

func (c *fullConn) IsValid() bool { return true }

func (c *fullConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	return &scriptedRows{}, nil
}

func (c *fullConn) ExecContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Result, error) {
	c.d.execs.Add(1)
	return driver.RowsAffected(1), nil
}

type fullTx struct{ d *fullDB }

func (tx fullTx) Commit() error   { tx.d.commits.Add(1); return nil }
func (tx fullTx) Rollback() error { tx.d.rollbacks.Add(1); return nil }

// fullStmt offers the context statement interfaces.
type fullStmt struct{ d *fullDB }

func (s *fullStmt) Close() error  { return nil }
func (s *fullStmt) NumInput() int { return -1 }

func (s *fullStmt) Exec([]driver.Value) (driver.Result, error) { //nolint:staticcheck // SA1019: driver.Stmt still requires Exec.
	s.d.execs.Add(1)
	return driver.RowsAffected(1), nil
}

func (s *fullStmt) Query([]driver.Value) (driver.Rows, error) { //nolint:staticcheck // SA1019: driver.Stmt still requires Query.
	s.d.queries.Add(1)
	return &scriptedRows{}, nil
}

func (s *fullStmt) ExecContext(_ context.Context, _ []driver.NamedValue) (driver.Result, error) {
	s.d.execs.Add(1)
	return driver.RowsAffected(1), nil
}

func (s *fullStmt) QueryContext(_ context.Context, _ []driver.NamedValue) (driver.Rows, error) {
	s.d.queries.Add(1)
	return &scriptedRows{}, nil
}

func (s *fullStmt) CheckNamedValue(*driver.NamedValue) error { return nil }

// prepareOnlyDB is a scripted connector with no direct context
// queryer/execer and no BeginTx: every statement must travel the
// prepare path, and transactions must use the legacy Begin. Its
// statement offers only the legacy Query/Exec pair, so context
// calls on the wrapper must fall back through driver.ErrSkip.
type prepareOnlyDB struct {
	prepares atomic.Int32
	queries  atomic.Int32
	execs    atomic.Int32
	begins   atomic.Int32
}

func (d *prepareOnlyDB) Connect(context.Context) (driver.Conn, error) {
	return &prepareOnlyConn{d}, nil
}
func (d *prepareOnlyDB) Driver() driver.Driver { return scriptedDriver{} }

type prepareOnlyConn struct{ d *prepareOnlyDB }

func (c *prepareOnlyConn) Prepare(string) (driver.Stmt, error) {
	c.d.prepares.Add(1)
	return &legacyStmt{d: c.d}, nil
}

func (c *prepareOnlyConn) PrepareContext(_ context.Context, _ string) (driver.Stmt, error) {
	c.d.prepares.Add(1)
	return &legacyStmt{d: c.d}, nil
}

func (c *prepareOnlyConn) Close() error { return nil }

func (c *prepareOnlyConn) Begin() (driver.Tx, error) {
	c.d.begins.Add(1)
	return fullTx{d: &fullDB{}}, nil
}

func (c *prepareOnlyConn) CheckNamedValue(*driver.NamedValue) error { return nil }

// legacyStmt offers only the pre-context statement pair.
type legacyStmt struct{ d *prepareOnlyDB }

func (s *legacyStmt) Close() error  { return nil }
func (s *legacyStmt) NumInput() int { return -1 }

func (s *legacyStmt) Exec([]driver.Value) (driver.Result, error) { //nolint:staticcheck // SA1019: driver.Stmt still requires Exec.
	s.d.execs.Add(1)
	return driver.RowsAffected(1), nil
}

func (s *legacyStmt) Query([]driver.Value) (driver.Rows, error) { //nolint:staticcheck // SA1019: driver.Stmt still requires Query.
	s.d.queries.Add(1)
	return &scriptedRows{}, nil
}

func drainRows(t *testing.T, rows *sql.Rows) {
	t.Helper()
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var x int64
		if err := rows.Scan(&x); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if x != 1 {
			t.Fatalf("row = %d, want 1", x)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
}

// TestConnectorForwardsPingBeginTxAndExec proves the non-query
// driver surface the production boot probe exercises (ping,
// repeatable-read transaction, exec) reaches the inner connection
// through the wrapper, and that an exec emits no read span.
func TestConnectorForwardsPingBeginTxAndExec(t *testing.T) {
	t.Parallel()

	d := &fullDB{}
	db := sql.OpenDB(WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)

	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "SET TRANSACTION READ ONLY"); err != nil {
		t.Fatalf("tx exec: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	// Legacy Begin routes through BeginTx on the wrapper.
	tx2, err := db.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := tx2.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if _, err := db.ExecContext(ctx, "SELECT 1"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if d.pings.Load() != 1 || d.begins.Load() != 2 || d.commits.Load() != 1 ||
		d.rollbacks.Load() != 1 || d.execs.Load() != 2 {
		t.Errorf("pings %d begins %d commits %d rollbacks %d execs %d, want 1/2/1/1/2",
			d.pings.Load(), d.begins.Load(), d.commits.Load(), d.rollbacks.Load(), d.execs.Load())
	}
	if got := len(rec.Snapshot()); got != 0 {
		t.Errorf("spans = %d, want 0 (exec/ping/tx are not code-flow reads)", got)
	}

	// A failing inner Ping surfaces through the wrapper.
	d.pingErr = errors.New("ping refused")
	db2 := sql.OpenDB(WrapConnector(d))
	t.Cleanup(func() { _ = db2.Close() })
	if err := db2.PingContext(ctx); err == nil {
		t.Fatal("ping with a failing inner: err = nil")
	}
}

// TestConnectorPreparePathsEmitExactlyOneSpan proves both prepared
// query routes — a context statement, and the QueryContext fallback
// through a prepared legacy statement — emit exactly one read span
// per query, never two.
func TestConnectorPreparePathsEmitExactlyOneSpan(t *testing.T) {
	t.Parallel()

	// Context statement route: PrepareContext + stmt QueryContext.
	d := &fullDB{}
	db := sql.OpenDB(WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)
	stmt, err := db.PrepareContext(ctx, "SELECT 1")
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	defer func() { _ = stmt.Close() }()
	rows, err := stmt.QueryContext(ctx)
	if err != nil {
		t.Fatalf("stmt QueryContext: %v", err)
	}
	drainRows(t, rows)
	if _, err := stmt.ExecContext(ctx); err != nil {
		t.Fatalf("stmt ExecContext: %v", err)
	}
	if got := len(rec.Snapshot()); got != 1 {
		t.Fatalf("context-stmt spans = %d, want exactly 1", got)
	}

	// Fallback route: the inner connection has no context queryer,
	// so QueryContext travels prepare + legacy query (queryViaStmt).
	pd := &prepareOnlyDB{}
	pdb := sql.OpenDB(WrapConnector(pd))
	t.Cleanup(func() { _ = pdb.Close() })
	var prec storespans.RecordingStoreSpans
	pctx := storespans.WithStoreSpanRecorder(context.Background(), &prec)
	prows, err := pdb.QueryContext(pctx, "SELECT 1")
	if err != nil {
		t.Fatalf("fallback QueryContext: %v", err)
	}
	drainRows(t, prows)
	if pd.prepares.Load() != 1 || pd.queries.Load() != 1 {
		t.Errorf("fallback prepares %d queries %d, want 1/1", pd.prepares.Load(), pd.queries.Load())
	}
	if got := len(prec.Snapshot()); got != 1 {
		t.Errorf("fallback spans = %d, want exactly 1 (span-once, no double span)", got)
	}

	// Fallback exec: no context execer anywhere, so ExecContext
	// travels prepare + legacy exec and emits no span.
	if _, err := pdb.ExecContext(pctx, "SELECT 1"); err != nil {
		t.Fatalf("fallback ExecContext: %v", err)
	}
	if pd.execs.Load() != 1 {
		t.Errorf("fallback execs = %d, want 1", pd.execs.Load())
	}
	if got := len(prec.Snapshot()); got != 1 {
		t.Errorf("spans after fallback exec = %d, want still 1", got)
	}

	// Legacy Begin fallback: no ConnBeginTx on the inner.
	tx, err := pdb.BeginTx(pctx, nil)
	if err != nil {
		t.Fatalf("fallback BeginTx: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("fallback rollback: %v", err)
	}
	if pd.begins.Load() != 1 {
		t.Errorf("legacy begins = %d, want 1", pd.begins.Load())
	}
	// A connection without a Pinger pings clean through the wrapper.
	if err := pdb.PingContext(pctx); err != nil {
		t.Fatalf("ping without inner Pinger: %v", err)
	}
}

// TestSpanStmtContextFallbackIsErrSkip pins the fallback token
// (the bounded-connector shape): when the inner statement lacks
// the context interface, the wrapper must return driver.ErrSkip,
// never a generic error database/sql cannot classify. The
// working legacy fallback end to end is the queryViaStmt route
// proven in TestConnectorPreparePathsEmitExactlyOneSpan.
func TestSpanStmtContextFallbackIsErrSkip(t *testing.T) {
	t.Parallel()

	inner := &legacyStmt{d: &prepareOnlyDB{}}
	stmt := &spanStmt{inner: inner}
	if _, err := stmt.ExecContext(context.Background(), nil); !errors.Is(err, driver.ErrSkip) {
		t.Errorf("ExecContext err = %v, want driver.ErrSkip", err)
	}
	if _, err := stmt.QueryContext(context.Background(), nil); !errors.Is(err, driver.ErrSkip) {
		t.Errorf("QueryContext err = %v, want driver.ErrSkip", err)
	}
	if err := stmt.CheckNamedValue(&driver.NamedValue{Value: []string{"k"}}); !errors.Is(err, driver.ErrSkip) {
		t.Errorf("CheckNamedValue err = %v, want driver.ErrSkip", err)
	}
	if stmt.NumInput() != -1 {
		t.Errorf("NumInput = %d, want the inner -1", stmt.NumInput())
	}
	if err := stmt.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
}

// TestFallbackExecHonoursCancelledContext pins the fallback exec
// leg: with no context execer on the inner connection, an already
// cancelled context stops the exec before the legacy statement runs.
func TestFallbackExecHonoursCancelledContext(t *testing.T) {
	t.Parallel()

	pd := &prepareOnlyDB{}
	conn, err := WrapConnector(pd).Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	execer, ok := conn.(driver.ExecerContext)
	if !ok {
		t.Fatal("wrapped conn must offer ExecerContext")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := execer.ExecContext(ctx, "SELECT 1", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("ExecContext(cancelled) err = %v, want context.Canceled", err)
	}
	if pd.execs.Load() != 0 {
		t.Errorf("execs = %d, want 0 (cancelled before the statement ran)", pd.execs.Load())
	}
}

// TestConnectorConcurrentQueriesRace drives concurrent
// QueryContext calls through one pool: every query lands on the
// inner connection and emits exactly one span, with no shared-state
// race in the wrapper (run with -race).
func TestConnectorConcurrentQueriesRace(t *testing.T) {
	t.Parallel()

	d := &fullDB{}
	db := sql.OpenDB(WrapConnector(d))
	db.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = db.Close() })
	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)

	const n = 32
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := db.QueryContext(ctx, "SELECT 1")
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var x int64
				if err := rows.Scan(&x); err != nil {
					errs <- err
					return
				}
			}
			errs <- rows.Err()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil && !errors.Is(err, io.EOF) {
			t.Errorf("concurrent query: %v", err)
		}
	}
	if got := d.queries.Load(); got != n {
		t.Errorf("inner queries = %d, want %d", got, n)
	}
	if got := len(rec.Snapshot()); got != n {
		t.Errorf("spans = %d, want %d (one per concurrent query)", got, n)
	}
}

// TestConnectorSessionAndValidityForward calls the session
// interfaces database/sql itself drives on pooled connections, so
// a wrapper that dropped them would fail here instead of silently
// narrowing the pool at production reuse.
func TestConnectorSessionAndValidityForward(t *testing.T) {
	t.Parallel()

	d := &fullDB{}
	conn, err := WrapConnector(d).Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	resetter, ok := conn.(driver.SessionResetter)
	if !ok {
		t.Fatal("wrapped conn must offer SessionResetter")
	}
	if err := resetter.ResetSession(context.Background()); err != nil || d.resets.Load() != 1 {
		t.Errorf("ResetSession = %v after %d inner resets, want forwarded once", err, d.resets.Load())
	}
	validator, ok := conn.(driver.Validator)
	if !ok || !validator.IsValid() {
		t.Errorf("wrapped conn validity = %v/%v, want forwarded true", ok, validator.IsValid())
	}
	checker, ok := conn.(driver.NamedValueChecker)
	if !ok {
		t.Fatal("wrapped conn must offer NamedValueChecker")
	}
	if err := checker.CheckNamedValue(&driver.NamedValue{Value: []string{"k"}}); err != nil {
		t.Errorf("CheckNamedValue = %v, want the inner accept", err)
	}
	if err := conn.Close(); err != nil {
		t.Errorf("close: %v", err)
	}

	// Without the inner interfaces the wrapper answers with the
	// database/sql defaults: valid, resettable, ErrSkip checks.
	bare, err := WrapConnector(&prepareOnlyDB{}).Connect(context.Background())
	if err != nil {
		t.Fatalf("bare connect: %v", err)
	}
	if v, ok := bare.(driver.Validator); !ok || !v.IsValid() {
		t.Errorf("bare validity = %v, want default true", ok)
	}
	if r, ok := bare.(driver.SessionResetter); !ok || r.ResetSession(context.Background()) != nil {
		t.Errorf("bare reset = %v, want default nil", ok)
	}
}
