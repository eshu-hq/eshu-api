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

// Repositories L3 content-A runtime zero-core + readiness proof
// (census docs/decisions/repositories-census.md L3): for every
// flipped route, flag ON answers the shared-key class locally
// with the transport tripwire and the core counter at zero.
// By-language and language-inventory are PG-only legs (the
// pinned handler source touches no Neo4j), so their local
// evidence is the dispatched PG statement, not a graph span;
// tree keeps the graph selector/ref legs, so it carries the
// neo4j span like the L1/L2 graph-legged routes. Foreign
// credential classes still relay explicitly and
// credential-less callers still get the standing 401 with zero
// core contact. All three routes are PG-legged, so graph-unready
// OR db-unready answers the local 503 before the library is
// touched — including the trailing-slash twins, which ride the
// flipped list subtree (by-language, language-inventory) or
// their explicit twin registration (tree). Dead-DB and
// failure-injection shapes prove the handler failure stages
// answer locally with zero core contact. A DB-nil library mux
// is deliberately never built here: the seam 503s every L3
// spelling instead (pinned below), the same
// unreachable-configuration argument as L1/L2.

// TestZeroCore_RepositoriesL3Claims is the static zero-core
// half for #258, #259, and #267.
func TestZeroCore_RepositoriesL3Claims(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/repositories/by-language", Handler: "Server.serveRepositoriesByLanguageLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/repositories/language-inventory", Handler: "Server.serveRepositoriesLanguageInventoryLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/repositories/{repo_id}/tree", Handler: "Server.serveRepositoriesTreeLocal", Credential: "shared-key"},
	})
}

// repositoriesL3ZeroRoutes is the runtime-proof table: one
// census-valid shared-key target per flipped route.
var repositoriesL3ZeroRoutes = []struct {
	route string
	path  string
}{
	{"by-language", "/api/v0/repositories/by-language?language=go"},
	{"language-inventory", "/api/v0/repositories/language-inventory"},
	{"tree", "/api/v0/repositories/repo-current/tree"},
}

// TestRepositoriesL3FlagOnRelayPreservation pins, per flipped
// route, that flag ON does not move the gate.
func TestRepositoriesL3FlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, tc := range repositoriesL3ZeroRoutes {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesContentMux(t, repositoriesContentSeed())}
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

// TestRepositoriesL3OnUsesNoDefaultClient pins the full
// runtime zero-core claim per flipped route on the real seeded
// library serve. Not parallel: it swaps http.DefaultTransport.
func TestRepositoriesL3OnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, tc := range repositoriesL3ZeroRoutes {
		seed := repositoriesContentSeed()
		library := repositoriesMuxOver(t, repositoriesFakeDB(t, seed))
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
		counter.AssertZero(t, "repositories l3 "+tc.route+" real-library serve")
		switch tc.route {
		case "tree":
			// Non-vacuous: the served bytes carry the indexed
			// tree with the graph-resolved selector behind
			// them, and the graph legs emit the neo4j span.
			for _, want := range []string{`"ref":"` + repositoriesContentCurSHA + `"`, `"name":"cmd"`} {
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
		default:
			// Content-only legs emit no graph span (the
			// pinned handlers touch no Neo4j); the local
			// evidence is the dispatched PG statement on
			// this very serve plus the non-vacuous bytes.
			var fragment, want string
			if tc.route == "by-language" {
				fragment, want = "language_rows AS MATERIALIZED", `"repository_count":2`
			} else {
				fragment, want = "per_repo AS", `"language":"go"`
			}
			seed.mu.Lock()
			stmts := strings.Join(seed.stmts, "\n")
			seed.mu.Unlock()
			if !strings.Contains(stmts, fragment) {
				t.Errorf("%s issued no %q PG read on its own serve; issued:\n%s", tc.route, fragment, stmts)
			}
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s body lacks %s: %.400q", tc.route, want, rec.Body.String())
			}
		}
	}
}

// TestRepositoriesL3ReadinessGates pins the seam split: every
// L3 route needs BOTH stores, so each flipped spelling stops
// on the not-configured 503 while the graph is unready or
// while the reader is unready (library untouched, zero core).
// The by-language and language-inventory twins ride the
// flipped list subtree; the tree twin has its explicit
// registration. Ready serves reach the library (which 404s
// the twins exactly as core does today — the parity suite
// pins the bytes).
func TestRepositoriesL3ReadinessGates(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		target     string
		graph      bool
		db         bool
		wantStatus int
		wantBody   string
	}{
		{"by-language graph unready", "/api/v0/repositories/by-language?language=go", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"by-language db unready", "/api/v0/repositories/by-language?language=go", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"by-language both ready", "/api/v0/repositories/by-language?language=go", true, true, http.StatusOK, ""},
		{"by-language slash graph unready", "/api/v0/repositories/by-language/", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"by-language slash db unready", "/api/v0/repositories/by-language/", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"by-language slash both ready", "/api/v0/repositories/by-language/", true, true, http.StatusNotFound, "404 page not found"},
		{"inventory graph unready", "/api/v0/repositories/language-inventory", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"inventory db unready", "/api/v0/repositories/language-inventory", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"inventory both ready", "/api/v0/repositories/language-inventory", true, true, http.StatusOK, ""},
		{"inventory slash graph unready", "/api/v0/repositories/language-inventory/", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"inventory slash db unready", "/api/v0/repositories/language-inventory/", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"inventory slash both ready", "/api/v0/repositories/language-inventory/", true, true, http.StatusNotFound, "404 page not found"},
		{"tree graph unready", "/api/v0/repositories/repo-current/tree", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"tree db unready", "/api/v0/repositories/repo-current/tree", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"tree both ready", "/api/v0/repositories/repo-current/tree", true, true, http.StatusOK, ""},
		{"tree slash graph unready", "/api/v0/repositories/repo-current/tree/", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"tree slash db unready", "/api/v0/repositories/repo-current/tree/", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"tree slash both ready", "/api/v0/repositories/repo-current/tree/", true, true, http.StatusNotFound, "404 page not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesContentMux(t, repositoriesContentSeed())}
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
			counter.AssertZero(t, "repositories l3 readiness "+tc.name)
		})
	}
}

// TestRepositoriesL3DeadDBShapes proves the L3 routes answer
// through the local lane over the dead DB (never a mux 404,
// never core): each route fails at its first PG touchpoint
// with its fixed 500. Backend text never leaks.
func TestRepositoriesL3DeadDBShapes(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOver(t, repositoriesDeadDB(t)), true)
	// The graph legs succeed over the shaped fake, so the dead
	// DB surfaces at the first PG touchpoint: the by-language
	// aggregate-plus-page and its limit==0 count shape, the
	// inventory aggregate, the tree file list (via the
	// fallback), the tree path context (via the pushed-down
	// language path), and the catalog match on a non-canonical
	// selector.
	for _, tc := range []struct {
		route   string
		target  string
		wantMsg string
	}{
		{"by-language read", "/api/v0/repositories/by-language?language=go", "repositories by language read failed"},
		{"by-language count", "/api/v0/repositories/by-language?language=go&limit=0", "repositories by language count failed"},
		{"inventory", "/api/v0/repositories/language-inventory", "repository language inventory read failed"},
		{"tree files", "/api/v0/repositories/repo-current/tree", "repository tree file list failed"},
		{"tree path context", "/api/v0/repositories/repo-current/tree?language=go", "repository tree path context read failed"},
		{"tree catalog match", "/api/v0/repositories/payments/tree", "repository selector lookup failed"},
	} {
		rec := serveRepositoriesIdentical(handler, tc.target, "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.wantMsg) {
			t.Errorf("%s = %d %q, want the 500 %q", tc.route, rec.Code, rec.Body.String(), tc.wantMsg)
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
	counter.AssertZero(t, "repositories l3 dead-DB shapes")
}

// TestRepositoriesL3FailureAttribution proves each failing L3
// read stage answers its own fixed message with zero core
// contact: the by-language aggregate-plus-page vs count
// shapes, the inventory aggregate, the tree file list vs path
// context vs ref validation. Backend text never leaks: no
// body carries the forced-failure marker.
func TestRepositoriesL3FailureAttribution(t *testing.T) {
	t.Parallel()

	const marker = "repositories-l3-forced-read-failure"
	failSeed := func(frag string) *repositoriesPGSeed {
		seed := repositoriesContentSeed()
		seed.fail = map[string]error{frag: errors.New(marker)}
		return seed
	}
	for _, tc := range []struct {
		route   string
		seed    *repositoriesPGSeed
		target  string
		wantMsg string
	}{
		{"by-language read", failSeed("language_rows AS MATERIALIZED"), "/api/v0/repositories/by-language?language=go", "repositories by language read failed"},
		{"by-language count", failSeed("COUNT(DISTINCT repo_id)"), "/api/v0/repositories/by-language?language=go&limit=0", "repositories by language count failed"},
		{"inventory", failSeed("per_repo AS"), "/api/v0/repositories/language-inventory", "repository language inventory read failed"},
		{"tree files", failSeed("ORDER BY relative_path"), "/api/v0/repositories/repo-current/tree", "repository tree file list failed"},
		{"tree path context", failSeed("EXISTS ("), "/api/v0/repositories/repo-current/tree?language=go", "repository tree path context read failed"},
		{"tree ref validation", failSeed("FROM repository_refs"), "/api/v0/repositories/repo-current/tree?ref=" + repositoriesContentStaleName, "repository tree ref validation failed"},
	} {
		_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOver(t, repositoriesFakeDB(t, tc.seed)), true)
		rec := serveRepositoriesIdentical(handler, tc.target, "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.wantMsg) {
			t.Errorf("%s = %d %q, want the 500 %q", tc.route, rec.Code, rec.Body.String(), tc.wantMsg)
		}
		if strings.Contains(rec.Body.String(), marker) {
			t.Errorf("%s body leaks backend text: %q", tc.route, rec.Body.String())
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.route, core.hits)
		}
		counter.AssertZero(t, "repositories l3 failure attribution "+tc.route)
	}
}

// TestRepositoriesL3ScopedRelayEquality pins the denial leg on
// the flipped content-A routes: a foreign-class caller relays
// in both flag states, so ON and OFF answers are core's bytes
// identically, and junk/credential-less callers take the
// standing dest 401 in both states, with the library never
// touched by the gate.
func TestRepositoriesL3ScopedRelayEquality(t *testing.T) {
	t.Parallel()

	library := &repositoriesCountingMux{Handler: repositoriesContentMux(t, repositoriesContentSeed())}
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
		"/api/v0/repositories/by-language?language=go",
		"/api/v0/repositories/language-inventory",
		"/api/v0/repositories/repo-current/tree",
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
