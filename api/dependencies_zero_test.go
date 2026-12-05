// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Dependencies zero-core proof (eshu-hq/eshu-api#212; census
// docs/decisions/dependencies-census.md):
//   1. Static AST census (TestZeroCore_DependenciesClaim) proving
//      Server.serveDependenciesLocal reaches no core sink.
//   2. Runtime P-READ proof through the real pinned coreserve library
//      over the production graphread QueryRunner: exactly 1 Neo4j read
//      span, 0 Postgres spans, 0 core calls, credential-less silence.
//   3. http.DefaultTransport tripwire + stubCore 0 hits on real serve.
//   4. Positive control proving the counter fires when flag is OFF.
// Plus: recorded-statement Cypher write-scanner corpus for unanchored
// ForwardCypher, anchored ForwardCypher, and reverseCypher; fail-closed
// 503 matrix; auth matrix (foreign relay vs dest 401); flag-OFF identity;
// and proof that all 14 sibling w8bNarrowWave routes remain untouched.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestZeroCore_DependenciesClaim is the static AST zero-core claim for
// GET /api/v0/dependencies under the shared-key class.
func TestZeroCore_DependenciesClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{
			Pattern:    "GET /api/v0/dependencies",
			Handler:    "Server.serveDependenciesLocal",
			Credential: "shared-key",
		},
	})
}

// TestDependenciesProofRead is the runtime P-READ proof: shared-key ON
// emits 1 Neo4j read span (0 Postgres spans, 0 core calls) for forward
// and reverse queries; credential-less callers answer 401 with 0 spans
// and 0 core calls.
func TestDependenciesProofRead(t *testing.T) {
	t.Parallel()

	library := depsSeededMux(t, &depsGraphFake{})
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithDependenciesCompute(true).
		WithDependenciesLibrary(library).
		WithDependenciesGraphReady(true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	cases := []ProofCase{
		{
			Name:         "forward unanchored local success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: dependenciesPath + "?limit=10", Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1},
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 0, Max: 0},
			},
		},
		{
			Name:         "reverse anchored local success",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: dependenciesPath + "?direction=reverse&package=tslib&limit=10", Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1},
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 0, Max: 0},
			},
		},
		{
			Name:         "credential-less silence",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: dependenciesPath + "?limit=10", Credential: "missing"}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	}
	RunProof(t, handler, counter, rec, cases)
	for _, span := range rec.Snapshot() {
		if span.System == StoreSystemPostgreSQL {
			t.Errorf("unexpected PostgreSQL span on Neo4j-only dependencies lane: %+v", span)
		}
		if span.System == StoreSystemNeo4j && span.Name != graphread.ImpactSpanName {
			t.Errorf("neo4j span name = %q, want %q", span.Name, graphread.ImpactSpanName)
		}
	}
}

// TestDependenciesOnUsesNoDefaultClient installs the http.DefaultTransport
// tripwire alongside stubCore and CoreCallCounter on real library serves.
// Not parallel: mutates http.DefaultTransport.
func TestDependenciesOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := depsSeededMux(t, &depsGraphFake{})
	_, handler, core, counter := depsServer(t, library, true)
	for _, target := range []string{
		dependenciesPath,
		dependenciesPath + "?direction=forward&package=@eshu/core&ecosystem=npm&limit=10",
		dependenciesPath + "?direction=reverse&package=tslib&limit=10",
	} {
		rec := serveDeps(handler, target, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultTransport calls = %d, want 0", target, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", target, core.hits)
		}
	}
	counter.AssertZero(t, "dependencies real-library serve")
}

// TestDependenciesProofPositiveControl pins that the zero-core counter is
// live: flipping the flag OFF on the same server forwards to core (1 hit)
// while leaving the library untouched.
func TestDependenciesProofPositiveControl(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, _, core, counter := depsServer(t, library, true)
	srv.WithDependenciesCompute(false)
	handler := srv.Handler(DefaultV0Sunset)

	rec := serveDeps(handler, dependenciesPath+"?limit=10", "", nil)
	if rec.Code != http.StatusOK || counter.Calls() != 1 || core.hits != 1 || library.callCount() != 0 {
		t.Fatalf("OFF = %d (counter=%d core=%d library=%d), want 200 with 1 core forward and 0 library calls",
			rec.Code, counter.Calls(), core.hits, library.callCount())
	}
}

// TestDependenciesCypherJoinsScannerCorpus drives the real pinned handler
// across unanchored ForwardCypher, anchored ForwardCypher, and reverseCypher
// and proves every recorded statement scans clean under graphread.WriteFindings.
func TestDependenciesCypherJoinsScannerCorpus(t *testing.T) {
	t.Parallel()

	fake := &depsGraphFake{}
	_, handler, _, counter := depsServer(t, depsSeededMux(t, fake), true)

	for _, target := range []string{
		dependenciesPath + "?limit=10",
		dependenciesPath + "?direction=forward&package=@eshu/core&ecosystem=npm&after_name=chalk&after_edge=edge-1&limit=10",
		dependenciesPath + "?direction=reverse&package=tslib&ecosystem=npm&after_name=pkg:npm/@eshu/core&after_edge=edge-2&limit=10",
	} {
		rec := serveDeps(handler, target, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
	}

	stmts := fake.statements()
	if len(stmts) != 3 {
		t.Fatalf("recorded %d statements, want 3 (unanchored forward, anchored forward, reverse)", len(stmts))
	}
	var sawUnanchoredFwd, sawAnchoredFwd, sawReverse bool
	for _, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); findings != nil {
			t.Errorf("statement returned write findings %v:\n%s", findings, stmt)
		}
		switch {
		case strings.HasPrefix(stmt, "MATCH (src:Package)-[:HAS_VERSION]"):
			sawUnanchoredFwd = true
		case strings.HasPrefix(stmt, "MATCH (src:Package {normalized_name: $package})-[:HAS_VERSION]"):
			sawAnchoredFwd = true
		case strings.HasPrefix(stmt, "MATCH (target:Package {normalized_name: $package})<-[:DEPENDS_ON_PACKAGE]"):
			sawReverse = true
		}
	}
	if !sawUnanchoredFwd || !sawAnchoredFwd || !sawReverse {
		t.Errorf("corpus coverage unanchoredFwd=%v anchoredFwd=%v reverse=%v, want all true",
			sawUnanchoredFwd, sawAnchoredFwd, sawReverse)
	}
	counter.AssertZero(t, "dependencies cypher scanner corpus")
}

// TestDependenciesFailClosed503 pins every fail-closed branch: unconfigured
// core origin (s.core == nil), nil library, !graphReady (both exact path
// and trailing-slash twin), and the authorizer deny branch (403).
func TestDependenciesFailClosed503(t *testing.T) {
	t.Parallel()

	t.Run("core nil", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		tel := NewTelemetry(nil)
		srv := NewServer("", skeletonTestKey).
			WithTelemetry(tel).
			WithDependenciesCompute(true).
			WithDependenciesLibrary(library).
			WithDependenciesGraphReady(true)
		rec := serveDeps(srv.Handler(DefaultV0Sunset), dependenciesPath, "", nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d %q, want 503", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != "" {
			t.Errorf("Retry-After = %q, want empty", rec.Header().Get("Retry-After"))
		}
		if library.callCount() != 0 {
			t.Errorf("library calls = %d, want 0", library.callCount())
		}
		if got := tel.snapshot().dispatches["dependencies"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("outcomeLocal503 = %d, want 1", got)
		}
	})

	t.Run("library nil", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		srv, _, core, counter := depsServer(t, nil, true)
		srv.WithTelemetry(tel)
		rec := serveDeps(srv.Handler(DefaultV0Sunset), dependenciesPath, "", nil)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "dependencies compute is not configured") {
			t.Fatalf("status = %d %q, want local not-configured 503", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != "" {
			t.Errorf("Retry-After = %q, want empty", rec.Header().Get("Retry-After"))
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "dependencies nil library")
		if got := tel.snapshot().dispatches["dependencies"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("outcomeLocal503 = %d, want 1", got)
		}
	})

	t.Run("graph not ready", func(t *testing.T) {
		t.Parallel()
		for _, target := range []string{dependenciesPath, dependenciesPath + "/"} {
			library := &countingLibrary{body: `{"local":true}`}
			tel := NewTelemetry(nil)
			srv, _, core, counter := depsServer(t, library, false)
			srv.WithTelemetry(tel)
			rec := serveDeps(srv.Handler(DefaultV0Sunset), target, "", nil)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "dependencies compute is not configured") {
				t.Errorf("%s: status = %d %q, want local not-configured 503", target, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s: Retry-After = %q, want empty", target, rec.Header().Get("Retry-After"))
			}
			if library.callCount() != 0 || core.hits != 0 {
				t.Errorf("%s: library=%d core=%d, want 0 and 0", target, library.callCount(), core.hits)
			}
			counter.AssertZero(t, "dependencies !graphReady "+target)
			if got := tel.snapshot().dispatches["dependencies"][viaNative][outcomeLocal503]; got != 1 {
				t.Errorf("%s: outcomeLocal503 = %d, want 1", target, got)
			}
		}
	})

	t.Run("authorizer deny branch", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		tel := NewTelemetry(nil)
		srv, _, core, counter := depsServer(t, library, true)
		srv.WithTelemetry(tel)
		rec := httptest.NewRecorder()
		srv.serveDependenciesLocalAs(rec, authedRequest(http.MethodGet, dependenciesPath), false)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), w8bNarrowFamilyDenyMessage) {
			t.Fatalf("deny status = %d %q, want 403 %q", rec.Code, rec.Body.String(), w8bNarrowFamilyDenyMessage)
		}
		if library.callCount() != 0 || core.hits != 0 {
			t.Errorf("library=%d core=%d, want 0 and 0", library.callCount(), core.hits)
		}
		counter.AssertZero(t, "dependencies authorizer deny")
		snap := tel.snapshot()
		if snap.authorizer["dependencies"][decisionDeny] != 1 || snap.dispatches["dependencies"][viaNative][outcomeDenied] != 1 {
			t.Errorf("telemetry deny=%d outcomeDenied=%d, want 1 and 1",
				snap.authorizer["dependencies"][decisionDeny], snap.dispatches["dependencies"][viaNative][outcomeDenied])
		}
	})
}

// TestDependenciesFlagOnAuthMatrix pins the W8b-narrow auth matrix with
// ESHU_API_DEPENDENCIES_COMPUTE ON: foreign credentials relay explicitly
// (viaRelay), unauth/junk cookie/empty apiKey get local 401 with zero core
// contact and zero library contact.
func TestDependenciesFlagOnAuthMatrix(t *testing.T) {
	t.Parallel()

	t.Run("foreign credentials relay", func(t *testing.T) {
		t.Parallel()
		for name, headers := range map[string]map[string]string{
			"scoped bearer":       {"Authorization": "Bearer eshu_tok_scoped"},
			"oidc bearer":         {"Authorization": "Bearer eyJ.oidc.jwt"},
			"session cookie":      {"Cookie": "eshu_session=sess_123"},
			"host session cookie": {"Cookie": "__Host-eshu_session=sess_456"},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				library := &countingLibrary{body: `{"local":true}`}
				tel := NewTelemetry(nil)
				srv, _, core, _ := depsServer(t, library, true)
				srv.WithTelemetry(tel)
				rec := serveDeps(srv.Handler(DefaultV0Sunset), dependenciesPath+"?limit=5", "", headers)
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Fatalf("%s: status = %d %q, want relayed 200", name, rec.Code, rec.Body.String())
				}
				if core.hits != 1 || library.callCount() != 0 {
					t.Errorf("%s: core=%d library=%d, want 1 and 0", name, core.hits, library.callCount())
				}
				if got := tel.snapshot().dispatches["dependencies"][viaRelay][outcomeCoreOK]; got != 1 {
					t.Errorf("%s: viaRelay core_ok = %d, want 1", name, got)
				}
			})
		}
	})

	t.Run("unauth and junk cookie get local 401", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		_, handler, core, counter := depsServer(t, library, true)
		for name, headers := range map[string]map[string]string{
			"no credential": {"X-Test": "1"},
			"junk cookie":   {"Cookie": "tracking=abc"},
		} {
			rec := serveDeps(handler, dependenciesPath, "", headers)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s: status = %d %q, want 401", name, rec.Code, rec.Body.String())
			}
		}
		if core.hits != 0 || library.callCount() != 0 {
			t.Errorf("core=%d library=%d, want 0 and 0", core.hits, library.callCount())
		}
		counter.AssertZero(t, "dependencies unauth 401")
	})

	t.Run("empty apiKey fails closed 401", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		upstream := newLingerServer(t, core.handler())
		t.Cleanup(upstream.Close)
		srv := NewServer(upstream.URL, "").
			WithDependenciesCompute(true).
			WithDependenciesLibrary(library).
			WithDependenciesGraphReady(true)
		counter := InstallCoreCallCounter(srv)
		rec := serveDeps(srv.Handler(DefaultV0Sunset), dependenciesPath, "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("empty apiKey status = %d %q, want 401", rec.Code, rec.Body.String())
		}
		if core.hits != 0 || library.callCount() != 0 {
			t.Errorf("core=%d library=%d, want 0 and 0", core.hits, library.callCount())
		}
		counter.AssertZero(t, "dependencies empty apiKey 401")
	})
}

// TestDependenciesFlagOnLeavesSiblingsUntouched pins that flipping
// ESHU_API_DEPENDENCIES_COMPUTE ON affects only GET /api/v0/dependencies
// and leaves all 14 sibling w8bNarrowWave routes forwarding to core.
func TestDependenciesFlagOnLeavesSiblingsUntouched(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, _ := depsServer(t, library, true)

	siblings := 0
	for _, entry := range w8bNarrowWave {
		if entry.Path == dependenciesPath {
			continue
		}
		siblings++
		reqPath := strings.ReplaceAll(entry.Path, "{incident_id}", "inc-42")
		reqBody := ""
		if entry.Method == http.MethodPost {
			reqBody = `{}`
		}
		before := core.hits
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, w8bNarrowAuthedReq(entry.Method, reqPath, reqBody))
		if rec.Code != http.StatusOK || core.hits != before+1 {
			t.Errorf("sibling %s %s: status=%d core hits %d->%d, want 200 and +1 core hit",
				entry.Method, entry.Path, rec.Code, before, core.hits)
		}
	}
	if siblings != 14 {
		t.Fatalf("checked %d sibling w8bNarrowWave routes, want 14", siblings)
	}
	if library.callCount() != 0 {
		t.Errorf("dependencies library called %d times by sibling routes, want 0", library.callCount())
	}
}

// TestDependenciesCallerDeadlineAndCancelPolicy pins the WithCoreCallerDeadline
// classification contract end to end through the dependencies lane:
// (a) an expired caller/handler deadline returns core's fixed 500 (not 504
// and not the seam's 503), (b) server-side ErrGraphReadDeadline returns 504,
// and (c) client cancellation returns 499 — all with zero core contact.
func TestDependenciesCallerDeadlineAndCancelPolicy(t *testing.T) {
	t.Parallel()

	t.Run("expired caller deadline returns core 500", func(t *testing.T) {
		t.Parallel()
		srv, _, core, counter := depsServer(t, depsSeededMux(t, &depsGraphFake{block: true}), true)
		srv.WithDependenciesBudget(50 * time.Millisecond)
		handler := srv.Handler(DefaultV0Sunset)

		start := time.Now()
		rec := serveDeps(handler, dependenciesPath+"?limit=10", "", nil)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "dependency graph read failed") {
			t.Fatalf("expired budget in graph leg = %d %q, want core fixed 500", rec.Code, rec.Body.String())
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("returned after %v, want short caller deadline to stop graph leg", elapsed)
		}

		// Also pin a plain caller-supplied context deadline shorter than the seam budget.
		srv2, handler2, core2, counter2 := depsServer(t, depsSeededMux(t, &depsGraphFake{block: true}), true)
		_ = srv2
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		req := authedRequest(http.MethodGet, dependenciesPath+"?limit=10").WithContext(ctx)
		rec2 := httptest.NewRecorder()
		handler2.ServeHTTP(rec2, req)
		if rec2.Code != http.StatusInternalServerError || !strings.Contains(rec2.Body.String(), "dependency graph read failed") {
			t.Fatalf("expired caller context = %d %q, want core fixed 500", rec2.Code, rec2.Body.String())
		}
		if core.hits != 0 || core2.hits != 0 {
			t.Errorf("core hits = (%d, %d), want (0, 0)", core.hits, core2.hits)
		}
		counter.AssertZero(t, "dependencies expired budget 500")
		counter2.AssertZero(t, "dependencies expired caller deadline 500")
	})

	t.Run("server-side ErrGraphReadDeadline returns 504", func(t *testing.T) {
		t.Parallel()
		deadlineErr := &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}
		_, handler, core, counter := depsServer(t, depsSeededMux(t, &depsGraphFake{err: deadlineErr}), true)
		rec := serveDeps(handler, dependenciesPath+"?limit=10", "", nil)
		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("server-side deadline = %d %q, want 504", rec.Code, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "dependencies server-side deadline 504")
	})

	t.Run("client cancellation returns 499", func(t *testing.T) {
		t.Parallel()
		_, handler, core, counter := depsServer(t, depsSeededMux(t, &depsGraphFake{block: true}), true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := authedRequest(http.MethodGet, dependenciesPath+"?limit=10").WithContext(ctx)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 499 {
			t.Fatalf("client cancel = %d %q, want 499", rec.Code, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "dependencies client cancel 499")
	})
}

// TestDependenciesComputeEnabledNilGetenv pins that a nil getenv falls
// back to os.Getenv. Not parallel: uses t.Setenv.
func TestDependenciesComputeEnabledNilGetenv(t *testing.T) {
	t.Setenv(DependenciesComputeEnvVar, "")
	if DependenciesComputeEnabled(nil) {
		t.Fatal("DependenciesComputeEnabled(nil) with unset env = true, want false")
	}
	t.Setenv(DependenciesComputeEnvVar, "true")
	if !DependenciesComputeEnabled(nil) {
		t.Fatal("DependenciesComputeEnabled(nil) with true env = false, want true")
	}
}
