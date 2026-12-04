// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Hermetic fixtures for the posture-summary leaf (eshu-hq/eshu-api#271,
// census docs/decisions/secrets-iam-census.md "Graph leg"): the
// summary's five GROUP BY answers on the scripted database, and a
// graphread session fake that answers the five grant-posture
// statements with non-zero counts. The library reaches the fake through
// the real graphread.QueryRunner (scanner, slots, bridged error faces,
// spans), derived with the findings span name exactly as the boot
// derives it. Like the list fake, neither fake evaluates predicates:
// both parity legs run the same library over the same fakes.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// secretsIAMPostureSummaryTarget is the summary GET for scope S.
const secretsIAMPostureSummaryTarget = secretsIAMPostureSummaryPath + "?scope_id=S"

// secretsIAMBucket is one (bucket, bucket_count) answer row.
type secretsIAMBucket struct {
	bucket string
	count  int64
}

// secretsIAMSummaryKey keys the summary answers by fact kind and the
// allow-listed payload field the statement groups by.
func secretsIAMSummaryKey(kind, field string) string { return kind + "/" + field }

// isSecretsIAMSummaryQuery reports whether query is the summary GROUP
// BY template rather than a list statement.
func isSecretsIAMSummaryQuery(query string) bool {
	return strings.Contains(query, "bucket_count")
}

// bucketRows answers one summary statement: the field comes from the
// rendered template's payload->>'<field>' projection.
func (d *secretsIAMFakeDB) bucketRows(kind, query string) driver.Rows {
	field := ""
	if _, rest, ok := strings.Cut(query, "payload->>'"); ok {
		field, _, _ = strings.Cut(rest, "'")
	}
	return &secretsIAMBucketRows{rows: d.summary[secretsIAMSummaryKey(kind, field)]}
}

type secretsIAMBucketRows struct {
	rows []secretsIAMBucket
	next int
}

func (*secretsIAMBucketRows) Columns() []string { return []string{"bucket", "bucket_count"} }
func (*secretsIAMBucketRows) Close() error      { return nil }
func (r *secretsIAMBucketRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	dest[0] = r.rows[r.next].bucket
	dest[1] = r.rows[r.next].count
	r.next++
	return nil
}

// secretsIAMSummarySeed is the shaped list world plus non-zero buckets
// for all five summary statements, including an 'unknown' bucket.
func secretsIAMSummarySeed() *secretsIAMFakeDB {
	db := secretsIAMSeed()
	db.summary = map[string][]secretsIAMBucket{
		secretsIAMSummaryKey(secretsIAMTrustChainKind, "state"):      {{"exact", 2}, {"partial", 1}},
		secretsIAMSummaryKey(secretsIAMObservationKind, "risk_type"): {{"external_trust", 1}, {"wildcard", 2}},
		secretsIAMSummaryKey(secretsIAMObservationKind, "severity"):  {{"high", 1}, {"low", 1}, {"medium", 1}},
		secretsIAMSummaryKey(secretsIAMAccessPathKind, "state"):      {{"exact", 2}, {"partial", 1}},
		secretsIAMSummaryKey(secretsIAMPostureGapKind, "gap_type"):   {{"missing_binding", 2}, {"unknown", 1}},
	}
	return db
}

// secretsIAMGraphFake is a graphread.SessionFactory that answers the
// five grant-posture statements (shaped by their grouping key or flag)
// and records every statement and parameter bag it was handed.
type secretsIAMGraphFake struct {
	mu    sync.Mutex
	empty bool
	// stall holds every statement until its context ends, then
	// returns the context error: a graph that never answers.
	stall  bool
	runErr error
	stmts  []string
	params []map[string]any
}

func (f *secretsIAMGraphFake) NewReadSession(context.Context) graphread.Session {
	return &secretsIAMGraphSession{f: f}
}

func (f *secretsIAMGraphFake) Close(context.Context) error { return nil }

// recorded returns a copy of the statements run so far.
func (f *secretsIAMGraphFake) recorded() ([]string, []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stmts...), append([]map[string]any(nil), f.params...)
}

type secretsIAMGraphSession struct{ f *secretsIAMGraphFake }

func (s *secretsIAMGraphSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	s.f.stmts = append(s.f.stmts, cypher)
	s.f.params = append(s.f.params, params)
	stall := s.f.stall
	s.f.mu.Unlock()
	if stall {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	if s.f.runErr != nil {
		return nil, s.f.runErr
	}
	if s.f.empty {
		return nil, nil
	}
	return secretsIAMGraphShape(cypher), nil
}

func (s *secretsIAMGraphSession) Close(context.Context) error { return nil }

// secretsIAMGraphShape answers one statement with driver-typed values
// (Neo4j integers arrive as int64).
func secretsIAMGraphShape(cypher string) []map[string]any {
	bucket := func(name string, n int64) map[string]any {
		return map[string]any{"bucket": name, "bucket_count": n}
	}
	switch {
	case strings.Contains(cypher, "rel.grant_outcome"):
		return []map[string]any{bucket("allowed", 3), bucket("denied", 1)}
	case strings.Contains(cypher, "rel.resolution_mode"):
		return []map[string]any{bucket("exact", 2), bucket("unknown", 2)}
	case strings.Contains(cypher, "rel.is_public"):
		return []map[string]any{{"total": int64(1)}}
	case strings.Contains(cypher, "rel.is_cross_account"):
		return []map[string]any{{"total": int64(2)}}
	case strings.Contains(cypher, "rel.is_service_principal"):
		return []map[string]any{{"total": int64(3)}}
	default:
		return nil
	}
}

// secretsIAMGraphRunner is the real QueryRunner over fake, derived by
// graphread.QueryRunner.ForFindingsLane, the same derivation
// cmd/eshu-api's findingsOpenGraph uses (findings span name and core's
// caller-deadline policy).
func secretsIAMGraphRunner(t testing.TB, fake *secretsIAMGraphFake) *graphread.QueryRunner {
	t.Helper()
	q, err := graphread.NewQueryRunner(fake, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return q.ForFindingsLane()
}

// secretsIAMGraphMux builds the pinned library mux over db and graph
// with the boot's deployment values.
func secretsIAMGraphMux(t testing.TB, db *sql.DB, graph coreserve.GraphQuery) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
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

// secretsIAMSummaryMux is the library over the scripted database and
// the graph fake.
func secretsIAMSummaryMux(t testing.TB, db *secretsIAMFakeDB, graph *secretsIAMGraphFake) http.Handler {
	t.Helper()
	return secretsIAMGraphMux(t, secretsIAMSQLDB(t, db), secretsIAMGraphRunner(t, graph))
}

// secretsIAMSummaryServer builds a dest server with the secrets/IAM
// flag ON over library with explicit readiness for each store, a live
// stub core, and a counting transport.
func secretsIAMSummaryServer(t testing.TB, library http.Handler, dbReady, graphReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	srv, handler, core, counter := secretsIAMServer(t, library, dbReady)
	srv.WithFindingsGraphReady(graphReady)
	return srv, handler, core, counter
}
