// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/failureread"
)

// readerProofDB is a database/sql connector that answers the statements of
// the collector-failure read path by shape and counts them: the host's
// standby check, then core's reader statements. class is the failure class
// of every row it serves. It emits no spans by design, so every span the
// proofs count comes from internal/failureread.
type readerProofDB struct {
	class   string
	queries atomic.Int32
}

func (d *readerProofDB) Connect(context.Context) (driver.Conn, error) { return readerProofConn{d}, nil }
func (d *readerProofDB) Driver() driver.Driver                        { return readerProofDriver{} }

type readerProofDriver struct{}

func (readerProofDriver) Open(string) (driver.Conn, error) { return nil, errors.New("connector only") }

type readerProofConn struct{ d *readerProofDB }

func (readerProofConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (readerProofConn) Close() error                             { return nil }
func (readerProofConn) Begin() (driver.Tx, error)                { return nil, errors.New("no transactions") }
func (readerProofConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c readerProofConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	at := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	switch {
	case strings.Contains(query, "pg_is_in_recovery"):
		return &readerProofRows{cols: 1, rows: [][]driver.Value{{false}}}, nil
	case strings.Contains(query, "WHERE instance_id = $1 AND collector_kind = $2"):
		return &readerProofRows{cols: 5, rows: [][]driver.Value{{true, nil, false, nil, true}}}, nil
	case strings.Contains(query, "WITH cand AS MATERIALIZED"):
		return &readerProofRows{cols: 7, rows: [][]driver.Value{{"s1", c.d.class, "fetch_page", at, "w1", false, nil}}}, nil
	case strings.Contains(query, "WHERE instance_id = ANY($1::text[])"):
		return &readerProofRows{cols: 4, rows: [][]driver.Value{{"inst-1", "jira", true, true}}}, nil
	case strings.Contains(query, "FROM collector_terminal_failure_acknowledgements"):
		return &readerProofRows{cols: 10, rows: [][]driver.Value{{"jira", "inst-1", "s1", c.d.class, at, "w1", "r", "shared_token", "", at}}}, nil
	}
	return nil, errors.New("readerProofDB: unexpected statement")
}

type readerProofRows struct {
	cols int
	rows [][]driver.Value
	pos  int
}

func (r *readerProofRows) Columns() []string { return make([]string, r.cols) }
func (r *readerProofRows) Close() error      { return nil }

func (r *readerProofRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// readerProofStore is the production pair over a readerProofDB: the host
// adapter and core's real reader.
func readerProofStore(t *testing.T, class string) (*failureread.Store, *readerProofDB) {
	t.Helper()
	d := &readerProofDB{class: class}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	return failureread.NewStore(db, failureread.AdaptCoreReader(coreserve.NewCollectorFailureReader(db))), d
}
