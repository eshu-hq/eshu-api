// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// Repositories L5 per-read degradation matrix (epic #69,
// repositories wave, census docs/decisions/repositories-
// census.md L5): each serving sub-read failing independently
// answers its exact degraded vocabulary (or its fixed fatal
// shape) with partial payload bytes byte-identical ON vs
// standalone vs OFF-forward. The table names the failing
// read, the injected fragment (PG fail map or graph fail
// map), the serving target, and the exact expected outcome.
// Reads that cannot observably fail in the cold-read-model
// world are excluded by design, not by omission: the scope
// lookup, the dependency-count aggregate, and the
// resolved_relationships legs already miss (zero rows) on
// the happy path, so failing them converges on the same
// graph fallback with identical bytes — the serving graph
// counts carry those rows instead. The deployable-unit merge
// never issues on a cold read model (it runs only on a live
// one); the pin's own context_degraded_reads_test.go covers
// it.

// contextPartialReasons extracts the partial_reasons set from
// one context body for exact-vocabulary assertions.
func contextPartialReasons(t *testing.T, body string) []string {
	t.Helper()
	const prefix = `"partial_reasons":[`
	start := strings.Index(body, prefix)
	if start < 0 {
		t.Fatalf("context body lacks partial_reasons: %.300q", body)
	}
	rest := body[start+len(prefix):]
	end := strings.Index(rest, "]")
	if end < 0 {
		t.Fatalf("context partial_reasons unterminated: %.300q", body)
	}
	inner := strings.TrimSpace(rest[:end])
	if inner == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(inner, ",") {
		out = append(out, strings.Trim(strings.TrimSpace(part), `"`))
	}
	return out
}

// repositoriesContextDegradeRow is one matrix row: the failing
// sub-read, its injection, and the exact expected outcome on
// all three legs.
type repositoriesContextDegradeRow struct {
	name string
	// target is the serving target; pgFail arms the PG fail
	// map, graphFail the graph fail map (never both on one
	// row, except the coupled coverage+languages row the
	// handler itself couples).
	target    string
	pgFail    string
	graphFail string
	status    int
	// reasons is the exact partial_reasons set on the 200s;
	// fatal rows carry no reasons.
	reasons []string
	// present lists body markers that must survive the
	// degradation; absent lists markers that must be gone.
	present []string
	absent  []string
}

// repositoriesContextDegradeRows is the L5 matrix. Fragments
// are chosen for isolation: each matches only the serving
// read it names (verified by the dispatch test's per-serve
// statement lists).
var repositoriesContextDegradeRows = []repositoriesContextDegradeRow{
	{
		name: "coverage", target: "/api/v0/repositories/repo-current/context",
		pgFail: "as file_count", status: http.StatusOK,
		reasons: []string{"repository_context_content_coverage_degraded"},
		present: []string{`"file_count":17`, `"languages":[]`},
	},
	{
		name: "entry points content", target: "/api/v0/repositories/repo-current/context",
		pgFail: "entity_type = 'Function'", status: http.StatusOK,
		reasons: nil,
		present: []string{`"entry_points":[]`},
		absent:  []string{`"name":"main"`},
	},
	{
		name: "infrastructure content", target: "/api/v0/repositories/repo-current/context",
		pgFail: "entity_type = ANY($2::text[])", status: http.StatusOK,
		reasons: nil,
		present: []string{`"infrastructure":[]`},
		absent:  []string{`"K8sResource"`},
	},
	{
		name: "file window", target: "/api/v0/repositories/repo-billing/context",
		pgFail: "ORDER BY relative_path", status: http.StatusOK,
		reasons: []string{"repository_context_file_read_degraded"},
		// The failed window skips the artifact load
		// entirely: neither the artifacts nor the overview
		// the load would have built may appear.
		absent: []string{`"deployment_artifacts"`, `"infrastructure_overview"`},
	},
	{
		name: "hydrate", target: "/api/v0/repositories/repo-current/context",
		pgFail: "relative_path = ANY($2::text[])", status: http.StatusOK,
		reasons: []string{"deployment_artifacts_read_degraded"},
	},
	{
		name: "manifest page", target: "/api/v0/repositories/repo-current/context",
		pgFail: "config_kind' = 'dependency'", status: http.StatusOK,
		reasons: []string{"manifest_dependencies_read_degraded"},
		present: []string{`"manifest_dependencies":{"count":0`},
	},
	{
		name: "manifest targets", target: "/api/v0/repositories/repo-current/context",
		pgFail: "delta_union_base_commit_sha", status: http.StatusOK,
		reasons: []string{"manifest_dependencies_read_degraded"},
	},
	{
		name: "manifest freshness", target: "/api/v0/repositories/repo-current/context",
		pgFail: "COALESCE(scope.active_generation_id", status: http.StatusOK,
		reasons: []string{"manifest_dependencies_read_degraded"},
	},
	{
		name: "selector catalog", target: "/api/v0/repositories/payments/context",
		pgFail: "local_path' = $1", status: http.StatusInternalServerError,
		present: []string{"repository selector lookup failed"},
	},
	{
		name: "counts workload", target: "/api/v0/repositories/repo-current/context",
		graphFail: "count(DISTINCT w) AS count", status: http.StatusInternalServerError,
		present: []string{"repository context summary count query failed"},
	},
	{
		name: "counts platform", target: "/api/v0/repositories/repo-current/context",
		graphFail: "INSTANCE_OF", status: http.StatusInternalServerError,
		present: []string{"repository context summary count query failed"},
	},
	{
		name: "counts dependency", target: "/api/v0/repositories/repo-current/context",
		graphFail: "count(DISTINCT dep) AS count", status: http.StatusInternalServerError,
		present: []string{"repository context summary count query failed"},
	},
	{
		name: "base row", target: "/api/v0/repositories/repo-current/context",
		graphFail: "RETURN r.id as id, r.name as name", status: http.StatusInternalServerError,
		present: []string{"repository context lookup failed"},
	},
	{
		name: "selector graph", target: "/api/v0/repositories/billing-svc/context",
		graphFail: "$repo_selector", status: http.StatusInternalServerError,
		present: []string{"repository selector lookup failed"},
	},
	{
		name: "relationships", target: "/api/v0/repositories/repo-current/context",
		graphFail: "RETURN type(rel) AS type, target.name AS target_name", status: http.StatusOK,
		reasons: []string{"relationships_read_degraded"},
		// The overview panel still derives from its own
		// successful read, so only the relationships panel
		// empties; the reason is the exact attribution.
		present: []string{`"relationships":[]`},
	},
	{
		name: "relationship overview out", target: "/api/v0/repositories/repo-current/context",
		graphFail: "r.name AS source_name", status: http.StatusOK,
		reasons: []string{"relationship_overview_read_degraded"},
	},
	{
		name: "relationship overview in", target: "/api/v0/repositories/billing-svc/context",
		graphFail: "source.name AS source_name", status: http.StatusOK,
		reasons: []string{"relationship_overview_read_degraded"},
	},
	{
		name: "consumers", target: "/api/v0/repositories/repo-billing/context",
		graphFail: "AS consumer_name", status: http.StatusOK,
		reasons: []string{"consumers_read_degraded"},
		present: []string{`"consumers":[]`},
	},
	{
		name: "api surface detail", target: "/api/v0/repositories/repo-current/context",
		graphFail: "endpoint.path AS path", status: http.StatusOK,
		reasons: []string{"api_surface_read_degraded"},
		absent:  []string{`"/api/things"`},
	},
	{
		name: "api surface count", target: "/api/v0/repositories/repo-current/context",
		graphFail: "count(endpoint) AS endpoint_count", status: http.StatusOK,
		reasons: []string{"api_surface_read_degraded"},
		absent:  []string{`"/api/things"`},
	},
	{
		name: "source tool", target: "/api/v0/repositories/repo-current/context",
		graphFail: "rel.source_tool AS source_tool", status: http.StatusOK,
		reasons: []string{"source_tool_breakdown_read_degraded"},
	},
	{
		// The content entry-points read answers Available on
		// an empty table, so the graph fallback only runs on
		// a content error: this row fails both, and the
		// graph failure then degrades with its reason.
		name: "entry points graph", target: "/api/v0/repositories/repo-current/context",
		pgFail: "entity_type = 'Function'", graphFail: "(fn:Function)", status: http.StatusOK,
		reasons: []string{"entry_points_read_degraded"},
		present: []string{`"entry_points":[]`},
	},
	{
		name: "infrastructure graph", target: "/api/v0/repositories/repo-billing/context",
		graphFail: "CONTAINS]->(infra)", status: http.StatusOK,
		reasons: []string{"infrastructure_read_degraded"},
	},
	{
		name: "languages graph", target: "/api/v0/repositories/repo-current/context",
		pgFail: "as file_count", graphFail: "f.language AS language", status: http.StatusOK,
		reasons: []string{"repository_context_content_coverage_degraded", "languages_read_degraded"},
		// The summary count falls back to the graph file
		// count while languages go empty: the two fallbacks
		// are independent.
		present: []string{`"languages":[]`, `"file_count":17`},
	},
	{
		name: "runtime declarations", target: "/api/v0/repositories/repo-current/context",
		graphFail: "AS lowest_resolved_major", status: http.StatusOK,
		reasons: []string{"runtime_declarations_read_degraded"},
		absent:  []string{`"runtime":"go"`},
	},
	{
		name: "deployment evidence", target: "/api/v0/repositories/repo-current/context",
		graphFail: "HAS_DEPLOYMENT_EVIDENCE]->(artifact", status: http.StatusInternalServerError,
		present: []string{"repository context deployment evidence read failed"},
	},
	{
		name: "related sources", target: "/api/v0/repositories/repo-current/context",
		graphFail: "related.id AS repo_id", status: http.StatusOK,
		reasons: []string{"deployment_artifacts_read_degraded"},
	},
}

// TestRepositoriesContextDegradationParity runs every matrix
// row across all three legs: the injected failure answers
// its exact vocabulary with partial payload bytes identical
// ON vs standalone vs OFF-forward.
func TestRepositoriesContextDegradationParity(t *testing.T) {
	t.Parallel()
	for _, row := range repositoriesContextDegradeRows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			seed := repositoriesContextSeed()
			if row.pgFail != "" {
				seed.fail = map[string]error{row.pgFail: errors.New("repositories-l5-forced-read-failure")}
			}
			fake := repositoriesContextGraph(t, seed)
			if row.graphFail != "" {
				fake.fail = map[string]error{row.graphFail: errors.New("repositories-l5-forced-graph-failure")}
			}
			library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
			runRepositoriesContextDifferential(t, "repositories-context-degrade/"+row.name,
				[]repositoriesParityInput{{row.name, row.target, ""}}, library)

			got := serveRepositoriesIdentical(library, row.target, "")
			if got.Code != row.status {
				t.Fatalf("%s = %d %q, want the handler %d", row.name, got.Code, got.Body.String(), row.status)
			}
			if row.status == http.StatusOK {
				reasons := contextPartialReasons(t, got.Body.String())
				if len(reasons) != len(row.reasons) {
					t.Fatalf("%s reasons = %q, want exactly %q: %.600q", row.name, reasons, row.reasons, got.Body.String())
				}
				for i, want := range row.reasons {
					if reasons[i] != want {
						t.Fatalf("%s reasons = %q, want exactly %q: %.600q", row.name, reasons, row.reasons, got.Body.String())
					}
				}
			}
			for _, want := range row.present {
				if !strings.Contains(got.Body.String(), want) {
					t.Errorf("%s lacks %s: %.600q", row.name, want, got.Body.String())
				}
			}
			for _, want := range row.absent {
				if strings.Contains(got.Body.String(), want) {
					t.Errorf("%s still carries %s: %.600q", row.name, want, got.Body.String())
				}
			}
			for _, leaked := range []string{"repositories-l5-forced", "127.0.0.1", "dial", "connect"} {
				if strings.Contains(got.Body.String(), leaked) {
					t.Errorf("%s body leaks backend text %q: %.400q", row.name, leaked, got.Body.String())
				}
			}
		})
	}
}
