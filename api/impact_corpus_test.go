// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Recorded-statement scanner corpus (arbiter ruling Required
// proof 3): a P1-style probe drives all 13 impact operations
// through the standalone library mux over a recording
// GraphQuery (impact_corpus_fake_test.go) and asserts every
// recorded statement scans zero-finding under the production
// scanner — so the scanner is proven against leaves that flip
// later, not just the pilot. Statements enter this proof only
// by being recorded from the real handlers; no pin Cypher is
// hand-copied here.
//
// The fake answers shaped rows where pinned resolvers need
// them, so data-conditional graph-only legs render and record
// instead of stopping at an unresolved anchor: blast-radius
// terraform dependents and the tier lookup, change-surface
// traversals, the entity-map neighborhood, the
// explain-dependency-path shortestPath, the
// trace-resource-to-code repo paths, and the
// resource-investigation sections. Each probe carries a
// minimum statement count and named per-leg gates (matched by
// call kind and bound-parameter signature, never by statement
// text), so a leg that stops rendering fails this suite
// instead of silently recording fewer statements. Unresolved
// probes keep the full resolver ladders rendering.
//
// Scope limits, stated plainly: probes are shared-key
// (unscoped) requests, so scoped-caller statement variants
// render nothing here; legs behind a PG-first read record
// nothing over the dead DB (the quartet's topic/changed-paths
// bodies). Trace-exposure-path is PG-anchor-first in full, so
// its probes run over the hermetic fake content DB
// (impact_corpus_fake_db_test.go) whose seeded handler row
// resolves and classifies, and the real handler's
// buildExposurePathCypher traversal records here at per-leg
// minimums (L6 closure of the census scanner-corpus debt).
// Deployment-trace legs render through the shaped workload
// context to the first PG facet boundary (workloadContextLegs);
// legs behind that facet (consumer search, provisioning
// chains, deployment-evidence content fallback) are SQL, not
// Cypher, and their following graph legs need content success
// the dead DB never grants. Live data parity stays L8.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// corpusLeg is one named data-conditional leg a probe must
// render, identified by call kind and bound-parameter
// signature. Legs are matched on parameter keys only: the
// corpus never keys assertions on statement text, which stays
// library-controlled and non-finite (ruling Q1.1).
type corpusLeg struct {
	name   string
	call   string   // "run", "single", or "" for either
	has    []string // parameter keys that must be present
	absent []string // parameter keys that must be absent
	count  int      // minimum matching statements; 0 means 1
}

// corpusProbe is one handler-valid body (census "Valid
// differential bodies", plus variant probes that render extra
// statement families) with its floor: it must record at least
// min statements, including every named leg. A min of 0 marks
// a PG-first body whose graph legs the dead DB gates; those
// bodies stay in the table so the gate is visible, not silent.
type corpusProbe struct {
	body string
	min  int
	legs []corpusLeg
}

// corpusRoute is one operation's probe set. graphOnly routes
// have no PG leg that can gate every graph read, so their
// totals must be non-zero. contentDB routes are PG-anchor
// first in full: their probes run over the fake-content-DB
// mux so the anchor resolves and the graph legs record.
type corpusRoute struct {
	path      string
	probes    []corpusProbe
	graphOnly bool
	contentDB bool
}

// blastTierLeg is the tier-lookup leg every non-empty
// blast-radius affected set renders (repo_ids bound, no
// limit): it exists only when the affected set is non-empty,
// so it is the canary for the shaped rows reaching enrichment.
var blastTierLeg = corpusLeg{
	name: "tier lookup", call: "run",
	has: []string{"repo_ids"}, absent: []string{"limit", "target_name"},
}

// changeSurfaceLegs are the resolver-plus-traversal legs the
// change-surface family renders once the shaped anchor
// resolves: resolver probes bind target, the outgoing
// per-depth reads bind target_id+limit, and the repository
// consumers bind target_id alone. Depth defaults to 4, and
// empty pages never fill the probe, so each traversal renders
// one statement per depth.
var changeSurfaceLegs = []corpusLeg{
	{name: "target resolver", call: "run", has: []string{"target"}, absent: []string{"target_id"}},
	{name: "outgoing traversal", call: "run", has: []string{"target_id", "limit"}, count: 4},
	{name: "repository consumers", call: "run", has: []string{"target_id"}, absent: []string{"limit"}, count: 4},
}

// exposureTraversalLeg is the bounded CALLS traversal the
// classified exposure source renders: one Run bound on the
// resolved entity id, the sink-relationship catalog, and the
// result limit (depth is interpolated into the statement, so
// the max_depth probe is a distinct rendered family under
// the same signature).
var exposureTraversalLeg = corpusLeg{
	name: "exposure CALLS traversal", call: "run",
	has: []string{"source_entity_id", "sink_rels", "limit"},
}

// workloadSelectorLegs are the deployment pair's selector
// reads: the id lookup (RunSingle) and, on a miss, the name
// lookup (Run), both bound on service_name.
var workloadSelectorLegs = []corpusLeg{
	{name: "workload selector id lookup", call: "single", has: []string{"service_name"}},
	{name: "workload selector name lookup", call: "run", has: []string{"service_name"}},
}

// workloadContextLegs are the deployment pair's
// service-context legs behind a resolved selector (L7): the
// workload context lookup and its DEFINES repository resolve,
// the deployment topology reads (instances and provisioned
// platforms), and the repository-keyed context/enrichment
// reads (dependencies, the infrastructure graph fallback, and
// the graph API surface). Legs past the graph deployment-
// evidence stage ride PG facets and file legs, so over the
// dead DB the enrichment stops there; that boundary is the
// recorded minimum, not a silent truncation.
var workloadContextLegs = []corpusLeg{
	{name: "workload context lookup", call: "single", has: []string{"workload_id"}},
	{name: "context repository resolve", call: "run", has: []string{"workload_id", "repository_limit"}},
	{name: "deployment topology instances", call: "run", has: []string{"workload_id", "instance_limit"}},
	{name: "deployment topology platforms", call: "run", has: []string{"repo_id", "provisioned_platform_limit"}},
	// Since coreserve v0.9.22 the repository dependencies read is
	// bounded (QueryRepoDependenciesBounded binds $limit), so it joins
	// the infrastructure graph fallback in the repo_id+limit family and
	// the API-surface endpoint count is the one unbounded
	// repository-keyed read left.
	{name: "repository API surface count", call: "run", has: []string{"repo_id"}, absent: []string{"workload_id", "limit", "provisioned_platform_limit"}},
	{name: "bounded dependencies and infrastructure graph fallback", call: "run", has: []string{"repo_id", "limit"}, count: 2},
}

var corpusRoutes = []corpusRoute{
	{path: "/api/v0/impact/blast-radius", graphOnly: true, probes: []corpusProbe{
		{body: `{"target":"payments","target_type":"repository"}`, min: 2, legs: []corpusLeg{
			{name: "repository affected", call: "run", has: []string{"target_name"}},
			blastTierLeg,
		}},
		{body: `{"target":"vpc","target_type":"terraform_module"}`, min: 3, legs: []corpusLeg{
			{name: "terraform source repos", call: "run", has: []string{"target_name"}},
			{name: "terraform dependents", call: "run", has: []string{"repo_ids", "limit"}, absent: []string{"target_name"}},
			blastTierLeg,
		}},
		{body: `{"target":"databases","target_type":"crossplane_xrd"}`, min: 2, legs: []corpusLeg{
			{name: "crossplane affected", call: "run", has: []string{"target_name"}},
			blastTierLeg,
		}},
		{body: `{"target":"orders","target_type":"sql_table"}`, min: 2, legs: []corpusLeg{
			{name: "sql table affected", call: "run", has: []string{"target_name"}},
			blastTierLeg,
		}},
	}},
	{path: "/api/v0/impact/change-surface", graphOnly: true, probes: []corpusProbe{
		{body: `{"target":"payments","kind":"repository"}`, min: 9, legs: changeSurfaceLegs},
	}},
	{path: "/api/v0/impact/change-surface/investigate", probes: []corpusProbe{
		// PG-first: the topic body reads the content store
		// before any graph statement can render.
		{body: `{"repo_id":"repo_1","topic":"auth refresh"}`, min: 0},
		{body: `{"target":"payments"}`, min: 10, legs: changeSurfaceLegs},
		// Unresolved anchor: the full generic resolver ladder
		// renders, no traversal follows.
		{body: `{"target":"corpus-unresolved"}`, min: 10},
	}},
	{path: "/api/v0/impact/contracts", graphOnly: true, probes: []corpusProbe{
		{body: `{"provider_repo_id":"repo_1"}`, min: 1, legs: []corpusLeg{
			{name: "contract providers", call: "run", has: []string{"provider_repo_id"}},
		}},
	}},
	{path: "/api/v0/impact/deployment-config-influence", probes: []corpusProbe{
		// Shaped selector + workload context resolve, so the
		// deployment context legs render to the first PG facet
		// boundary (workloadContextLegs).
		{body: `{"service_name":"payments"}`, min: 8, legs: append([]corpusLeg{workloadSelectorLegs[0]}, workloadContextLegs...)},
		{body: `{"service_name":"corpus-unresolved"}`, min: 2, legs: workloadSelectorLegs},
	}},
	{path: "/api/v0/impact/developer-change-plan", probes: []corpusProbe{
		// PG-first: changed paths read the content store
		// before any graph statement can render.
		{body: `{"repo_id":"repo_1","changed_paths":["src/a.go"],"developer_intent":"refactor"}`, min: 0},
		{body: `{"target":"payments","developer_intent":"refactor"}`, min: 10, legs: changeSurfaceLegs},
		{body: `{"target":"corpus-unresolved","developer_intent":"refactor"}`, min: 10},
	}},
	{path: "/api/v0/impact/entity-map", graphOnly: true, probes: []corpusProbe{
		// Repository anchors render the incoming traversal
		// only (no default outgoing family).
		{body: `{"from":"payments","from_type":"repository"}`, min: 2, legs: []corpusLeg{
			{name: "start resolver", call: "run", has: []string{"from"}, absent: []string{"from_id"}},
			{name: "neighborhood traversal", call: "run", has: []string{"from_id"}},
		}},
		// Workload anchors render both traversal directions.
		{body: `{"from":"payments","from_type":"service"}`, min: 3, legs: []corpusLeg{
			{name: "start resolver", call: "run", has: []string{"from"}, absent: []string{"from_id"}},
			{name: "neighborhood traversal (both directions)", call: "run", has: []string{"from_id"}, count: 2},
		}},
		// Depth past 1 adds the variable-length traversal
		// family beside the direct read.
		{body: `{"from":"payments","from_type":"repository","depth":2}`, min: 3, legs: []corpusLeg{
			{name: "start resolver", call: "run", has: []string{"from"}, absent: []string{"from_id"}},
			{name: "neighborhood traversal (direct + variable)", call: "run", has: []string{"from_id"}, count: 2},
		}},
		{body: `{"from":"corpus-unresolved","from_type":"repository"}`, min: 3},
	}},
	{path: "/api/v0/impact/explain-dependency-path", graphOnly: true, probes: []corpusProbe{
		{body: `{"source":"repo_a","target":"repo_b"}`, min: 3, legs: []corpusLeg{
			{name: "source anchor resolve", call: "single", has: []string{"source_id"}, absent: []string{"target_id"}},
			{name: "target anchor resolve", call: "single", has: []string{"target_id"}, absent: []string{"source_id"}},
			{name: "shortestPath", call: "single", has: []string{"source_id", "target_id"}},
		}},
	}},
	{path: "/api/v0/impact/pre-change", probes: []corpusProbe{
		// PG-first: changed paths read the content store
		// before any graph statement can render.
		{body: `{"repo_id":"repo_1","changed_paths":["src/a.go"]}`, min: 0},
		{body: `{"target":"payments"}`, min: 10, legs: changeSurfaceLegs},
		{body: `{"target":"corpus-unresolved"}`, min: 10},
	}},
	{path: "/api/v0/impact/resource-investigation", graphOnly: true, probes: []corpusProbe{
		{body: `{"resource_id":"res_1"}`, min: 15, legs: []corpusLeg{
			{name: "selector fanout", call: "run", has: []string{"selector"}},
			{name: "section workloads", call: "run", has: []string{"resource_id", "environment"}},
			{name: "instance workloads", call: "run", has: []string{"instance_ids"}},
			{
				name: "repo paths (incoming + outgoing)", call: "run", has: []string{"resource_id"},
				absent: []string{"environment", "selector", "instance_ids"}, count: 2,
			},
		}},
	}},
	{path: "/api/v0/impact/trace-deployment-chain", probes: []corpusProbe{
		{body: `{"service_name":"payments"}`, min: 8, legs: append([]corpusLeg{workloadSelectorLegs[0]}, workloadContextLegs...)},
		{body: `{"service_name":"corpus-unresolved"}`, min: 2, legs: workloadSelectorLegs},
	}},
	{path: "/api/v0/impact/trace-exposure-path", contentDB: true, probes: []corpusProbe{
		// The fake content DB resolves and classifies the
		// seeded handler on both census body forms, so the
		// CALLS traversal renders (default depth), and the
		// max_depth variant records its own depth-rendered
		// statement family.
		{body: `{"source_entity_id":"corpus-exposure-handler"}`, min: 1, legs: []corpusLeg{exposureTraversalLeg}},
		{body: `{"source":"payments","repo_id":"repo_1"}`, min: 1, legs: []corpusLeg{exposureTraversalLeg}},
		{body: `{"source_entity_id":"corpus-exposure-handler","max_depth":2}`, min: 1, legs: []corpusLeg{exposureTraversalLeg}},
		// Unresolved anchor: no traversal follows.
		{body: `{"source_entity_id":"ent_missing"}`, min: 0},
	}},
	{path: "/api/v0/impact/trace-resource-to-code", graphOnly: true, probes: []corpusProbe{
		{body: `{"start":"res_1"}`, min: 2, legs: []corpusLeg{
			{name: "start anchor resolve", call: "run", has: []string{"start_id", "candidate_limit"}},
			{name: "repo path traversal", call: "run", has: []string{"start_id", "limit"}},
		}},
	}},
}

// legCount returns how many recorded statements match a leg.
func legMatches(rec recordedStatement, leg corpusLeg) bool {
	if leg.call == "run" && rec.single {
		return false
	}
	if leg.call == "single" && !rec.single {
		return false
	}
	for _, key := range leg.has {
		if !slices.Contains(rec.keys, key) {
			return false
		}
	}
	for _, key := range leg.absent {
		if slices.Contains(rec.keys, key) {
			return false
		}
	}
	return true
}

// TestImpactScannerCorpusAllRoutes drives all 13 operations
// through the standalone library mux over the recording graph
// and asserts the production scanner accepts every recorded
// statement, with per-probe minimums and per-leg gates so a
// leg that stops rendering fails instead of passing quietly.
// The wave table and the corpus table must name the same 13
// paths.
func TestImpactScannerCorpusAllRoutes(t *testing.T) {
	t.Parallel()

	graph := &recordingGraphQuery{}
	mux := impactBlastMux(t, deadImpactDB(t), graph)
	// contentDB routes resolve their PG anchor before any
	// graph read, so they run over the fake content DB; both
	// muxes share the one recording graph.
	contentMux := impactBlastMux(t, fakeContentDB(t), graph)

	wavePaths := map[string]bool{}
	for _, entry := range impactWave {
		wavePaths[entry.Path] = true
	}
	if len(corpusRoutes) != len(wavePaths) {
		t.Fatalf("corpus covers %d routes, wave holds %d", len(corpusRoutes), len(wavePaths))
	}

	total := 0
	for _, route := range corpusRoutes {
		if !wavePaths[route.path] {
			t.Errorf("corpus route %s is not on the wave", route.path)
			continue
		}
		routeStart := len(graph.recorded())
		routeMux := mux
		if route.contentDB {
			routeMux = contentMux
		}
		for i, probe := range route.probes {
			start := len(graph.recorded())
			req := authedRequest(http.MethodPost, route.path)
			req.Body = io.NopCloser(strings.NewReader(probe.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			routeMux.ServeHTTP(rec, req)
			// Reachability, not success: shaped, empty-graph,
			// and dead-DB legs answer their handler verdicts.
			// A mux 404 would mean the route never mounted.
			if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
				t.Errorf("%s probe %d: mux 404, route not mounted", route.path, i)
			}
			recorded := graph.recorded()[start:]
			total += len(recorded)
			t.Logf("%s probe %d recorded %d statement(s)", route.path, i, len(recorded))
			if len(recorded) < probe.min {
				t.Errorf("%s probe %d recorded %d statement(s), want at least %d: a leg stopped rendering",
					route.path, i, len(recorded), probe.min)
			}
			for _, leg := range probe.legs {
				want := leg.count
				if want == 0 {
					want = 1
				}
				got := 0
				for _, stmt := range recorded {
					if legMatches(stmt, leg) {
						got++
					}
				}
				if got < want {
					t.Errorf("%s probe %d: leg %q rendered %d statement(s), want at least %d",
						route.path, i, leg.name, got, want)
				}
			}
			for _, stmt := range recorded {
				if findings := graphread.WriteFindings(stmt.cypher); len(findings) != 0 {
					t.Errorf("%s probe %d: production scanner refuses a rendered statement (findings %v): %q",
						route.path, i, findings, stmt.cypher)
				}
			}
		}
		routeRecorded := graph.recorded()[routeStart:]
		if route.graphOnly && len(routeRecorded) == 0 {
			t.Errorf("%s: graph-only route recorded no statement", route.path)
		}
		t.Logf("%s recorded %d statement(s) total", route.path, len(routeRecorded))
	}
	if total == 0 {
		t.Fatal("corpus recorded no statements at all")
	}
	t.Logf("corpus total: %d recorded statements, all zero-finding", total)
}
