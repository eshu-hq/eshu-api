// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/failureread"
)

// emptyRowsDB is a database/sql connector whose every statement answers
// zero rows and counts the statements, so core's real reader serves an
// empty page or an empty list without a server.
type emptyRowsDB struct{ queries atomic.Int32 }

func (e *emptyRowsDB) Connect(context.Context) (driver.Conn, error) { return emptyRowsConn{e}, nil }
func (e *emptyRowsDB) Driver() driver.Driver                        { return emptyRowsDriver{} }

type emptyRowsDriver struct{}

func (emptyRowsDriver) Open(string) (driver.Conn, error) { return nil, errors.New("connector only") }

type emptyRowsConn struct{ e *emptyRowsDB }

func (emptyRowsConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (emptyRowsConn) Close() error                             { return nil }
func (emptyRowsConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (emptyRowsConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c emptyRowsConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	c.e.queries.Add(1)
	return emptyRows{}, nil
}

type emptyRows struct{}

func (emptyRows) Columns() []string           { return []string{"x"} }
func (emptyRows) Close() error                { return nil }
func (emptyRows) Next(_ []driver.Value) error { return io.EOF }

// emptyReaderStore is the production adapter over core's real reader on an
// emptyRowsDB.
func emptyReaderStore(t *testing.T) (*failureread.Store, *emptyRowsDB) {
	t.Helper()
	e := &emptyRowsDB{}
	db := sql.OpenDB(e)
	t.Cleanup(func() { _ = db.Close() })
	return failureread.NewStore(db, failureread.AdaptCoreReader(coreserve.NewCollectorFailureReader(db))), e
}

// countingSource answers store, missing, and err and counts its calls.
type countingSource struct {
	calls   atomic.Int32
	store   *failureread.Store
	missing []string
	err     error
}

func (c *countingSource) source() (*failureread.Store, []string, error) {
	c.calls.Add(1)
	return c.store, c.missing, c.err
}
