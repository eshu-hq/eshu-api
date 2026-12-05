// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Hermetic fixtures for the AWS runtime-drift findings lane
// (eshu-hq/eshu-api#369; POST /api/v0/aws/runtime-drift/findings): a
// scripted database answering the two drift statements (COUNT(*) and
// ordered list with LIMIT/OFFSET slicing), wrapped behind the
// production "findings read" span connector, and the pinned coreserve
// library mux with Graph nil (zero Neo4j dependency).

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// awsRuntimeDriftFakeDB is the scripted database behind the library mux
// for POST /api/v0/aws/runtime-drift/findings.
type awsRuntimeDriftFakeDB struct {
	drift     []string
	failCount bool
	failList  bool
	delay     time.Duration
	queries   atomic.Int64
}

// awsRuntimeDriftSeed returns a shaped four-finding seed spanning
// distinct finding_kinds, management_statuses, outcomes, and promotion
// verdicts so outcome_groups and LIMIT/OFFSET pagination are genuinely
// exercised.
func awsRuntimeDriftSeed() *awsRuntimeDriftFakeDB {
	return &awsRuntimeDriftFakeDB{
		drift: []string{
			`{"arn":"arn:aws:s3:::drift-bucket-a","finding_kind":"unmanaged_cloud_resource","management_status":"cloud_only","candidate_kind":"s3_bucket","confidence":0.92,"recommended_action":"import","missing_evidence":["terraform_state"]}`,
			`{"arn":"arn:aws:ecs:us-east-1:123456789012:service/prod/api","finding_kind":"image_version_drift","management_status":"managed_by_terraform","candidate_kind":"ecs_service","confidence":0.95}`,
			`{"arn":"arn:aws:rds:us-east-1:123456789012:db:orders","finding_kind":"value_comparison_inconclusive","management_status":"ambiguous","candidate_kind":"rds_instance","confidence":0.55,"warning_flags":["ambiguous_match"]}`,
			`{"arn":"arn:aws:ec2:us-east-1:123456789012:vpc/vpc-stale","finding_kind":"orphaned_cloud_resource","management_status":"stale_iac_candidate","candidate_kind":"vpc","confidence":0.65}`,
		},
	}
}

// awsRuntimeDriftMalformedSeed returns a seed whose payload JSON is
// malformed, exercising the store decode-failure fixed 500 face.
func awsRuntimeDriftMalformedSeed() *awsRuntimeDriftFakeDB {
	return &awsRuntimeDriftFakeDB{drift: []string{`{"arn":`}}
}

func (d *awsRuntimeDriftFakeDB) Connect(context.Context) (driver.Conn, error) {
	return awsRuntimeDriftFakeConn{d: d}, nil
}

func (d *awsRuntimeDriftFakeDB) Driver() driver.Driver { return awsRuntimeDriftFakeDriver{d: d} }

type awsRuntimeDriftFakeDriver struct{ d *awsRuntimeDriftFakeDB }

func (f awsRuntimeDriftFakeDriver) Open(string) (driver.Conn, error) {
	return awsRuntimeDriftFakeConn(f), nil
}

type awsRuntimeDriftFakeConn struct{ d *awsRuntimeDriftFakeDB }

func (awsRuntimeDriftFakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("aws runtime drift fake: no prepare")
}
func (awsRuntimeDriftFakeConn) Close() error { return nil }
func (awsRuntimeDriftFakeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("aws runtime drift fake: no transactions")
}
func (awsRuntimeDriftFakeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c awsRuntimeDriftFakeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	d := c.d
	d.queries.Add(1)
	if d.delay > 0 {
		select {
		case <-time.After(d.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	intArg := func(idx int) int {
		if idx < 0 || idx >= len(args) {
			return -1
		}
		switch v := args[idx].Value.(type) {
		case int64:
			return int(v)
		case int:
			return v
		default:
			return -1
		}
	}
	switch {
	case strings.Contains(query, "COUNT(*)") && strings.Contains(query, "fact_records AS fact"):
		if d.failCount {
			return nil, errors.New("aws drift fake: count on fact_records failed on host internal-db-7")
		}
		return &awsRuntimeDriftFakeRows{cols: []string{"count"}, rows: [][]driver.Value{{int64(len(d.drift))}}}, nil
	case strings.Contains(query, "ORDER BY fact.observed_at"):
		if d.failList {
			return nil, errors.New("aws drift fake: list on fact_records failed on host internal-db-7")
		}
		observed := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
		out := make([][]driver.Value, 0, len(d.drift))
		for i, payload := range d.drift {
			out = append(out, []driver.Value{
				"aws-drift-" + strconv.Itoa(i+1),
				"aws:123456789012:us-east-1:s3",
				"gen-aws-1",
				"aws",
				observed.Add(-time.Duration(i) * time.Minute),
				[]byte(payload),
			})
		}
		offset := intArg(len(args) - 1)
		limit := intArg(len(args) - 2)
		if offset > 0 {
			if offset >= len(out) {
				out = nil
			} else {
				out = out[offset:]
			}
		}
		if limit >= 0 && limit < len(out) {
			out = out[:limit]
		}
		return &awsRuntimeDriftFakeRows{
			cols: []string{"fact_id", "scope_id", "generation_id", "source_system", "observed_at", "payload"},
			rows: out,
		}, nil
	default:
		return nil, errors.New("aws runtime drift fake: unscripted statement")
	}
}

type awsRuntimeDriftFakeRows struct {
	cols []string
	rows [][]driver.Value
	next int
}

func (r *awsRuntimeDriftFakeRows) Columns() []string { return r.cols }
func (*awsRuntimeDriftFakeRows) Close() error        { return nil }
func (r *awsRuntimeDriftFakeRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

// awsRuntimeDriftSQLDB opens fake behind the production "findings read"
// span connector, matching findingsread.Open.
func awsRuntimeDriftSQLDB(t testing.TB, fake *awsRuntimeDriftFakeDB) *sql.DB {
	t.Helper()
	db := sql.OpenDB(codeflowread.WrapConnectorWithName(fake, "findings read"))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// awsRuntimeDriftMux builds the pinned library mux over db with Graph
// nil, matching a PG-only findings boot (AWSRuntimeDrift=true alone).
func awsRuntimeDriftMux(t testing.TB, db *sql.DB) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// awsRuntimeDriftSeededMux returns the library mux over fake with no graph.
func awsRuntimeDriftSeededMux(t testing.TB, fake *awsRuntimeDriftFakeDB) http.Handler {
	t.Helper()
	return awsRuntimeDriftMux(t, awsRuntimeDriftSQLDB(t, fake))
}

// awsRuntimeDriftServer builds a dest server with AWSRuntimeDrift ON,
// a live stub core, and a counting transport.
func awsRuntimeDriftServer(t testing.TB, library http.Handler, dbReady, graphReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithFindingsFlags(FindingsFlags{AWSRuntimeDrift: true}).
		WithFindingsLibrary(library).
		WithFindingsDBReady(dbReady).
		WithFindingsGraphReady(graphReady)
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// serveAWSRuntimeDrift issues one POST with a pinned correlation ID
// under the given credential headers (nil is the shared key).
func serveAWSRuntimeDrift(handler http.Handler, target, body, accept string, headers map[string]string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodPost, target)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")
	if headers != nil {
		req.Header.Del("Authorization")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
