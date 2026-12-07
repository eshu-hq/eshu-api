// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Auth-G6d L1 (eshu-hq/eshu-api#603, G6/G7 ruling sections 1 and 9): the
// two provider-config probe routes (#343 enable, #345 test-connection)
// ride the G6 seam at the provider-config loop (api/router_auth.go). Flag
// off they keep their legacy lane exactly; flag on they serve the
// provider_probe library mux verbatim through the write lane, or the G1
// local 503 when no G6d mux is wired. Create, update, revert and disable
// share the loop but are G6b, and the three GET reads are G6c: neither
// ever reaches the G6d library.

// g6dWant is the exact wave table, in the ruling's order.
var g6dWant = []string{
	"POST /api/v0/auth/admin/provider-configs/{provider_config_id}/enable",
	"POST /api/v0/auth/admin/provider-configs/{provider_config_id}/test-connection",
}

// g6dProbes lists every G6d spelling the seam switches: the two exact
// paths (wildcards filled) and the slash twin the provider-config loop
// registers for each on the same seamed handler.
func g6dProbes() []g2Probe {
	var out []g2Probe
	for _, route := range g6dWant {
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "pc-g6d")
		family := classifyFamily(path)
		out = append(out, g2Probe{method, path, family}, g2Probe{method, path + "/", family})
	}
	return out
}

// g6dOtherLibraries attaches a recording library to every earlier wave
// and to the three other G6 classes, so a test can prove none of them
// ever sees a G6d route.
func g6dOtherLibraries(srv *Server) []*recordingLibrary {
	others := make([]*recordingLibrary, 8)
	for i := range others {
		others[i] = &recordingLibrary{}
	}
	srv.WithAuthG2Library(others[0]).WithAuthG3Library(others[1]).WithAuthG4Library(others[2]).
		WithAuthG5aLibrary(others[3]).WithAuthG5bLibrary(others[4]).
		WithAuthG6aLibrary(others[5]).WithAuthG6bLibrary(others[6]).WithAuthG6cLibrary(others[7])
	return others
}

// TestAuthG6dRouteTableIsTheTwoRoutes pins the wave table to exactly the
// two G6d patterns, each an entry of the provider-config loop's table (and
// of no other registration table), and the exported list to a copy of it.
func TestAuthG6dRouteTableIsTheTwoRoutes(t *testing.T) {
	got, ok := authG6dRouteTable().([]string)
	if !ok {
		t.Fatalf("authG6dRouteTable() = %T, want []string", authG6dRouteTable())
	}
	if strings.Join(got, "|") != strings.Join(g6dWant, "|") {
		t.Fatalf("authG6dRouteTable() = %v, want %v", got, g6dWant)
	}
	for _, r := range got {
		if !slices.Contains(providerConfigRoutes, r) {
			t.Errorf("G6d route %q is not in the provider-config loop's table", r)
		}
		for name, table := range map[string][]string{
			"adminIdentityRoutes": adminIdentityRoutes, "setupMutationRoutes": setupMutationRoutes,
			"d8Routes": d8Routes, "leafbGatedPatterns": leafbGatedPatterns(),
		} {
			if slices.Contains(table, r) {
				t.Errorf("G6d route %q also registers in %s", r, name)
			}
		}
	}
	if len(authG6dRouteSet) != len(g6dWant) {
		t.Fatalf("authG6dRouteSet holds %d routes, want %d", len(authG6dRouteSet), len(g6dWant))
	}
	exported := AuthG6dRoutes()
	if strings.Join(exported, "|") != strings.Join(g6dWant, "|") {
		t.Fatalf("AuthG6dRoutes() = %v, want %v", exported, g6dWant)
	}
	exported[0] = "mutated"
	if AuthG6dRoutes()[0] != g6dWant[0] {
		t.Fatal("AuthG6dRoutes() returned the seam's own slice, want a copy")
	}
}

// TestAuthG6dFlagOffKeepsLegacyLanes pins the dark default: with the flag
// off and a G6d library attached, every G6d spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG6dFlagOffKeepsLegacyLanes(t *testing.T) {
	lib := &recordingLibrary{}
	withLib := NewServer(skeletonTestKey).WithAuthG6dLibrary(lib)
	plain := NewServer(skeletonTestKey)
	for _, p := range g6dProbes() {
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
	ctrl := g2Serve(plain, g6dProbes()[0].method, g6dProbes()[0].path, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	})
	if ctrl.Code != http.StatusServiceUnavailable {
		t.Fatalf("flag-off control = %d %q, want local 503", ctrl.Code, ctrl.Body.String())
	}
}

// TestAuthG6dFlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no G6d mux (every other wave's and
// class's mux wired) answers the G1 local 503 bytes for every spelling and
// credential class, never the relay, with zero core calls.
func TestAuthG6dFlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g6dOtherLibraries(srv)
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g6dProbes() {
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
			t.Fatalf("another library %d served G6d routes %v, want none", i, served)
		}
	}
}

// TestAuthG6dFlagOnServesLibraryVerbatim pins the mount: every spelling and
// credential class reaches the G6d library through the write lane (the
// legacy RequireAuth gate bypassed, so even a credential-less request
// does), its status, headers, and bytes come back unmodified, no other
// library sees a G6d route, and core is never contacted.
func TestAuthG6dFlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib := &laneLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g6dOtherLibraries(srv)
	srv.WithAuthG6dLibrary(lib)
	want := 0
	for _, p := range g6dProbes() {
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
			t.Errorf("request %d reached the G6d library outside the write lane", i)
		}
	}
	for i, other := range others {
		if served := other.served(); len(served) != 0 {
			t.Fatalf("another library %d served G6d routes %v, want none", i, served)
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG6dFlagOnMountsNoOtherRoute pins the mount scope: with the flag
// on, no other route ever reaches the G6d library: not provider-config
// create, update, revert or disable (G6b, same loop) or their slash twins,
// not the three provider-config GET reads (G6c), not the admin-identity,
// d8, setup, earlier-wave, or unrelated routes.
func TestAuthG6dFlagOnMountsNoOtherRoute(t *testing.T) {
	_ = newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	g6dOtherLibraries(srv)
	srv.WithAuthG6dLibrary(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	routes := append([]string(nil), providerConfigRoutes...)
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
	routes = append(routes, "GET /api/v0/auth/providers", "PUT /api/v0/auth/admin/provider-configs", "GET /api/v0/repositories")
	probed := 0
	for _, route := range routes {
		if authG6dRouteSet[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		g2Serve(srv, method, path, key)
		g2Serve(srv, method, path+"/", key)
		probed++
	}
	if probed < 40 {
		t.Fatalf("probed %d non-G6d routes, want the full neighbour set", probed)
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("the G6d library served non-G6d spellings %v, want none", served)
	}
}
