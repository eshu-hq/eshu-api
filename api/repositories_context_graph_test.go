// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql/driver"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Repositories L5 mixed dispatch proof (epic #69, repositories
// wave, census docs/decisions/repositories-census.md L5): the
// fakes answer every statement the flipped serve issues — the
// context coverage, read-model, entry-points, infrastructure,
// file-window, hydration, manifest, selector, and base legs
// on PG plus the identity, counts, relationship, evidence,
// API surface, runtime, and related-source legs on the graph
// — with real rows, pinned per statement delta on the serve
// itself. Any still-undispatched shape fails closed in both
// fakes and would 500 both parity legs (fatal legs) or add an
// unexpected partial reason (degrading legs) instead of
// passing empty.

// TestRepositoriesContextPGUnknownFailsClosed pins the
// fail-closed contract for the L5 arms (an unmatched query
// errors, never an empty success), alongside the exec-mode
// slot the manifest arms skip.
func TestRepositoriesContextPGUnknownFailsClosed(t *testing.T) {
	t.Parallel()
	seed := repositoriesContextSeed()
	if _, _, ok, _ := seed.queryContext(`SELECT 1 FROM content_files WHERE nonsense = 1`, nil); ok {
		t.Error("queryContext: unknown query reported handled, want fail-closed")
	}
	if _, _, err := seed.query(`SELECT 1 FROM nope`, nil); err == nil {
		t.Error("query: unknown query returned nil error, want fail-closed")
	}
	// The pgx exec-mode lead argument is consumed, never
	// bound: the manifest page sees the scope as $1 exactly
	// like the pin's SQL numbers it.
	scope, includeDev, fetch := contextManifestArgs([]driver.NamedValue{
		{Ordinal: 1, Value: int64(2)},
		{Ordinal: 2, Value: "repo-current"},
		{Ordinal: 3, Value: nil},
		{Ordinal: 4, Value: ""},
		{Ordinal: 5, Value: int64(51)},
		{Ordinal: 6, Value: false},
	})
	if scope != "repo-current" || includeDev || fetch != 51 {
		t.Errorf("manifest args = %q,%v,%d, want repo-current,false,51", scope, includeDev, fetch)
	}
}

// TestRepositoriesContextFakeGraphUnknownFailsClosed pins the
// shared graph fake's fail-closed contract on the context
// legs (the context routes reuse the L1 graph fake): an
// undispatched cypher errors in both Run and RunSingle.
func TestRepositoriesContextFakeGraphUnknownFailsClosed(t *testing.T) {
	t.Parallel()
	f := newRepositoriesFakeGraph(repositoriesSeedGraphRepos())
	ctx := context.Background()
	sess := &repositoriesFakeGraphSession{f: f}
	if _, err := sess.Run(ctx, `MATCH (n:Nope) RETURN n`, nil, time.Second); err == nil {
		t.Error("Run: unknown cypher returned nil error, want fail-closed")
	}
	if _, err := sess.RunSingle(ctx, `MATCH (n:Nope) RETURN n`, nil, time.Second); err == nil {
		t.Error("RunSingle: unknown cypher returned nil error, want fail-closed")
	}
}

// TestRepositoriesL5DispatchesEveryStatement serves one
// request per flipped shape through a caller-held seed and
// graph fake and pins that every PG and graph statement the
// serve issues dispatches to a canned shape with real rows:
// the context coverage, scope, counts, read-model, entry
// points, infrastructure, file-window, hydration, blank
// check, manifest, selector, and base legs plus the graph
// identity, counts, relationships, evidence, API surface,
// runtime, and related-source legs. Canonical selectors
// short-circuit in the pin (LooksCanonicalRepositoryID:
// "repo-*" resolves with zero store calls), so only the
// repository base row reaches the graph on canonical serves.
func TestRepositoriesL5DispatchesEveryStatement(t *testing.T) {
	t.Parallel()
	seed := repositoriesContextSeed()
	fake := repositoriesContextGraph(t, seed)
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	serve := func(target string) *httptest.ResponseRecorder {
		return serveRepositoriesIdentical(library, target, "")
	}
	for _, tc := range []struct {
		target string
		status int
		pg     []string
		graph  []string
		// wantPG/wantGraph pin the exact per-serve statement
		// deltas. A new store leg on any serve fails here,
		// not as a silent totals drift. Totals: 58 PG + 65
		// graph across the 4-serve corpus.
		wantPG    int
		wantGraph int
	}{
		{
			"/api/v0/repositories/repo-current/context",
			http.StatusOK,
			[]string{
				"coalesce(language, 'unknown') as language",
				"source_key = $1",
				"count(DISTINCT r.target_repo_id)",
				"WITH scoped_relationships",
				"entity_type = 'Function'",
				"entity_type = ANY($2::text[])",
				"LIMIT $2",
				"content, content_hash",
				"btrim(content",
				"config_kind' = 'dependency'",
				"delta_union_base_commit_sha",
				"COALESCE(scope.active_generation_id",
			},
			[]string{
				"RETURN r.id as id", "count(DISTINCT w) AS count",
				"INSTANCE_OF", "count(DISTINCT dep) AS count",
				"target.name AS target_name",
				"'outgoing' AS direction", "'incoming' AS direction",
				"consumer.name AS consumer_name", "EXPOSES_ENDPOINT",
				"endpoint.path AS path",
				"HAS_DEPLOYMENT_EVIDENCE", "EVIDENCES_REPOSITORY_RELATIONSHIP",
				"related.id AS repo_id",
				"DECLARES_RUNTIME", "count(d) AS declaration_total",
			},
			15, 16,
		},
		{
			// Catalog-hit: the same fan-out as canonical
			// plus the catalog match read.
			"/api/v0/repositories/payments/context",
			http.StatusOK,
			[]string{
				"local_path' = $1",
				"coalesce(language, 'unknown') as language",
				"WITH scoped_relationships",
				"entity_type = 'Function'",
				"LIMIT $2",
				"config_kind' = 'dependency'",
				"delta_union_base_commit_sha",
				"COALESCE(scope.active_generation_id",
			},
			[]string{
				"RETURN r.id as id", "count(DISTINCT w) AS count",
				"target.name AS target_name",
				"'outgoing' AS direction",
				"consumer.name AS consumer_name", "EXPOSES_ENDPOINT",
				"endpoint.path AS path",
				"HAS_DEPLOYMENT_EVIDENCE",
				"related.id AS repo_id",
				"DECLARES_RUNTIME",
			},
			16, 16,
		},
		{
			// Graph selector: the miss falls through to the
			// graph selector read, and the empty
			// content-entity world exposes the graph
			// infrastructure fallback (the entry-points leg
			// stays content-answered: Available on empty).
			"/api/v0/repositories/billing-svc/context",
			http.StatusOK,
			[]string{
				"local_path' = $1",
				"coalesce(language, 'unknown') as language",
				"WITH scoped_relationships",
				"entity_type = 'Function'",
				"entity_type = ANY($2::text[])",
				"LIMIT $2",
			},
			[]string{
				"$repo_selector",
				"RETURN r.id as id", "count(DISTINCT w) AS count",
				"INSTANCE_OF",
				"target.name AS target_name",
				"'incoming' AS direction",
				"consumer.name AS consumer_name", "EXPOSES_ENDPOINT",
				"HAS_DEPLOYMENT_EVIDENCE",
				"CONTAINS]->(infra)",
				"source_tool IS NOT NULL",
				"DECLARES_RUNTIME",
			},
			16, 17,
		},
		{
			// Empty world: no files beyond the window, no
			// entities, no manifest facts; the API detail
			// never issues (count 0) while the graph
			// infrastructure fallback does.
			"/api/v0/repositories/repo-notselected/context",
			http.StatusOK,
			[]string{
				"coalesce(language, 'unknown') as language",
				"WITH scoped_relationships",
				"entity_type = 'Function'",
				"LIMIT $2",
				"config_kind' = 'dependency'",
			},
			[]string{
				"RETURN r.id as id",
				"target.name AS target_name",
				"EXPOSES_ENDPOINT",
				"CONTAINS]->(infra)",
				"HAS_DEPLOYMENT_EVIDENCE",
				"related.id AS repo_id",
				"DECLARES_RUNTIME",
			},
			11, 16,
		},
	} {
		pgBefore, graphBefore := repositoriesParityStmtCounts(seed, fake)
		rec := serve(tc.target)
		if rec.Code != tc.status {
			t.Fatalf("%s = %d %q, want the handler %d", tc.target, rec.Code, rec.Body.String(), tc.status)
		}
		pgNew, graphNew := repositoriesParityNewStmts(t, seed, fake, pgBefore, graphBefore)
		if len(pgNew) != tc.wantPG || len(graphNew) != tc.wantGraph {
			t.Errorf("%s issued %d pg + %d graph statements, want %d + %d:\npg:\n%s\ngraph:\n%s",
				tc.target, len(pgNew), len(graphNew), tc.wantPG, tc.wantGraph,
				strings.Join(pgNew, "\n"), strings.Join(graphNew, "\n"))
		}
		joinedPG, joinedGraph := strings.Join(pgNew, "\n"), strings.Join(graphNew, "\n")
		for _, shape := range tc.pg {
			if !strings.Contains(joinedPG, shape) {
				t.Errorf("%s issued no %q PG statement on its own serve; pg since serve start:\n%s", tc.target, shape, joinedPG)
			}
		}
		for _, shape := range tc.graph {
			if !strings.Contains(joinedGraph, shape) {
				t.Errorf("%s issued no %q graph statement on its own serve; graph since serve start:\n%s", tc.target, shape, joinedGraph)
			}
		}
	}
	seed.mu.Lock()
	pgTotal := len(seed.stmts)
	seed.mu.Unlock()
	fake.mu.Lock()
	graphTotal := len(fake.stmts)
	fake.mu.Unlock()
	if pgTotal != 58 || graphTotal != 65 {
		t.Errorf("l5 dispatch corpus issued %d pg + %d graph statements, want 58 + 65", pgTotal, graphTotal)
	}
}

// queryContextGraph dispatches one pin cypher from the L5
// context legs to its canned rows. It runs ahead of the
// shared arms because the context reads anchor on the same
// repository node the base-row arm matches. Relationship,
// consumer, evidence, and count rows derive from the fake's
// seeded edge world with real repository names, so the
// panels exercise the pin's row mapping; the auxiliary
// single-purpose reads (infra, entry-points, languages,
// source-tool graphs) model an empty graph world, since the
// content read model serves those panels. An unmatched L5
// cypher reports handled=false so the shared arms keep their
// shape; anything still undispatched fails closed in the
// shared switch, exactly like every sibling lane.
func (f *repositoriesFakeGraph) queryContextGraph(cypher string, params map[string]any) ([]map[string]any, bool) {
	id := stringParam(params, "repo_id")
	switch {
	case strings.Contains(cypher, "artifact.id AS artifact_id"):
		if strings.Contains(cypher, "HAS_DEPLOYMENT_EVIDENCE]->(artifact") {
			return contextEvidenceRows(f, id, "outgoing"), true
		}
		return contextEvidenceRows(f, id, "incoming"), true
	case strings.Contains(cypher, "related.id AS repo_id"):
		return contextRelatedSources(f, id), true
	case strings.Contains(cypher, "count(DISTINCT w) AS count"):
		return []map[string]any{{"count": f.workloadCounts[id]}}, true
	case strings.Contains(cypher, "INSTANCE_OF"):
		return []map[string]any{{"count": f.platformCounts[id]}}, true
	case strings.Contains(cypher, "count(DISTINCT dep) AS count"):
		return []map[string]any{{"count": int64(len(contextOutEdges(f.edges, id)))}}, true
	case strings.Contains(cypher, "count(DISTINCT f) AS count"):
		var n int64
		if c, ok := f.graphCoverage[id]; ok {
			n = c[0]
		}
		return []map[string]any{{"count": n}}, true
	case strings.Contains(cypher, "CONTAINS]->(infra)"):
		return nil, true
	case strings.Contains(cypher, "(fn:Function)"):
		return nil, true
	case strings.Contains(cypher, "f.language IS NOT NULL"):
		return nil, true
	case strings.Contains(cypher, "source_tool IS NOT NULL"):
		return nil, true
	case strings.Contains(cypher, "count(d) AS declaration_total"):
		var total int64
		for _, row := range f.runtimeDecls[id] {
			if n, ok := row[1].(int64); ok {
				total += n
			}
		}
		return []map[string]any{{"declaration_total": total}}, true
	case strings.Contains(cypher, "DECLARES_RUNTIME"):
		var out []map[string]any
		for _, row := range f.runtimeDecls[id] {
			rt, _ := row[0].(string)
			decls, _ := row[1].(int64)
			resolved, _ := row[2].(int64)
			major, _ := row[3].(int64)
			out = append(out, map[string]any{
				"runtime": rt, "declaration_count": decls,
				"resolved_count": resolved, "lowest_resolved_major": major,
			})
		}
		return out, true
	case strings.Contains(cypher, "'outgoing' AS direction"):
		return contextOverviewRows(f, id, "outgoing"), true
	case strings.Contains(cypher, "'incoming' AS direction"):
		return contextOverviewRows(f, id, "incoming"), true
	case strings.Contains(cypher, "target.name AS target_name"):
		return contextDependencyRows(f, id), true
	case strings.Contains(cypher, "consumer.name AS consumer_name"):
		return contextConsumerRows(f, id), true
	case strings.Contains(cypher, "endpoint.path AS path"):
		return contextEndpointRows(f, id, intParam(params, "limit")), true
	case strings.Contains(cypher, "EXPOSES_ENDPOINT"):
		return []map[string]any{{"endpoint_count": f.endpointCounts[id]}}, true
	}
	return nil, false
}

// contextManifestFreshness emulates the pin's manifest scope
// freshness lookup: the active generation, status, and
// observed time for known scopes. Unknown scopes read zero
// rows (ScopeFound false), never an error.
// contextOutEdges keeps the seeded edges leaving one
// repository, in seed order.
func contextOutEdges(edges [][2]string, id string) [][2]string {
	var out [][2]string
	for _, edge := range edges {
		if edge[0] == id {
			out = append(out, edge)
		}
	}
	return out
}

// contextInEdges keeps the seeded edges entering one
// repository, in seed order.
func contextInEdges(edges [][2]string, id string) [][2]string {
	var out [][2]string
	for _, edge := range edges {
		if edge[1] == id {
			out = append(out, edge)
		}
	}
	return out
}

// contextRepoName resolves one repository id to its canned
// graph name for the relationship panels.
func contextRepoName(f *repositoriesFakeGraph, id string) string {
	if row := repoByID(f.repos, id); row != nil {
		return stringVal(row, "name")
	}
	return id
}

// contextRepoRemoteURL resolves one repository id to its
// canned graph remote URL for the evidence panel.
func contextRepoRemoteURL(f *repositoriesFakeGraph, id string) string {
	if row := repoByID(f.repos, id); row != nil {
		return stringVal(row, "remote_url")
	}
	return ""
}

// contextDependencyRows answers the pin's outgoing
// dependencies read: one row per seeded out-edge with the
// real target names, in edge order.
func contextDependencyRows(f *repositoriesFakeGraph, id string) []map[string]any {
	var out []map[string]any
	for _, edge := range contextOutEdges(f.edges, id) {
		out = append(out, map[string]any{
			"type":        "DEPENDS_ON",
			"target_name": contextRepoName(f, edge[1]),
			"target_id":   edge[1],
		})
	}
	return out
}

// contextOverviewRows answers one pin relationship-overview
// direction: the seeded edges of that direction with real
// endpoint names, in edge order.
func contextOverviewRows(f *repositoriesFakeGraph, id, direction string) []map[string]any {
	var out []map[string]any
	if direction == "outgoing" {
		for _, edge := range contextOutEdges(f.edges, id) {
			out = append(out, map[string]any{
				"direction": "outgoing", "type": "DEPENDS_ON",
				"source_name": contextRepoName(f, edge[0]), "source_id": edge[0],
				"target_name": contextRepoName(f, edge[1]), "target_id": edge[1],
			})
		}
		return out
	}
	for _, edge := range contextInEdges(f.edges, id) {
		out = append(out, map[string]any{
			"direction": "incoming", "type": "DEPENDS_ON",
			"source_name": contextRepoName(f, edge[0]), "source_id": edge[0],
			"target_name": contextRepoName(f, edge[1]), "target_id": edge[1],
		})
	}
	return out
}

// contextConsumerRows answers the pin's consumers read: one
// row per seeded in-edge with the real consumer names, in
// edge order.
func contextConsumerRows(f *repositoriesFakeGraph, id string) []map[string]any {
	var out []map[string]any
	for _, edge := range contextInEdges(f.edges, id) {
		out = append(out, map[string]any{
			"consumer_name": contextRepoName(f, edge[0]),
			"consumer_id":   edge[0],
		})
	}
	return out
}

// contextEvidenceRows answers one pin deployment-evidence
// direction: one artifact row per seeded edge of that
// direction with real endpoint names, in edge order. A
// repository with no edges in that direction reads no rows,
// the honest no-evidence world.
func contextEvidenceRows(f *repositoriesFakeGraph, id, direction string) []map[string]any {
	var edges [][2]string
	if direction == "outgoing" {
		edges = contextOutEdges(f.edges, id)
	} else {
		edges = contextInEdges(f.edges, id)
	}
	var out []map[string]any
	for _, edge := range edges {
		out = append(out, map[string]any{
			"direction": direction, "artifact_id": "ev-1",
			"name": "k8s-deploy", "domain": "deploy", "path": "deploy/k8s.yaml",
			"evidence_kind": "config", "artifact_family": "kubernetes",
			"extractor": "static", "relationship_type": "DEPENDS_ON",
			"resolved_id": "res-1", "generation_id": "gen-1",
			"confidence": "high", "environment": "prod",
			"runtime_platform_kind": "",
			"matched_alias":         "", "matched_value": "",
			"evidence_source": "graph",
			"start_line":      int64(1), "end_line": int64(40),
			"commit_sha": repositoriesContentCurSHA,
			"ref_value":  "", "ref_pinned": false,
			"source_repo_id":         edge[0],
			"source_repo_name":       contextRepoName(f, edge[0]),
			"source_repo_remote_url": contextRepoRemoteURL(f, edge[0]),
			"source_repo_scope_id":   "",
			"target_repo_id":         edge[1],
			"target_repo_name":       contextRepoName(f, edge[1]),
			"target_repo_remote_url": contextRepoRemoteURL(f, edge[1]),
			"target_repo_scope_id":   "",
		})
	}
	return out
}

// contextRelatedSources answers the pin's related-repository
// artifact-sources read: the distinct neighbor repositories
// of the seeded edge world. The access filter keeps shared-key
// rows unchanged, so the fake returns every neighbor.
func contextRelatedSources(f *repositoriesFakeGraph, id string) []map[string]any {
	seen := map[string]bool{}
	var out []map[string]any
	for _, edge := range append(contextOutEdges(f.edges, id), contextInEdges(f.edges, id)...) {
		other := edge[1]
		if edge[1] == id {
			other = edge[0]
		}
		if seen[other] {
			continue
		}
		seen[other] = true
		out = append(out, map[string]any{
			"repo_id": other, "repo_name": contextRepoName(f, other),
		})
	}
	return out
}
