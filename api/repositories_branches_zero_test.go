// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Repositories L2 branches runtime zero-core + readiness
// proof (census docs/decisions/repositories-census.md L2):
// for the flipped branches route, flag ON answers the
// shared-key class locally with the transport tripwire and
// the core counter at zero and a graph store span as the
// local evidence, while foreign credential classes still
// relay explicitly and credential-less callers still get the
// standing 401 with zero core contact. Branches is
// graph-AND-PG-legged (pinned handler source consumes the
// graph selector/ref legs and the content refs/fallback
// legs), so graph-unready OR db-unready answers the local
// 503 before the library is touched. Dead-DB and
// failure-injection shapes prove the handler failure stages
// answer locally with zero core contact. A DB-nil library
// mux is deliberately never built here: the seam 503s every
// branches spelling instead (pinned below), the same
// unreachable-configuration argument as L1.

// TestZeroCore_RepositoriesL2BranchesClaim is the static
// zero-core half for #260.
func TestZeroCore_RepositoriesL2BranchesClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/repositories/{repo_id}/branches", Handler: "Server.serveRepositoriesBranchesLocal", Credential: "shared-key"},
	})
}

// repositoriesBranchesZeroPath is the census-valid
// shared-key target for the runtime proof.
const repositoriesBranchesZeroPath = "/api/v0/repositories/repo-current/branches"

// TestRepositoriesL2FlagOnRelayPreservation pins that flag
// ON does not move the gate on the flipped branches route.
func TestRepositoriesL2FlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	library := &repositoriesCountingMux{Handler: repositoriesSeededMux(t, repositoriesBranchesSeed())}
	_, handler, core, _ := repositoriesL1Server(t, library, true)
	serve := func(class string) *httptest.ResponseRecorder {
		req := authedRequest(http.MethodGet, repositoriesBranchesZeroPath)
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
}

// TestRepositoriesL2OnUsesNoDefaultClient pins the full
// runtime zero-core claim on the real seeded library serve.
// Not parallel: it swaps http.DefaultTransport.
func TestRepositoriesL2OnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := repositoriesSeededMux(t, repositoriesBranchesSeed())
	_, handler, core, counter := repositoriesL1Server(t, library, true)

	recorder := &storespans.RecordingStoreSpans{}
	req := authedRequest(http.MethodGet, repositoriesBranchesZeroPath)
	req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("branches = %d %q, want the local handler 200", rec.Code, rec.Body.String())
	}
	// Non-vacuous: the served bytes carry the seeded ref rows.
	for _, want := range []string{`"name":"main"`, `"head_sha":"aaa000"`, `"default_branch":"main"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("branches body lacks %s, the graph/PG rows never reached the bytes: %.500q", want, rec.Body.String())
		}
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "repositories l2 branches real-library serve")
	found := false
	for _, span := range recorder.Snapshot() {
		if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
			found = true
		}
	}
	if !found {
		t.Errorf("no %s neo4j span in %v, want the local graph read", graphread.ImpactSpanName, recorder.Snapshot())
	}
}

// TestRepositoriesL2ReadinessGates pins the seam split:
// branches needs BOTH stores, so the flipped route stops on
// the not-configured 503 while the graph is unready or while
// the reader is unready (library untouched, zero core). The
// trailing-slash twin rides the same gate: unready answers
// the 503, ready reaches the library (which 404s the twin
// exactly as core does today — the parity suite pins the
// bytes).
func TestRepositoriesL2ReadinessGates(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		target     string
		graph      bool
		db         bool
		wantStatus int
		wantBody   string
	}{
		{"graph unready", "/api/v0/repositories/repo-current/branches", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"db unready", "/api/v0/repositories/repo-current/branches", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"both ready", "/api/v0/repositories/repo-current/branches", true, true, http.StatusOK, ""},
		{"slash graph unready", "/api/v0/repositories/repo-current/branches/", false, true, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"slash db unready", "/api/v0/repositories/repo-current/branches/", true, false, http.StatusServiceUnavailable, "repositories compute is not configured"},
		{"slash both ready", "/api/v0/repositories/repo-current/branches/", true, true, http.StatusNotFound, "404 page not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			library := &repositoriesCountingMux{Handler: repositoriesSeededMux(t, repositoriesBranchesSeed())}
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
			counter.AssertZero(t, "repositories l2 readiness "+tc.name)
		})
	}
}

// TestRepositoriesL2DeadDBShapes proves the branches route
// answers through the local lane over the dead DB (never a
// mux 404, never core): a canonical selector fails at the
// refs read with the fixed 500, and a non-canonical
// selector fails at the catalog match with the fixed
// lookup-failure 500. Backend text never leaks.
func TestRepositoriesL2DeadDBShapes(t *testing.T) {
	t.Parallel()

	_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOver(t, repositoriesDeadDB(t)), true)
	for _, tc := range []struct {
		route   string
		target  string
		wantMsg string
	}{
		{"refs read", "/api/v0/repositories/repo-current/branches", "repository branches ref read failed"},
		{"catalog match", "/api/v0/repositories/payments/branches", "repository selector lookup failed"},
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
	counter.AssertZero(t, "repositories l2 dead-DB shapes")
}

// TestRepositoriesL2FailureAttribution proves the refs
// failure stage answers its own fixed message with zero
// core contact and no backend text. The fallback file leg
// instead degrades to the empty 200 by pin design
// (indexedCommitSHA swallows the read error and reports no
// commit row), pinned here against the same seeded world.
func TestRepositoriesL2FailureAttribution(t *testing.T) {
	t.Parallel()

	const marker = "repositories-l2-forced-read-failure"
	refsFail := repositoriesBranchesSeed()
	refsFail.fail = map[string]error{"FROM repository_refs": errors.New(marker)}
	_, handler, core, counter := repositoriesL1Server(t, repositoriesSeededMux(t, refsFail), true)
	rec := serveRepositoriesIdentical(handler, "/api/v0/repositories/repo-current/branches", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "repository branches ref read failed") {
		t.Errorf("refs fail = %d %q, want the 500 ref read message", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), marker) {
		t.Errorf("refs fail body leaks backend text: %q", rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "repositories l2 failure attribution refs")

	filesFail := repositoriesBranchesSeed()
	filesFail.fail = map[string]error{"ORDER BY relative_path": errors.New(marker)}
	_, filesHandler, filesCore, filesCounter := repositoriesL1Server(t, repositoriesSeededMux(t, filesFail), true)
	rec = serveRepositoriesIdentical(filesHandler, "/api/v0/repositories/repo-unknown/branches", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"branches":[]`) {
		t.Errorf("files fail = %d %q, want the degraded empty 200", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), marker) {
		t.Errorf("files fail body leaks backend text: %q", rec.Body.String())
	}
	if filesCore.hits != 0 {
		t.Errorf("core hits = %d, want 0", filesCore.hits)
	}
	filesCounter.AssertZero(t, "repositories l2 failure attribution files")
}

// TestRepositoriesL2ScopedRelayEquality pins the denial
// leg on the flipped branches route: a foreign-class caller
// relays in both flag states, so ON and OFF answers are
// core's bytes identically, and junk/credential-less
// callers take the standing 401 in both states, with the
// library never touched by the gate.
func TestRepositoriesL2ScopedRelayEquality(t *testing.T) {
	t.Parallel()

	library := &repositoriesCountingMux{Handler: repositoriesSeededMux(t, repositoriesBranchesSeed())}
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
	target := "/api/v0/repositories/repo-current/branches"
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
	if got := library.calls.Load(); got != 0 {
		t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
	}
}
