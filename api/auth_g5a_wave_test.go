// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"testing"
)

// Auth-G5a L1 (eshu-hq/eshu-api#581, G5 ruling sections 1 and 10): the
// five self-service credential routes (#358 login, #361 password rotate,
// #354 break-glass session, #359 and #360 TOTP begin and confirm) ride the
// G5 seam. Login, rotate, and break-glass session are d8 public routes
// (exact paths only, no slash twin); TOTP begin and confirm are d8 gated
// routes whose slash twins ride the same seam. Flag off they keep their d8
// lane exactly; flag on they serve the identity_login library mux through
// the write lane, or the G1 local 503 when no G5a mux is wired.

// g5aWant is the exact wave table, in ruling order.
var g5aWant = []string{
	"POST /api/v0/auth/local/login",
	"POST /api/v0/auth/local/password/rotate",
	"POST /api/v0/auth/local/break-glass/session",
	"POST /api/v0/auth/local/mfa/totp/begin",
	"POST /api/v0/auth/local/mfa/totp/confirm",
}

// g5aPublic reports whether route is a d8 public route (exact path only).
func g5aPublic(route string) bool {
	for _, r := range d8PublicRoutes {
		if r == route {
			return true
		}
	}
	return false
}

// g5aProbes lists every G5a spelling the seam switches: the five exact
// paths, plus the slash twins of the two gated TOTP routes.
func g5aProbes() []g2Probe {
	var out []g2Probe
	for _, route := range g5aWant {
		method, path, _ := strings.Cut(route, " ")
		family := classifyFamily(path)
		out = append(out, g2Probe{method, path, family})
		if !g5aPublic(route) {
			out = append(out, g2Probe{method, path + "/", family})
		}
	}
	return out
}

// TestAuthG5aRouteTableIsTheFiveRoutes pins the wave table to exactly the
// five G5a patterns: login, rotate, and break-glass session are d8 public
// routes (exact only), TOTP begin and confirm are d8 gated routes with a
// slash twin, and the exported list is a copy.
func TestAuthG5aRouteTableIsTheFiveRoutes(t *testing.T) {
	got, ok := authG5aRouteTable().([]string)
	if !ok {
		t.Fatalf("authG5aRouteTable() = %T, want []string", authG5aRouteTable())
	}
	if strings.Join(got, "|") != strings.Join(g5aWant, "|") {
		t.Fatalf("authG5aRouteTable() = %v, want %v", got, g5aWant)
	}
	gated := map[string]bool{}
	for _, r := range d8GatedRoutes {
		gated[r] = true
	}
	wantPublic := map[string]bool{d8Login: true, d8PasswordRotate: true, d8BreakGlassSession: true}
	for _, r := range got {
		switch {
		case wantPublic[r]:
			if !g5aPublic(r) || gated[r] {
				t.Errorf("G5a route %q must be a d8 public route only", r)
			}
		case !gated[r] || g5aPublic(r):
			t.Errorf("G5a route %q must be a d8 gated route only", r)
		case d8SlashSkip[r]:
			t.Errorf("G5a route %q has no slash twin in the d8 loop", r)
		}
		if !authG5aRouteSet[r] {
			t.Errorf("G5a route %q is not in the seam's lookup set", r)
		}
	}
	if len(authG5aRouteSet) != len(g5aWant) {
		t.Errorf("authG5aRouteSet holds %d routes, want %d", len(authG5aRouteSet), len(g5aWant))
	}
	exported := AuthG5aRoutes()
	if strings.Join(exported, "|") != strings.Join(g5aWant, "|") {
		t.Fatalf("AuthG5aRoutes() = %v, want %v", exported, g5aWant)
	}
	exported[0] = "mutated"
	if AuthG5aRoutes()[0] != g5aWant[0] {
		t.Fatal("AuthG5aRoutes() returned the seam's own slice, want a copy")
	}
}

// TestAuthG5aFlagOffKeepsLegacyLanes pins the dark default: with the flag
// off and a G5a library attached, every G5a spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG5aFlagOffKeepsLegacyLanes(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	withLib := NewServer(core.srv.URL, skeletonTestKey).WithAuthG5aLibrary(lib)
	plain := NewServer(core.srv.URL, skeletonTestKey)
	for _, p := range g5aProbes() {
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

// TestAuthG5aFlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no G5a mux (even with every earlier
// wave's mux and the G5b mux wired) answers the G1 local 503 bytes for
// every spelling and credential class, never the relay, with zero core
// calls, and no other library sees a G5a route.
func TestAuthG5aFlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	others := []*recordingLibrary{{}, {}, {}, {}}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).
		WithAuthG2Library(others[0]).WithAuthG3Library(others[1]).WithAuthG4Library(others[2]).WithAuthG5bLibrary(others[3])
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g5aProbes() {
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
			t.Fatalf("library %d served G5a routes %v, want none", i, served)
		}
	}
}

// TestAuthG5aFlagOnNilCoreAnswersG1NilCore503 mirrors the G1 nil-core leg.
func TestAuthG5aFlagOnNilCoreAnswersG1NilCore503(t *testing.T) {
	srv := NewServer("", skeletonTestKey).WithAuthCompute(true).WithAuthG5aLibrary(&recordingLibrary{})
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	for _, p := range g5aProbes() {
		got := g2Serve(srv, p.method, p.path, func(*http.Request) {})
		if got.Code != http.StatusServiceUnavailable || got.Body.String() != g1.Body.String() {
			t.Errorf("%s %s = %d %q, want the G1 nil-core 503 %q", p.method, p.path, got.Code, got.Body.String(), g1.Body.String())
		}
	}
}

// TestAuthG5aFlagOnServesLibraryVerbatim pins the mount: every G5a
// spelling and credential class reaches the G5a library through the write
// lane (d8Gate bypassed on the gated pair, so even a credential-less
// request does), its status, headers, and bytes come back unmodified, no
// other wave's library sees a G5a route, and core is never contacted.
func TestAuthG5aFlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib := &laneLibrary{}
	others := []*recordingLibrary{{}, {}, {}, {}}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).
		WithAuthG2Library(others[0]).WithAuthG3Library(others[1]).WithAuthG4Library(others[2]).
		WithAuthG5bLibrary(others[3]).WithAuthG5aLibrary(lib)
	want := 0
	for _, p := range g5aProbes() {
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
	for i, write := range lib.lanes() {
		if !write {
			t.Errorf("request %d reached the G5a library outside the write lane", i)
		}
	}
	for i, other := range others {
		if served := other.served(); len(served) != 0 {
			t.Fatalf("library %d served G5a routes %v, want none", i, served)
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG5aFlagOnMountsNoOtherRoute pins the mount scope: with the flag
// on, no other d8, setup, admin-identity, G2, G3, or G4 route, no slash
// spelling of the three public G5a routes (those stay on the generic
// relay), and no unrelated route ever reaches the G5a library.
func TestAuthG5aFlagOnMountsNoOtherRoute(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).
		WithAuthG2Library(&recordingLibrary{}).WithAuthG3Library(&recordingLibrary{}).
		WithAuthG4Library(&recordingLibrary{}).WithAuthG5bLibrary(&recordingLibrary{}).WithAuthG5aLibrary(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	none := func(*http.Request) {}
	routes := append([]string(nil), d8Routes...)
	routes = append(routes, setupMutationRoutes...)
	routes = append(routes, authG2Routes...)
	routes = append(routes, authG3Routes...)
	routes = append(routes, authG4Routes...)
	routes = append(routes, adminIdentityRoutes...)
	routes = append(routes, "GET /api/v0/auth/local/login", "PUT /api/v0/auth/local/mfa/totp/begin",
		"GET /api/v0/auth/local/mfa/totp/confirm", "POST /api/v0/auth/local/mfa/totp", "GET /api/v0/repositories")
	for _, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		if !authG5aRouteSet[route] {
			g2Serve(srv, method, path, key)
			g2Serve(srv, method, path, none)
		}
		if g5aPublic(route) {
			g2Serve(srv, method, path+"/", key)
			g2Serve(srv, method, path+"/", none)
			g2Serve(srv, method, path+"/probe", none)
		}
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("the G5a library served non-G5a spellings %v, want none", served)
	}
}

// TestAuthG5aFlagOnFilesLocalOutcomes pins the dispatch signal on a public
// and a gated G5a route: a library answer files local_ok (or local_503 /
// local_retryable_503 when the library itself answers 503), the
// unconfigured lane files local_503, and no core latency is ever recorded.
func TestAuthG5aFlagOnFilesLocalOutcomes(t *testing.T) {
	for _, path := range []string{"/api/v0/auth/local/login", "/api/v0/auth/local/mfa/totp/begin"} {
		core := newCountingCore(t)
		tel := NewTelemetry(discardLogger())
		family := classifyFamily(path)
		srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).WithAuthG5aLibrary(&recordingLibrary{})
		g2Serve(srv, http.MethodPost, path, func(*http.Request) {})
		srv.WithAuthG5aLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		g2Serve(srv, http.MethodPost, path, func(*http.Request) {})
		srv.WithAuthG5aLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
		g2Serve(srv, http.MethodPost, path, func(*http.Request) {})
		srv.WithAuthG5aLibrary(nil)
		g2Serve(srv, http.MethodPost, path, func(*http.Request) {})
		native := tel.snapshot().dispatches[family]["native"]
		for outcome, want := range map[string]uint64{outcomeLocalOK: 1, outcomeLocalRetryable: 1, outcomeLocal503: 2} {
			if got := native[outcome]; got != want {
				t.Errorf("POST %s dispatches[%s][native][%s] = %d, want %d (all: %v)", path, family, outcome, got, want, native)
			}
		}
		for outcome := range native {
			if strings.HasPrefix(outcome, "core") {
				t.Errorf("POST %s flag-on lane filed core outcome %q", path, outcome)
			}
		}
		if n := core.calls.Load(); n != 0 {
			t.Fatalf("POST %s core calls = %d, want 0", path, n)
		}
	}
}
