// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"testing"
)

// Auth-G4 L1 (eshu-hq/eshu-api#569): the seven session and token
// lifecycle routes (#348 POST and #168 DELETE browser-session, #317 PATCH
// browser-session/context, #186 GET and #349 POST local/api-tokens, #350
// POST .../{token_id}/revoke, #351 POST .../{token_id}/rotate) and their
// trailing-slash twins ride one seam in the d8 loop, wrapped around the G2
// seam. Flag off they keep the d8 lane exactly; flag on they bypass d8Gate
// and serve the session_write library mux verbatim, or the G1 local 503
// when no G4 mux is wired.

// g4Want is the exact wave table, in d8 registration order.
var g4Want = []string{
	"POST /api/v0/auth/browser-session",
	"DELETE /api/v0/auth/browser-session",
	"PATCH /api/v0/auth/browser-session/context",
	"GET /api/v0/auth/local/api-tokens",
	"POST /api/v0/auth/local/api-tokens",
	"POST /api/v0/auth/local/api-tokens/{token_id}/revoke",
	"POST /api/v0/auth/local/api-tokens/{token_id}/rotate",
}

// g4Probes lists every G4 spelling: the seven exact paths (wildcards
// filled) and their trailing-slash twins.
func g4Probes() []g2Probe {
	var out []g2Probe
	for _, route := range g4Want {
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "tok-p")
		family := classifyFamily(path)
		out = append(out, g2Probe{method, path, family}, g2Probe{method, path + "/", family})
	}
	return out
}

// TestAuthG4RouteTableIsTheSevenRoutes pins the wave table to exactly the
// seven G4 patterns, each a d8 gated route with a slash twin (the seam
// lives in the d8 loop), and the exported list to a copy of it.
func TestAuthG4RouteTableIsTheSevenRoutes(t *testing.T) {
	got, ok := authG4RouteTable().([]string)
	if !ok {
		t.Fatalf("authG4RouteTable() = %T, want []string", authG4RouteTable())
	}
	if strings.Join(got, "|") != strings.Join(g4Want, "|") {
		t.Fatalf("authG4RouteTable() = %v, want %v", got, g4Want)
	}
	gated := map[string]bool{}
	for _, r := range d8GatedRoutes {
		gated[r] = true
	}
	for _, r := range got {
		if !gated[r] {
			t.Errorf("G4 route %q is not a d8 gated route; the seam would never see it", r)
		}
		if d8SlashSkip[r] {
			t.Errorf("G4 route %q has no slash twin in the d8 loop", r)
		}
	}
	exported := AuthG4Routes()
	if strings.Join(exported, "|") != strings.Join(g4Want, "|") {
		t.Fatalf("AuthG4Routes() = %v, want %v", exported, g4Want)
	}
	exported[0] = "mutated"
	if AuthG4Routes()[0] != g4Want[0] {
		t.Fatal("AuthG4Routes() returned the seam's own slice, want a copy")
	}
}

// TestAuthG4NoRouteInTwoWaves pins that no pattern is served by two auth
// waves: the G2, G3, and G4 seams own disjoint route sets.
func TestAuthG4NoRouteInTwoWaves(t *testing.T) {
	owner := map[string]string{}
	for _, wave := range []struct {
		name   string
		routes []string
	}{{"G2", authG2Routes}, {"G3", authG3Routes}, {"G4", authG4Routes}} {
		for _, r := range wave.routes {
			if prev, dup := owner[r]; dup {
				t.Errorf("route %q is in both %s and %s", r, prev, wave.name)
			}
			owner[r] = wave.name
		}
	}
	if len(owner) != len(authG2Routes)+len(authG3Routes)+len(authG4Routes) {
		t.Fatalf("waves own %d distinct routes, want %d", len(owner), len(authG2Routes)+len(authG3Routes)+len(authG4Routes))
	}
}

// TestAuthG4FlagOffKeepsLegacyLanes pins the dark default: with the flag
// off and a G4 library attached, every G4 spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG4FlagOffKeepsLegacyLanes(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	withLib := NewServer(core.srv.URL, skeletonTestKey).WithAuthG4Library(lib)
	plain := NewServer(core.srv.URL, skeletonTestKey)
	for _, p := range g4Probes() {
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
	if core.calls.Load() == 0 {
		t.Fatal("positive control: the flag-off legacy lanes never reached core; the core detector is broken")
	}
}

// TestAuthG4FlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no G4 mux (even with the G2 and G3 muxes
// wired) answers the G1 local 503 bytes for every spelling and credential
// class, never the relay, with zero core calls.
func TestAuthG4FlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	g2, g3 := &recordingLibrary{}, &recordingLibrary{}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(g2).WithAuthG3Library(g3)
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g4Probes() {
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
	if served := append(g2.served(), g3.served()...); len(served) != 0 {
		t.Fatalf("the G2 or G3 library served G4 routes %v, want none", served)
	}
}

// TestAuthG4FlagOnNilCoreAnswersG1NilCore503 mirrors the G1 nil-core leg.
func TestAuthG4FlagOnNilCoreAnswersG1NilCore503(t *testing.T) {
	srv := NewServer("", skeletonTestKey).WithAuthCompute(true).WithAuthG4Library(&recordingLibrary{})
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	for _, p := range g4Probes() {
		got := g2Serve(srv, p.method, p.path, func(*http.Request) {})
		if got.Code != http.StatusServiceUnavailable || got.Body.String() != g1.Body.String() {
			t.Errorf("%s %s = %d %q, want the G1 nil-core 503 %q", p.method, p.path, got.Code, got.Body.String(), g1.Body.String())
		}
	}
}

// TestAuthG4FlagOnServesLibraryVerbatim pins the mount: every spelling and
// credential class reaches the G4 library (d8Gate bypassed, so even a
// credential-less request does), its status, headers, and bytes come back
// unmodified, neither the G2 nor the G3 library sees a G4 route, and core
// is never contacted.
func TestAuthG4FlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib, g2, g3 := &recordingLibrary{}, &recordingLibrary{}, &recordingLibrary{}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).
		WithAuthG2Library(g2).WithAuthG3Library(g3).WithAuthG4Library(lib)
	want := 0
	for _, p := range g4Probes() {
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
	if served := append(g2.served(), g3.served()...); len(served) != 0 {
		t.Fatalf("the G2 or G3 library served G4 routes %v, want none", served)
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG4FlagOnMountsNoOtherRoute pins the mount scope: with the flag
// on, no other d8, G2, G3, or unrelated route ever reaches the G4 library.
func TestAuthG4FlagOnMountsNoOtherRoute(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).
		WithAuthG2Library(&recordingLibrary{}).WithAuthG3Library(&recordingLibrary{}).WithAuthG4Library(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	routes := append([]string(nil), d8Routes...)
	routes = append(routes, authG2Routes...)
	routes = append(routes, authG3Routes...)
	routes = append(routes, adminIdentityRoutes...)
	routes = append(routes, "GET /api/v0/auth/sessions", "GET /api/v0/auth/admin/api-tokens",
		"PUT /api/v0/auth/browser-session", "GET /api/v0/repositories")
	for _, route := range routes {
		if authG4RouteSet[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		g2Serve(srv, method, path, key)
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("the G4 library served non-G4 routes %v, want none", served)
	}
}

// TestAuthG4FlagOnFilesLocalOutcomes pins the dispatch signal: a library
// answer files local_ok (or local_503 / local_retryable_503 when the
// library itself answers 503), the unconfigured lane files local_503, and
// no core latency is ever recorded, on a write and on the list.
func TestAuthG4FlagOnFilesLocalOutcomes(t *testing.T) {
	for _, probe := range []struct{ method, path string }{
		{http.MethodPost, "/api/v0/auth/local/api-tokens"},
		{http.MethodGet, "/api/v0/auth/local/api-tokens"},
	} {
		core := newCountingCore(t)
		tel := NewTelemetry(discardLogger())
		family := classifyFamily(probe.path)
		srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).WithAuthG4Library(&recordingLibrary{})
		g2Serve(srv, probe.method, probe.path, func(*http.Request) {})
		srv.WithAuthG4Library(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		g2Serve(srv, probe.method, probe.path, func(*http.Request) {})
		srv.WithAuthG4Library(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
		g2Serve(srv, probe.method, probe.path, func(*http.Request) {})
		srv.WithAuthG4Library(nil)
		g2Serve(srv, probe.method, probe.path, func(*http.Request) {})
		native := tel.snapshot().dispatches[family]["native"]
		for outcome, want := range map[string]uint64{outcomeLocalOK: 1, outcomeLocalRetryable: 1, outcomeLocal503: 2} {
			if got := native[outcome]; got != want {
				t.Errorf("%s %s dispatches[%s][native][%s] = %d, want %d (all: %v)", probe.method, probe.path, family, outcome, got, want, native)
			}
		}
		for outcome := range native {
			if strings.HasPrefix(outcome, "core") {
				t.Errorf("%s %s flag-on lane filed core outcome %q", probe.method, probe.path, outcome)
			}
		}
		if n := core.calls.Load(); n != 0 {
			t.Fatalf("%s %s core calls = %d, want 0", probe.method, probe.path, n)
		}
	}
}
