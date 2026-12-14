// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Auth-G5b L1 (eshu-hq/eshu-api#582, G5 ruling sections 1 and 10): the ten
// operator and first-run routes (#352 bootstrap, #353 break-glass enable,
// #355 invitation create, #356 invitation accept, #364 #363 #362 the admin
// password reset, MFA reset and disable, #367 #366 #368 the setup claim,
// admin and MFA steps), plus setup step 4 (POST /api/v0/auth/setup/complete,
// core #12776, coreserve v0.9.22), ride the G5 seam at their registration
// loops.
// Flag off they keep their legacy lanes exactly; flag on they serve the
// identity_write library mux verbatim through the write lane, or the G1
// local 503 when no G5b mux is wired.

// g5bWant is the exact wave table, in the ruling's order.
var g5bWant = []string{
	"POST /api/v0/auth/local/bootstrap",
	"POST /api/v0/auth/local/break-glass",
	"POST /api/v0/auth/local/invitations",
	"POST /api/v0/auth/local/invitations/accept",
	"POST /api/v0/auth/local/users/{user_id}/password",
	"POST /api/v0/auth/local/users/{user_id}/mfa-reset",
	"POST /api/v0/auth/local/users/{user_id}/disable",
	"POST /api/v0/auth/setup/claim",
	"POST /api/v0/auth/setup/admin",
	"POST /api/v0/auth/setup/mfa",
	"POST /api/v0/auth/setup/complete",
}

// g5bSlashTwin reports whether the loop that registers route also
// registers its trailing-slash twin on the same seamed handler: the setup
// and d8 gated loops do (minus the two d8SlashSkip entries), the d8 public
// loop registers exact paths only.
func g5bSlashTwin(route string) bool {
	if slices.Contains(setupMutationRoutes, route) || slices.Contains(setupAuthenticatedRoutes, route) {
		return true
	}
	return slices.Contains(d8GatedRoutes, route) && !d8SlashSkip[route]
}

// g5bProbes lists every G5b spelling the seam switches: the eleven exact
// paths (wildcards filled) and the slash twins their loop registers.
func g5bProbes() []g2Probe {
	var out []g2Probe
	for _, route := range g5bWant {
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "u-p")
		family := classifyFamily(path)
		out = append(out, g2Probe{method, path, family})
		if g5bSlashTwin(route) {
			out = append(out, g2Probe{method, path + "/", family})
		}
	}
	return out
}

// TestAuthG5bRouteTableIsTheTenRoutes pins the wave table to exactly the
// eleven G5b patterns in their registration tables (ten at the wave's
// cut, plus setup step 4 from core #12776 in the authenticated setup
// loop): the setup trio in the
// setup loop, invitation accept in the d8 public loop, the other six in
// the d8 gated loop; and the exported list to a copy of it.
func TestAuthG5bRouteTableIsTheTenRoutes(t *testing.T) {
	got, ok := authG5bRouteTable().([]string)
	if !ok {
		t.Fatalf("authG5bRouteTable() = %T, want []string", authG5bRouteTable())
	}
	if strings.Join(got, "|") != strings.Join(g5bWant, "|") {
		t.Fatalf("authG5bRouteTable() = %v, want %v", got, g5bWant)
	}
	site := map[string]string{
		setupClaimRoute: "setup", setupAdminRoute: "setup", setupMFARoute: "setup",
		setupCompleteRoute: "setup-authenticated", d8InvitationsAccept: "public",
	}
	for _, r := range got {
		want := site[r]
		if want == "" {
			want = "gated"
		}
		var have []string
		for name, table := range map[string][]string{"setup": setupMutationRoutes, "setup-authenticated": setupAuthenticatedRoutes, "gated": d8GatedRoutes, "public": d8PublicRoutes} {
			if slices.Contains(table, r) {
				have = append(have, name)
			}
		}
		if len(have) != 1 || have[0] != want {
			t.Errorf("G5b route %q registers in %v, want only the %s loop", r, have, want)
		}
	}
	if len(authG5bRouteSet) != len(g5bWant) {
		t.Fatalf("authG5bRouteSet holds %d routes, want %d", len(authG5bRouteSet), len(g5bWant))
	}
	exported := AuthG5bRoutes()
	if strings.Join(exported, "|") != strings.Join(g5bWant, "|") {
		t.Fatalf("AuthG5bRoutes() = %v, want %v", exported, g5bWant)
	}
	exported[0] = "mutated"
	if AuthG5bRoutes()[0] != g5bWant[0] {
		t.Fatal("AuthG5bRoutes() returned the seam's own slice, want a copy")
	}
}

// TestAuthG5bFlagOffKeepsLegacyLanes pins the dark default: with the flag
// off and a G5b library attached, every G5b spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG5bFlagOffKeepsLegacyLanes(t *testing.T) {
	lib := &recordingLibrary{}
	withLib := NewServer(skeletonTestKey).WithAuthG5bLibrary(lib)
	plain := NewServer(skeletonTestKey)
	for _, p := range g5bProbes() {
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
	ctrl := g2Serve(plain, g5bProbes()[0].method, g5bProbes()[0].path, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	})
	if ctrl.Code != http.StatusServiceUnavailable {
		t.Fatalf("flag-off control = %d %q, want local 503", ctrl.Code, ctrl.Body.String())
	}
}

// TestAuthG5bFlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no G5b mux (every earlier wave's mux and
// the G5a mux wired) answers the G1 local 503 bytes for every spelling and
// credential class, never the relay, with zero core calls.
func TestAuthG5bFlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	others := []*recordingLibrary{{}, {}, {}, {}}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(others[0]).
		WithAuthG3Library(others[1]).WithAuthG4Library(others[2]).WithAuthG5aLibrary(others[3])
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g5bProbes() {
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
			t.Fatalf("another wave's library %d served G5b routes %v, want none", i, served)
		}
	}
}

// TestAuthG5bFlagOnServesLibraryVerbatim pins the mount: every spelling and
// credential class reaches the G5b library through the write lane (the d8
// gate and the setup and public write-throughs bypassed, so even a
// credential-less request does), its status, headers, and bytes come back
// unmodified, no other wave's library sees a G5b route, and core is never
// contacted.
func TestAuthG5bFlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib := &laneLibrary{}
	others := []*recordingLibrary{{}, {}, {}, {}}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(others[0]).
		WithAuthG3Library(others[1]).WithAuthG4Library(others[2]).WithAuthG5aLibrary(others[3]).WithAuthG5bLibrary(lib)
	want := 0
	for _, p := range g5bProbes() {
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
			t.Errorf("request %d reached the G5b library outside the write lane", i)
		}
	}
	for i, other := range others {
		if served := other.served(); len(served) != 0 {
			t.Fatalf("another wave's library %d served G5b routes %v, want none", i, served)
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG5bFlagOnMountsNoOtherRoute pins the mount scope: with the flag
// on, no other d8, setup, admin-identity, earlier-wave, G5a, or unrelated
// route ever reaches the G5b library, nor does the public accept route's
// slash spelling (the public loop registers exact paths only).
func TestAuthG5bFlagOnMountsNoOtherRoute(t *testing.T) {
	_ = newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(skeletonTestKey).WithAuthCompute(true).
		WithAuthG2Library(&recordingLibrary{}).WithAuthG3Library(&recordingLibrary{}).
		WithAuthG4Library(&recordingLibrary{}).WithAuthG5aLibrary(&recordingLibrary{}).WithAuthG5bLibrary(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	routes := append([]string(nil), d8Routes...)
	routes = append(routes, setupMutationRoutes...)
	routes = append(routes, authG2Routes...)
	routes = append(routes, authG3Routes...)
	routes = append(routes, authG4Routes...)
	routes = append(routes, AuthG5aRoutes()...)
	routes = append(routes, adminIdentityRoutes...)
	routes = append(routes, setupStateRoute, "GET /api/v0/auth/sessions", "GET /api/v0/auth/local/invitations",
		"PUT /api/v0/auth/local/bootstrap", "GET /api/v0/auth/setup/claim", "GET /api/v0/repositories")
	for _, route := range routes {
		if authG5bRouteSet[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		g2Serve(srv, method, path, key)
	}
	g2Serve(srv, http.MethodPost, "/api/v0/auth/local/invitations/accept/", key)
	g2Serve(srv, http.MethodPost, "/api/v0/auth/local/invitations/", key)
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("the G5b library served non-G5b spellings %v, want none", served)
	}
}
