// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Ecosystem zero-core static & runtime proofs, fail-closed 503 guards,
// auth matrix, flag parsing, and sibling "infra" D4 route isolation
// (epic #69, issues #219 GET /api/v0/ecosystem/overview and #407 POST
// /api/v0/ecosystem/graph-summary).

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestZeroCore_EcosystemClaim is the static AST zero-core proof for
// both #219 and #407: Server.serveEcosystemLocal reaches zero core sinks.
func TestZeroCore_EcosystemClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/ecosystem/overview", Handler: "Server.serveEcosystemLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/ecosystem/graph-summary", Handler: "Server.serveEcosystemLocal", Credential: "shared-key"},
	})
}

// TestEcosystemProofRead is the runtime P-READ proof: #219 emits 4
// Neo4j read spans (0 PG), #407 ecosystem-wide emits 4 Neo4j read spans
// (0 PG), and #407 repo-scoped emits 11 Neo4j read spans (0 PG), all
// named graphread.EcosystemSpanName, with zero core contact;
// credential-less callers answer 401 with zero spans and zero core calls.
func TestEcosystemProofRead(t *testing.T) {
	t.Parallel()

	library := ecosystemSeededMux(t, &ecosystemFake{})
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithEcosystemCompute(true).
		WithEcosystemLibrary(library).
		WithEcosystemGraphReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	cases := []ProofCase{
		{
			Name:         "overview local success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: ecosystemOverviewPath, Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 4, Max: 4},
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 0, Max: 0},
			},
		},
		{
			Name:         "graph-summary ecosystem-wide local success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: ecosystemGraphSummaryPath, Body: `{}`, Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 4, Max: 4},
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 0, Max: 0},
			},
		},
		{
			Name:         "graph-summary repo-scoped local success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: ecosystemGraphSummaryPath, Body: `{"repo_id":"repo-1","limit":5}`, Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 11, Max: 11},
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 0, Max: 0},
			},
		},
		{
			Name:         "overview credential-less silence",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: ecosystemOverviewPath, Credential: "missing"}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
		{
			Name:         "graph-summary credential-less silence",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: ecosystemGraphSummaryPath, Body: `{}`, Credential: "missing"}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	}
	RunProof(t, handler, counter, rec, cases)

	spans := rec.Snapshot()
	if len(spans) != 19 {
		t.Fatalf("total spans = %d, want 19 (4 + 4 + 11)", len(spans))
	}
	for _, span := range spans {
		if span.System != StoreSystemNeo4j || span.Operation != StoreOpRead || span.Name != graphread.EcosystemSpanName {
			t.Errorf("span = %+v, want neo4j read named %q", span, graphread.EcosystemSpanName)
		}
	}
}

// TestEcosystemOnUsesNoDefaultClient pins the runtime zero-core claim
// with an http.DefaultTransport tripwire. Not parallel: swaps
// http.DefaultTransport.
func TestEcosystemOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := ecosystemSeededMux(t, &ecosystemFake{})
	_, handler, core, counter := ecosystemServer(t, library, true)
	for _, tc := range []struct{ method, target, body string }{
		{http.MethodGet, ecosystemOverviewPath, ""},
		{http.MethodPost, ecosystemGraphSummaryPath, `{}`},
		{http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-1","limit":5}`},
	} {
		rec := serveEcosystem(handler, tc.method, tc.target, tc.body, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d %q, want 200", tc.method, tc.target, rec.Code, rec.Body.String())
		}
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Fatalf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "ecosystem default transport tripwire")
}

// TestEcosystemFailClosed503NeverPanics proves the critical nil-graph
// panic trap in getEcosystemOverview is closed: s.core == nil,
// library == nil, and !graphReady (even over a real Graph:nil coreserve
// mux) all fail closed with local 503, no Retry-After, outcomeLocal503,
// and zero core hits on both #219 and #407.
func TestEcosystemFailClosed503NeverPanics(t *testing.T) {
	t.Parallel()

	probes := []struct{ method, target, body string }{
		{http.MethodGet, ecosystemOverviewPath, ""},
		{http.MethodPost, ecosystemGraphSummaryPath, `{}`},
		{http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-1"}`},
	}

	t.Run("core origin nil", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		srv := NewServer("", skeletonTestKey).
			WithTelemetry(tel).
			WithEcosystemCompute(true).
			WithEcosystemLibrary(&countingLibrary{body: `{"ok":true}`}).
			WithEcosystemGraphReady(true)
		handler := srv.Handler(DefaultV0Sunset)
		for _, p := range probes {
			rec := serveEcosystem(handler, p.method, p.target, p.body, "", nil)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s %s: %d Retry-After=%q %q, want 503 no Retry-After", p.method, p.target, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
		}
		if got := tel.snapshot().dispatches["infra"][viaNative][outcomeLocal503]; got != uint64(len(probes)) {
			t.Errorf("infra outcomeLocal503 = %d, want %d", got, len(probes))
		}
	})

	t.Run("library nil", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		srv, _, core, counter := ecosystemServer(t, nil, true)
		srv.WithTelemetry(tel)
		handler := srv.Handler(DefaultV0Sunset)
		for _, p := range probes {
			rec := serveEcosystem(handler, p.method, p.target, p.body, "", nil)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s %s: %d Retry-After=%q %q, want 503 no Retry-After", p.method, p.target, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "library nil")
		if got := tel.snapshot().dispatches["infra"][viaNative][outcomeLocal503]; got != uint64(len(probes)) {
			t.Errorf("infra outcomeLocal503 = %d, want %d", got, len(probes))
		}
	})

	t.Run("graphReady false over real nil-Graph coreserve mux never panics", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		nilGraphMux := ecosystemSeededMux(t, nil)
		srv, _, core, counter := ecosystemServer(t, nilGraphMux, false)
		srv.WithTelemetry(tel)
		handler := srv.Handler(DefaultV0Sunset)
		for _, p := range probes {
			rec := serveEcosystem(handler, p.method, p.target, p.body, "", nil)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s %s: %d Retry-After=%q %q, want 503 no Retry-After", p.method, p.target, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "graphReady false")
		if got := tel.snapshot().dispatches["infra"][viaNative][outcomeLocal503]; got != uint64(len(probes)) {
			t.Errorf("infra outcomeLocal503 = %d, want %d", got, len(probes))
		}
	})
}

// TestEcosystemAuthMatrix pins the full auth matrix for both #219 and
// #407: shared-key local (0 core), foreign bearer and session cookie
// relay explicitly on viaRelay (0 library), credential-less / junk
// cookie / empty apiKey get dest 401 (0 core, 0 library), and
// allScopes=false answers 403 with d4FamilyDenyMessage.
func TestEcosystemAuthMatrix(t *testing.T) {
	t.Parallel()

	routes := []struct{ method, target, body string }{
		{http.MethodGet, ecosystemOverviewPath, ""},
		{http.MethodPost, ecosystemGraphSummaryPath, `{}`},
	}

	t.Run("flag ON auth matrix", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		tel := NewTelemetry(nil)
		srv, _, core, _ := ecosystemServer(t, library, true)
		srv.WithTelemetry(tel)
		handler := srv.Handler(DefaultV0Sunset)

		for _, rt := range routes {
			rec := serveEcosystem(handler, rt.method, rt.target, rt.body, "", nil)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"local":true`) {
				t.Fatalf("shared-key %s %s = %d %q, want local 200", rt.method, rt.target, rec.Code, rec.Body.String())
			}
		}
		if core.hits != 0 || library.callCount() != int64(len(routes)) {
			t.Fatalf("after shared-key: core=%d lib=%d, want 0/%d", core.hits, library.callCount(), len(routes))
		}
		if snap := tel.snapshot(); snap.authorizer["infra"][decisionAllow] != uint64(len(routes)) || snap.authorizer["infra"][decisionDeny] != 0 {
			t.Errorf("authorizer = %+v, want infra allow=%d deny=0", snap.authorizer["infra"], len(routes))
		}

		foreignCreds := map[string]map[string]string{
			"scoped bearer":    {"Authorization": "Bearer sc_scoped_123"},
			"oidc bearer":      {"Authorization": "Bearer eyJ.oidc.jwt"},
			"eshu_session":     {"Cookie": "eshu_session=sess_1"},
			"__Host_session":   {"Cookie": "__Host-eshu_session=sess_2"},
			"wrong shared key": {"Authorization": "Bearer wrong-key"},
		}
		for _, rt := range routes {
			for name, hdrs := range foreignCreds {
				beforeCore := core.hits
				beforeLib := library.callCount()
				rec := serveEcosystem(handler, rt.method, rt.target, rt.body, "", hdrs)
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Errorf("%s %s (%s) = %d %q, want relayed 200", rt.method, rt.target, name, rec.Code, rec.Body.String())
				}
				if core.hits != beforeCore+1 || library.callCount() != beforeLib {
					t.Errorf("%s %s (%s): core %d->%d lib %d->%d, want +1 core 0 lib", rt.method, rt.target, name, beforeCore, core.hits, beforeLib, library.callCount())
				}
			}
		}
		wantRelay := uint64(len(routes) * len(foreignCreds))
		if got := tel.snapshot().dispatches["infra"][viaRelay][outcomeCoreOK]; got != wantRelay {
			t.Errorf("infra viaRelay core_ok = %d, want %d", got, wantRelay)
		}

		for _, rt := range routes {
			for name, hdrs := range map[string]map[string]string{
				"no credential": {"X-None": "1"},
				"junk cookie":   {"Cookie": "tracking=abc"},
			} {
				beforeCore := core.hits
				beforeLib := library.callCount()
				rec := serveEcosystem(handler, rt.method, rt.target, rt.body, "", hdrs)
				if rec.Code != http.StatusUnauthorized || core.hits != beforeCore || library.callCount() != beforeLib {
					t.Errorf("%s %s (%s) = %d (core=%d lib=%d), want local 401 zero core/lib", rt.method, rt.target, name, rec.Code, core.hits, library.callCount())
				}
			}
		}
	})

	t.Run("empty apiKey fails closed 401", func(t *testing.T) {
		t.Parallel()
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		upstream := newLingerServer(t, core.handler())
		t.Cleanup(upstream.Close)
		library := &countingLibrary{body: `{"local":true}`}
		handler := NewServer(upstream.URL, "").
			WithEcosystemCompute(true).
			WithEcosystemLibrary(library).
			WithEcosystemGraphReady(true).
			Handler(DefaultV0Sunset)
		for _, rt := range routes {
			rec := serveEcosystem(handler, rt.method, rt.target, rt.body, "", nil)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("empty key %s %s = %d, want 401", rt.method, rt.target, rec.Code)
			}
		}
		if core.hits != 0 || library.callCount() != 0 {
			t.Fatalf("empty key: core=%d lib=%d, want 0/0", core.hits, library.callCount())
		}
	})

	t.Run("authorizer deny branch answers 403", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		library := &countingLibrary{body: `{"local":true}`}
		srv, _, core, _ := ecosystemServer(t, library, true)
		srv.WithTelemetry(tel)
		for _, rt := range routes {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(rt.method, rt.target, strings.NewReader(rt.body))
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			srv.serveEcosystemLocalAs(rec, req, false)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), d4FamilyDenyMessage) {
				t.Errorf("deny %s %s = %d %q, want 403 %q", rt.method, rt.target, rec.Code, rec.Body.String(), d4FamilyDenyMessage)
			}
		}
		if core.hits != 0 || library.callCount() != 0 {
			t.Fatalf("deny: core=%d lib=%d, want 0/0", core.hits, library.callCount())
		}
		snap := tel.snapshot()
		if snap.authorizer["infra"][decisionDeny] != uint64(len(routes)) || snap.dispatches["infra"][viaNative][outcomeDenied] != uint64(len(routes)) {
			t.Errorf("telemetry = %+v, want infra deny=%d outcomeDenied=%d", snap, len(routes), len(routes))
		}
	})
}

// TestEcosystemFlagAndSiblingInfraRoutesUntouched pins flag parsing,
// budget default/override/reset, and proves that enabling
// ESHU_API_ECOSYSTEM_COMPUTE leaves all 7 other "infra" d4Wave routes
// keeping their existing waveComputeTerminal behavior
// (serveD4Terminated when their own flags are off).
func TestEcosystemFlagAndSiblingInfraRoutesUntouched(t *testing.T) {
	t.Parallel()

	if EcosystemComputeEnvVar != "ESHU_API_ECOSYSTEM_COMPUTE" {
		t.Fatalf("env var = %q", EcosystemComputeEnvVar)
	}
	for raw, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false,
		"1": true, "true": true, " TRUE ": true, "\t1\n": true,
	} {
		got := EcosystemComputeEnabled(func(k string) string {
			if k == EcosystemComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("EcosystemComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
	if EcosystemComputeEnabled(nil) {
		t.Error("EcosystemComputeEnabled(nil) = true in clean env, want false")
	}
	if s := NewServer("http://core.invalid", skeletonTestKey); s.ecosystemRequestBudget() != EcosystemRequestBudget {
		t.Fatalf("default budget = %v, want %v", s.ecosystemRequestBudget(), EcosystemRequestBudget)
	} else {
		s.WithEcosystemRequestBudget(5 * time.Second)
		if s.ecosystemRequestBudget() != 5*time.Second {
			t.Fatalf("custom budget = %v, want 5s", s.ecosystemRequestBudget())
		}
		s.WithEcosystemRequestBudget(0)
		if s.ecosystemRequestBudget() != EcosystemRequestBudget {
			t.Fatalf("restored budget = %v, want %v", s.ecosystemRequestBudget(), EcosystemRequestBudget)
		}
	}
	if EcosystemRequestBudget != dispatchTimeout {
		t.Fatalf("EcosystemRequestBudget = %v, want dispatchTimeout %v", EcosystemRequestBudget, dispatchTimeout)
	}

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := ecosystemServer(t, library, true)
	siblings := 0
	for _, entry := range d4Wave {
		if entry.Family != "infra" {
			continue
		}
		if (entry.Method == http.MethodGet && entry.Path == ecosystemOverviewPath) ||
			(entry.Method == http.MethodPost && entry.Path == ecosystemGraphSummaryPath) {
			continue
		}
		siblings++
		before := core.hits
		body := ""
		if entry.Method == http.MethodPost {
			body = `{}`
		}
		rec := serveEcosystem(handler, entry.Method, entry.Path, body, "", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) || core.hits != before+1 || library.callCount() != 0 {
			t.Errorf("sibling infra %s %s: status=%d core=%d->%d lib=%d, want core forward untouched",
				entry.Method, entry.Path, rec.Code, before, core.hits, library.callCount())
		}
	}
	if siblings != 7 {
		t.Fatalf("checked %d sibling infra d4Wave routes, want 7", siblings)
	}
}
