// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Repositories L5 mixed runtime zero-core + readiness proof
// (census docs/decisions/repositories-census.md L5): for the
// flipped context route, flag ON answers the shared-key class
// locally with the transport tripwire and the core counter at
// zero. The context serve always resolves through the graph
// selector and base row, so every local serve carries the
// neo4j span. Foreign credential classes still relay
// explicitly and credential-less callers still get the
// standing 401 with zero core contact. The route is
// mixed-store, so graph-unready OR db-unready answers the
// local 503 before the library is touched — including the
// trailing-slash twin, which rides its explicit registration
// to the library's 404, exactly as core does today. Dead-DB,
// failure-injection (fixed-500 attribution, graph-error
// 500s, 499 cancel), and readiness shapes prove the handler
// stages answer locally with zero core contact. A DB-nil
// library mux is deliberately never built here: the seam 503s
// every L5 spelling instead, the same unreachable-configuration
// argument as L1–L4.

// TestZeroCore_RepositoriesL5Claims is the static zero-core
// half for #262.
func TestZeroCore_RepositoriesL5Claims(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/repositories/{repo_id}/context", Handler: "Server.serveRepositoriesContextLocal", Credential: "shared-key"},
	})
}

// repositoriesL5ZeroRoutes is the runtime-proof table: the
// one census-valid shared-key target for the flipped route.
var repositoriesL5ZeroRoutes = []struct {
	route string
	path  string
}{
	{"context", "/api/v0/repositories/repo-current/context"},
}

// TestRepositoriesL5FlagOnRelayPreservation pins, for the
// flipped route, that flag ON does not move the gate.
func TestRepositoriesL5FlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, tc := range repositoriesL5ZeroRoutes {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesContextMux(t, repositoriesContextSeed())}
			_, handler, core, _ := repositoriesL1Server(t, library, true)
			serve := func(class string) *httptest.ResponseRecorder {
				req := authedRequest(http.MethodGet, tc.path)
				switch class {
				case "foreign":
					req.Header.Set("Authorization", "Bearer [REDACTED]")
				case "session":
					req.Header.Del("Authorization")
					req.Header.Set("Cookie", "eshu_session=sess_123")
				case "junk":
					req.Header.Del("Authorization")
					req.Header.Set("Cookie", "tracking=abc")
				case "none":
					req.Header.Del("Authorization")
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}
			for _, class := range []string{"foreign", "session"} {
				before := core.hits
				rec := serve(class)
				if core.hits != before+1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Errorf("%s: %d %q with core hits %d->%d, want the explicit relay", class, rec.Code, rec.Body.String(), before, core.hits)
				}
			}
			for _, class := range []string{"junk", "none"} {
				before := core.hits
				rec := serve(class)
				if rec.Code != http.StatusUnauthorized || core.hits != before {
					t.Errorf("%s: %d with core hits %d->%d, want the standing 401 and no core contact", class, rec.Code, before, core.hits)
				}
			}
			if got := library.calls.Load(); got != 0 {
				t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
			}
		})
	}
}

// TestRepositoriesL5OnUsesNoDefaultClient pins the full
// runtime zero-core claim on the flipped route's real seeded
// library serve. Not parallel: it swaps http.DefaultTransport.
func TestRepositoriesL5OnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, tc := range repositoriesL5ZeroRoutes {
		seed := repositoriesContextSeed()
		library := repositoriesContextMux(t, seed)
		_, handler, core, counter := repositoriesL1Server(t, library, true)

		recorder := &storespans.RecordingStoreSpans{}
		req := authedRequest(http.MethodGet, tc.path)
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: = %d %q, want the local handler 200", tc.route, rec.Code, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", tc.route, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.route, core.hits)
		}
		counter.AssertZero(t, "repositories l5 "+tc.route+" real-library serve")
		// Non-vacuous: the served bytes carry the mixed-store
		// panels (graph-resolved identity plus content-store
		// coverage and read-model rows), and the graph legs
		// emit the neo4j span.
		for _, want := range []string{`"id":"repo-current"`, `"file_count":17`, `"package_name":"lodash"`} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s body lacks %s, the graph/PG rows never reached the bytes: %.500q", tc.route, want, rec.Body.String())
			}
		}
		found := false
		for _, span := range recorder.Snapshot() {
			if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no %s neo4j span in %v, want the local graph read", tc.route, graphread.ImpactSpanName, recorder.Snapshot())
		}
	}
}

// TestRepositoriesL5ReadinessGates pins the seam split: the
// mixed route needs BOTH stores, so each flipped spelling
// stops on the not-configured 503 while the graph is unready
// or while the reader is unready (library untouched, zero
// core). The trailing-slash twin rides its explicit
// registration to the library's 404, exactly as core answers
// it today.
func TestRepositoriesL5ReadinessGates(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		target     string
		graph      bool
		db         bool
		wantStatus int
		wantBody   string
	}{
		{"graph unready", "/api/v0/repositories/repo-current/context", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"db unready", "/api/v0/repositories/repo-current/context", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"both ready", "/api/v0/repositories/repo-current/context", true, true, http.StatusOK, ""},
		{"slash graph unready", "/api/v0/repositories/repo-current/context/", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"slash db unready", "/api/v0/repositories/repo-current/context/", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"slash both ready", "/api/v0/repositories/repo-current/context/", true, true, http.StatusNotFound, "404 page not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesContextMux(t, repositoriesContextSeed())}
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			t.Cleanup(upstream.Close)
			srv := NewServer(upstream.URL, skeletonTestKey).
				WithRepositoriesCompute(true).WithRepositoriesLibrary(library).
				WithRepositoriesGraphReady(tc.graph).WithRepositoriesDBReady(tc.db)
			counter := InstallCoreCallCounter(srv)
			rec := serveRepositoriesIdentical(srv.Handler(DefaultV0Sunset), tc.target, "")
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Errorf("got %d %q, want %d containing %q", rec.Code, rec.Body.String(), tc.wantStatus, tc.wantBody)
			}
			if tc.wantStatus == http.StatusServiceUnavailable {
				if got := library.calls.Load(); got != 0 {
					t.Errorf("library calls = %d, want 0 while a store is unready", got)
				}
			} else if got := library.calls.Load(); got != 1 {
				t.Errorf("library calls = %d, want 1: readiness passed to the library", got)
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "repositories l5 readiness "+tc.name)
		})
	}
}

// TestRepositoriesL5DeadDBShapes proves the flipped route
// answers through the local lane over the dead DB (never a
// mux 404, never core). The dead store surfaces at the
// deployment-evidence read-model leg — the first fatal PG
// touchpoint on this route — with its fixed 500. Backend
// text never leaks.
func TestRepositoriesL5DeadDBShapes(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOver(t, repositoriesDeadDB(t)), true)
	// The graph legs succeed over the shaped fake, so the dead
	// DB surfaces at the deployment-evidence read model: a
	// failed read there answers the error status, never a
	// partial and never the graph.
	for _, tc := range []struct {
		route   string
		target  string
		status  int
		wantMsg string
	}{
		{"evidence read", "/api/v0/repositories/repo-current/context", http.StatusInternalServerError, "repository context deployment evidence read failed"},
		{"catalog match", "/api/v0/repositories/payments/context", http.StatusInternalServerError, "repository selector lookup failed"},
	} {
		rec := serveRepositoriesIdentical(handler, tc.target, "")
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.wantMsg) {
			t.Errorf("%s = %d %q, want %d containing %q", tc.route, rec.Code, rec.Body.String(), tc.status, tc.wantMsg)
		}
		for _, leaked := range []string{"127.0.0.1", "parity", "password", "dial", "connect"} {
			if strings.Contains(rec.Body.String(), leaked) {
				t.Errorf("%s body leaks backend text %q: %q", tc.route, leaked, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "repositories l5 dead-DB shapes")
}

// TestRepositoriesL5ClientCancelParity pins the 499: with the
// request canceled, the pin maps the genuine client cancel to
// its fixed message on the standalone leg and the flag-ON leg
// identically. The OFF-forward leg cannot carry a canceled
// context (the forward itself fails), so parity is
// standalone==ON by design.
func TestRepositoriesL5ClientCancelParity(t *testing.T) {
	t.Parallel()

	seed := repositoriesContextSeed()
	library := repositoriesContextMux(t, seed)
	srv, handler, core, counter := repositoriesL1Server(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	want := serveRepositoriesCanceled(standalone, "/api/v0/repositories/repo-current/context", "")
	got := serveRepositoriesCanceled(handler, "/api/v0/repositories/repo-current/context", "")
	// 499 is the pin's nonstandard client-closed status (no
	// net/http constant names it).
	if want.Code != 499 || !strings.Contains(want.Body.String(), "repository context lookup failed") {
		t.Fatalf("standalone cancel = %d %q, want 499 containing the lookup message", want.Code, want.Body.String())
	}
	assertRepositoriesParity(t, "repositories-l5-cancel/context", got, want)
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "repositories l5 cancel context")
}

// TestRepositoriesL5ScopedRelayEquality pins the denial leg on
// the flipped context route: a foreign-class caller relays in
// both flag states, so ON and OFF answers are core's bytes
// identically, and junk/credential-less callers take the
// standing dest 401 in both states, with the library never
// touched by the gate.
func TestRepositoriesL5ScopedRelayEquality(t *testing.T) {
	t.Parallel()

	library := &repositoriesCountingMux{Handler: repositoriesContextMux(t, repositoriesContextSeed())}
	coreServer := newLingerServer(t, library.Handler)
	t.Cleanup(coreServer.Close)
	srv := NewServer(coreServer.URL, skeletonTestKey).
		WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	serve := func(target, class string) *httptest.ResponseRecorder {
		req := authedRequest(http.MethodGet, target)
		switch class {
		case "scoped bearer", "oidc bearer":
			req.Header.Set("Authorization", "Bearer [REDACTED]")
		case "browser session", "host-prefixed":
			req.Header.Del("Authorization")
		case "junk cookie":
			req.Header.Del("Authorization")
			req.Header.Set("Cookie", "tracking=abc")
		case "credential-less":
			req.Header.Del("Authorization")
		}
		if class == "host-prefixed" {
			req.Header.Set("Cookie", "__Host-eshu_session=secure")
		}
		if class == "browser session" {
			req.Header.Set("Cookie", "eshu_session=sess_123")
		}
		req.Header.Set(correlationHeader, "parity-correlation")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	targets := []string{
		"/api/v0/repositories/repo-current/context",
	}
	for _, target := range targets {
		for _, name := range []string{"scoped bearer", "oidc bearer", "browser session", "host-prefixed"} {
			srv.WithRepositoriesCompute(false)
			want := serve(target, name)
			srv.WithRepositoriesCompute(true)
			got := serve(target, name)
			assertRepositoriesParity(t, target+"/scoped-relay/"+name, got, want)
		}
		for _, name := range []string{"junk cookie", "credential-less"} {
			srv.WithRepositoriesCompute(false)
			wantOff := serve(target, name)
			srv.WithRepositoriesCompute(true)
			gotOn := serve(target, name)
			assertRepositoriesParity(t, target+"/deny/"+name, gotOn, wantOff)
			if gotOn.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: ON = %d, want the standing dest 401", target, name, gotOn.Code)
			}
		}
	}
	if got := library.calls.Load(); got != 0 {
		t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
	}
}

// TestRepositoriesL5NilDBUnreachable pins that the dest lane
// never builds the content-absent configuration the pin's
// fallback legs would serve: the seam answers the local 503
// while the reader is unready, so the nil-store coverage and
// manifest shapes stay pin-behavior records, never lane
// claims. This test serves the flipped route with the reader
// unready and asserts the seam stops before the library.
func TestRepositoriesL5NilDBUnreachable(t *testing.T) {
	t.Parallel()

	library := &repositoriesCountingMux{Handler: repositoriesContextMux(t, repositoriesContextSeed())}
	_, handler, core, counter := repositoriesL1Server(t, library, false)
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/context", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "repositories compute is not configured") {
		t.Errorf("got %d %q, want the seam 503 while the reader is unready", rec.Code, rec.Body.String())
	}
	if got := library.calls.Load(); got != 0 {
		t.Errorf("library calls = %d, want 0 while the reader is unready", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "repositories l5 nil-db unreachable")
}

// TestRepositoriesL5GraphErrorShapes pins the fixed 500s for
// graph failures on the fatal legs: the base-row and selector
// reads fail closed with their fixed messages and zero core
// contact. Backend text never leaks.
func TestRepositoriesL5GraphErrorShapes(t *testing.T) {
	t.Parallel()

	const marker = "repositories-l5-forced-graph-failure"
	for _, tc := range []struct {
		name   string
		target string
		frag   string
		status int
		want   string
	}{
		{"base row", "/api/v0/repositories/repo-current/context", "RETURN r.id as id, r.name as name", http.StatusInternalServerError, "repository context lookup failed"},
		{"selector", "/api/v0/repositories/billing-svc/context", "$repo_selector", http.StatusInternalServerError, "repository selector lookup failed"},
		{"evidence direction", "/api/v0/repositories/repo-current/context", "HAS_DEPLOYMENT_EVIDENCE]->(artifact", http.StatusInternalServerError, "repository context deployment evidence read failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := repositoriesContextSeed()
			fake := repositoriesContextGraph(t, seed)
			fake.fail = map[string]error{tc.frag: errors.New(marker)}
			_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake), true)
			got := serveRepositoriesIdentical(handler, tc.target, "")
			if got.Code != tc.status || !strings.Contains(got.Body.String(), tc.want) {
				t.Fatalf("%s = %d %q, want %d containing %q", tc.name, got.Code, got.Body.String(), tc.status, tc.want)
			}
			if strings.Contains(got.Body.String(), marker) {
				t.Errorf("%s body leaks backend text: %q", tc.name, got.Body.String())
			}
			if core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
			}
			counter.AssertZero(t, "repositories l5 graph error "+tc.name)
		})
	}
}
