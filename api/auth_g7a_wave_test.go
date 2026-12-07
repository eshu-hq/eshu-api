// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Auth-G7a L1 (eshu-hq/eshu-api#606, G6/G7 ruling sections 1 and 9): the
// three SAML login routes (#193 metadata, #192 login, #365 ACS) ride the
// G7 seam at the SAML registration loop (api/router_auth.go). Flag off
// they keep their termination lane exactly; flag on they serve the
// saml_login library mux verbatim through the G7 lane, or the G1 local
// 503 when no G7a mux is wired. The loop registers exact paths only, so
// the slash spellings never reach the library.

// g7aWant is the exact wave table, in the ruling's order.
var g7aWant = []string{
	"GET /api/v0/auth/saml/providers/{provider_id}/metadata",
	"GET /api/v0/auth/saml/providers/{provider_id}/login",
	"POST /api/v0/auth/saml/providers/{provider_id}/acs",
}

// g7aProbes lists every G7a spelling the seam switches: the three exact
// paths with the provider wildcard filled.
func g7aProbes() []g2Probe {
	var out []g2Probe
	for _, route := range g7aWant {
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "pc-g7a")
		out = append(out, g2Probe{method, path, classifyFamily(path)})
	}
	return out
}

// g7aOtherLibraries attaches a recording library to every earlier wave
// and to the five other G6/G7 classes, so a test can prove none of them
// ever sees a G7a route.
func g7aOtherLibraries(srv *Server) []*recordingLibrary {
	others := make([]*recordingLibrary, 10)
	for i := range others {
		others[i] = &recordingLibrary{}
	}
	srv.WithAuthG2Library(others[0]).WithAuthG3Library(others[1]).WithAuthG4Library(others[2]).
		WithAuthG5aLibrary(others[3]).WithAuthG5bLibrary(others[4]).
		WithAuthG6aLibrary(others[5]).WithAuthG6bLibrary(others[6]).WithAuthG6cLibrary(others[7]).
		WithAuthG6dLibrary(others[8]).WithAuthG7bLibrary(others[9])
	return others
}

// TestAuthG7aRouteTableIsTheThreeRoutes pins the wave table to exactly the
// three G7a patterns, each an entry of the SAML loop's table (and of no
// other registration table), and the exported list to a copy of it.
func TestAuthG7aRouteTableIsTheThreeRoutes(t *testing.T) {
	got, ok := authG7aRouteTable().([]string)
	if !ok {
		t.Fatalf("authG7aRouteTable() = %T, want []string", authG7aRouteTable())
	}
	if strings.Join(got, "|") != strings.Join(g7aWant, "|") {
		t.Fatalf("authG7aRouteTable() = %v, want %v", got, g7aWant)
	}
	for _, r := range got {
		if !slices.Contains(d9SAMLRoutes, r) {
			t.Errorf("G7a route %q is not in the SAML loop's table", r)
		}
		for name, table := range map[string][]string{
			"d9Routes": d9Routes, "d9GitHubRoutes": d9GitHubRoutes, "d8Routes": d8Routes,
			"providerConfigRoutes": providerConfigRoutes, "leafbGatedPatterns": leafbGatedPatterns(),
		} {
			if slices.Contains(table, r) {
				t.Errorf("G7a route %q also registers in %s", r, name)
			}
		}
	}
	if len(authG7aRouteSet) != len(g7aWant) {
		t.Fatalf("authG7aRouteSet holds %d routes, want %d", len(authG7aRouteSet), len(g7aWant))
	}
	exported := AuthG7aRoutes()
	if strings.Join(exported, "|") != strings.Join(g7aWant, "|") {
		t.Fatalf("AuthG7aRoutes() = %v, want %v", exported, g7aWant)
	}
	exported[0] = "mutated"
	if AuthG7aRoutes()[0] != g7aWant[0] {
		t.Fatal("AuthG7aRoutes() returned the seam's own slice, want a copy")
	}
}

// TestAuthG7aFlagOffKeepsLegacyLanes pins the dark default: with the flag
// off and a G7a library attached, every G7a spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG7aFlagOffKeepsLegacyLanes(t *testing.T) {
	lib := &recordingLibrary{}
	withLib := NewServer(skeletonTestKey).WithAuthG7aLibrary(lib)
	plain := NewServer(skeletonTestKey)
	for _, p := range g7aProbes() {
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
	ctrl := g2Serve(plain, g7aProbes()[0].method, g7aProbes()[0].path, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	})
	if ctrl.Code != http.StatusServiceUnavailable {
		t.Fatalf("flag-off control = %d %q, want local 503", ctrl.Code, ctrl.Body.String())
	}
}

// TestAuthG7aFlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no G7a mux (every other wave's and
// class's mux wired) answers the G1 local 503 bytes for every spelling and
// credential class, never the relay, with zero core calls.
func TestAuthG7aFlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g7aOtherLibraries(srv)
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g7aProbes() {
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
			t.Fatalf("another library %d served G7a routes %v, want none", i, served)
		}
	}
}

// TestAuthG7aFlagOnServesLibraryVerbatim pins the mount: every spelling and
// credential class reaches the G7a library (the termination lane
// bypassed), its status, headers, and bytes come back unmodified, no other
// library sees a G7a route, and core is never contacted. Login and ACS
// ride the G7 lane's writer; metadata, a pure GET, rides the read lane.
func TestAuthG7aFlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib := &g7LaneLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g7aOtherLibraries(srv)
	srv.WithAuthG7aLibrary(lib)
	var wantG7 []bool
	for _, p := range g7aProbes() {
		for _, c := range g2Credentials() {
			wantG7 = append(wantG7, !strings.HasSuffix(p.path, "/metadata"))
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
	if served := lib.served(); len(served) != len(wantG7) {
		t.Fatalf("library served %d requests, want %d", len(served), len(wantG7))
	}
	writes, g7 := lib.lanes(), lib.g7Lanes()
	for i := range wantG7 {
		if writes[i] {
			t.Errorf("request %d reached the G7a library through the G4 write lane", i)
		}
		if g7[i] != wantG7[i] {
			t.Errorf("request %d: G7 lane = %v, want %v (metadata takes the read lane)", i, g7[i], wantG7[i])
		}
	}
	for i, other := range others {
		if served := other.served(); len(served) != 0 {
			t.Fatalf("another library %d served G7a routes %v, want none", i, served)
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG7aFlagOnMountsNoOtherRoute pins the mount scope: with the flag
// on, no other route ever reaches the G7a library: not the SAML slash
// spellings or the other methods on the three paths, not the OIDC and
// GitHub login pairs (G7b), not the provider list, the provider-config
// routes, or any earlier-wave or unrelated route.
func TestAuthG7aFlagOnMountsNoOtherRoute(t *testing.T) {
	_ = newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	g7aOtherLibraries(srv)
	srv.WithAuthG7aLibrary(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	routes := []string{
		"POST /api/v0/auth/saml/providers/{provider_id}/metadata", "POST /api/v0/auth/saml/providers/{provider_id}/login",
		"GET /api/v0/auth/saml/providers/{provider_id}/acs", "PUT /api/v0/auth/saml/providers/{provider_id}/acs",
		"GET /api/v0/auth/saml/providers/{provider_id}", "GET /api/v0/auth/saml/providers",
	}
	routes = append(routes, d9Routes...)
	routes = append(routes, d9GitHubRoutes...)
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
	routes = append(routes, "GET /api/v0/auth/providers", "GET /api/v0/repositories")
	probed := 0
	for _, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		if !authG7aRouteSet[route] {
			g2Serve(srv, method, path, key)
		}
		// Every slash spelling, the three G7a paths' included, stays off
		// the library: the SAML loop registers exact paths only.
		g2Serve(srv, method, path+"/", key)
		probed++
	}
	for _, route := range g7aWant {
		method, path, _ := strings.Cut(route, " ")
		g2Serve(srv, method, routeTableWildcard.ReplaceAllString(path, "p")+"/", key)
		probed++
	}
	if probed < 50 {
		t.Fatalf("probed %d non-G7a spellings, want the full neighbour set", probed)
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("the G7a library served non-G7a spellings %v, want none", served)
	}
}
