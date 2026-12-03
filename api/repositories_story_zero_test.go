// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// correlationIDSrub normalizes the per-answer correlation
// nonce so deny bodies compare on contract, not nonce.
var correlationIDSrub = regexp.MustCompile(`"correlation_id":"[^"]*"`)

// Repositories L6 story runtime zero-core + readiness proof
// (census docs/decisions/repositories-census.md L6): for the
// flipped story route, flag ON answers the shared-key class
// locally with the transport tripwire and the core counter at
// zero. The story serve always resolves through the graph
// selector and base row, so every local serve carries the
// neo4j span. Foreign credential classes still relay
// explicitly and credential-less callers still get the
// standing 401 with zero core contact. The route is
// mixed-store, so graph-unready OR db-unready answers the
// local 503 before the library is touched — including the
// trailing-slash twin and the v1 spellings, which ride their
// explicit registrations. Dead-DB, failure-injection (fixed
// 500 attribution, graph-error 504/503 shapes, 499 cancel),
// and readiness shapes prove the handler stages answer
// locally with zero core contact. A DB-nil library mux is
// deliberately never built here: the seam 503s every L6
// spelling instead, the same unreachable-configuration
// argument as L1–L5.

// TestZeroCore_RepositoriesL6Claims is the static zero-core
// half for #266.
func TestZeroCore_RepositoriesL6Claims(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/repositories/{repo_id}/story", Handler: "Server.serveRepositoriesStoryLocal", Credential: "shared-key"},
	})
}

// repositoriesL6ZeroRoutes is the runtime-proof table: the
// one census-valid shared-key target for the flipped route.
var repositoriesL6ZeroRoutes = []struct {
	route string
	path  string
}{
	{"story", "/api/v0/repositories/repo-current/story"},
}

// TestRepositoriesL6FlagOnRelayPreservation pins, for the
// flipped route, that flag ON does not move the gate.
func TestRepositoriesL6FlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, tc := range repositoriesL6ZeroRoutes {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesStoryMux(t, repositoriesStorySeed())}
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

// TestRepositoriesL6OnUsesNoDefaultClient pins the full
// runtime zero-core claim on the flipped route's real seeded
// library serve. Not parallel: it swaps http.DefaultTransport.
func TestRepositoriesL6OnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, tc := range repositoriesL6ZeroRoutes {
		seed := repositoriesStorySeed()
		library := repositoriesStoryMux(t, seed)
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
		counter.AssertZero(t, "repositories l6 "+tc.route+" real-library serve")
		// Non-vacuous: the served bytes carry the graph
		// identity, the read-model summary, and one real row
		// per story panel, and the graph legs emit the neo4j
		// span.
		for _, want := range []string{`"id":"repo-current"`, `"workloads":["api","web"]`, `"finding_count":1`} {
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

// TestRepositoriesL6ReadinessGates pins the seam split: the
// story route needs BOTH stores, so each flipped spelling
// stops on the not-configured 503 while the graph is unready
// or while the reader is unready (library untouched, zero
// core). The trailing-slash twin and the v1 spellings ride
// their explicit registrations exactly as core answers them
// today.
func TestRepositoriesL6ReadinessGates(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		target     string
		graph      bool
		db         bool
		wantStatus int
		wantBody   string
	}{
		{"graph unready", "/api/v0/repositories/repo-current/story", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"db unready", "/api/v0/repositories/repo-current/story", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"both ready", "/api/v0/repositories/repo-current/story", true, true, http.StatusOK, ""},
		{"slash graph unready", "/api/v0/repositories/repo-current/story/", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"slash db unready", "/api/v0/repositories/repo-current/story/", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"slash both ready", "/api/v0/repositories/repo-current/story/", true, true, http.StatusNotFound, "404 page not found"},
		{"v1 graph unready", "/api/v1/repositories/repo-current/story", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"v1 db unready", "/api/v1/repositories/repo-current/story", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"v1 both ready", "/api/v1/repositories/repo-current/story", true, true, http.StatusOK, `"id":"repo-current"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesStoryMux(t, repositoriesStorySeed())}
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
			counter.AssertZero(t, "repositories l6 readiness "+tc.name)
		})
	}
}

// TestRepositoriesStoryDenyParity byte-compares the story
// deny branch against the D4 deny branch: the L6 terminal
// judges with the story's own authorizer and deny text
// (authorizeStorySharedKey, storyFamilyDenyMessage), and
// this test fails the lane if they ever diverge from the D4
// pair (authorizeD4SharedKey, d4FamilyDenyMessage), even
// though the texts agree today.
func TestRepositoriesStoryDenyParity(t *testing.T) {
	t.Parallel()

	newServer := func() *Server { return NewServer("http://127.0.0.1:1", skeletonTestKey) }
	storyCode, storyBody := func() (int, string) {
		srv := newServer()
		req := authedRequest(http.MethodGet, "/api/v0/repositories/repo-current/story")
		rec := httptest.NewRecorder()
		srv.serveRepositoriesStoryLocalAs(rec, req, false)
		return rec.Code, rec.Body.String()
	}()
	d4Code, d4Body := func() (int, string) {
		srv := newServer()
		req := authedRequest(http.MethodGet, "/api/v0/repositories/repo-current/story")
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, req, false, true)
		return rec.Code, rec.Body.String()
	}()
	if storyCode != http.StatusForbidden || d4Code != http.StatusForbidden {
		t.Fatalf("deny codes = %d/%d, want 403/403", storyCode, d4Code)
	}
	// Correlation ids are per-answer nonces; the deny contract
	// is everything else.
	scrub := func(body string) string {
		return correlationIDSrub.ReplaceAllString(body, `"correlation_id":"..."`)
	}
	if scrub(storyBody) != scrub(d4Body) {
		t.Fatalf("story deny body differs from the D4 deny body:\nstory %.300q\nd4    %.300q", storyBody, d4Body)
	}
	if !strings.Contains(storyBody, storyFamilyDenyMessage) || storyFamilyDenyMessage != d4FamilyDenyMessage {
		t.Fatalf("deny text drift: story %q vs d4 %q", storyFamilyDenyMessage, d4FamilyDenyMessage)
	}
}

// TestRepositoriesL6DeadDBShapes proves the flipped route
// answers through the local lane over the dead DB (never a
// mux 404, never core), with the 500 at the first fatal PG
// touchpoint per selector class: the semantic overview for a
// canonical selector (coverage degrades, the summary reads
// nil, the entity list fails), the catalog read for a
// non-canonical selector, and the 404 for an unknown
// canonical id (the graph base row misses). Backend text
// never leaks.
func TestRepositoriesL6DeadDBShapes(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOver(t, repositoriesDeadDB(t)), true)
	// The graph legs succeed over the shaped fake, so the dead
	// DB surfaces at the first fatal PG touchpoint per
	// selector class.
	for _, tc := range []struct {
		route   string
		target  string
		status  int
		wantMsg string
	}{
		{"semantic overview", "/api/v0/repositories/repo-current/story", http.StatusInternalServerError, "repository story semantic overview read failed"},
		{"catalog match", "/api/v0/repositories/payments/story", http.StatusInternalServerError, "repository selector lookup failed"},
		{"graph selector", "/api/v0/repositories/billing-svc/story", http.StatusInternalServerError, "repository selector lookup failed"},
		{"unknown canonical", "/api/v0/repositories/repo-nope/story", http.StatusNotFound, "repository not found"},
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
	counter.AssertZero(t, "repositories l6 dead-DB shapes")
}

// TestRepositoriesL6ClientCancelParity pins the 499: with the
// request canceled, the pin maps the genuine client cancel to
// its fixed message on the standalone leg and the flag-ON leg
// identically. The OFF-forward leg cannot carry a canceled
// context (the forward itself fails), so parity is
// standalone==ON by design.
func TestRepositoriesL6ClientCancelParity(t *testing.T) {
	t.Parallel()

	seed := repositoriesStorySeed()
	library := repositoriesStoryMux(t, seed)
	srv, handler, core, counter := repositoriesL1Server(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	want := serveRepositoriesCanceled(standalone, "/api/v0/repositories/repo-current/story", "")
	got := serveRepositoriesCanceled(handler, "/api/v0/repositories/repo-current/story", "")
	// 499 is the pin's nonstandard client-closed status (no
	// net/http constant names it).
	if want.Code != 499 || !strings.Contains(want.Body.String(), "repository story lookup failed") {
		t.Fatalf("standalone cancel = %d %q, want 499 containing the lookup message", want.Code, want.Body.String())
	}
	assertRepositoriesParity(t, "repositories-l6-cancel/story", got, want)
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "repositories l6 cancel story")
}

// TestRepositoriesL6ScopedRelayEquality pins the denial leg on
// the flipped route: a foreign-class caller relays in both
// flag states, so ON and OFF answers are core's bytes
// identically, and junk/credential-less callers take the
// standing dest 401 in both states, with the library never
// touched by the gate.
func TestRepositoriesL6ScopedRelayEquality(t *testing.T) {
	t.Parallel()

	library := &repositoriesCountingMux{Handler: repositoriesStoryMux(t, repositoriesStorySeed())}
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
			if class == "browser session" {
				req.Header.Set("Cookie", "eshu_session=sess_123")
			} else {
				req.Header.Set("Cookie", "__Host-eshu_session=secure")
			}
		case "junk cookie", "credential-less":
			req.Header.Del("Authorization")
			if class == "junk cookie" {
				req.Header.Set("Cookie", "tracking=abc")
			}
		}
		req.Header.Set(correlationHeader, "parity-correlation")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	for _, target := range []string{
		"/api/v0/repositories/repo-current/story",
		"/api/v0/repositories/repo-current/story/",
		"/api/v1/repositories/repo-current/story",
	} {
		// Foreign classes relay explicitly in both flag
		// states: the core origin is the same seeded mux, so
		// ON and OFF answers are core's bytes identically
		// (the library judges the foreign class itself).
		for _, class := range []string{"scoped bearer", "oidc bearer", "browser session", "host-prefixed"} {
			srv.WithRepositoriesCompute(false)
			want := serve(target, class)
			srv.WithRepositoriesCompute(true)
			got := serve(target, class)
			assertRepositoriesParity(t, target+"/scoped-relay/"+class, got, want)
		}
		for _, class := range []string{"junk cookie", "credential-less"} {
			srv.WithRepositoriesCompute(false)
			wantOff := serve(target, class)
			srv.WithRepositoriesCompute(true)
			gotOn := serve(target, class)
			assertRepositoriesParity(t, target+"/deny/"+class, gotOn, wantOff)
			if gotOn.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: ON = %d, want the standing dest 401", target, class, gotOn.Code)
			}
		}
	}
	if got := library.calls.Load(); got != 0 {
		t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
	}
}
