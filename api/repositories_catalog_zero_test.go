// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Catalog runtime zero-core, cross-flag isolation, credential class,
// and readiness proof (epic #69, issue #198):
//   - Flag parsing for ESHU_API_CATALOG_COMPUTE.
//   - 4-layer zero-core proof for GET /api/v0/catalog shared-key
//     local compute (static AST AssertNoCorePath, DefaultTransport
//     tripwire, CoreCallCounter + stubCore zero, and Neo4j store span).
//   - Cross-flag isolation in both directions:
//       (repositories=ON, catalog=OFF) -> catalog forwards, 10 repos local.
//       (repositories=OFF, catalog=ON) -> catalog local, 10 repos + story forward.
//   - Readiness and fail-closed local 503 when core==nil, library==nil,
//     !repositoriesGraphReady, or !repositoriesDBReady (needsDB=true),
//     plus request-budget expiry 503 with Retry-After.
//   - Foreign credential classes (non-key Bearer, session cookie) relay
//     explicitly; unauth, junk cookie, empty Bearer, or empty server key
//     answer local 401 with zero core and zero library contact.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestCatalogComputeFlagParses pins the flag name and boolean parser.
func TestCatalogComputeFlagParses(t *testing.T) {
	if CatalogComputeEnvVar != "ESHU_API_CATALOG_COMPUTE" {
		t.Fatalf("flag name = %q", CatalogComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CatalogComputeEnabled(func(key string) string {
			if key == CatalogComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	if CatalogComputeEnabled(nil) {
		t.Error("nil getenv with the flag unset must stay off")
	}
}

// TestZeroCore_RepositoriesCatalogClaims is the static AST zero-core
// census entry for GET /api/v0/catalog (shared-key class).
func TestZeroCore_RepositoriesCatalogClaims(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/catalog", Handler: "Server.serveRepositoriesCatalogLocal", Credential: "shared-key"},
	})
}

// TestRepositoriesCatalogOnUsesNoDefaultClient pins the full 4-layer
// runtime zero-core claim on a populated real-library serve. Not
// parallel: swaps http.DefaultTransport.
func TestRepositoriesCatalogOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	pg, graph := catalogPopulatedWorld()
	library := catalogMuxOver(t, catalogFakeDB(t, pg), graph)
	_, handler, core, counter := catalogServer(t, library, true, true)

	recorder := &storespans.RecordingStoreSpans{}
	req := authedRequest(http.MethodGet, "/api/v0/catalog")
	req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("catalog = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "catalog real-library serve")

	for _, want := range []string{
		`"id":"repo-api"`,
		`"is_dependency":true`,
		`"id":"workload:repo-api:api-gw"`,
		`"materialization_status":"identity_only"`,
		`"tier":"tier-1"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("catalog body lacks %s: %q", want, rec.Body.String())
		}
	}

	foundNeo4j := false
	for _, span := range recorder.Snapshot() {
		if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
			foundNeo4j = true
		}
	}
	if !foundNeo4j {
		t.Errorf("no %s neo4j span in %v, want local graph read", graphread.ImpactSpanName, recorder.Snapshot())
	}
}

// TestRepositoriesCatalogCrossFlagIsolation proves independent flag
// ownership in both directions:
//   - repositories=ON, catalog=OFF keeps /api/v0/catalog forwarding.
//   - repositories=OFF, catalog=ON keeps all 10 /api/v0/repositories/*
//     routes (and story) forwarding while /api/v0/catalog runs locally.
func TestRepositoriesCatalogCrossFlagIsolation(t *testing.T) {
	t.Parallel()

	repoPaths := []string{
		"/api/v0/repositories",
		"/api/v0/repositories/by-language",
		"/api/v0/repositories/language-inventory",
		"/api/v0/repositories/repo-current/freshness",
		"/api/v0/repositories/repo-current/branches",
		"/api/v0/repositories/repo-current/tree",
		"/api/v0/repositories/repo-current/content",
		"/api/v0/repositories/repo-current/coverage",
		"/api/v0/repositories/repo-current/stats",
		"/api/v0/repositories/repo-current/context",
	}
	catalogPaths := []string{
		"/api/v0/catalog",
		"/api/v0/catalog/",
		"/api/v1/catalog",
	}

	t.Run("repositories ON catalog OFF forwards catalog", func(t *testing.T) {
		t.Parallel()
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		t.Cleanup(upstream.Close)

		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer(upstream.URL, skeletonTestKey).
			WithRepositoriesCompute(true).WithCatalogCompute(false).
			WithRepositoriesLibrary(library).
			WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		handler := srv.Handler(DefaultV0Sunset)

		for _, target := range catalogPaths {
			beforeCore := core.hits
			beforeLib := library.callCount()
			rec := serveRepositoriesGet(handler, target)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("%s: got %d %q, want forwarded core answer", target, rec.Code, rec.Body.String())
			}
			if core.hits != beforeCore+1 {
				t.Errorf("%s: core hits %d -> %d, want +1", target, beforeCore, core.hits)
			}
			if library.callCount() != beforeLib {
				t.Errorf("%s: library calls %d -> %d, want 0", target, beforeLib, library.callCount())
			}
		}
		for _, target := range repoPaths {
			beforeCore := core.hits
			beforeLib := library.callCount()
			rec := serveRepositoriesGet(handler, target)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
				t.Errorf("%s: got %d %q, want local answer", target, rec.Code, rec.Body.String())
			}
			if core.hits != beforeCore || library.callCount() != beforeLib+1 {
				t.Errorf("%s: core=%d->%d lib=%d->%d, want local only", target, beforeCore, core.hits, beforeLib, library.callCount())
			}
		}
	})

	t.Run("repositories OFF catalog ON forwards all 10 repositories routes", func(t *testing.T) {
		t.Parallel()
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(t, mux)
		t.Cleanup(upstream.Close)

		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer(upstream.URL, skeletonTestKey).
			WithRepositoriesCompute(false).WithCatalogCompute(true).
			WithRepositoriesLibrary(library).
			WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		handler := srv.Handler(DefaultV0Sunset)

		for _, target := range catalogPaths {
			beforeCore := core.hits
			beforeLib := library.callCount()
			rec := serveRepositoriesGet(handler, target)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
				t.Errorf("%s: got %d %q, want local answer", target, rec.Code, rec.Body.String())
			}
			if core.hits != beforeCore || library.callCount() != beforeLib+1 {
				t.Errorf("%s: core=%d->%d lib=%d->%d, want local only", target, beforeCore, core.hits, beforeLib, library.callCount())
			}
		}
		allRepoForward := append(append([]string(nil), repoPaths...), "/api/v0/repositories/repo-current/story")
		for _, target := range allRepoForward {
			beforeCore := core.hits
			beforeLib := library.callCount()
			rec := serveRepositoriesGet(handler, target)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("%s: got %d %q, want forwarded core answer", target, rec.Code, rec.Body.String())
			}
			if core.hits != beforeCore+1 {
				t.Errorf("%s: core hits %d -> %d, want +1", target, beforeCore, core.hits)
			}
			if library.callCount() != beforeLib {
				t.Errorf("%s: library calls %d -> %d, want 0", target, beforeLib, library.callCount())
			}
		}
	})
}

// TestRepositoriesCatalogReadinessGates pins fail-closed local 503
// when core==nil, library==nil, !graphReady, or !dbReady (needsDB=true),
// plus request-budget expiry 503 with Retry-After.
func TestRepositoriesCatalogReadinessGates(t *testing.T) {
	t.Parallel()

	t.Run("unconfigured core origin answers local 503", func(t *testing.T) {
		t.Parallel()
		pg, graph := catalogPopulatedWorld()
		library := &repositoriesCountingMux{Handler: catalogMuxOver(t, catalogFakeDB(t, pg), graph)}
		srv := NewServer("", skeletonTestKey).
			WithCatalogCompute(true).WithRepositoriesLibrary(library).
			WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		rec := serveRepositoriesIdentical(srv.Handler(DefaultV0Sunset), "/api/v0/catalog", "")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") {
			t.Errorf("got %d %q, want unconfigured-origin 503", rec.Code, rec.Body.String())
		}
		if got := library.calls.Load(); got != 0 {
			t.Errorf("library calls = %d, want 0", got)
		}
	})

	t.Run("nil library answers local 503", func(t *testing.T) {
		t.Parallel()
		_, handler, core, counter := catalogServer(t, nil, true, true)
		rec := serveRepositoriesIdentical(handler, "/api/v0/catalog", "")
		if rec.Code != http.StatusServiceUnavailable ||
			!strings.Contains(rec.Body.String(), "eshu-api: catalog compute is not configured") ||
			!strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("got %d %q, want catalog not-configured 503 with reason=unconfigured", rec.Code, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "catalog nil library")
	})

	for _, tc := range []struct {
		name       string
		target     string
		graph      bool
		db         bool
		wantStatus int
		wantBody   string
	}{
		{"graph unready", "/api/v0/catalog", false, true, http.StatusServiceUnavailable, "eshu-api: catalog compute is not configured"},
		{"db unready", "/api/v0/catalog", true, false, http.StatusServiceUnavailable, "eshu-api: catalog compute is not configured"},
		{"both ready", "/api/v0/catalog", true, true, http.StatusOK, `"id":"repo-api"`},
		{"slash graph unready", "/api/v0/catalog/", false, true, http.StatusServiceUnavailable, "eshu-api: catalog compute is not configured"},
		{"slash db unready", "/api/v0/catalog/", true, false, http.StatusServiceUnavailable, "eshu-api: catalog compute is not configured"},
		{"slash both ready", "/api/v0/catalog/", true, true, http.StatusNotFound, "404 page not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pg, graph := catalogPopulatedWorld()
			library := &repositoriesCountingMux{Handler: catalogMuxOver(t, catalogFakeDB(t, pg), graph)}
			_, handler, core, counter := catalogServer(t, library, tc.graph, tc.db)
			rec := serveRepositoriesIdentical(handler, tc.target, "")
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Errorf("got %d %q, want %d containing %q", rec.Code, rec.Body.String(), tc.wantStatus, tc.wantBody)
			}
			if tc.wantStatus == http.StatusServiceUnavailable {
				if got := library.calls.Load(); got != 0 {
					t.Errorf("library calls = %d, want 0 while store unready", got)
				}
			} else if got := library.calls.Load(); got != 1 {
				t.Errorf("library calls = %d, want 1", got)
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "catalog readiness "+tc.name)
		})
	}

	t.Run("budget expiry answers retryable 503", func(t *testing.T) {
		t.Parallel()
		srv, handler, core, counter := catalogServer(t, silentRepositoriesLibrary{}, true, true)
		srv.repositoriesBudget = repositoriesTestBudget
		rec := serveRepositoriesIdentical(handler, "/api/v0/catalog", "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d %q, want 503", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != repositoriesBudgetRetryAfter {
			t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), repositoriesBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), "did not answer within the request budget") {
			t.Errorf("body = %q, want budget expiry message", rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "catalog budget expiry")
	})
}

// TestRepositoriesCatalogFlagOnRelayPreservation pins foreign
// credential relay (non-key Bearer, session cookie) and local 401
// (unauth, junk cookie, empty Bearer, empty server key) with zero
// library contact.
func TestRepositoriesCatalogFlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	pg, graph := catalogPopulatedWorld()
	library := &repositoriesCountingMux{Handler: catalogMuxOver(t, catalogFakeDB(t, pg), graph)}
	_, handler, core, _ := catalogServer(t, library, true, true)

	serve := func(class string) *httptest.ResponseRecorder {
		req := authedRequest(http.MethodGet, "/api/v0/catalog")
		switch class {
		case "foreign":
			req.Header.Set("Authorization", "Bearer scoped-token-value")
		case "session":
			req.Header.Del("Authorization")
			req.Header.Set("Cookie", "eshu_session=sess_123")
		case "host-session":
			req.Header.Del("Authorization")
			req.Header.Set("Cookie", "__Host-eshu_session=secure")
		case "junk":
			req.Header.Del("Authorization")
			req.Header.Set("Cookie", "tracking=abc")
		case "empty-bearer":
			req.Header.Set("Authorization", "Bearer ")
		case "none":
			req.Header.Del("Authorization")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	for _, class := range []string{"foreign", "session", "host-session"} {
		before := core.hits
		rec := serve(class)
		if rec.Code != http.StatusOK || core.hits != before+1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("%s: got %d %q core=%d->%d, want explicit relay", class, rec.Code, rec.Body.String(), before, core.hits)
		}
	}
	for _, class := range []string{"junk", "empty-bearer", "none"} {
		before := core.hits
		rec := serve(class)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("%s: got %d core=%d->%d, want local 401 and zero core contact", class, rec.Code, before, core.hits)
		}
	}
	if got := library.calls.Load(); got != 0 {
		t.Errorf("library calls = %d, want 0", got)
	}

	// Empty server key fails closed with local 401 even when catalog flag is on.
	emptyKeyCore := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	emptyMux := http.NewServeMux()
	emptyMux.Handle("/", emptyKeyCore.handler())
	emptyUpstream := newLingerServer(t, emptyMux)
	t.Cleanup(emptyUpstream.Close)
	emptySrv := NewServer(emptyUpstream.URL, "").
		WithCatalogCompute(true).WithRepositoriesLibrary(library).
		WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	rec := serveRepositoriesIdentical(emptySrv.Handler(DefaultV0Sunset), "/api/v0/catalog", "")
	if rec.Code != http.StatusUnauthorized || emptyKeyCore.hits != 0 || library.calls.Load() != 0 {
		t.Errorf("empty server key: code=%d core=%d lib=%d, want 401 with zero core/lib contact",
			rec.Code, emptyKeyCore.hits, library.calls.Load())
	}
}

// TestRepositoriesCatalogScopedRelayEquality proves foreign classes
// and unauth/junk denials produce identical bytes with flag OFF vs ON.
func TestRepositoriesCatalogScopedRelayEquality(t *testing.T) {
	t.Parallel()

	pg, graph := catalogPopulatedWorld()
	library := &repositoriesCountingMux{Handler: catalogMuxOver(t, catalogFakeDB(t, pg), graph)}
	coreServer := newLingerServer(t, library.Handler)
	t.Cleanup(coreServer.Close)
	srv := NewServer(coreServer.URL, skeletonTestKey).
		WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	serve := func(class string) *httptest.ResponseRecorder {
		req := authedRequest(http.MethodGet, "/api/v0/catalog")
		switch class {
		case "scoped bearer", "oidc bearer":
			req.Header.Set("Authorization", "Bearer foreign-token")
		case "browser session":
			req.Header.Del("Authorization")
			req.Header.Set("Cookie", "eshu_session=sess_123")
		case "host-prefixed":
			req.Header.Del("Authorization")
			req.Header.Set("Cookie", "__Host-eshu_session=secure")
		case "junk cookie":
			req.Header.Del("Authorization")
			req.Header.Set("Cookie", "tracking=abc")
		case "credential-less":
			req.Header.Del("Authorization")
		}
		req.Header.Set(correlationHeader, "parity-correlation")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	for _, name := range []string{"scoped bearer", "oidc bearer", "browser session", "host-prefixed"} {
		srv.WithCatalogCompute(false)
		want := serve(name)
		srv.WithCatalogCompute(true)
		got := serve(name)
		assertRepositoriesParity(t, "catalog/scoped-relay/"+name, got, want)
	}
	for _, name := range []string{"junk cookie", "credential-less"} {
		srv.WithCatalogCompute(false)
		want := serve(name)
		srv.WithCatalogCompute(true)
		got := serve(name)
		assertRepositoriesParity(t, "catalog/deny/"+name, got, want)
		if got.Code != http.StatusUnauthorized {
			t.Errorf("catalog %s: ON = %d, want 401", name, got.Code)
		}
	}
	if got := library.calls.Load(); got != 0 {
		t.Errorf("library calls = %d, want 0", got)
	}
}

// TestRepositoriesCatalogClientCancelParity pins 499 parity on a
// canceled request context with zero core contact.
func TestRepositoriesCatalogClientCancelParity(t *testing.T) {
	t.Parallel()

	pg, graph := catalogPopulatedWorld()
	library := catalogMuxOver(t, catalogFakeDB(t, pg), graph)
	srv, handler, core, counter := catalogServer(t, library, true, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	want := serveRepositoriesCanceled(standalone, "/api/v0/catalog", "")
	got := serveRepositoriesCanceled(handler, "/api/v0/catalog", "")
	if want.Code != 499 {
		t.Fatalf("standalone cancel = %d %q, want 499", want.Code, want.Body.String())
	}
	assertRepositoriesParity(t, "catalog-cancel", got, want)
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "catalog client cancel")
}
