// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Graph entities zero-core proof, Cypher scanner corpus, fail-closed
// guards, auth matrix, and sibling route isolation
// (eshu-hq/eshu-api#229; census docs/decisions/graph-entities-census.md).

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestZeroCore_GraphEntitiesClaim is the static AST zero-core proof:
// Server.serveGraphEntitiesLocal reaches no core sink.
func TestZeroCore_GraphEntitiesClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/graph/entities", Handler: "Server.serveGraphEntitiesLocal", Credential: "shared-key"},
	})
}

// TestGraphEntitiesProofRead is the runtime P-READ proof: counts-only
// emits 1 Neo4j read span (0 PG), kind=services emits 2 Neo4j read
// spans (0 PG), all named graphread.GraphEntitiesSpanName, with zero
// core contact; credential-less callers get 401 with zero spans and
// zero core calls.
func TestGraphEntitiesProofRead(t *testing.T) {
	t.Parallel()

	library := graphEntitiesSeededMux(t, &graphEntitiesFake{})
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithGraphEntitiesCompute(true).
		WithGraphEntitiesLibrary(library).
		WithGraphEntitiesGraphReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	cases := []ProofCase{
		{
			Name:         "counts only local success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: graphEntitiesPath, Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1},
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 0, Max: 0},
			},
		},
		{
			Name:         "kind list local success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: graphEntitiesPath + "?kind=services&limit=10", Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 2, Max: 2},
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 0, Max: 0},
			},
		},
		{
			Name:         "credential-less silence",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: graphEntitiesPath, Credential: "missing"}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	}
	RunProof(t, handler, counter, rec, cases)

	spans := rec.Snapshot()
	if len(spans) != 3 {
		t.Fatalf("total spans = %d (%+v), want 3", len(spans), spans)
	}
	for _, span := range spans {
		if span.System != StoreSystemNeo4j || span.Operation != StoreOpRead || span.Name != graphread.GraphEntitiesSpanName {
			t.Errorf("span = %+v, want neo4j read named %q", span, graphread.GraphEntitiesSpanName)
		}
	}
}

// TestGraphEntitiesOnUsesNoDefaultClient pins the runtime zero-core
// claim with an http.DefaultTransport tripwire. Not parallel because
// it swaps http.DefaultTransport.
func TestGraphEntitiesOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := graphEntitiesSeededMux(t, &graphEntitiesFake{})
	_, handler, core, counter := graphEntitiesServer(t, library, true)
	for _, target := range []string{graphEntitiesPath, graphEntitiesPath + "?kind=services&limit=5"} {
		rec := serveGraphEntities(handler, target, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultTransport calls = %d, want 0", target, got)
		}
		if core.hits != 0 {
			t.Fatalf("%s: core hits = %d, want 0", target, core.hits)
		}
		counter.AssertZero(t, "graph entities default transport tripwire "+target)
	}
}

// TestGraphEntitiesProofPositiveControl proves the counter is live:
// with the flag OFF on the same server, one shared-key call forwards
// to core and never touches the library.
func TestGraphEntitiesProofPositiveControl(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := graphEntitiesServer(t, library, true)
	srv.WithGraphEntitiesCompute(false)
	rec := serveGraphEntities(handler, graphEntitiesPath, "", nil)
	if rec.Code != http.StatusOK || counter.Calls() != 1 || core.hits != 1 || library.callCount() != 0 {
		t.Fatalf("OFF = %d (counter=%d core=%d library=%d), want 200 with 1 core hit and 0 library calls",
			rec.Code, counter.Calls(), core.hits, library.callCount())
	}
}

// TestGraphEntitiesCypherJoinsTheScannerCorpus drives the real pinned
// GraphEntityInventoryHandler for counts-only and all 8 curated kinds
// (with and without search q), recording every rendered Cypher
// statement and asserting graphread.WriteFindings(stmt) == nil on each.
func TestGraphEntitiesCypherJoinsTheScannerCorpus(t *testing.T) {
	t.Parallel()

	fake := &graphEntitiesFake{}
	_, handler, _, counter := graphEntitiesServer(t, graphEntitiesSeededMux(t, fake), true)

	targets := []string{graphEntitiesPath}
	kinds := []string{
		"services", "repositories", "libraries", "container_images",
		"environments", "cloud_resources", "identity_iam", "networking",
	}
	for _, kind := range kinds {
		targets = append(targets,
			graphEntitiesPath+"?kind="+kind+"&limit=10",
			graphEntitiesPath+"?kind="+kind+"&q=api&limit=10",
		)
	}
	for _, target := range targets {
		rec := serveGraphEntities(handler, target, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
	}
	counter.AssertZero(t, "cypher scanner corpus")

	stmts := fake.statements()
	if len(stmts) < 1+2*len(kinds) {
		t.Fatalf("recorded %d statements, want at least %d", len(stmts), 1+2*len(kinds))
	}
	sawCounts := false
	sawCloudExclusion := false
	labelsPlain := map[string]bool{}
	labelsSearch := map[string]bool{}
	wantLabels := []string{
		"Workload", "Repository", "Module", "ContainerImage",
		"Environment", "CloudResource", "ExternalPrincipal", "SecurityGroupRule",
	}
	for _, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("WriteFindings = %v for statement:\n%s", findings, stmt)
		}
		if strings.HasPrefix(stmt, "CALL {") && strings.Contains(stmt, "RETURN services, repositories") {
			sawCounts = true
			continue
		}
		if strings.Contains(stmt, "aws_appsync_api_key") {
			sawCloudExclusion = true
		}
		label := extractMatchLabel(stmt)
		if strings.Contains(stmt, "CONTAINS $q") {
			labelsSearch[label] = true
		} else {
			labelsPlain[label] = true
		}
	}
	if !sawCounts {
		t.Error("counts CALL { MATCH ... } statement was not recorded")
	}
	if !sawCloudExclusion {
		t.Error("CloudResource aws_appsync_api_key exclusion was not recorded")
	}
	for _, label := range wantLabels {
		if !labelsPlain[label] {
			t.Errorf("missing plain list statement for label %s", label)
		}
		if !labelsSearch[label] {
			t.Errorf("missing search list statement for label %s", label)
		}
	}
}

// TestGraphEntitiesFailClosed503NeverPanics proves the critical
// nil-graph trap is closed: s.core == nil, library == nil, and
// !graphReady (even with a real Graph:nil coreserve mux that would
// panic if invoked) all fail closed with local 503, no Retry-After,
// outcomeLocal503, and zero core hits.
func TestGraphEntitiesFailClosed503NeverPanics(t *testing.T) {
	t.Parallel()

	t.Run("core origin nil", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		srv := NewServer("", skeletonTestKey).
			WithTelemetry(tel).
			WithGraphEntitiesCompute(true).
			WithGraphEntitiesLibrary(&countingLibrary{body: `{"ok":true}`}).
			WithGraphEntitiesGraphReady(true)
		rec := serveGraphEntities(srv.Handler(DefaultV0Sunset), graphEntitiesPath, "", nil)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("core=nil: %d Retry-After=%q %q, want 503 with no Retry-After", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}
		if got := tel.snapshot().dispatches["graph_entities"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("outcomeLocal503 = %d, want 1", got)
		}
	})

	t.Run("library nil", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		srv, _, core, counter := graphEntitiesServer(t, nil, true)
		srv.WithTelemetry(tel)
		rec := serveGraphEntities(srv.Handler(DefaultV0Sunset), graphEntitiesPath, "", nil)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("library=nil: %d Retry-After=%q %q, want 503 with no Retry-After", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "library nil")
		if got := tel.snapshot().dispatches["graph_entities"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("outcomeLocal503 = %d, want 1", got)
		}
	})

	t.Run("graphReady false over real nil-Graph coreserve mux never panics", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		// Build a REAL coreserve mux with Graph: nil — calling its
		// GraphEntityInventoryHandler directly would panic at :188.
		nilGraphMux := graphEntitiesSeededMux(t, nil)
		srv, _, core, counter := graphEntitiesServer(t, nilGraphMux, false)
		srv.WithTelemetry(tel)
		for _, target := range []string{graphEntitiesPath, graphEntitiesPath + "?kind=services", graphEntitiesPath + "/"} {
			rec := serveGraphEntities(srv.Handler(DefaultV0Sunset), target, "", nil)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s: %d Retry-After=%q %q, want 503 with no Retry-After", target, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "graphReady false")
		if got := tel.snapshot().dispatches["graph_entities"][viaNative][outcomeLocal503]; got != 3 {
			t.Errorf("outcomeLocal503 = %d, want 3", got)
		}
	})
}

// TestGraphEntitiesAuthMatrix pins the full auth matrix with flag ON
// and flag OFF: shared-key local (0 core), foreign credentials relay
// explicitly on viaRelay (0 library), credential-less / junk cookie /
// empty apiKey get dest 401 (0 core, 0 library), and the authorizer
// deny branch answers 403.
func TestGraphEntitiesAuthMatrix(t *testing.T) {
	t.Parallel()

	t.Run("flag ON auth matrix", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		tel := NewTelemetry(nil)
		srv, _, core, _ := graphEntitiesServer(t, library, true)
		srv.WithTelemetry(tel)
		handler := srv.Handler(DefaultV0Sunset)

		// Shared key -> local 200, zero core contact, allow observed.
		rec := serveGraphEntities(handler, graphEntitiesPath, "", nil)
		if rec.Code != http.StatusOK || core.hits != 0 || library.callCount() != 1 {
			t.Fatalf("shared-key = %d (core=%d lib=%d), want local 200", rec.Code, core.hits, library.callCount())
		}
		if snap := tel.snapshot(); snap.authorizer["graph_entities"][decisionAllow] != 1 || snap.authorizer["graph_entities"][decisionDeny] != 0 {
			t.Errorf("shared-key authorizer = %+v, want graph_entities allow=1 deny=0", snap.authorizer["graph_entities"])
		}

		// Foreign credentials -> explicit relay (viaRelay), 0 library calls.
		for name, headers := range map[string]map[string]string{
			"scoped bearer":    {"Authorization": "Bearer scoped-tok-123"},
			"oidc bearer":      {"Authorization": "Bearer eyJ.oidc.jwt"},
			"eshu_session":     {"Cookie": "eshu_session=sess_1"},
			"__Host_session":   {"Cookie": "__Host-eshu_session=sess_2"},
			"wrong shared key": {"Authorization": "Bearer wrong-key"},
		} {
			beforeCore := core.hits
			beforeLib := library.callCount()
			r := serveGraphEntities(handler, graphEntitiesPath, "", headers)
			if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"relayed":true`) {
				t.Errorf("%s = %d %q, want relayed 200", name, r.Code, r.Body.String())
			}
			if core.hits != beforeCore+1 || library.callCount() != beforeLib {
				t.Errorf("%s: core %d->%d lib %d->%d, want +1 core and 0 lib", name, beforeCore, core.hits, beforeLib, library.callCount())
			}
		}
		if got := tel.snapshot().dispatches["graph_entities"][viaRelay][outcomeCoreOK]; got != 5 {
			t.Errorf("viaRelay core_ok = %d, want 5", got)
		}

		// No credential / junk cookie -> dest 401, 0 core, 0 library.
		for name, headers := range map[string]map[string]string{
			"no credential": {"X-None": "1"},
			"junk cookie":   {"Cookie": "tracking=abc"},
		} {
			beforeCore := core.hits
			beforeLib := library.callCount()
			r := serveGraphEntities(handler, graphEntitiesPath, "", headers)
			if r.Code != http.StatusUnauthorized || core.hits != beforeCore || library.callCount() != beforeLib {
				t.Errorf("%s = %d (core=%d lib=%d), want local 401 with zero core/lib", name, r.Code, core.hits, library.callCount())
			}
		}
	})

	t.Run("empty apiKey fails closed 401", func(t *testing.T) {
		t.Parallel()
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		upstream := newLingerServer(t, core.handler())
		t.Cleanup(upstream.Close)
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer(upstream.URL, "").
			WithGraphEntitiesCompute(true).
			WithGraphEntitiesLibrary(library).
			WithGraphEntitiesGraphReady(true)
		rec := serveGraphEntities(srv.Handler(DefaultV0Sunset), graphEntitiesPath, "", nil)
		if rec.Code != http.StatusUnauthorized || core.hits != 0 || library.callCount() != 0 {
			t.Fatalf("empty key = %d (core=%d lib=%d), want 401 with zero core/lib", rec.Code, core.hits, library.callCount())
		}
	})

	t.Run("authorizer deny branch answers 403", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		srv, _, core, _ := graphEntitiesServer(t, &countingLibrary{body: `{"local":true}`}, true)
		srv.WithTelemetry(tel)
		rec := httptest.NewRecorder()
		srv.serveGraphEntitiesLocalAs(rec, w8bNarrowAuthedReq(http.MethodGet, graphEntitiesPath, ""), false)
		if rec.Code != http.StatusForbidden || core.hits != 0 {
			t.Fatalf("deny = %d (core=%d), want 403", rec.Code, core.hits)
		}
		snap := tel.snapshot()
		if snap.authorizer["graph_entities"][decisionDeny] != 1 || snap.dispatches["graph_entities"][viaNative][outcomeDenied] != 1 {
			t.Errorf("telemetry = %+v, want deny=1 and outcomeDenied=1", snap)
		}
	})
}

// TestGraphEntitiesFlagAndSiblingW8bNarrowRoutesUntouched pins flag
// parsing and proves that enabling ESHU_API_GRAPH_ENTITIES_COMPUTE
// leaves all 14 sibling w8bNarrowWave routes forwarding to core.
func TestGraphEntitiesFlagAndSiblingW8bNarrowRoutesUntouched(t *testing.T) {
	t.Parallel()

	if GraphEntitiesComputeEnvVar != "ESHU_API_GRAPH_ENTITIES_COMPUTE" {
		t.Fatalf("env var = %q", GraphEntitiesComputeEnvVar)
	}
	for raw, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false,
		"1": true, "true": true, " TRUE ": true, "\t1\n": true,
	} {
		got := GraphEntitiesComputeEnabled(func(k string) string {
			if k == GraphEntitiesComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("GraphEntitiesComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
	if s := NewServer("http://core.invalid", skeletonTestKey); s.graphEntitiesRequestBudget() != GraphEntitiesRequestBudget {
		t.Fatalf("default budget = %v, want %v", s.graphEntitiesRequestBudget(), GraphEntitiesRequestBudget)
	} else if s.WithGraphEntitiesBudget(5 * time.Second); s.graphEntitiesRequestBudget() != 5*time.Second {
		t.Fatalf("custom budget = %v, want 5s", s.graphEntitiesRequestBudget())
	}
	if GraphEntitiesRequestBudget != dispatchTimeout {
		t.Fatalf("GraphEntitiesRequestBudget = %v, want dispatchTimeout %v", GraphEntitiesRequestBudget, dispatchTimeout)
	}

	// All 14 sibling w8bNarrowWave routes stay on the core forward.
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := graphEntitiesServer(t, library, true)
	siblings := 0
	for _, entry := range w8bNarrowWave {
		if entry.Path == graphEntitiesPath {
			continue
		}
		siblings++
		before := core.hits
		reqPath := strings.ReplaceAll(entry.Path, "{incident_id}", "inc-1")
		body := ""
		if entry.Method == http.MethodPost {
			body = `{}`
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, w8bNarrowAuthedReq(entry.Method, reqPath, body))
		if rec.Code != http.StatusOK || core.hits != before+1 || library.callCount() != 0 {
			t.Errorf("sibling %s %s: status=%d core=%d->%d lib=%d, want core forward untouched",
				entry.Method, entry.Path, rec.Code, before, core.hits, library.callCount())
		}
	}
	if siblings != 14 {
		t.Fatalf("checked %d sibling routes, want 14", siblings)
	}
}
