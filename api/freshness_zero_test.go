// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Freshness zero-core proof (Wave 2B Unit 2B-3; census
// docs/decisions/freshness-census.md):
//   1. Static AST census (TestZeroCore_FreshnessClaim) proving
//      Server.serveFreshnessLocal reaches no core sink for all three routes
//      (#226 changed-since, #227 generations, #228 services/changed-since).
//   2. Flag parsing + request budget pin (FreshnessRequestBudget == dispatchTimeout).
//   3. Fail-closed 503 matrix: core nil, library nil, !dbReady (beating 400
//      param validation), authorizer deny branch (403), and retryable budget
//      expiry 503 (Retry-After: 1).
//   4. Runtime P-READ proof over the pinned coreserve mux + read-span-wrapped
//      driver: >= 1 PostgreSQL read span, 0 Neo4j spans, 0 core calls on shared
//      key; foreign credentials relay; credential-less / junk cookie / empty
//      apiKey 401 cleanly; flag OFF forwards to core; http.DefaultTransport
//      tripwire fires zero outbound requests while flag ON.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func freshnessLocalServer(t *testing.T, library http.Handler, dbReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)

	srv := NewServer(upstream.URL, skeletonTestKey).
		WithFreshnessCompute(true).
		WithFreshnessComputeLibrary(library).
		WithFreshnessDBReady(dbReady)
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

func freshnessServe(handler http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if _, ok := headers["Authorization"]; !ok {
		if _, hasCookie := headers["Cookie"]; !hasCookie && len(headers) == 0 {
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		}
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestZeroCore_FreshnessClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{
			Pattern:    "GET " + freshnessChangedSincePath,
			Handler:    "Server.serveFreshnessLocal",
			Credential: "shared-key",
		},
		{
			Pattern:    "GET " + freshnessGenerationsPath,
			Handler:    "Server.serveFreshnessLocal",
			Credential: "shared-key",
		},
		{
			Pattern:    "GET " + freshnessServiceChangedSincePath,
			Handler:    "Server.serveFreshnessLocal",
			Credential: "shared-key",
		},
	})
}

func TestFreshnessComputeFlagAndBudget(t *testing.T) {
	if FreshnessComputeEnvVar != "ESHU_API_FRESHNESS_COMPUTE" {
		t.Fatalf("FreshnessComputeEnvVar = %q, want ESHU_API_FRESHNESS_COMPUTE", FreshnessComputeEnvVar)
	}
	if FreshnessRequestBudget != dispatchTimeout {
		t.Fatalf("FreshnessRequestBudget = %v, want dispatchTimeout %v", FreshnessRequestBudget, dispatchTimeout)
	}
	for raw, want := range map[string]bool{
		"":       false,
		"0":      false,
		"false":  false,
		"no":     false,
		"off":    false,
		"1":      true,
		"true":   true,
		" TRUE ": true,
		"\t1\n":  true,
	} {
		got := FreshnessComputeEnabled(func(k string) string {
			if k == FreshnessComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("FreshnessComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
	t.Setenv(FreshnessComputeEnvVar, "true")
	if !FreshnessComputeEnabled(nil) {
		t.Fatal("FreshnessComputeEnabled(nil) did not read process environment")
	}
}

func TestFreshnessComputeReadinessFailClosed(t *testing.T) {
	t.Parallel()

	t.Run("core nil", func(t *testing.T) {
		t.Parallel()
		lib := &countingLibrary{body: `{"local":true}`}
		tel := NewTelemetry(nil)
		srv := NewServer("", skeletonTestKey).
			WithTelemetry(tel).
			WithFreshnessCompute(true).
			WithFreshnessComputeLibrary(lib).
			WithFreshnessDBReady(true)
		rec := freshnessServe(srv.Handler(DefaultV0Sunset), http.MethodGet, freshnessGenerationsPath, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d %q, want 503", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != "" {
			t.Errorf("Retry-After = %q, want empty", rec.Header().Get("Retry-After"))
		}
		if lib.callCount() != 0 {
			t.Errorf("library calls = %d, want 0", lib.callCount())
		}
		if got := tel.snapshot().dispatches["freshness"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("outcomeLocal503 = %d, want 1", got)
		}
	})

	t.Run("library nil", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		srv, handler, core, counter := freshnessLocalServer(t, nil, true)
		srv.WithTelemetry(tel)
		for _, path := range []string{
			freshnessChangedSincePath,
			freshnessChangedSincePath + "/",
			freshnessGenerationsPath,
			freshnessServiceChangedSincePath,
		} {
			rec := freshnessServe(handler, http.MethodGet, path, nil)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "freshness compute is not configured") {
				t.Errorf("%s: status = %d %q, want local not-configured 503", path, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s: Retry-After = %q, want empty", path, rec.Header().Get("Retry-After"))
			}
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "freshness nil library")
		if got := tel.snapshot().dispatches["freshness"][viaNative][outcomeLocal503]; got != 4 {
			t.Errorf("outcomeLocal503 = %d, want 4", got)
		}
	})

	t.Run("db not ready beats param 400 across all three routes", func(t *testing.T) {
		t.Parallel()
		// Intentionally omit required query parameters (which upstream would
		// reject as 400 before checking h.ChangedSince == nil) and verify
		// !dbReady fails closed with 503 BEFORE reaching the coreserve mux.
		for _, path := range []string{
			freshnessChangedSincePath,
			freshnessChangedSincePath + "?limit=bad",
			freshnessGenerationsPath + "?status=bogus",
			freshnessServiceChangedSincePath,
			freshnessServiceChangedSincePath + "/",
		} {
			lib := &countingLibrary{body: `{"local":true}`}
			tel := NewTelemetry(nil)
			srv, handler, core, counter := freshnessLocalServer(t, lib, false)
			srv.WithTelemetry(tel)
			rec := freshnessServe(handler, http.MethodGet, path, nil)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "freshness compute is not configured") {
				t.Errorf("%s: status = %d %q, want local 503", path, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s: Retry-After = %q, want empty", path, rec.Header().Get("Retry-After"))
			}
			if lib.callCount() != 0 || core.hits != 0 {
				t.Errorf("%s: lib=%d core=%d, want 0 and 0", path, lib.callCount(), core.hits)
			}
			counter.AssertZero(t, "freshness !dbReady "+path)
		}
	})

	t.Run("authorizer deny branch", func(t *testing.T) {
		t.Parallel()
		lib := &countingLibrary{body: `{"local":true}`}
		tel := NewTelemetry(nil)
		srv, _, core, counter := freshnessLocalServer(t, lib, true)
		srv.WithTelemetry(tel)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, freshnessChangedSincePath, nil)
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		srv.serveFreshnessLocalAs(rec, req, false)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), freshnessFamilyDenyMessage) {
			t.Fatalf("deny = %d %q, want 403 %q", rec.Code, rec.Body.String(), freshnessFamilyDenyMessage)
		}
		if lib.callCount() != 0 || core.hits != 0 {
			t.Errorf("lib=%d core=%d, want 0 and 0", lib.callCount(), core.hits)
		}
		counter.AssertZero(t, "freshness deny")
		snap := tel.snapshot()
		if snap.authorizer["freshness"][decisionDeny] != 1 || snap.dispatches["freshness"][viaNative][outcomeDenied] != 1 {
			t.Errorf("telemetry deny=%d outcomeDenied=%d, want 1 and 1",
				snap.authorizer["freshness"][decisionDeny], snap.dispatches["freshness"][viaNative][outcomeDenied])
		}
	})

	t.Run("budget expiry returns retryable 503", func(t *testing.T) {
		t.Parallel()
		blocking := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		})
		tel := NewTelemetry(nil)
		srv, handler, core, counter := freshnessLocalServer(t, blocking, true)
		srv.WithTelemetry(tel).WithFreshnessBudget(15 * time.Millisecond)
		rec := freshnessServe(handler, http.MethodGet, freshnessGenerationsPath, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("budget expiry status = %d %q, want 503", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != "1" {
			t.Errorf("Retry-After = %q, want 1", rec.Header().Get("Retry-After"))
		}
		if !strings.Contains(rec.Body.String(), freshnessBudgetMessage) {
			t.Errorf("body = %q, want %q", rec.Body.String(), freshnessBudgetMessage)
		}
		if !strings.Contains(rec.Body.String(), reasonTimeout) {
			t.Errorf("body = %q, want reason %q", rec.Body.String(), reasonTimeout)
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "freshness budget expiry")
		snap := tel.snapshot()
		if snap.dispatches["freshness"][viaNative][outcomeLocalRetryable] != 1 {
			t.Errorf("outcomeLocalRetryable = %d, want 1", snap.dispatches["freshness"][viaNative][outcomeLocalRetryable])
		}
	})
}

func TestFreshnessProofReadAndAuthMatrix(t *testing.T) {
	t.Parallel()

	t.Run("runtime P-READ over real coreserve mux", func(t *testing.T) {
		t.Parallel()
		db, _ := openFreshnessScriptedDB(t, freshnessScriptedConfig{})
		lib := buildFreshnessTestMux(t, db, "")
		srv := NewServer("http://core.invalid", skeletonTestKey).
			WithFreshnessCompute(true).
			WithFreshnessComputeLibrary(lib).
			WithFreshnessDBReady(true)
		counter := InstallCoreCallCounter(srv)
		rec := &RecordingStoreSpans{}
		handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

		cases := []ProofCase{
			{
				Name:         "changed-since local success",
				Kind:         ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodGet, Path: freshnessChangedSincePath + "?scope_id=scope-1&since_generation_id=gen-1", Credential: "valid"}},
				WantStatuses: []int{http.StatusOK},
				WantSpans: []StoreSpanExpectation{
					{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 10},
					{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 0, Max: 0},
				},
			},
			{
				Name:         "generations local success",
				Kind:         ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodGet, Path: freshnessGenerationsPath + "?limit=5", Credential: "valid"}},
				WantStatuses: []int{http.StatusOK},
				WantSpans: []StoreSpanExpectation{
					{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 5},
					{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 0, Max: 0},
				},
			},
			{
				Name:         "services changed-since local success",
				Kind:         ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodGet, Path: freshnessServiceChangedSincePath + "?service_id=svc-1&since_generation_id=sg-1", Credential: "valid"}},
				WantStatuses: []int{http.StatusOK},
				WantSpans: []StoreSpanExpectation{
					{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 20},
					{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 0, Max: 0},
				},
			},
			{
				Name:         "credential-less silence",
				Kind:         ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodGet, Path: freshnessChangedSincePath + "?scope_id=scope-1&since_generation_id=gen-1", Credential: "missing"}},
				WantStatuses: []int{http.StatusUnauthorized},
			},
		}
		RunProof(t, handler, counter, rec, cases)

		// Positive control: flag OFF forwards to core.
		srvOff, handlerOff, coreOff, offCounter := freshnessLocalServer(t, lib, true)
		srvOff.WithFreshnessCompute(false)
		recOff := freshnessServe(handlerOff, http.MethodGet, freshnessChangedSincePath, nil)
		if recOff.Code != http.StatusOK || !strings.Contains(recOff.Body.String(), `"relayed":true`) {
			t.Fatalf("flag OFF status = %d %q, want 200 core forward", recOff.Code, recOff.Body.String())
		}
		if coreOff.hits != 1 || offCounter.Calls() != 1 {
			t.Fatalf("flag OFF coreHits=%d counter=%d, want 1 and 1", coreOff.hits, offCounter.Calls())
		}
	})

	t.Run("foreign credentials relay and unauth or junk cookie 401", func(t *testing.T) {
		t.Parallel()
		for name, headers := range map[string]map[string]string{
			"scoped bearer":       {"Authorization": "Bearer eshu_tok_scoped"},
			"oidc bearer":         {"Authorization": "Bearer eyJ.oidc.jwt"},
			"session cookie":      {"Cookie": "eshu_session=sess_123"},
			"host session cookie": {"Cookie": "__Host-eshu_session=sess_456"},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				lib := &countingLibrary{body: `{"local":true}`}
				tel := NewTelemetry(nil)
				srv, handler, core, _ := freshnessLocalServer(t, lib, true)
				srv.WithTelemetry(tel)
				rec := freshnessServe(handler, http.MethodGet, freshnessChangedSincePath, headers)
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Fatalf("%s: status = %d %q, want relayed 200", name, rec.Code, rec.Body.String())
				}
				if core.hits != 1 || lib.callCount() != 0 {
					t.Errorf("%s: core=%d lib=%d, want 1 and 0", name, core.hits, lib.callCount())
				}
				if got := tel.snapshot().dispatches["freshness"][viaRelay][outcomeCoreOK]; got != 1 {
					t.Errorf("%s: viaRelay core_ok = %d, want 1", name, got)
				}
			})
		}

		lib := &countingLibrary{body: `{"local":true}`}
		_, handler, core, counter := freshnessLocalServer(t, lib, true)
		for name, headers := range map[string]map[string]string{
			"no credential": {"X-Test": "1"},
			"junk cookie":   {"Cookie": "tracking=abc"},
		} {
			rec := freshnessServe(handler, http.MethodGet, freshnessGenerationsPath, headers)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s: status = %d %q, want 401", name, rec.Code, rec.Body.String())
			}
		}
		if core.hits != 0 || lib.callCount() != 0 {
			t.Errorf("core=%d lib=%d, want 0 and 0", core.hits, lib.callCount())
		}
		counter.AssertZero(t, "freshness unauth 401")

		emptySrv := NewServer(core.handlerURL(t), "").
			WithFreshnessCompute(true).
			WithFreshnessComputeLibrary(lib).
			WithFreshnessDBReady(true)
		emptyCounter := InstallCoreCallCounter(emptySrv)
		rec := freshnessServe(emptySrv.Handler(DefaultV0Sunset), http.MethodGet, freshnessServiceChangedSincePath, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("empty apiKey status = %d %q, want 401", rec.Code, rec.Body.String())
		}
		emptyCounter.AssertZero(t, "freshness empty apiKey")
	})
}

func (c *stubCore) handlerURL(t *testing.T) string {
	t.Helper()
	srv := newLingerServer(t, c.handler())
	t.Cleanup(srv.Close)
	return srv.URL
}

type blockingRoundTripper struct {
	trips atomic.Int64
}

func (b *blockingRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	b.trips.Add(1)
	return nil, context.DeadlineExceeded
}

func TestFreshnessDefaultTransportTripwire(t *testing.T) {
	orig := http.DefaultTransport
	trip := &blockingRoundTripper{}
	http.DefaultTransport = trip
	t.Cleanup(func() { http.DefaultTransport = orig })

	db, _ := openFreshnessScriptedDB(t, freshnessScriptedConfig{})
	lib := buildFreshnessTestMux(t, db, "")
	srv := NewServer("http://127.0.0.1:1", skeletonTestKey).
		WithFreshnessCompute(true).
		WithFreshnessComputeLibrary(lib).
		WithFreshnessDBReady(true)
	h := srv.Handler(DefaultV0Sunset)

	for _, target := range []string{
		freshnessChangedSincePath + "?scope_id=scope-1&since_generation_id=gen-1",
		"/api/v1/freshness/changed-since?scope_id=scope-1&since_generation_id=gen-1",
		freshnessGenerationsPath + "?limit=5",
		"/api/v1/freshness/generations?limit=5",
		freshnessServiceChangedSincePath + "?service_id=svc-1&since_generation_id=sg-1",
		"/api/v1/freshness/services/changed-since?service_id=svc-1&since_generation_id=sg-1",
	} {
		rec := freshnessServe(h, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
	}
	if trip.trips.Load() != 0 {
		t.Fatalf("DefaultTransport tripwire fired %d times while flag ON", trip.trips.Load())
	}
}
