// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package failureread

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

// fakeAnswer is one scripted statement result: columns and rows, or err.
type fakeAnswer struct {
	cols    []string
	rows    [][]driver.Value
	err     error
	nextErr error // returned by Next after the rows
}

// fakeDB is a database/sql driver that answers each statement from
// answer, keyed on the statement text, and logs every statement it runs.
// It lets the tests drive core's real reader without a server.
type fakeDB struct {
	mu         sync.Mutex
	answer     func(query string, args []driver.NamedValue) fakeAnswer
	connectErr error
	// connectFrom, when positive, fails every connect from that number on
	// with connectErr; zero fails every connect when connectErr is set.
	connectFrom int
	connects    int
	queries     []string
	open        int // rows open at once, the most seen
	cur         int
}

func (f *fakeDB) Connect(context.Context) (driver.Conn, error) {
	f.mu.Lock()
	f.connects++
	n := f.connects
	f.mu.Unlock()
	if f.connectErr != nil && n >= f.connectFrom {
		return nil, f.connectErr
	}
	return &fakeConn{f: f}, nil
}

func (f *fakeDB) Driver() driver.Driver { return fakeDriver{} }

func (f *fakeDB) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.queries...)
}

// sqlDB opens a pool over f with the ceiling the reader pool uses.
func (f *fakeDB) sqlDB(t *testing.T) *sql.DB {
	t.Helper()
	db := sql.OpenDB(f)
	db.SetMaxOpenConns(DefaultMaxConns)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("fakeDriver: use the connector")
}

type fakeConn struct{ f *fakeDB }

func (c *fakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("fakeConn: prepare unsupported")
}
func (c *fakeConn) Close() error              { return nil }
func (c *fakeConn) Begin() (driver.Tx, error) { return nil, errors.New("fakeConn: no transactions") }

// CheckNamedValue accepts every argument as is (core binds a []string).
func (c *fakeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *fakeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f := c.f
	f.mu.Lock()
	f.queries = append(f.queries, query)
	f.mu.Unlock()
	a := f.answer(query, args)
	if a.err != nil {
		return nil, a.err
	}
	f.mu.Lock()
	f.cur++
	f.open = max(f.open, f.cur)
	f.mu.Unlock()
	return &fakeRows{f: f, cols: a.cols, rows: a.rows, nextErr: a.nextErr}, nil
}

type fakeRows struct {
	f       *fakeDB
	cols    []string
	rows    [][]driver.Value
	nextErr error
	i       int
	closed  bool
}

func (r *fakeRows) Columns() []string { return r.cols }

func (r *fakeRows) Close() error {
	if !r.closed {
		r.closed = true
		r.f.mu.Lock()
		r.f.cur--
		r.f.mu.Unlock()
	}
	return nil
}

func (r *fakeRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		if r.nextErr != nil {
			return r.nextErr
		}
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

// Statement keys the fake recognizes, one per statement the read path
// runs: the host's primary check and core's four reader statements.
const (
	stmtPrimary       = "primary"
	stmtInstance      = "instance"
	stmtList          = "list"
	stmtAcks          = "acks"
	stmtAckInstances  = "ack_instances"
	stmtUnrecognized  = "unrecognized"
	primaryStatement  = "SELECT pg_is_in_recovery()"
	instanceStatement = "FROM collector_instances\nWHERE instance_id = $1 AND collector_kind = $2"
)

// statementOf classifies query.
func statementOf(query string) string {
	switch {
	case query == primaryStatement:
		return stmtPrimary
	case strings.Contains(query, instanceStatement):
		return stmtInstance
	case strings.Contains(query, "WITH cand AS MATERIALIZED"):
		return stmtList
	case strings.Contains(query, "FROM collector_terminal_failure_acknowledgements\nWHERE ($1 = ''"):
		return stmtAcks
	case strings.Contains(query, "WHERE instance_id = ANY($1::text[])"):
		return stmtAckInstances
	default:
		return stmtUnrecognized
	}
}

// statementsOf classifies a query log.
func statementsOf(queries []string) string {
	out := make([]string, len(queries))
	for i, q := range queries {
		out[i] = statementOf(q)
	}
	return strings.Join(out, ",")
}

// script answers by statement key; a key without an entry answers no rows.
func script(answers map[string]fakeAnswer) func(string, []driver.NamedValue) fakeAnswer {
	return func(query string, _ []driver.NamedValue) fakeAnswer {
		if a, ok := answers[statementOf(query)]; ok {
			return a
		}
		return fakeAnswer{cols: []string{"x"}}
	}
}
