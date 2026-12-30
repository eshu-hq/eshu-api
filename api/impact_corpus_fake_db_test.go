// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Hermetic content DB for the trace-exposure-path legs (#426,
// census REQUIRED scanner-corpus debt, closed at L6): the
// pinned library builds its content reader over
// CoreServeDeps.DB only — no ContentStore is injectable through
// the mux — so the PG content anchor is shaped here at the
// database/sql driver seam, the same seam the dead DB sits on.
// The driver answers the content_entities point read
// (GetEntityContent) and the exact-name search
// (SearchEntitiesByName) with one classified handler row, so
// resolveExposureSource reaches buildExposurePathCypher and the
// recording graph captures the real handler's traversal — no
// pin Cypher is hand-copied anywhere. Every other statement
// fails, exactly like the dead DB's legs.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
)

// corpusExposureEntityID is the seeded handler entity's id: the
// by-id probe body names it, and the exact-name probe resolves
// to it.
const corpusExposureEntityID = "corpus-exposure-handler"

// corpusExposureSourceName is the seeded handler's entity_name:
// the exact-name probe's source in repo_1.
const corpusExposureSourceName = "payments"

// corpusExposureMetadata classifies the seeded handler as an
// HTTP-handler taint source through the library's own
// dead_code_root_kinds projection.
const corpusExposureMetadata = `{"dead_code_root_kinds":["go.net_http_handler_signature"]}`

// fakeContentDB opens a *sql.DB over the fake content driver:
// QueryRow/Query over content_entities answer the seeded
// handler row, anything else errors.
func fakeContentDB(t *testing.T) *sql.DB {
	t.Helper()
	db := sql.OpenDB(fakeContentConnector{})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// fakeContentConnector is the driver.Connector for fakeContentDB.
type fakeContentConnector struct{}

func (fakeContentConnector) Connect(context.Context) (driver.Conn, error) {
	return fakeContentConn{}, nil
}

func (fakeContentConnector) Driver() driver.Driver { return fakeContentDriver{} }

// fakeContentDriver exists only so the connector can name one;
// connections come from Connect.
type fakeContentDriver struct{}

func (fakeContentDriver) Open(string) (driver.Conn, error) { return fakeContentConn{}, nil }

// fakeContentConn answers content_entities reads from the
// seeded handler row and refuses everything else.
type fakeContentConn struct{}

func (fakeContentConn) Prepare(query string) (driver.Stmt, error) {
	return fakeContentStmt{query: query}, nil
}

func (fakeContentConn) Close() error { return nil }

func (fakeContentConn) Begin() (driver.Tx, error) {
	return nil, errors.New("fake content DB: no transactions")
}

// QueryContext routes one statement to the seeded rows: the
// by-id point read binds entity_id, the name search binds
// repo_id + name under ILIKE. Unrecognized statements fail, so
// a leg that starts reading elsewhere fails loudly here.
func (fakeContentConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return fakeContentRowsFor(query, args)
}

func fakeContentRowsFor(query string, args []driver.NamedValue) (driver.Rows, error) {
	if !strings.Contains(query, "content_entities") {
		return nil, errors.New("fake content DB: unsupported statement")
	}
	switch {
	case strings.Contains(query, "entity_name ILIKE"):
		// SearchEntitiesByName(repo, "", name, limit): only the
		// seeded (repo_1, payments) pair matches.
		cols := []string{
			"entity_id", "repo_id", "relative_path", "entity_type", "entity_name",
			"start_line", "end_line", "language", "source_cache", "metadata", "indexed_at",
		}
		if len(args) >= 2 && argString(args[0]) == "repo_1" && argString(args[1]) == corpusExposureSourceName {
			return &fakeContentRows{cols: cols, rows: [][]driver.Value{append(corpusExposureRow(), nil)}}, nil
		}
		return &fakeContentRows{cols: cols}, nil
	case strings.Contains(query, "entity_id = $1"):
		// GetEntityContent(id): only the seeded id resolves.
		if len(args) >= 1 && argString(args[0]) == corpusExposureEntityID {
			return &fakeContentRows{rows: [][]driver.Value{corpusExposureRow()}}, nil
		}
		return &fakeContentRows{}, nil
	default:
		return nil, errors.New("fake content DB: unsupported content statement")
	}
}

func argString(arg driver.NamedValue) string {
	value, _ := arg.Value.(string)
	return value
}

// corpusExposureRow is the seeded content_entities row in the
// pinned content reader's scan order.
func corpusExposureRow() []driver.Value {
	return []driver.Value{
		corpusExposureEntityID, "repo_1", "src/handler.go", "function",
		corpusExposureSourceName, int64(1), int64(10), "go", "",
		[]byte(corpusExposureMetadata),
	}
}

// fakeContentStmt adapts prepared statements to the same rows
// (database/sql prefers QueryerContext, but a driver must
// answer Prepare coherently).
type fakeContentStmt struct{ query string }

func (s fakeContentStmt) Close() error  { return nil }
func (s fakeContentStmt) NumInput() int { return -1 }

func (s fakeContentStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("fake content DB: read only")
}

func (s fakeContentStmt) Query(values []driver.Value) (driver.Rows, error) {
	args := make([]driver.NamedValue, len(values))
	for i, value := range values {
		args[i] = driver.NamedValue{Ordinal: i + 1, Value: value}
	}
	return fakeContentRowsFor(s.query, args)
}

// fakeContentRows streams the seeded rows.
type fakeContentRows struct {
	cols []string
	rows [][]driver.Value
	next int
}

func (r *fakeContentRows) Columns() []string {
	if len(r.cols) > 0 {
		return r.cols
	}
	return []string{
		"entity_id", "repo_id", "relative_path", "entity_type", "entity_name",
		"start_line", "end_line", "language", "source_cache", "metadata",
	}
}

func (r *fakeContentRows) Close() error { return nil }

func (r *fakeContentRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

var (
	_ driver.Connector      = fakeContentConnector{}
	_ driver.Conn           = fakeContentConn{}
	_ driver.QueryerContext = fakeContentConn{}
	_ driver.Rows           = (*fakeContentRows)(nil)
)
