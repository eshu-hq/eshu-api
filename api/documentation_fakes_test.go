// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Hermetic fixtures for the documentation lane (eshu-hq/eshu-api#213–
// #218, census docs/decisions/documentation-census.md): a database that
// answers every statement with zero rows (one zero for the count total)
// or fails every statement,
// the pinned coreserve library mux over it behind the production span
// connector, and a dest server with the documentation flag ON served
// through its full production handler. Zero rows reach every route's empty
// answer (200 empty pages and aggregates, 404 packets), and the input
// checks reach their 400s before any statement. The seeded 200, 403,
// and 404 rows the census lists need real PostgreSQL: the live proof
// (cmd/eshu-api TestDocumentationReaderLive) runs them.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// documentationFakeDB is a database whose every statement answers zero
// rows, fails when fail is set, or blocks until its context ends when
// stall is set. queries counts statements started.
type documentationFakeDB struct {
	fail    bool
	stall   bool
	queries atomic.Int64
}

// Connect implements driver.Connector.
func (d *documentationFakeDB) Connect(context.Context) (driver.Conn, error) {
	return documentationFakeConn{d: d}, nil
}

// Driver implements driver.Connector.
func (d *documentationFakeDB) Driver() driver.Driver { return documentationFakeDriver{d: d} }

type documentationFakeDriver struct{ d *documentationFakeDB }

func (f documentationFakeDriver) Open(string) (driver.Conn, error) {
	return documentationFakeConn(f), nil
}

type documentationFakeConn struct{ d *documentationFakeDB }

func (documentationFakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("documentation fake: no prepare")
}
func (documentationFakeConn) Close() error { return nil }
func (documentationFakeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("documentation fake: no transactions")
}
func (documentationFakeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

// QueryContext answers the store failure, or zero rows — except the
// count route's total (Q11, "SELECT COUNT(*) AS total"), an aggregate
// that always yields one row in PostgreSQL, which answers one zero.
func (c documentationFakeConn) QueryContext(ctx context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.stall {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if c.d.fail {
		return nil, errors.New("documentation fake: relation fact_records is unavailable on host internal-db-7")
	}
	if strings.Contains(query, "COUNT(*) AS total") {
		return &documentationRows{columns: []string{"total"}, rows: [][]driver.Value{{int64(0)}}}, nil
	}
	return &documentationRows{}, nil
}

// documentationRows answers rows in order.
type documentationRows struct {
	columns []string
	rows    [][]driver.Value
	next    int
}

func (r *documentationRows) Columns() []string { return r.columns }
func (*documentationRows) Close() error        { return nil }
func (r *documentationRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

// documentationSQLDB opens fake behind the production span connector,
// labeled exactly as findingsread.Open labels it.
func documentationSQLDB(t testing.TB, fake *documentationFakeDB) *sql.DB {
	t.Helper()
	db := sql.OpenDB(codeflowread.WrapConnectorWithName(fake, "findings read"))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// documentationMux is the pinned library mux over fake with the boot's
// deployment values (the secrets/IAM fixture's builder).
func documentationMux(t testing.TB, fake *documentationFakeDB) http.Handler {
	t.Helper()
	return secretsIAMMux(t, documentationSQLDB(t, fake))
}

// documentationServer builds a dest server with the documentation flag
// ON over library, a live stub core, and a counting transport, and
// returns its full production handler (Server.Handler).
func documentationServer(t testing.TB, library http.Handler, dbReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithFindingsFlags(FindingsFlags{Documentation: true}).
		WithFindingsLibrary(library).WithFindingsDBReady(dbReady)
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// documentationFlippedPatterns are the six flipped wave patterns, in
// census issue order (#213–#218).
var documentationFlippedPatterns = []string{
	"/api/v0/documentation/evidence-packets/{packet_id}/freshness",
	"/api/v0/documentation/facts",
	"/api/v0/documentation/findings",
	"/api/v0/documentation/findings/count",
	"/api/v0/documentation/findings/inventory",
	"/api/v0/documentation/findings/{finding_id}/evidence-packet",
}

// documentationRouteTargets are one handler-valid request per flipped
// route, in the same order.
var documentationRouteTargets = []string{
	"/api/v0/documentation/evidence-packets/pkt_1/freshness",
	"/api/v0/documentation/facts?scope_id=s1",
	"/api/v0/documentation/findings?scope_id=s1",
	"/api/v0/documentation/findings/count",
	"/api/v0/documentation/findings/inventory",
	"/api/v0/documentation/findings/find_1/evidence-packet",
}
