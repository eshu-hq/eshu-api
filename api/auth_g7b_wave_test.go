// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// Auth-G7b L1 (eshu-hq/eshu-api#609, G6/G7 ruling sections 1 and 9): the
// four OIDC and GitHub login routes (#189 OIDC login, #188 OIDC callback,
// #185 GitHub login, #184 GitHub callback) ride the G7 seam at the OIDC
// and GitHub loops (api/router_auth.go). Flag off they keep their legacy
// terminated lanes byte for byte; flag on they serve the oauth_login
// library mux verbatim through the G7 lane, or the G1 local 503 when no
// G7b mux is wired. The mountable form is blocked on the upstream
// login-path injectable HTTP client seam plus internal/idpegress
// (unmounted fail-closed only at coreserve v0.3.0).

// g7bWant is the exact wave table, in the ruling's order.
var g7bWant = []string{
	d9OIDCLogin,      // #189 GET /api/v0/auth/oidc/login
	d9OIDCCallback,   // #188 GET /api/v0/auth/oidc/callback
	d9GitHubLogin,    // #185 GET /api/v0/auth/github/login
	d9GitHubCallback, // #184 GET /api/v0/auth/github/callback
}

// g7bProbes lists every G7b spelling the seam switches: the four exact
// paths. The D9 loops register exact paths only (no slash twins), so the
// slash spellings stay on the generic relay by design.
func g7bProbes() []g2Probe {
	var out []g2Probe
	for _, route := range g7bWant {
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "pc-g7b")
		out = append(out, g2Probe{method, path, classifyFamily(path)})
	}
	return out
}

// g7bOtherLibraries attaches a recording library to every earlier wave
// and to the other G6/G7 classes, so a test can prove none of them ever
// sees a G7b route.
func g7bOtherLibraries(srv *Server) []*recordingLibrary {
	others := make([]*recordingLibrary, 9)
	for i := range others {
		others[i] = &recordingLibrary{}
	}
	srv.WithAuthG2Library(others[0]).WithAuthG3Library(others[1]).WithAuthG4Library(others[2]).
		WithAuthG5aLibrary(others[3]).WithAuthG5bLibrary(others[4]).
		WithAuthG6aLibrary(others[5]).WithAuthG6bLibrary(others[6]).WithAuthG6cLibrary(others[7]).
		WithAuthG6dLibrary(others[8])
	srv.WithAuthG7aLibrary(&recordingLibrary{})
	return others
}

// TestAuthG7bRouteTableIsTheFourRoutes pins the wave table to exactly the
// four G7b patterns, each an entry of the OIDC or GitHub loop's table (and
// of no other registration table), and the exported list to a copy of it.
func TestAuthG7bRouteTableIsTheFourRoutes(t *testing.T) {
	got, ok := authG7bRouteTable().([]string)
	if !ok {
		t.Fatalf("authG7bRouteTable() = %T, want []string", authG7bRouteTable())
	}
	if strings.Join(got, "|") != strings.Join(g7bWant, "|") {
		t.Fatalf("authG7bRouteTable() = %v, want %v", got, g7bWant)
	}
	for _, r := range got {
		if !slices.Contains(d9Routes, r) && !slices.Contains(d9GitHubRoutes, r) {
			t.Errorf("G7b route %q is in neither the OIDC nor the GitHub loop's table", r)
		}
		for name, table := range map[string][]string{
			"d9SAMLRoutes": d9SAMLRoutes, "providerConfigRoutes": providerConfigRoutes,
			"adminIdentityRoutes": adminIdentityRoutes, "setupMutationRoutes": setupMutationRoutes,
			"d8Routes": d8Routes,
		} {
			if slices.Contains(table, r) {
				t.Errorf("G7b route %q also registers in %s", r, name)
			}
		}
	}
	if len(authG7bRouteSet) != len(g7bWant) {
		t.Fatalf("authG7bRouteSet holds %d routes, want %d", len(authG7bRouteSet), len(g7bWant))
	}
	exported := AuthG7bRoutes()
	if strings.Join(exported, "|") != strings.Join(g7bWant, "|") {
		t.Fatalf("AuthG7bRoutes() = %v, want %v", exported, g7bWant)
	}
	exported[0] = "mutated"
	if AuthG7bRoutes()[0] != g7bWant[0] {
		t.Fatal("AuthG7bRoutes() returned the seam's own slice, want a copy")
	}
}

// TestAuthG7bFlagOffKeepsLegacyLanes pins the dark default: with the flag
// off and a G7b library attached, every G7b spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG7bFlagOffKeepsLegacyLanes(t *testing.T) {
	lib := &recordingLibrary{}
	withLib := NewServer(skeletonTestKey).WithAuthG7bLibrary(lib)
	plain := NewServer(skeletonTestKey)
	for _, p := range g7bProbes() {
		for _, c := range g2Credentials() {
			got := g2Serve(withLib, p.method, p.path, c.apply)
			want := g2Serve(plain, p.method, p.path, c.apply)
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Errorf("%s %s [%s] flag off = %d %q, want the legacy lane %d %q",
					p.method, p.path, c.name, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			if g, w := g2HeadersSansDate(got.Header()), g2HeadersSansDate(want.Header()); g != w {
				t.Errorf("%s %s [%s] flag off headers = %s, want the legacy lane %s", p.method, p.path, c.name, g, w)
			}
		}
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("library served %v with the flag off, want nothing", served)
	}
	ctrl := g2Serve(plain, g7bProbes()[0].method, g7bProbes()[0].path, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	})
	if ctrl.Code != http.StatusServiceUnavailable {
		t.Fatalf("flag-off control = %d %q, want local 503", ctrl.Code, ctrl.Body.String())
	}
}

// TestAuthG7bFlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no G7b mux (every other wave's and
// class's mux wired) answers the G1 local 503 bytes for every spelling and
// credential class, never the relay, with zero core calls.
func TestAuthG7bFlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g7bOtherLibraries(srv)
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g7bProbes() {
		for _, c := range g2Credentials() {
			got := g2Serve(srv, p.method, p.path, c.apply)
			if got.Code != http.StatusServiceUnavailable || got.Body.String() != g1.Body.String() {
				t.Errorf("%s %s [%s] = %d %q, want the G1 local 503 %q", p.method, p.path, c.name, got.Code, got.Body.String(), g1.Body.String())
			}
			if got.Header().Get("Retry-After") != "" {
				t.Errorf("%s %s [%s] carries Retry-After; the local 503 is permanent", p.method, p.path, c.name)
			}
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
	for i, lib := range others {
		if served := lib.served(); len(served) != 0 {
			t.Fatalf("another library %d served G7b routes %v, want none", i, served)
		}
	}
}

// TestAuthG7bFlagOnServesLibraryVerbatim pins the seam wiring over a
// fake-attached library (the mountable form is blocked until the upstream
// login-path seam lands; until then no boot attaches a real mux): every
// spelling and credential class reaches the G7b library through the G7
// lane, its status, headers, and bytes come back unmodified, no other
// library sees a G7b route, and core is never contacted.
func TestAuthG7bFlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib := &laneLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g7bOtherLibraries(srv)
	srv.WithAuthG7bLibrary(lib)
	want := 0
	for _, p := range g7bProbes() {
		for _, c := range g2Credentials() {
			want++
			got := g2Serve(srv, p.method, p.path, c.apply)
			if got.Code != http.StatusAccepted || got.Body.String() != g2LibraryBody {
				t.Errorf("%s %s [%s] = %d %q, want the library 202 bytes", p.method, p.path, c.name, got.Code, got.Body.String())
			}
			h := got.Header()
			if h.Get("Content-Type") != "application/x-library" || h.Get("Cache-Control") != "no-store, private" ||
				strings.Join(h.Values("X-Library"), ",") != "one,two" {
				t.Errorf("%s %s [%s] headers = %v, want the library headers verbatim", p.method, p.path, c.name, h)
			}
		}
	}
	if served := lib.served(); len(served) != want {
		t.Fatalf("library served %d requests, want %d", len(served), want)
	}
	for i, other := range others {
		if served := other.served(); len(served) != 0 {
			t.Fatalf("another library %d served G7b routes %v, want none", i, served)
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG7bFlagOnMountsNoOtherRoute pins the seam scope: with the flag
// on, no other route ever reaches the G7b library: not the SAML triple
// (G7a, same seam), not the provider-config or admin-identity routes, not
// the d8, setup, or earlier-wave routes.
func TestAuthG7bFlagOnMountsNoOtherRoute(t *testing.T) {
	_ = newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	g7bOtherLibraries(srv)
	srv.WithAuthG7bLibrary(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	routes := append([]string(nil), d9SAMLRoutes...)
	routes = append(routes, providerConfigRoutes...)
	routes = append(routes, leafbGatedPatterns()...)
	routes = append(routes, adminIdentityRoutes...)
	routes = append(routes, signInPolicyRoute, setupStateRoute)
	routes = append(routes, d8Routes...)
	routes = append(routes, setupMutationRoutes...)
	routes = append(routes, authG2Routes...)
	routes = append(routes, authG3Routes...)
	routes = append(routes, authG4Routes...)
	routes = append(routes, AuthG5aRoutes()...)
	routes = append(routes, AuthG5bRoutes()...)
	routes = append(routes, AuthG6aRoutes()...)
	routes = append(routes, AuthG6bRoutes()...)
	routes = append(routes, AuthG6cRoutes()...)
	routes = append(routes, "GET /api/v0/auth/providers", "GET /api/v0/repositories")
	probed := 0
	for _, route := range routes {
		if authG7bRouteSet[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		g2Serve(srv, method, path, key)
		probed++
	}
	if probed < 40 {
		t.Fatalf("probed %d non-G7b routes, want the full neighbour set", probed)
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("the G7b library served non-G7b spellings %v, want none", served)
	}
}

// g7bCanaries are the secret-shaped strings the request-log test plants in
// queries, cookies, headers, and library answers. The login start legs
// carry no body; the callback legs carry the OAuth code and state in the
// query, and the library's answer carries the session.
var g7bCanaries = []string{
	"code-canary-7b1", "state-canary-7b1", "bearer-canary-7b1",
	"csrf-canary-7b1", "cookie-canary-7b1", "query-canary-7b1", "answer-canary-7b1",
}

// g7bEchoLibrary answers a canary body and a Set-Cookie without reading
// the request.
type g7bEchoLibrary struct{}

func (g7bEchoLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.ReadAll(r.Body)
	w.Header().Set("Set-Cookie", "__Host-eshu_session=answer-canary-7b1; Path=/; Secure; HttpOnly")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"login":"answer-canary-7b1"}`))
}

// TestAuthG7bRequestLogNeverCarriesQueryOrSecrets pins the logging hazard
// (G6/G7 ruling section 7): on every G7b spelling, served by the library
// and by the unconfigured local 503, neither the request log line nor GET
// /metrics carries any byte of the callback query (code, state), the
// bearer, the cookie, the CSRF header, or the library's answer.
func TestAuthG7bRequestLogNeverCarriesQueryOrSecrets(t *testing.T) {
	for _, leg := range []struct {
		name string
		lib  http.Handler
	}{{"library", g7bEchoLibrary{}}, {"unconfigured", nil}} {
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		srv := NewServer(skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).
			WithAuthG7bLibrary(leg.lib)
		h := srv.Handler("")
		lines := 0
		for _, p := range g7bProbes() {
			req := httptest.NewRequest(p.method, p.path+"?code=code-canary-7b1&state=state-canary-7b1&query-canary-7b1=1", nil)
			req.Header.Set("X-Correlation-ID", "corr-g7b-log")
			req.Header.Set("X-Eshu-CSRF", "csrf-canary-7b1")
			req.Header.Set("Authorization", "Bearer bearer-canary-7b1")
			req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "cookie-canary-7b1"})
			h.ServeHTTP(httptest.NewRecorder(), req)
			lines++
		}
		metrics := httptest.NewRecorder()
		h.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if got := strings.Count(logs.String(), `"msg":"api request"`); got != lines {
			t.Fatalf("%s: %d api request lines, want %d (one per request)", leg.name, got, lines)
		}
		for _, canary := range g7bCanaries {
			if strings.Contains(logs.String(), canary) {
				t.Errorf("%s: the request log carries %q", leg.name, canary)
			}
			if strings.Contains(metrics.Body.String(), canary) {
				t.Errorf("%s: GET /metrics carries %q", leg.name, canary)
			}
		}
	}
}

// TestAuthG7bNoEgressWhileUnmounted is the no-egress pin tripwire: with
// the flag on, the OIDC issuer and the GitHub API root pointed at counting
// local HTTP servers (env and provider-config-shaped values), and no G7b
// mux attached, all four routes answer the G1 local 503 with zero server
// hits. A future pin bump or boot edit that makes G7b fetch turns this red.
func TestAuthG7bNoEgressWhileUnmounted(t *testing.T) {
	oidcHits := 0
	oidc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		oidcHits++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer oidc.Close()
	githubHits := 0
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		githubHits++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer github.Close()
	t.Setenv("ESHU_AUTH_OIDC_ENABLED", "1")
	t.Setenv("ESHU_AUTH_OIDC_CONFIG_FILE", oidc.URL+"/oidc.json")
	t.Setenv("ESHU_AUTH_GITHUB_ENABLED", "1")
	t.Setenv("ESHU_AUTH_GITHUB_CONFIG_FILE", github.URL+"/github.json")
	core := newCountingCore(t)
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	h := srv.Handler("")
	for _, p := range g7bProbes() {
		for _, c := range g2Credentials() {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(p.method, p.path, nil)
			c.apply(req)
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s %s [%s] = %d, want the G1 local 503", p.method, p.path, c.name, rec.Code)
			}
		}
	}
	if oidcHits != 0 || githubHits != 0 {
		t.Fatalf("unmounted G7b reached the IdP servers: oidc=%d github=%d, want zero", oidcHits, githubHits)
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}
