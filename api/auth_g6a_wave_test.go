// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Auth-G6a L1 (eshu-hq/eshu-api#594, G6/G7 ruling sections 1 and 9): the six
// admin_write routes (#357 invitation revoke, #346 role-assignment grant,
// #347 role-assignment revoke, #339 IdP group mapping create, #167 IdP
// group mapping delete, #316 the sign-in-policy PATCH) ride the G6 seam at
// their two registration sites (the admin-identity loop in
// api/router_auth.go and the sign-in-policy single in
// api/native_singles.go). Flag off they keep their legacy lanes exactly;
// flag on they serve the admin_write library mux verbatim through the
// write lane, or the G1 local 503 when no G6a mux is wired.

// g6aWant is the exact wave table, in the ruling's order.
var g6aWant = []string{
	"POST /api/v0/auth/local/invitations/{invite_id}/revoke",
	"POST /api/v0/auth/admin/role-assignments",
	"POST /api/v0/auth/admin/role-assignments/revoke",
	"POST /api/v0/auth/admin/idp-group-mappings",
	"DELETE /api/v0/auth/admin/idp-group-mappings/{mapping_ref}",
	"PATCH /api/v0/auth/admin/sign-in-policy",
}

// g6aProbes lists every G6a spelling the seam switches: the six exact
// paths (wildcards filled) and the slash twin each site registers on the
// same seamed handler.
func g6aProbes() []g2Probe {
	var out []g2Probe
	for _, route := range g6aWant {
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "g6a-p")
		family := classifyFamily(path)
		out = append(out, g2Probe{method, path, family}, g2Probe{method, path + "/", family})
	}
	return out
}

// g6aOtherLibraries attaches a recording library for every wave and class
// but G6a and returns them, so a test can prove none of them sees a G6a
// route.
func g6aOtherLibraries(srv *Server) []*recordingLibrary {
	var libs []*recordingLibrary
	next := func() *recordingLibrary {
		lib := &recordingLibrary{}
		libs = append(libs, lib)
		return lib
	}
	srv.WithAuthG2Library(next()).WithAuthG3Library(next()).WithAuthG4Library(next()).
		WithAuthG5aLibrary(next()).WithAuthG5bLibrary(next()).WithAuthG6bLibrary(next()).
		WithAuthG6cLibrary(next()).WithAuthG6dLibrary(next()).WithAuthG7aLibrary(next()).WithAuthG7bLibrary(next())
	return libs
}

// TestAuthG6aRouteTableIsTheSixRoutes pins the wave table to exactly the
// six G6a patterns at their registration sites: the five admin identity
// mutations in the admin-identity loop and the PATCH at the sign-in-policy
// single; and the exported list to a copy of it.
func TestAuthG6aRouteTableIsTheSixRoutes(t *testing.T) {
	got, ok := authG6aRouteTable().([]string)
	if !ok {
		t.Fatalf("authG6aRouteTable() = %T, want []string", authG6aRouteTable())
	}
	if strings.Join(got, "|") != strings.Join(g6aWant, "|") {
		t.Fatalf("authG6aRouteTable() = %v, want %v", got, g6aWant)
	}
	for _, r := range got {
		inLoop := slices.Contains(adminIdentityRoutes, r)
		if (r == signInPolicyRoute) == inLoop {
			t.Errorf("G6a route %q: admin-identity loop %v, want the loop for every route but the sign-in-policy PATCH", r, inLoop)
		}
	}
	if len(authG6aRouteSet) != len(g6aWant) {
		t.Fatalf("authG6aRouteSet holds %d routes, want %d", len(authG6aRouteSet), len(g6aWant))
	}
	exported := AuthG6aRoutes()
	if strings.Join(exported, "|") != strings.Join(g6aWant, "|") {
		t.Fatalf("AuthG6aRoutes() = %v, want %v", exported, g6aWant)
	}
	exported[0] = "mutated"
	if AuthG6aRoutes()[0] != g6aWant[0] {
		t.Fatal("AuthG6aRoutes() returned the seam's own slice, want a copy")
	}
}

// TestAuthG6aFlagOffKeepsLegacyLanes pins the dark default: with the flag
// off and a G6a library attached, every G6a spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG6aFlagOffKeepsLegacyLanes(t *testing.T) {
	lib := &recordingLibrary{}
	withLib := NewServer(skeletonTestKey).WithAuthG6aLibrary(lib)
	plain := NewServer(skeletonTestKey)
	for _, p := range g6aProbes() {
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
	ctrl := g2Serve(plain, g6aProbes()[0].method, g6aProbes()[0].path, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	})
	if ctrl.Code != http.StatusServiceUnavailable {
		t.Fatalf("flag-off control = %d %q, want local 503", ctrl.Code, ctrl.Body.String())
	}
}

// TestAuthG6aFlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no G6a mux (every other wave's and
// class's mux wired) answers the G1 local 503 bytes for every spelling and
// credential class, never the relay, with zero core calls.
func TestAuthG6aFlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g6aOtherLibraries(srv)
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g6aProbes() {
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
			t.Fatalf("another wave's library %d served G6a routes %v, want none", i, served)
		}
	}
}

// TestAuthG6aFlagOnServesLibraryVerbatim pins the mount: every spelling and
// credential class reaches the G6a library through the write lane (the
// RequireAuth gate and the sign-in-policy writer gate bypassed, so even a
// credential-less request does), its status, headers, and bytes come back
// unmodified, no other wave's library sees a G6a route, and core is never
// contacted.
func TestAuthG6aFlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib := &laneLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	others := g6aOtherLibraries(srv)
	srv.WithAuthG6aLibrary(lib)
	want := 0
	for _, p := range g6aProbes() {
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
			t.Errorf("request %d reached the G6a library outside the write lane", i)
		}
	}
	for i, other := range others {
		if served := other.served(); len(served) != 0 {
			t.Fatalf("another wave's library %d served G6a routes %v, want none", i, served)
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG6aFlagOnMountsNoOtherRoute pins the mount scope: with the flag
// on, no other admin-identity, provider-config, sign-in-policy,
// earlier-wave, G6/G7 class, or unrelated route ever reaches the G6a
// library, including the reads that share a G6a path under another method.
func TestAuthG6aFlagOnMountsNoOtherRoute(t *testing.T) {
	_ = newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true)
	g6aOtherLibraries(srv)
	srv.WithAuthG6aLibrary(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	routes := append([]string(nil), d8Routes...)
	routes = append(routes, setupMutationRoutes...)
	routes = append(routes, providerConfigRoutes...)
	routes = append(routes, authG2Routes...)
	routes = append(routes, authG3Routes...)
	routes = append(routes, authG4Routes...)
	routes = append(routes, AuthG5aRoutes()...)
	routes = append(routes, AuthG5bRoutes()...)
	for _, c := range authG6G7TwentyTwo {
		routes = append(routes, c.route)
	}
	routes = append(routes, setupStateRoute, "GET /api/v0/auth/sign-in-policy", "GET /api/v0/auth/admin/sign-in-policy",
		"GET /api/v0/auth/admin/role-assignments", "GET /api/v0/auth/admin/idp-group-mappings",
		"GET /api/v0/auth/local/invitations", "POST /api/v0/auth/admin/roles", "PUT /api/v0/auth/admin/sign-in-policy",
		"GET /api/v0/auth/admin/idp-group-mappings/{mapping_ref}", "GET /api/v0/repositories")
	probed := 0
	for _, route := range routes {
		if authG6aRouteSet[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		g2Serve(srv, method, path, key)
		probed++
	}
	if probed < 40 {
		t.Fatalf("probed %d non-G6a routes, want the full neighbour list", probed)
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("the G6a library served non-G6a spellings %v, want none", served)
	}
}
