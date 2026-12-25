// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

const (
	ecoDepGraphTestPath   = "/api/v0/ecosystem/dependency-graph"
	ecoDepGraphTestPathV1 = "/api/v1/ecosystem/dependency-graph"

	ecoRepoAppID      = "repository:r_app00001"
	ecoRepoPlatformID = "repository:r_plat0001"
	ecoRepoXRDID      = "repository:r_xrd00001"
	ecoRepoIsolatedID = "repository:r_iso00001"
	ecoRepoSecretID   = "repository:r_sec00001"
)

// v0920EcosystemDependencyGraphReadSpecKeys claims the dependency-graph GET
// path for TestD5Wiring_NoUndocumentedGETs.
var v0920EcosystemDependencyGraphReadSpecKeys = []string{
	"/api/v0/ecosystem/dependency-graph",
}

type ecoDepGraphRepoFixture struct {
	id        string
	name      string
	slug      string
	connected bool
	platform  bool
}

type ecoDepGraphFakeGraph struct {
	truncateRepos bool
	truncateEdges bool

	mu    sync.Mutex
	stmts []string
	calls atomic.Int64
}

func (g *ecoDepGraphFakeGraph) NewReadSession(context.Context) graphread.Session {
	return ecoDepGraphFakeSession{g: g}
}

func (g *ecoDepGraphFakeGraph) Close(context.Context) error { return nil }

func (g *ecoDepGraphFakeGraph) statements() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.stmts...)
}

type ecoDepGraphFakeSession struct{ g *ecoDepGraphFakeGraph }

func (ecoDepGraphFakeSession) Close(context.Context) error { return nil }

func ecoDepAllowedRepo(params map[string]any, id string) bool {
	raw, ok := params["allowed_repository_ids"]
	if !ok {
		return true
	}
	allowed, _ := raw.([]string)
	return slices.Contains(allowed, id)
}

func ecoDepRequestedRepo(params map[string]any, id string) bool {
	raw, ok := params["repo_ids"]
	if !ok {
		return true
	}
	ids, _ := raw.([]string)
	return slices.Contains(ids, id)
}

func (s ecoDepGraphFakeSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.g.calls.Add(1)
	s.g.mu.Lock()
	s.g.stmts = append(s.g.stmts, cypher)
	s.g.mu.Unlock()

	fixtures := []ecoDepGraphRepoFixture{
		{id: ecoRepoXRDID, name: "crossplane-xrd-rds", slug: "acme/crossplane-xrd-rds", connected: true, platform: true},
		{id: ecoRepoIsolatedID, name: "docs-handbook", slug: "acme/docs-handbook", connected: false, platform: false},
		{id: ecoRepoPlatformID, name: "iac-eks-addons", slug: "acme/iac-eks-addons", connected: true, platform: true},
		{id: ecoRepoAppID, name: "payments-api", slug: "acme/payments-api", connected: true, platform: false},
		{id: ecoRepoSecretID, name: "secret-billing", slug: "acme/secret-billing", connected: true, platform: false},
	}

	filterRepos := func(cypher string) []ecoDepGraphRepoFixture {
		isPlatform := strings.Contains(cypher, "CrossplaneXRD") && strings.Contains(cypher, "TerraformResource")
		isConnected := strings.Contains(cypher, "SATISFIED_BY") && !isPlatform
		orgPrefix, _ := params["org_prefix"].(string)
		var out []ecoDepGraphRepoFixture
		for _, repo := range fixtures {
			if !ecoDepAllowedRepo(params, repo.id) {
				continue
			}
			if orgPrefix != "" && !strings.HasPrefix(strings.ToLower(repo.slug), orgPrefix) {
				continue
			}
			if isPlatform && !repo.platform {
				continue
			}
			if isConnected && !repo.connected {
				continue
			}
			out = append(out, repo)
		}
		return out
	}

	switch {
	case strings.Contains(cypher, "RETURN count(r) AS total_count"):
		if s.g.truncateRepos {
			return []map[string]any{{"total_count": int64(250)}}, nil
		}
		return []map[string]any{{"total_count": int64(len(filterRepos(cypher)))}}, nil

	case strings.Contains(cypher, "RETURN r.id AS id"):
		if s.g.truncateRepos {
			limit, _ := params["limit"].(int)
			if limit <= 0 {
				limit = 201
			}
			rows := make([]map[string]any, 0, limit)
			for i := 0; i < limit; i++ {
				id := "repository:r_bulk_" + ecoDepPadInt(i)
				if !ecoDepAllowedRepo(params, id) {
					continue
				}
				rows = append(rows, map[string]any{
					"id":        id,
					"name":      "svc-" + ecoDepPadInt(i),
					"repo_slug": "acme/svc-" + ecoDepPadInt(i),
				})
			}
			return rows, nil
		}
		cursorName, hasCursor := params["cursor_name"].(string)
		cursorID, _ := params["cursor_id"].(string)
		limit, _ := params["limit"].(int)
		var rows []map[string]any
		for _, repo := range filterRepos(cypher) {
			if hasCursor && (repo.name < cursorName || (repo.name == cursorName && repo.id <= cursorID)) {
				continue
			}
			rows = append(rows, map[string]any{
				"id":        repo.id,
				"name":      repo.name,
				"repo_slug": repo.slug,
			})
			if limit > 0 && len(rows) >= limit {
				break
			}
		}
		return rows, nil

	case strings.Contains(cypher, "-[rel:SATISFIED_BY]->"):
		var rows []map[string]any
		if ecoDepRequestedRepo(params, ecoRepoAppID) &&
			ecoDepAllowedRepo(params, ecoRepoAppID) &&
			ecoDepAllowedRepo(params, ecoRepoXRDID) {
			rows = append(rows, map[string]any{
				"source_id":   ecoRepoAppID,
				"source_name": "payments-api",
				"source_slug": "acme/payments-api",
				"target_id":   ecoRepoXRDID,
				"target_name": "crossplane-xrd-rds",
				"target_slug": "acme/crossplane-xrd-rds",
				"verb":        "SATISFIED_BY",
				"source_tool": "",
			})
		}
		return rows, nil

	case strings.Contains(cypher, "type(rel) AS verb"):
		if s.g.truncateEdges {
			limit, _ := params["limit"].(int)
			if limit <= 0 {
				limit = 10001
			}
			rows := make([]map[string]any, 0, limit)
			for i := 0; i < limit; i++ {
				rows = append(rows, map[string]any{
					"source_id":   ecoRepoAppID,
					"source_name": "payments-api",
					"source_slug": "acme/payments-api",
					"target_id":   "repository:r_edge_" + ecoDepPadInt(i),
					"target_name": "dep-" + ecoDepPadInt(i),
					"target_slug": "acme/dep-" + ecoDepPadInt(i),
					"verb":        "DEPENDS_ON",
					"source_tool": "gomod",
				})
			}
			return rows, nil
		}
		candidates := []map[string]any{
			{
				"source_id":   ecoRepoAppID,
				"source_name": "payments-api",
				"source_slug": "acme/payments-api",
				"target_id":   ecoRepoPlatformID,
				"target_name": "iac-eks-addons",
				"target_slug": "acme/iac-eks-addons",
				"verb":        "DEPLOYS_FROM",
				"source_tool": "argocd",
			},
			{
				"source_id":   ecoRepoAppID,
				"source_name": "payments-api",
				"source_slug": "acme/payments-api",
				"target_id":   ecoRepoSecretID,
				"target_name": "secret-billing",
				"target_slug": "acme/secret-billing",
				"verb":        "DEPENDS_ON",
				"source_tool": "gomod",
			},
			{
				"source_id":   ecoRepoPlatformID,
				"source_name": "iac-eks-addons",
				"source_slug": "acme/iac-eks-addons",
				"target_id":   ecoRepoXRDID,
				"target_name": "crossplane-xrd-rds",
				"target_slug": "acme/crossplane-xrd-rds",
				"verb":        "USES_MODULE",
				"source_tool": "terraform",
			},
		}
		var rows []map[string]any
		for _, row := range candidates {
			src, _ := row["source_id"].(string)
			tgt, _ := row["target_id"].(string)
			if !ecoDepRequestedRepo(params, src) {
				continue
			}
			if !ecoDepAllowedRepo(params, src) || !ecoDepAllowedRepo(params, tgt) {
				continue
			}
			rows = append(rows, row)
		}
		return rows, nil

	default:
		return nil, nil
	}
}

func ecoDepPadInt(n int) string {
	const digits = "0123456789"
	buf := [5]byte{'0', '0', '0', '0', '0'}
	for i := len(buf) - 1; i >= 0 && n > 0; i-- {
		buf[i] = digits[n%10]
		n /= 10
	}
	return string(buf[:])
}

// ecoDepSummaryFakeDB serves repository_content_coverage_summaries batch reads
// through database/sql so localquery.NewCoreServeMux wires ContentReader ->
// EcosystemSummariesFromContent end-to-end.
type ecoDepSummaryFakeDB struct {
	queries atomic.Int64
}

func (f *ecoDepSummaryFakeDB) Connect(context.Context) (driver.Conn, error) {
	return ecoDepSummaryFakeConn{f: f}, nil
}

func (f *ecoDepSummaryFakeDB) Driver() driver.Driver { return ecoDepSummaryFakeDriver{f: f} }

type ecoDepSummaryFakeDriver struct{ f *ecoDepSummaryFakeDB }

func (d ecoDepSummaryFakeDriver) Open(string) (driver.Conn, error) {
	return ecoDepSummaryFakeConn(d), nil
}

type ecoDepSummaryFakeConn struct{ f *ecoDepSummaryFakeDB }

func (ecoDepSummaryFakeConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (ecoDepSummaryFakeConn) Close() error                        { return nil }
func (ecoDepSummaryFakeConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }

func (c ecoDepSummaryFakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.f.queries.Add(1)
	if !strings.Contains(query, "FROM repository_content_coverage_summaries") {
		return &ecoDepStaticRows{cols: []string{"repo_id", "language", "file_count", "indexed_at"}}, nil
	}
	requested := ecoDepParseStringArrayArg(args)
	ts := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	catalog := map[string][]driver.Value{
		ecoRepoAppID: {
			ecoRepoAppID, int64(42), int64(310), ts, ts,
			[]byte(`[{"language":"go","file_count":30},{"language":"yaml","file_count":12}]`),
			[]byte(`[{"entity_type":"Function","count":200},{"entity_type":"Struct","count":50}]`),
		},
		ecoRepoPlatformID: {
			ecoRepoPlatformID, int64(18), int64(95), ts, ts,
			[]byte(`[{"language":"hcl","file_count":10},{"language":"yaml","file_count":8}]`),
			[]byte(`[{"entity_type":"ArgoCDApplication","count":40},{"entity_type":"TerraformResource","count":35}]`),
		},
		ecoRepoXRDID: {
			ecoRepoXRDID, int64(9), int64(24), ts, ts,
			[]byte(`[{"language":"yaml","file_count":9}]`),
			[]byte(`[{"entity_type":"CrossplaneXRD","count":12}]`),
		},
		ecoRepoIsolatedID: {
			ecoRepoIsolatedID, int64(5), int64(5), ts, ts,
			[]byte(`[{"language":"markdown","file_count":5}]`),
			[]byte(`[{"entity_type":"Document","count":5}]`),
		},
		ecoRepoSecretID: {
			ecoRepoSecretID, int64(11), int64(60), ts, ts,
			[]byte(`[{"language":"go","file_count":11}]`),
			[]byte(`[{"entity_type":"Function","count":60}]`),
		},
	}
	var rows [][]driver.Value
	for _, id := range requested {
		if row, ok := catalog[id]; ok {
			rows = append(rows, row)
		}
	}
	return &ecoDepStaticRows{
		cols: []string{"repo_id", "file_count", "entity_count", "file_indexed_at", "entity_indexed_at", "languages", "entity_types"},
		rows: rows,
	}, nil
}

func ecoDepParseStringArrayArg(args []driver.NamedValue) []string {
	if len(args) == 0 {
		return nil
	}
	switch v := args[0].Value.(type) {
	case string:
		trimmed := strings.Trim(v, "{}")
		if trimmed == "" {
			return nil
		}
		parts := strings.Split(trimmed, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			out = append(out, strings.Trim(strings.TrimSpace(p), `"`))
		}
		return out
	case []byte:
		trimmed := strings.Trim(string(v), "{}")
		if trimmed == "" {
			return nil
		}
		parts := strings.Split(trimmed, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			out = append(out, strings.Trim(strings.TrimSpace(p), `"`))
		}
		return out
	default:
		return nil
	}
}

type ecoDepStaticRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *ecoDepStaticRows) Columns() []string { return r.cols }
func (r *ecoDepStaticRows) Close() error      { return nil }
func (r *ecoDepStaticRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func newV0920EcoDepGraphCoreMux(
	t *testing.T,
	fakeGraph *ecoDepGraphFakeGraph,
	fakeDB *ecoDepSummaryFakeDB,
	scoped localquery.ScopedTokenResolver,
) (http.Handler, localquery.CoreServeDeps) {
	t.Helper()
	var graph localquery.GraphQuery
	if fakeGraph != nil {
		q, err := graphread.NewQueryRunner(fakeGraph, graphread.Config{
			URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
			Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
		})
		if err != nil {
			t.Fatalf("NewQueryRunner: %v", err)
		}
		graph = q.ForEcosystemLane()
	}
	var db *sql.DB
	if fakeDB != nil {
		db = sql.OpenDB(fakeDB)
		t.Cleanup(func() { _ = db.Close() })
	}
	deps := localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       scoped,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   localquery.QueryProfile("production"),
		GraphBackend:              localquery.GraphBackendNeo4j,
		GraphDriven:               false,
	}
	mux, err := localquery.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux, deps
}
