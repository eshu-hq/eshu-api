// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// failConnectDB fails every connect with err.
type failConnectDB struct{ err error }

func (d failConnectDB) Connect(context.Context) (driver.Conn, error) { return nil, d.err }
func (d failConnectDB) Driver() driver.Driver                        { return scriptedDriver{} }

// failPrepareDB fails every legacy Prepare; it offers no context
// interfaces, so the wrapper must travel its fallback entries.
type failPrepareDB struct{ err error }

func (d failPrepareDB) Connect(context.Context) (driver.Conn, error) {
	return failPrepareConn{d}, nil
}
func (d failPrepareDB) Driver() driver.Driver { return scriptedDriver{} }

type failPrepareConn struct{ d failPrepareDB }

func (c failPrepareConn) Prepare(string) (driver.Stmt, error) { return nil, c.d.err }
func (c failPrepareConn) Close() error                        { return nil }
func (c failPrepareConn) Begin() (driver.Tx, error)           { return nil, errors.New("no transactions") }

// legacyPrepareDB offers only the legacy Prepare (no PrepareContext,
// no named-value checker, no context queryer/execer): every wrapper
// context entry must fall back through it.
type legacyPrepareDB struct{ prepares int32 }

func (d *legacyPrepareDB) Connect(context.Context) (driver.Conn, error) {
	return &legacyPrepareConn{d}, nil
}
func (d *legacyPrepareDB) Driver() driver.Driver { return scriptedDriver{} }

type legacyPrepareConn struct{ d *legacyPrepareDB }

func (c *legacyPrepareConn) Prepare(string) (driver.Stmt, error) {
	c.d.prepares++
	return okLegacyStmt{}, nil
}
func (c *legacyPrepareConn) Close() error              { return nil }
func (c *legacyPrepareConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// okLegacyStmt answers the legacy pair with one row.
type okLegacyStmt struct{}

func (okLegacyStmt) Close() error  { return nil }
func (okLegacyStmt) NumInput() int { return -1 }

func (okLegacyStmt) Exec([]driver.Value) (driver.Result, error) { //nolint:staticcheck // SA1019: exercising the legacy driver.Stmt pair on purpose.
	return driver.RowsAffected(1), nil
}

func (okLegacyStmt) Query([]driver.Value) (driver.Rows, error) { //nolint:staticcheck // SA1019: exercising the legacy driver.Stmt pair on purpose.
	return &scriptedRows{}, nil
}

// failPrepareCtxDB fails PrepareContext while offering no context
// queryer, so QueryContext must fail through queryViaStmt's prepare.
type failPrepareCtxDB struct{ err error }

func (d failPrepareCtxDB) Connect(context.Context) (driver.Conn, error) {
	return failPrepareCtxConn{d}, nil
}
func (d failPrepareCtxDB) Driver() driver.Driver { return scriptedDriver{} }

type failPrepareCtxConn struct{ d failPrepareCtxDB }

func (c failPrepareCtxConn) Prepare(string) (driver.Stmt, error) { return okLegacyStmt{}, nil }
func (c failPrepareCtxConn) PrepareContext(context.Context, string) (driver.Stmt, error) {
	return nil, c.d.err
}
func (c failPrepareCtxConn) Close() error              { return nil }
func (c failPrepareCtxConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// failQueryStmt fails the legacy Query and counts closes.
type failQueryStmt struct {
	closes int32
	err    error
}

func (s *failQueryStmt) Close() error {
	s.closes++
	return nil
}
func (s *failQueryStmt) NumInput() int { return -1 }

func (s *failQueryStmt) Exec([]driver.Value) (driver.Result, error) { //nolint:staticcheck // SA1019: driver.Stmt still requires Exec.
	return nil, s.err
}

func (s *failQueryStmt) Query([]driver.Value) (driver.Rows, error) { //nolint:staticcheck // SA1019: driver.Stmt still requires Query.
	return nil, s.err
}

// failQueryDB prepares (no context queryer) only failing statements,
// so queryViaStmt must close the statement on the query error.
type failQueryDB struct{ stmt *failQueryStmt }

func (d failQueryDB) Connect(context.Context) (driver.Conn, error) { return failQueryConn{d}, nil }
func (d failQueryDB) Driver() driver.Driver                        { return scriptedDriver{} }

type failQueryConn struct{ d failQueryDB }

func (c failQueryConn) Prepare(string) (driver.Stmt, error) { return c.d.stmt, nil }
func (c failQueryConn) PrepareContext(context.Context, string) (driver.Stmt, error) {
	return c.d.stmt, nil
}
func (c failQueryConn) Close() error              { return nil }
func (c failQueryConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }

// failQueryCtxStmt fails the context query.
type failQueryCtxStmt struct{ err error }

func (failQueryCtxStmt) Close() error  { return nil }
func (failQueryCtxStmt) NumInput() int { return -1 }

func (s failQueryCtxStmt) Exec([]driver.Value) (driver.Result, error) { //nolint:staticcheck // SA1019: driver.Stmt still requires Exec.
	return nil, s.err
}

func (s failQueryCtxStmt) Query([]driver.Value) (driver.Rows, error) { //nolint:staticcheck // SA1019: driver.Stmt still requires Query.
	return nil, s.err
}

func (s failQueryCtxStmt) ExecContext(context.Context, []driver.NamedValue) (driver.Result, error) {
	return nil, s.err
}

func (s failQueryCtxStmt) QueryContext(context.Context, []driver.NamedValue) (driver.Rows, error) {
	return nil, s.err
}

// failCheckStmt rejects one named value with err.
type failCheckStmt struct {
	okLegacyStmt
	err error
}

func (s failCheckStmt) CheckNamedValue(*driver.NamedValue) error { return s.err }

// TestConnectorConnectAndPrepareErrorsPropagate pins the open legs:
// a failing inner Connect, a failing legacy Prepare, and a failing
// PrepareContext each surface the inner error unchanged.
func TestConnectorConnectAndPrepareErrorsPropagate(t *testing.T) {
	t.Parallel()

	boom := errors.New("connect refused")
	if _, err := WrapReadSpanConnector(failConnectDB{boom}, "").Connect(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Connect err = %v, want the inner refusal", err)
	}

	prepBoom := errors.New("prepare refused")
	conn, err := WrapReadSpanConnector(failPrepareDB{prepBoom}, "").Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := conn.Prepare("SELECT 1"); !errors.Is(err, prepBoom) {
		t.Errorf("Prepare err = %v, want the inner refusal", err)
	}

	ctxBoom := errors.New("prepare context refused")
	conn, err = WrapReadSpanConnector(failPrepareCtxDB{ctxBoom}, "").Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := conn.(driver.ConnPrepareContext).PrepareContext(context.Background(), "SELECT 1"); !errors.Is(err, ctxBoom) {
		t.Errorf("PrepareContext err = %v, want the inner refusal", err)
	}
}

// TestConnectorPrepareContextFallsBackToLegacyPrepare pins the
// no-PrepareContext leg: the wrapper runs the legacy Prepare and the
// statement answers the legacy Query with no span (no context to
// record through).
func TestConnectorPrepareContextFallsBackToLegacyPrepare(t *testing.T) {
	t.Parallel()

	d := &legacyPrepareDB{}
	conn, err := WrapReadSpanConnector(d, "").Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	stmt, err := conn.(driver.ConnPrepareContext).PrepareContext(context.Background(), "SELECT 1")
	if err != nil {
		t.Fatalf("PrepareContext fallback: %v", err)
	}
	defer func() { _ = stmt.Close() }()
	if d.prepares != 1 {
		t.Fatalf("prepares = %d, want 1 through the legacy entry", d.prepares)
	}
	rows, err := stmt.(driver.Stmt).Query(nil) //nolint:staticcheck // SA1019: exercising the legacy driver.Stmt pair on purpose.
	if err != nil {
		t.Fatalf("legacy Query: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var one int64
	found := false
	for {
		dest := []driver.Value{new(int64)}
		if err := rows.Next(dest); err != nil {
			break
		}
		found = true
		one, _ = dest[0].(int64)
	}
	if !found || one != 1 {
		t.Fatalf("row = %d (found %v), want the scripted 1", one, found)
	}
}

// TestConnectorCheckNamedValueLegs pins both checker legs: a wrapped
// connection without a checker answers driver.ErrSkip (the
// database/sql default-converter path), and a wrapped statement
// forwards its inner checker's error unchanged.
func TestConnectorCheckNamedValueLegs(t *testing.T) {
	t.Parallel()

	bare, err := WrapReadSpanConnector(&legacyPrepareDB{}, "").Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := bare.(driver.NamedValueChecker).CheckNamedValue(&driver.NamedValue{Value: []string{"k"}}); !errors.Is(err, driver.ErrSkip) {
		t.Errorf("bare conn CheckNamedValue = %v, want driver.ErrSkip", err)
	}

	boom := errors.New("bad []string bind")
	stmt := &spanStmt{inner: failCheckStmt{err: boom}}
	if err := stmt.CheckNamedValue(&driver.NamedValue{Value: []string{"k"}}); !errors.Is(err, boom) {
		t.Errorf("stmt CheckNamedValue = %v, want the inner refusal", err)
	}
}

// TestConnectorFallbackExecPrepareError pins the exec fallback leg:
// with no context execer on the inner connection, a failing Prepare
// surfaces the inner error without emitting a span.
func TestConnectorFallbackExecPrepareError(t *testing.T) {
	t.Parallel()

	boom := errors.New("exec prepare refused")
	db := sql.OpenDB(WrapReadSpanConnector(failPrepareDB{boom}, ""))
	t.Cleanup(func() { _ = db.Close() })
	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)
	if _, err := db.ExecContext(ctx, "SELECT 1"); !errors.Is(err, boom) {
		t.Fatalf("ExecContext err = %v, want the inner refusal", err)
	}
	if got := len(rec.Snapshot()); got != 0 {
		t.Errorf("spans = %d, want 0 (a failed prepare starts no read)", got)
	}
}

// TestConnectorFallbackCarriesBoundArgs pins the argument conversion
// legs: a fallback QueryContext and a fallback ExecContext through a
// prepare-only connection forward their bound values to the legacy
// statement (covering the conversion loops) and the query emits
// exactly one span.
func TestConnectorFallbackCarriesBoundArgs(t *testing.T) {
	t.Parallel()

	pd := &prepareOnlyDB{}
	pdb := sql.OpenDB(WrapReadSpanConnector(pd, ""))
	t.Cleanup(func() { _ = pdb.Close() })
	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)

	rows, err := pdb.QueryContext(ctx, "SELECT 1", 1)
	if err != nil {
		t.Fatalf("fallback QueryContext with args: %v", err)
	}
	func() {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("rows: %v", err)
		}
	}()
	if pd.prepares.Load() != 1 || pd.queries.Load() != 1 {
		t.Errorf("prepares %d queries %d, want 1/1 with a bound value", pd.prepares.Load(), pd.queries.Load())
	}
	if got := len(rec.Snapshot()); got != 1 {
		t.Fatalf("spans = %d, want exactly 1", got)
	}

	if _, err := pdb.ExecContext(ctx, "SELECT 1", 1); err != nil {
		t.Fatalf("fallback ExecContext with args: %v", err)
	}
	if pd.execs.Load() != 1 {
		t.Errorf("execs = %d, want 1 with a bound value", pd.execs.Load())
	}
	if got := len(rec.Snapshot()); got != 1 {
		t.Errorf("spans after fallback exec = %d, want still 1", got)
	}
}

// TestConnectorQueryViaStmtErrorLegs pins the prepare-path failures:
// a failing PrepareContext surfaces its error, and a failing Query
// surfaces its error after closing the statement.
func TestConnectorQueryViaStmtErrorLegs(t *testing.T) {
	t.Parallel()

	prepBoom := errors.New("via-stmt prepare refused")
	db := sql.OpenDB(WrapReadSpanConnector(failPrepareCtxDB{prepBoom}, ""))
	t.Cleanup(func() { _ = db.Close() })
	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)
	if _, err := db.QueryContext(ctx, "SELECT 1"); !errors.Is(err, prepBoom) {
		t.Errorf("QueryContext err = %v, want the prepare refusal", err)
	}

	queryBoom := errors.New("via-stmt query refused")
	stmt := &failQueryStmt{err: queryBoom}
	db2 := sql.OpenDB(WrapReadSpanConnector(failQueryDB{stmt}, ""))
	t.Cleanup(func() { _ = db2.Close() })
	if _, err := db2.QueryContext(ctx, "SELECT 1"); !errors.Is(err, queryBoom) {
		t.Errorf("QueryContext err = %v, want the query refusal", err)
	}
	if stmt.closes != 1 {
		t.Errorf("stmt closes = %d, want 1 (the failed query closes its statement)", stmt.closes)
	}
	if got := len(rec.Snapshot()); got != 0 {
		t.Errorf("spans = %d, want 0 (no failed start emits a read)", got)
	}
}

// TestSpanStmtErrorLegsEmitNoSpan pins the statement error legs: a
// failing legacy Query and a failing context Query each surface the
// inner error without recording a read span.
func TestSpanStmtErrorLegsEmitNoSpan(t *testing.T) {
	t.Parallel()

	boom := errors.New("stmt query refused")
	var rec storespans.RecordingStoreSpans
	ctx := storespans.WithStoreSpanRecorder(context.Background(), &rec)

	legacy := &spanStmt{inner: &failQueryStmt{err: boom}, ctx: ctx}
	if _, err := legacy.Query(nil); !errors.Is(err, boom) { //nolint:staticcheck // SA1019: exercising the legacy driver.Stmt entry on purpose.
		t.Errorf("legacy Query err = %v, want the inner refusal", err)
	}

	querier := &spanStmt{inner: failQueryCtxStmt{boom}, ctx: ctx}
	if _, err := querier.QueryContext(ctx, nil); !errors.Is(err, boom) {
		t.Errorf("QueryContext err = %v, want the inner refusal", err)
	}
	if got := len(rec.Snapshot()); got != 0 {
		t.Errorf("spans = %d, want 0 (failed statements start no read)", got)
	}
}
