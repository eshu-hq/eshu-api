// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Catalog local compute Postgres test fake and mux builders (epic #69,
// issue #198): hermetic Postgres stand-in backing ListWorkloadIdentities
// and ListServiceCatalogCorrelations, plus the populated/empty worlds
// and coreserve mux/server helpers. The companion graph fake lives in
// api/repositories_catalog_graph_fake_test.go.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const catalogPGDriverName = "catalogpgfake198"

func init() {
	sql.Register(catalogPGDriverName, catalogPGDriver{})
}

type catalogIdentityRow struct {
	workloadName string
	repoID       string
	repoName     string
}

type catalogCorrelationRow struct {
	factID       string
	repositoryID string
	tier         string
	entityType   string
	ownerRef     string
}

type catalogPGSeed struct {
	identities   []catalogIdentityRow
	correlations []catalogCorrelationRow
	fail         map[string]error
	mu           sync.Mutex
	stmts        []string
}

var catalogPGRegistry = struct {
	sync.Mutex
	next   uint64
	byName map[string]*catalogPGSeed
}{byName: make(map[string]*catalogPGSeed)}

func catalogFakeDB(t *testing.T, seed *catalogPGSeed) *sql.DB {
	t.Helper()
	n := atomic.AddUint64(&catalogPGRegistry.next, 1)
	name := fmt.Sprintf("catalog-pg-seed-%d", n)
	catalogPGRegistry.Lock()
	catalogPGRegistry.byName[name] = seed
	catalogPGRegistry.Unlock()
	t.Cleanup(func() {
		catalogPGRegistry.Lock()
		delete(catalogPGRegistry.byName, name)
		catalogPGRegistry.Unlock()
	})
	db, err := sql.Open(catalogPGDriverName, name)
	if err != nil {
		t.Fatalf("open catalog fake PG: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type catalogPGDriver struct{}

func (catalogPGDriver) Open(name string) (driver.Conn, error) {
	catalogPGRegistry.Lock()
	seed := catalogPGRegistry.byName[name]
	catalogPGRegistry.Unlock()
	if seed == nil {
		return nil, fmt.Errorf("catalog pg fake: unknown seed %q", name)
	}
	return &catalogPGConn{seed: seed}, nil
}

type catalogPGConn struct {
	seed *catalogPGSeed
}

func (c *catalogPGConn) Prepare(query string) (driver.Stmt, error) {
	return &catalogPGStmt{conn: c, query: query}, nil
}

func (c *catalogPGConn) Close() error              { return nil }
func (c *catalogPGConn) Begin() (driver.Tx, error) { return catalogPGTx{}, nil }

func (c *catalogPGConn) CheckNamedValue(nv *driver.NamedValue) error {
	if valuer, ok := nv.Value.(driver.Valuer); ok {
		resolved, err := valuer.Value()
		if err != nil {
			return fmt.Errorf("catalog pg fake: arg value: %w", err)
		}
		nv.Value = resolved
	}
	switch v := nv.Value.(type) {
	case nil, string, bool, []byte, time.Time, int64, float64:
		return nil
	case int:
		nv.Value = int64(v)
		return nil
	case int32:
		nv.Value = int64(v)
		return nil
	case []string:
		nv.Value = repositoriesFakeStringList(v)
		return nil
	default:
		return fmt.Errorf("catalog pg fake: unsupported arg type %T", nv.Value)
	}
}

func (c *catalogPGConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.seed.mu.Lock()
	c.seed.stmts = append(c.seed.stmts, query)
	c.seed.mu.Unlock()
	cols, vals, err := c.seed.query(query, args)
	if err != nil {
		return nil, err
	}
	return &repositoriesFakeRows{cols: cols, vals: vals}, nil
}

type catalogPGStmt struct {
	conn  *catalogPGConn
	query string
}

func (s *catalogPGStmt) Close() error  { return nil }
func (s *catalogPGStmt) NumInput() int { return -1 }
func (s *catalogPGStmt) Exec(_ []driver.Value) (driver.Result, error) {
	return nil, fmt.Errorf("catalog pg fake: writes are not supported")
}

func (s *catalogPGStmt) Query(args []driver.Value) (driver.Rows, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.conn.QueryContext(context.Background(), s.query, named)
}

type catalogPGTx struct{}

func (catalogPGTx) Commit() error   { return nil }
func (catalogPGTx) Rollback() error { return nil }

func (s *catalogPGSeed) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.stmts)
}

func (s *catalogPGSeed) query(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
	for frag, err := range s.fail {
		if err != nil && strings.Contains(query, frag) {
			return nil, nil, err
		}
	}
	switch {
	case strings.Contains(query, "reducer_workload_identity"):
		limit := 0
		if len(args) > 0 {
			if n, ok := args[0].Value.(int64); ok {
				limit = int(n)
			}
		}
		sorted := slices.Clone(s.identities)
		sort.Slice(sorted, func(i, j int) bool {
			if sorted[i].workloadName != sorted[j].workloadName {
				return sorted[i].workloadName < sorted[j].workloadName
			}
			return sorted[i].repoName < sorted[j].repoName
		})
		if limit > 0 && len(sorted) > limit {
			sorted = sorted[:limit]
		}
		vals := make([][]driver.Value, 0, len(sorted))
		for _, row := range sorted {
			vals = append(vals, []driver.Value{row.workloadName, row.repoID, row.repoName})
		}
		return []string{"workload_name", "repo_id", "repo_name"}, vals, nil
	case strings.Contains(query, "candidate_repository_ids"):
		allowed := catalogAllowedReposArg(args)
		limit := 0
		if len(args) >= 12 {
			if n, ok := args[11].Value.(int64); ok {
				limit = int(n)
			}
		}
		sorted := slices.Clone(s.correlations)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].factID < sorted[j].factID })
		var vals [][]driver.Value
		for _, row := range sorted {
			if len(allowed) > 0 && !allowed[row.repositoryID] {
				continue
			}
			payload, err := json.Marshal(map[string]any{
				"repository_id": row.repositoryID,
				"tier":          row.tier,
				"entity_type":   row.entityType,
				"owner_ref":     row.ownerRef,
			})
			if err != nil {
				return nil, nil, err
			}
			vals = append(vals, []driver.Value{row.factID, payload})
			if limit > 0 && len(vals) >= limit {
				break
			}
		}
		return []string{"fact_id", "payload"}, vals, nil
	default:
		return nil, nil, fmt.Errorf("catalog pg fake: no canned response for query %.120q", query)
	}
}

func catalogAllowedReposArg(args []driver.NamedValue) map[string]bool {
	if len(args) < 13 {
		return nil
	}
	out := map[string]bool{}
	switch v := args[12].Value.(type) {
	case repositoriesFakeStringList:
		for _, item := range v {
			out[item] = true
		}
	case string:
		trimmed := strings.TrimSpace(v)
		trimmed = strings.TrimPrefix(trimmed, "{")
		trimmed = strings.TrimSuffix(trimmed, "}")
		if trimmed == "" {
			return nil
		}
		for _, part := range strings.Split(trimmed, ",") {
			item := strings.Trim(strings.TrimSpace(part), `"`)
			if item != "" {
				out[item] = true
			}
		}
	}
	return out
}

func catalogPopulatedWorld() (*catalogPGSeed, *catalogFakeGraph) {
	mkRepo := func(id, name, slug string) map[string]any {
		return map[string]any{
			"id": id, "name": name, "path": "/srv/" + slug, "local_path": "/srv/" + slug,
			"remote_url": "https://example.com/" + slug, "repo_slug": slug, "has_remote": true,
		}
	}
	graph := &catalogFakeGraph{
		repos: []map[string]any{
			mkRepo("repo-api", "API Gateway", "acme/api-gw"),
			mkRepo("repo-billing", "Billing Svc", "acme/billing"),
			mkRepo("repo-shared", "Shared Lib", "acme/shared"),
		},
		edges:             [][2]string{{"repo-api", "repo-shared"}},
		edgeCountOverride: -1,
		workloads: []catalogWorkloadSeed{
			{
				id: "workload:repo-api:api-gw", name: "api-gw", kind: "service",
				repoID: "repo-api", repoName: "API Gateway",
				instanceCount: 2, instanceEnvs: []any{"prod", "staging"},
				evidenceEnvs: []string{"eu-west"},
				siblings:     [][2]string{{"workload:repo-billing:api-gw", "repo-billing"}},
			},
			{
				id: "workload:repo-billing:worker", name: "worker", kind: "worker",
				repoID: "repo-billing", repoName: "Billing Svc",
				instanceCount: 1, instanceEnvs: []any{"prod"},
			},
		},
	}
	pg := &catalogPGSeed{
		identities: []catalogIdentityRow{
			// Duplicate of graph workload: dedupes by (repo_id, name).
			{workloadName: "workload:api-gw", repoID: "repo-api", repoName: "API Gateway"},
			// Identity-only workload: merges with materialization_status=identity_only.
			{workloadName: "workload:ledger", repoID: "repo-billing", repoName: "Billing Svc"},
		},
		correlations: []catalogCorrelationRow{
			{factID: "fact-corr-1", repositoryID: "repo-api", tier: "tier-1", entityType: "service", ownerRef: "team-platform"},
			{factID: "fact-corr-2", repositoryID: "repo-billing", tier: "tier-2", entityType: "service", ownerRef: "team-payments"},
		},
	}
	return pg, graph
}

func catalogEmptyWorld() (*catalogPGSeed, *catalogFakeGraph) {
	return &catalogPGSeed{}, &catalogFakeGraph{edgeCountOverride: -1}
}

func catalogMuxOver(t *testing.T, db *sql.DB, fake *catalogFakeGraph) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     repositoriesTestQueryRunner(t, fake),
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

func catalogServer(t *testing.T, library http.Handler, graphReady, dbReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithCatalogCompute(true).WithRepositoriesLibrary(library).
		WithRepositoriesGraphReady(graphReady).WithRepositoriesDBReady(dbReady)
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

var _ io.Closer = (*catalogPGConn)(nil)
