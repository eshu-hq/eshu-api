// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Shared live helpers for the PR5 dual-store status proofs
// (#287 hosted-readiness, #288 index): the Neo4j seed/cleanup
// through a raw test driver, the recording graph the reference
// mux's statement census rides, the graph gates merged into the
// status live environment, and the graph-down boot legs. The
// per-leaf proofs live in status_hosted_readiness_live_test.go
// and status_index_live_test.go; each owns its DSN and URI reads
// (the lane census requires both names inside a Test function,
// which each leaf file provides) and drives these legs through
// the real boot.

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// statusGraphGates is the graph half of a PR5 live boot env: the
// backend value plus the lane's own ESHU_API_GRAPH_READ_* set.
func statusGraphGates(uri, user, pass string) map[string]string {
	return map[string]string{
		graphBackendEnvVar:    graphread.RequiredBackend,
		graphread.EnvURI:      uri,
		graphread.EnvUsername: user,
		graphread.EnvPassword: pass,
		graphread.EnvDatabase: "neo4j",
		graphread.EnvMaxConns: "",
	}
}

// statusNeoCredentials reads the fixture graph credentials. The
// URI itself stays in each leaf's Test function (the lane
// census), so only user/password resolve here.
func statusNeoCredentials() (string, string) {
	user := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_USERNAME"))
	if user == "" {
		user = "neo4j"
	}
	return user, os.Getenv("ESHU_TEST_NEO4J_PASSWORD")
}

// statusGraphSeed is the seeded graph state both PR5 proofs
// share: three repositories (two canonical, one stub), a
// name-only Workload leftover, and its generation-stamped
// scoped twin defined by the first repository.
type statusGraphSeed struct {
	repoID      string
	name        string
	candidateID string
	twinID      string
	params      map[string]any
	cleanup     func()
}

// seedStatusGraphLive plants the shared graph seed through a raw
// write driver (test-only: production code never opens one) and
// registers its deletion with the test.
func seedStatusGraphLive(t *testing.T, uri, user, pass string) (*statusGraphSeed, neo4j.DriverWithContext, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	raw, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(ctx) })

	suffix := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UTC().UnixNano())
	seed := &statusGraphSeed{
		repoID: "stgraph-repo-" + suffix,
		name:   "stgraph-api-" + suffix,
	}
	seed.candidateID = "workload:" + seed.name
	seed.twinID = "workload:" + seed.repoID + ":" + seed.name
	seed.params = map[string]any{"repo": seed.repoID, "name": seed.name, "cand": seed.candidateID, "twin": seed.twinID}
	statusGraphExec(ctx, t, raw, `
CREATE (r:Repository {id: $repo, evidence_source: 'projector/canonical'})
CREATE (s:Repository {id: $repo + '-stub', evidence_source: 'stub'})
CREATE (c:Repository {id: $repo + '-canon2', evidence_source: 'projector/canonical'})
CREATE (w:Workload {id: $cand, name: $name, repo_id: $repo})
CREATE (tw:Workload {id: $twin, name: $name, repo_id: $repo, generation_id: 'gen-1'})
CREATE (r)-[:DEFINES]->(tw)
CREATE (r)-[:DEFINES]->(w)`, seed.params)
	seed.cleanup = func() {
		statusGraphExec(ctx, t, raw, `
MATCH (n) WHERE n.id IN [$repo, $repo + '-stub', $repo + '-canon2', $cand, $twin] DETACH DELETE n`, seed.params)
	}
	t.Cleanup(seed.cleanup)
	return seed, raw, ctx
}

// statusGraphExec runs one write statement through the raw test
// driver.
func statusGraphExec(ctx context.Context, t *testing.T, driver neo4j.DriverWithContext, cypher string, params map[string]any) {
	t.Helper()
	session := driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: "neo4j"})
	defer func() { _ = session.Close(ctx) }()
	result, err := session.Run(ctx, cypher, params)
	if err != nil {
		t.Fatalf("graph exec %q: %v", cypher, err)
	}
	if _, err := result.Collect(ctx); err != nil {
		t.Fatalf("graph collect %q: %v", cypher, err)
	}
}

// statusGraphCount reads the deployment-wide repository count
// through the raw driver, the oracle the payloads must match.
func statusGraphCount(ctx context.Context, t *testing.T, driver neo4j.DriverWithContext) int64 {
	t.Helper()
	session := driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: "neo4j"})
	defer func() { _ = session.Close(ctx) }()
	result, err := session.Run(ctx, "MATCH (r:Repository) RETURN count(r)", nil)
	if err != nil {
		t.Fatalf("graph count: %v", err)
	}
	records, err := result.Collect(ctx)
	if err != nil || len(records) == 0 {
		t.Fatalf("graph count collect: (%v, %v)", records, err)
	}
	n, _ := records[0].Values[0].(int64)
	return n
}

// statusGraphByState reads the indexed/stub split through the raw
// driver with the handler's own grouping rule, the by-state oracle.
func statusGraphByState(ctx context.Context, t *testing.T, driver neo4j.DriverWithContext) (int64, int64) {
	t.Helper()
	session := driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: "neo4j"})
	defer func() { _ = session.Close(ctx) }()
	result, err := session.Run(ctx, "MATCH (r:Repository)\nRETURN r.evidence_source AS src, count(*) AS count", nil)
	if err != nil {
		t.Fatalf("graph by-state: %v", err)
	}
	records, err := result.Collect(ctx)
	if err != nil {
		t.Fatalf("graph by-state collect: %v", err)
	}
	var indexed, stub int64
	for _, rec := range records {
		n, _ := rec.Values[1].(int64)
		if rec.Values[0] == "projector/canonical" {
			indexed += n
		} else {
			stub += n
		}
	}
	return indexed, stub
}

// statusRecordingGraph wraps a GraphQuery and records every call,
// so the reference mux's emitted statements can be censused
// against the seven allowlisted texts.
type statusRecordingGraph struct {
	inner localquery.GraphQuery
	mu    sync.Mutex
	calls []statusRecordedGraphCall
}

type statusRecordedGraphCall struct {
	single bool
	cypher string
	params map[string]any
}

func (g *statusRecordingGraph) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.record(false, cypher, params)
	return g.inner.Run(ctx, cypher, params)
}

func (g *statusRecordingGraph) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	g.record(true, cypher, params)
	return g.inner.RunSingle(ctx, cypher, params)
}

func (g *statusRecordingGraph) record(single bool, cypher string, params map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, statusRecordedGraphCall{single: single, cypher: cypher, params: params})
}

func (g *statusRecordingGraph) snapshot() []statusRecordedGraphCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.calls)
}

// statusLiveStatusRunner opens a real status adapter over the
// fixture graph for the reference mux.
func statusLiveStatusRunner(t *testing.T, uri, user, pass string) *graphread.StatusRunner {
	t.Helper()
	cfg, enabled, err := graphread.LoadConfig(func(key string) string {
		return map[string]string{
			graphread.EnvURI: uri, graphread.EnvUsername: user,
			graphread.EnvPassword: pass, graphread.EnvDatabase: "neo4j",
		}[key]
	}, graphread.RequiredBackend)
	if err != nil || !enabled {
		t.Fatalf("graph LoadConfig: (%v, %v)", enabled, err)
	}
	runner, err := graphread.OpenStatus(cfg)
	if err != nil {
		t.Fatalf("OpenStatus: %v", err)
	}
	t.Cleanup(func() { _ = runner.Close(context.Background()) })
	return runner
}

// statusGraphReferenceMux builds the owner-backed reference mux
// the way the PR5 boot builds the dest mux: same filtered getenv
// shape as supplyReferenceMux (gates map), shared key,
// governance from env, and the given graph attached with the
// neo4j backend. A nil graph is the graph-less oracle the
// neutrality leg compares against. Gates must carry the same
// summary-gate state the dest boot under test runs, or the
// stored-summary sources disagree by construction.
func statusGraphReferenceMux(t *testing.T, db *sql.DB, graph localquery.GraphQuery, gates map[string]string) http.Handler {
	t.Helper()
	getenv := bootEnv(gates)
	deps := localquery.CoreServeDeps{
		DB:                        db,
		Getenv:                    getenv,
		APIKey:                    "key",
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, true),
		Logger:                    discardLog(),
	}
	if graph != nil {
		deps.Graph = graph
		deps.GraphBackend = localquery.GraphBackend(graphread.RequiredBackend)
	}
	mux, err := localquery.NewCoreServeMux(deps)
	if err != nil || mux == nil {
		t.Fatalf("build graph reference mux = (%v, %v), want a mux", mux, err)
	}
	return mux
}

// requireStatusRecordedCensus asserts every statement the
// reference mux emitted under the shared key is byte-identical
// to one of the seven allowlisted texts, with matching method
// side — the executed half of the scoped-unreachability proof:
// no dynamically built scoped count, no grant parameters, ever.
func requireStatusRecordedCensus(t *testing.T, graph *statusRecordingGraph) {
	t.Helper()
	calls := graph.snapshot()
	if len(calls) == 0 {
		t.Fatal("reference mux emitted no graph statements; the census leg is vacuous")
	}
	for _, call := range calls {
		wantSingle, ok := statusReviewedLiveStatements[call.cypher]
		if !ok {
			t.Errorf("recorded statement %q is outside the seven-statement census", call.cypher)
			continue
		}
		if call.single != wantSingle {
			t.Errorf("statement %q recorded single=%v, want %v", call.cypher, call.single, wantSingle)
		}
		for key := range call.params {
			if strings.HasPrefix(key, "allowed_") || strings.HasPrefix(key, "scope_grant_") {
				t.Errorf("statement %q bound scoped grant parameter %q under the shared key", call.cypher, key)
			}
		}
	}
}

// statusReviewedLiveStatements is the seven-statement census as
// the live recorder judges it (text -> RunSingle), re-pinned
// independently of internal/graphread's own pins.
var statusReviewedLiveStatements = map[string]bool{
	"MATCH (r:Repository) RETURN count(r) as count":           true,
	"MATCH (n) RETURN count(n) AS node_count":                 true,
	"MATCH ()-[r]->() RETURN count(r) AS relationship_count":  true,
	"MATCH (w:Workload)\nWHERE 'workload:' + w.name = w.id AND w.generation_id IS NULL AND w.id > $after\nRETURN w.id AS id, w.name AS name, w.repo_id AS repo_id\nORDER BY w.id\nLIMIT $limit": false,
	"MATCH (i:WorkloadInstance)-[r:INSTANCE_OF]->(w:Workload)\nWHERE w.id IN $ids\nRETURN DISTINCT w.id AS id":                                                                                  false,
	"MATCH (i:WorkloadInstance)\nWHERE i.workload_id IN $ids\nRETURN DISTINCT i.workload_id AS id":                                                                                              false,
	"MATCH (rp:Repository)-[d:DEFINES]->(t:Workload)\nWHERE t.id IN $twin_ids AND t.generation_id IS NOT NULL\nRETURN t.id AS id, rp.id AS repo_id":                                             false,
	"MATCH (w:Workload)-[r]-(o)\nWHERE w.id IN $ids\nRETURN w.id AS id, type(r) AS type, startNode(r) = w AS outgoing, o.id AS other_id, labels(o) AS other_labels":                             false,
	"MATCH (r:Repository)\nRETURN r.evidence_source AS src, count(*) AS count":                                                                                                                  false,
}

// requireStatusGraphDown boots over the live reader role with the
// given graph gates (a dead Bolt address or a refused
// credential): every graph target answers the dest local 503,
// never a degraded 200, while the static list and the graph-free
// pipeline leaf keep serving locally over the same store.
func requireStatusGraphDown(t *testing.T, db *retireLiveDB, reader liveRole, gates map[string]string, targets []string) {
	t.Helper()
	b, logs := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), gates))
	if !strings.Contains(logs.String(), `"store_ready":true`) || !strings.Contains(logs.String(), `"graph_ready":false`) {
		t.Fatalf("boot is not store-ready/graph-down; logs:\n%s", logs.String())
	}
	for _, target := range targets {
		rec := bootScannerIdentical(b.handler, "key", target, "")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "status compute is not configured") {
			t.Errorf("graph down %s = %d %q, want the dest local 503, never a degraded 200", target, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"repository_count":0`) || strings.Contains(rec.Body.String(), `"state":"not_ready"`) {
			t.Errorf("graph down %s body %q is the library's degraded shape", target, rec.Body.String())
		}
	}
	if rec := bootScannerIdentical(b.handler, "key", "/api/v0/status/pipeline", ""); rec.Code != http.StatusOK {
		t.Errorf("graph down pipeline = %d %q, want the graph-free local 200", rec.Code, rec.Body.String())
	}
	if rec := bootScannerIdentical(b.handler, "key", "/api/v0/status/ingesters", ""); rec.Code != http.StatusOK {
		t.Errorf("graph down list = %d %q, want the local 200", rec.Code, rec.Body.String())
	}
}

// seedStatusRetirementsLive plants the collectors seed plus
// tombstone rows — one pending, one complete with retired_at,
// one readmitted (excluded from every aggregate) — so the index
// payload's repository_retirements block is non-vacuous and the
// readmitted exclusion is visible.
func seedStatusRetirementsLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedStatusCollectorsLive(t, db)
	now := time.Now().UTC()
	insert := `INSERT INTO repository_retirements (retirement_id, repo_id, scope_id, state, phase, reason_code, reason_hash, actor_class, idempotency_key_hash, scope_id_hash, generation_ids_hash, requested_at, retired_at, readmitted_at)
VALUES ($1, $2, 'st-scope', $3, $4, 'operator_retired', 'h', 'operator', $1, 'sh', 'gh', $5, $6, $7)`
	db.exec(t, insert, "st-ret-pending", "st-repo-pending", "pending", "fenced", now.Add(-2*time.Hour), nil, nil)
	db.exec(t, insert, "st-ret-complete", "st-repo-complete", "complete", "done", now.Add(-3*time.Hour), now.Add(-time.Hour), nil)
	db.exec(t, insert, "st-ret-readmitted", "st-repo-back", "complete", "done", now.Add(-4*time.Hour), now.Add(-time.Hour), now)
}
