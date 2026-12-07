// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Auth-G6c L1 (eshu-hq/eshu-api#600, G6/G7 ruling sections 1 and 9): the
// three provider-config reads (#177 list, #178 detail, #179 revisions) and
// their trailing-slash twins ride the G6 seam at the Leaf B wave-gated loop
// (api/router.go). Flag off they keep their legacy lane exactly; flag on
// they serve the provider_read library mux verbatim, or the G1 local 503
// when no G6c mux is wired. The other eight Leaf B gated routes and every
// provider-config write stay on their legacy lanes.

// g6cWant is the exact wave table, in issue order.
var g6cWant = []string{
	"GET /api/v0/auth/admin/provider-configs",
	"GET /api/v0/auth/admin/provider-configs/{provider_config_id}",
	"GET /api/v0/auth/admin/provider-configs/{provider_config_id}/revisions",
}

// g6cProbes lists every G6c spelling the seam switches: the three exact
// paths (wildcard filled) and their trailing-slash twins, which the Leaf B
// gated loop registers on the same seamed handler.
func g6cProbes() []g2Probe {
	var out []g2Probe
	for _, route := range g6cWant {
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "pc-p")
		family := classifyFamily(path)
		out = append(out, g2Probe{method, path, family}, g2Probe{method, path + "/", family})
	}
	return out
}

// g6cOtherLibraries attaches a recording library for every earlier wave
// and every other G6/G7 class to srv and returns them, so a test can prove
// none of them serves a G6c route.
func g6cOtherLibraries(srv *Server) []*recordingLibrary {
	libs := make([]*recordingLibrary, 10)
	for i := range libs {
		libs[i] = &recordingLibrary{}
	}
	srv.WithAuthG2Library(libs[0]).WithAuthG3Library(libs[1]).WithAuthG4Library(libs[2]).
		WithAuthG5aLibrary(libs[3]).WithAuthG5bLibrary(libs[4]).WithAuthG6aLibrary(libs[5]).
		WithAuthG6bLibrary(libs[6]).WithAuthG6dLibrary(libs[7]).WithAuthG7aLibrary(libs[8]).
		WithAuthG7bLibrary(libs[9])
	return libs
}

// TestAuthG6cRouteTableIsTheThreeRoutes pins the wave table to exactly the
// three provider-config reads, each a wave-gated Leaf B row (the one site
// the seam sees them at), and the exported list to a copy of it.
func TestAuthG6cRouteTableIsTheThreeRoutes(t *testing.T) {
	got, ok := authG6cRouteTable().([]string)
	if !ok {
		t.Fatalf("authG6cRouteTable() = %T, want []string", authG6cRouteTable())
	}
	if strings.Join(got, "|") != strings.Join(g6cWant, "|") {
		t.Fatalf("authG6cRouteTable() = %v, want %v", got, g6cWant)
	}
	gated := map[string]bool{}
	for _, e := range leafbWave {
		if e.Serve == leafbServeGated {
			gated[e.Method+" "+e.Path] = true
		}
	}
	for _, r := range got {
		if !gated[r] {
			t.Errorf("G6c route %q is not a wave-gated Leaf B row; the seam would never see it", r)
		}
		if slices.Contains(providerConfigRoutes, r) {
			t.Errorf("G6c route %q is a provider-config write", r)
		}
	}
	if len(authG6cRouteSet) != len(g6cWant) {
		t.Fatalf("authG6cRouteSet holds %d routes, want %d", len(authG6cRouteSet), len(g6cWant))
	}
	exported := AuthG6cRoutes()
	if strings.Join(exported, "|") != strings.Join(g6cWant, "|") {
		t.Fatalf("AuthG6cRoutes() = %v, want %v", exported, g6cWant)
	}
	exported[0] = "mutated"
	if AuthG6cRoutes()[0] != g6cWant[0] {
		t.Fatal("AuthG6cRoutes() returned the seam's own slice, want a copy")
	}
}

// TestAuthG6cFlagOffKeepsLegacyLanes pins the dark default: with the flag
// off and a G6c library attached, every G6c spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG6cFlagOffKeepsLegacyLanes(t *testing.T) {
	lib := &recordingLibrary{}
	withLib := NewServer(skeletonTestKey).WithAuthG6cLibrary(lib)
	plain := NewServer(skeletonTestKey)
	for _, p := range g6cProbes() {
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
	ctrl := g2Serve(plain, g6cProbes()[0].method, g6cProbes()[0].path, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	})
	if ctrl.Code != http.StatusServiceUnavailable {
		t.Fatalf("flag-off control = %d %q, want local 503", ctrl.Code, ctrl.Body.String())
	}
}

// TestAuthG6cFlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no G6c mux (every other wave's and
// class's mux wired) answers the G1 local 503 bytes for every spelling and
// credential class, never the relay, with zero core calls.
func TestAuthG6cFlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g6cOtherLibraries(srv)
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g6cProbes() {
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
			t.Fatalf("another library %d served G6c routes %v, want none", i, served)
		}
	}
}

// TestAuthG6cFlagOnServesLibraryVerbatim pins the mount: every spelling and
// credential class reaches the G6c library through the read lane
// (serveAuthLibraryLocal, the G2 budget lane; the Leaf B wave gate
// bypassed, so even a credential-less request does), its
// status, headers, and bytes come back unmodified, no other library sees a
// G6c route, and core is never contacted.
func TestAuthG6cFlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib := &laneLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g6cOtherLibraries(srv)
	srv.WithAuthG6cLibrary(lib)
	want := 0
	for _, p := range g6cProbes() {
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
	served := lib.served()
	if len(served) != want {
		t.Fatalf("library served %d requests, want %d", len(served), want)
	}
	for i, write := range lib.lanes() {
		if write {
			t.Errorf("request %d (%s) reached the G6c library through the write lane, want the read lane", i, served[i])
		}
	}
	for i, other := range others {
		if s := other.served(); len(s) != 0 {
			t.Fatalf("another library %d served G6c routes %v, want none", i, s)
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG6cFlagOnMountsNoOtherRoute pins the mount scope: with the flag
// on, the eight other Leaf B wave-gated routes, every provider-config write
// (and its twin), every admin-identity write, the sign-in-policy PATCH, the
// earlier waves' routes, and an unrelated route never reach the G6c
// library, nor does a provider-config method the library does not read.
func TestAuthG6cFlagOnMountsNoOtherRoute(t *testing.T) {
	_ = newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	g6cOtherLibraries(srv)
	srv.WithAuthG6cLibrary(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	var routes []string
	otherGated := 0
	for _, e := range leafbWave {
		route := e.Method + " " + e.Path
		routes = append(routes, route)
		if e.Serve == leafbServeGated && !authG6cRouteSet[route] {
			otherGated++
		}
	}
	if otherGated != 8 {
		t.Fatalf("other Leaf B wave-gated routes = %d, want the eight non-provider-config rows", otherGated)
	}
	routes = append(routes, providerConfigRoutes...)
	routes = append(routes, adminIdentityRoutes...)
	routes = append(routes, signInPolicyRoute)
	routes = append(routes, authG2Routes...)
	routes = append(routes, authG3Routes...)
	routes = append(routes, authG4Routes...)
	routes = append(routes, AuthG5aRoutes()...)
	routes = append(routes, AuthG5bRoutes()...)
	routes = append(routes, "DELETE /api/v0/auth/admin/provider-configs/{provider_config_id}",
		"PUT /api/v0/auth/admin/provider-configs/{provider_config_id}", "GET /api/v0/repositories")
	probed := 0
	for _, route := range routes {
		if authG6cRouteSet[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		for _, spelled := range []string{path, path + "/"} {
			g2Serve(srv, method, spelled, key)
			probed++
		}
	}
	if probed == 0 {
		t.Fatal("no route probed")
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("the G6c library served non-G6c spellings %v, want none", served)
	}
}
