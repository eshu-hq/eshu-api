// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeflowread

import (
	"context"
	"database/sql/driver"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// readSpanName is the store span every statement on a wrapped pool
// emits: core's reader runs exactly one read statement per
// cfg-summary call, so one request yields one span.
const readSpanName = "code-flow read"

// WrapConnectorWithName returns a connector with WrapConnector's
// forwarding and span shape but a caller-chosen span name, so the
// code-content reader pool (internal/codecontentread) reuses this
// implementation without mislabeling its spans "code-flow read".
// A nil inner connector yields nil. An empty name keeps readSpanName.
func WrapConnectorWithName(inner driver.Connector, name string) driver.Connector {
	if inner == nil {
		return nil
	}
	if name == "" {
		name = readSpanName
	}
	return spanConnector{inner: inner, name: name}
}

// WrapConnector returns a connector whose connections emit one
// postgresql/read store span per query they run, recorded through
// the query's own context (storespans). Core's code-flow reader
// issues its statement straight on the *sql.DB, so the driver is
// the only host layer that sees every real query; no span is
// emitted for a statement that fails to start. A nil inner
// connector yields nil.
func WrapConnector(inner driver.Connector) driver.Connector {
	return WrapConnectorWithName(inner, readSpanName)
}

type spanConnector struct {
	inner driver.Connector
	name  string
}

func (c spanConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &spanConn{inner: conn, name: c.name}, nil
}

func (c spanConnector) Driver() driver.Driver { return c.inner.Driver() }

// spanConn forwards every optional driver interface the wrapped
// connection offers, so wrapping never narrows what database/sql
// can do with a pgx stdlib connection (context prepares, named
// value checks for core's []string bind, ping, transactions,
// session reset, validity). Only the query paths add a span.
type spanConn struct {
	inner driver.Conn
	name  string
}

func (c *spanConn) Prepare(query string) (driver.Stmt, error) {
	stmt, err := c.inner.Prepare(query)
	if err != nil {
		return nil, err
	}
	return &spanStmt{inner: stmt, name: c.name}, nil
}

func (c *spanConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	preparer, ok := c.inner.(driver.ConnPrepareContext)
	if !ok {
		return c.Prepare(query)
	}
	stmt, err := preparer.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &spanStmt{inner: stmt, ctx: ctx, name: c.name}, nil
}

func (c *spanConn) Close() error { return c.inner.Close() }

// Begin is the legacy driver.Conn entry: it routes through
// BeginTx, which database/sql prefers whenever both exist.
func (c *spanConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *spanConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if beginner, ok := c.inner.(driver.ConnBeginTx); ok {
		return beginner.BeginTx(ctx, opts)
	}
	// driver.Conn still requires the legacy Begin; forwarding it is
	// the only path for a connection without ConnBeginTx.
	return c.inner.Begin() //nolint:staticcheck // SA1019: legacy Begin is the required fallback here.
}

func (c *spanConn) Ping(ctx context.Context) error {
	if pinger, ok := c.inner.(driver.Pinger); ok {
		return pinger.Ping(ctx)
	}
	return nil
}

// CheckNamedValue forwards core's argument checks ([]string fact
// kinds) to the wrapped connection; without it database/sql would
// reject them at the default converter.
func (c *spanConn) CheckNamedValue(nv *driver.NamedValue) error {
	if checker, ok := c.inner.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

func (c *spanConn) ResetSession(ctx context.Context) error {
	if resetter, ok := c.inner.(driver.SessionResetter); ok {
		return resetter.ResetSession(ctx)
	}
	return nil
}

func (c *spanConn) IsValid() bool {
	if validator, ok := c.inner.(driver.Validator); ok {
		return validator.IsValid()
	}
	return true
}

// QueryContext runs one query on the wrapped connection and, when
// the statement starts, emits its read span. A connection without
// a context queryer falls back to prepare + query, the leg
// database/sql itself takes.
func (c *spanConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if querier, ok := c.inner.(driver.QueryerContext); ok {
		rows, err := querier.QueryContext(ctx, query, args)
		if err != nil {
			return nil, err
		}
		recordNamedReadSpan(ctx, c.name)
		return rows, nil
	}
	return c.queryViaStmt(ctx, query, args)
}

// ExecContext forwards an exec without a span: this pool is
// read-only by grant, so an exec is never a code-flow read.
func (c *spanConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if execer, ok := c.inner.(driver.ExecerContext); ok {
		return execer.ExecContext(ctx, query, args)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stmt, err := c.inner.Prepare(query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stmt.Close() }()
	values := make([]driver.Value, len(args))
	for i, arg := range args {
		values[i] = arg.Value
	}
	return stmt.Exec(values) //nolint:staticcheck,wrapcheck // SA1019: legacy Stmt.Exec is the no-context-exec fallback; driver errors pass through database/sql unchanged.
}

func (c *spanConn) queryViaStmt(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	stmt, err := c.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	rows, err := stmt.Query(namedValues(args)) //nolint:staticcheck // SA1019: stmt is the span wrapper; its Query carries the prepare context.
	if err != nil {
		_ = stmt.Close()
		return nil, err
	}
	return &spanRows{Rows: rows, stmt: stmt}, nil
}

func namedValues(args []driver.NamedValue) []driver.Value {
	values := make([]driver.Value, len(args))
	for i, arg := range args {
		values[i] = arg.Value
	}
	return values
}

// spanStmt emits one read span per context query; a legacy Query
// (no context) carries no recorder and stays silent.
type spanStmt struct {
	inner driver.Stmt
	ctx   context.Context
	name  string
}

func (s *spanStmt) Close() error  { return s.inner.Close() }
func (s *spanStmt) NumInput() int { return s.inner.NumInput() }

func (s *spanStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.inner.Exec(args) //nolint:staticcheck,wrapcheck // SA1019: driver.Stmt still requires Exec; driver errors pass through database/sql unchanged.
}

func (s *spanStmt) Query(args []driver.Value) (driver.Rows, error) {
	rows, err := s.inner.Query(args) //nolint:staticcheck // SA1019: driver.Stmt still requires Query.
	if err != nil {
		return nil, err
	}
	if s.ctx != nil {
		recordNamedReadSpan(s.ctx, s.name)
	}
	return rows, nil
}

func (s *spanStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	if execer, ok := s.inner.(driver.StmtExecContext); ok {
		return execer.ExecContext(ctx, args)
	}
	// ErrSkip asks database/sql to fall back to the legacy Exec;
	// any other error here would block a statement it could run.
	return nil, driver.ErrSkip
}

func (s *spanStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	querier, ok := s.inner.(driver.StmtQueryContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	rows, err := querier.QueryContext(ctx, args)
	if err != nil {
		return nil, err
	}
	recordNamedReadSpan(ctx, s.name)
	return rows, nil
}

// CheckNamedValue forwards a wrapped statement's own checker.
func (s *spanStmt) CheckNamedValue(nv *driver.NamedValue) error {
	if checker, ok := s.inner.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

// spanRows closes the fallback statement with its rows.
type spanRows struct {
	driver.Rows
	stmt driver.Stmt
}

func (r *spanRows) Close() error {
	err := r.Rows.Close()
	if cerr := r.stmt.Close(); err == nil {
		err = cerr
	}
	return err
}

// recordReadSpan emits one postgresql/read store span.
func recordReadSpan(ctx context.Context) {
	recordNamedReadSpan(ctx, readSpanName)
}

// recordNamedReadSpan emits one postgresql/read store span under
// name: the spanConnector methods call it with their connector's
// name so WrapConnectorWithName spans carry the caller's label.
func recordNamedReadSpan(ctx context.Context, name string) {
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      name,
	})
}
