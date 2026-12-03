// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Repositories L4 content-B verdict proof (epic #69, repositories
// wave, census docs/decisions/repositories-census.md L4): the
// bounded-budget verdicts — the stats 504, the genuine 2 s route
// timeout degrade, and the 499 client-cancel mapping — plus the
// scoped-class relay equality. Dead-DB, failure attribution, and
// readiness shapes live in the zero suite beside the claims.

// mustRepositoriesContentBFallbackHandler builds a flag-ON
// db-ready dest server over the caller's (failing) seed for
// the verdict spot checks.
func mustRepositoriesContentBFallbackHandler(t *testing.T, seed *repositoriesPGSeed) http.Handler {
	t.Helper()
	_, handler, _, _ := repositoriesL1Server(t, repositoriesContentBMux(t, seed), true)
	return handler
}

// TestRepositoriesStatsSelectorTimeoutParity pins the stats
// 504 in parity: a bounded selector read that outruns its
// budget maps to 504 with the fixed lookup-failure body,
// never a 400 downgrade and never a relay. The injected error
// wraps the genuine context.DeadlineExceeded, so the pin maps
// it through its real timeout branch.
func TestRepositoriesStatsSelectorTimeoutParity(t *testing.T) {
	t.Parallel()
	seed := repositoriesContentBSeed()
	seed.fail = map[string]error{"local_path' = $1": context.DeadlineExceeded}
	runRepositoriesDualDifferentialWithSeed(t, "repositories-stats-selector-timeout",
		[]repositoriesParityInput{
			{"selector timeout", "/api/v0/repositories/payments/stats", ""},
		}, seed)

	rec := serveRepositoriesIdentical(mustRepositoriesContentBFallbackHandler(t, seed),
		"/api/v0/repositories/payments/stats", "")
	if rec.Code != http.StatusGatewayTimeout || !strings.Contains(rec.Body.String(), "repository selector lookup failed") {
		t.Errorf("stats selector timeout = %d %q, want the 504 lookup shape", rec.Code, rec.Body.String())
	}
}

// TestRepositoriesStatsRealTimeoutDegrade pins the stats 2 s
// route timeout end to end: with the content coverage read
// blocked, the pin's own budget expires and the route degrades
// to the 200 partial with the timeout last_error and the
// timeout missing-evidence vocabulary — the genuine budget
// path, not an injected error value. The fake honors the
// query context only on the armed fragment; every other leg
// answers from the seed. Slow by design (~2 s per leg).
func TestRepositoriesStatsRealTimeoutDegrade(t *testing.T) {
	t.Parallel()
	seed := repositoriesContentBSeed()
	seed.fail = map[string]error{"SELECT count(*) FROM content_files": errFakeHonorCtx}
	runRepositoriesDualDifferentialWithSeed(t, "repositories-stats-timeout",
		[]repositoriesParityInput{
			{"coverage timeout", "/api/v0/repositories/repo-current/stats", ""},
		}, seed)

	rec := serveRepositoriesIdentical(mustRepositoriesContentBFallbackHandler(t, seed),
		"/api/v0/repositories/repo-current/stats", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("stats timeout = %d %q, want the degraded 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"file_count":null`, `"entity_count":null`,
		`"counts_available":false`, `"timeout":true`, `"truncated":true`,
		`"missing_evidence":["content_store_coverage_timeout"]`,
		`"last_error":"content store coverage exceeded 2s route timeout"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("stats timeout lacks %s (budget never expired?): %.600q", want, rec.Body.String())
		}
	}
}

// serveRepositoriesCanceled issues one shared-key GET over a
// pre-canceled context: the pin maps a genuine client cancel
// to its 499.
func serveRepositoriesCanceled(handler http.Handler, target, accept string) *httptest.ResponseRecorder {
	ctx, cancel := context.WithCancel(context.Background())
	req := authedRequest(http.MethodGet, target)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	req = req.WithContext(ctx)
	cancel()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestRepositoriesL4ClientCancelParity pins the 499s: with
// the request canceled and the in-flight read returning the
// genuine context error, each route answers 499 with its
// fixed message on the standalone leg and the flag-ON leg
// identically. The OFF-forward leg cannot carry a canceled
// context (the forward itself fails), so parity is
// standalone==ON, documented here, not excepted.
func TestRepositoriesL4ClientCancelParity(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		route   string
		target  string
		frag    string
		wantMsg string
	}{
		// Content and stats fail first at the graph
		// selector/ref legs (the real QueryRunner honors
		// the canceled context), so no failure injection
		// is armed: the 499s below are the pin's own
		// cancel mapping on the first failing leg.
		{"content", "/api/v0/repositories/repo-current/content?path=cmd/api/main.go", "", "repository content lookup failed"},
		{"coverage", "/api/v0/repositories/repo-current/coverage", "SELECT count(*) FROM content_files", "repository coverage query failed"},
		{"stats", "/api/v0/repositories/repo-current/stats", "", "repository stats query failed"},
	} {
		t.Run(tc.route, func(t *testing.T) {
			t.Parallel()
			seed := repositoriesContentBSeed()
			if tc.frag != "" {
				seed.fail = map[string]error{tc.frag: errFakeHonorCtx}
			}
			library := repositoriesContentBMux(t, seed)
			srv, handler, core, counter := repositoriesL1Server(t, library, true)
			standalone := deprecationHeadersMiddleware(
				v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

			want := serveRepositoriesCanceled(standalone, tc.target, "")
			got := serveRepositoriesCanceled(handler, tc.target, "")
			// 499 is the pin's nonstandard client-closed
			// status (no net/http constant names it).
			if want.Code != 499 || !strings.Contains(want.Body.String(), tc.wantMsg) {
				t.Errorf("standalone cancel = %d %q, want 499 containing %q", want.Code, want.Body.String(), tc.wantMsg)
			}
			assertRepositoriesParity(t, "repositories-l4-cancel/"+tc.route, got, want)
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "repositories l4 cancel "+tc.route)
		})
	}
}

// TestRepositoriesL4ScopedRelayEquality pins the denial leg on
// the flipped content-B routes: a foreign-class caller relays
// in both flag states, so ON and OFF answers are core's bytes
// identically, and junk/credential-less callers take the
// standing dest 401 in both states, with the library never
// touched by the gate.
func TestRepositoriesL4ScopedRelayEquality(t *testing.T) {
	t.Parallel()

	library := &repositoriesCountingMux{Handler: repositoriesContentBMux(t, repositoriesContentBSeed())}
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
		"/api/v0/repositories/repo-current/content?path=cmd/api/main.go",
		"/api/v0/repositories/repo-current/coverage",
		"/api/v0/repositories/repo-current/stats",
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
