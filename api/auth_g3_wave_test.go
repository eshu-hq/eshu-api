// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

// Auth-G3 L1 (eshu-hq/eshu-api#557): the nine admin reads (#172 #173
// #174 #175 #176 #180 #181 #182 #187) and their trailing-slash twins ride
// one seam at their two registration sites (the d3 loop and the admin
// sign-in-policy registrar). Flag off they keep their legacy lanes
// exactly; flag on they bypass the legacy gate and serve the admin_read
// library mux verbatim, or the G1 local 503 when no G3 mux is wired. The
// three provider-config reads moved to G6c and never reach G3.

// g3Want is the exact wave table, in registration order.
var g3Want = []string{
	"GET /api/v0/auth/admin/api-tokens",
	"GET /api/v0/auth/admin/idp-group-mappings",
	"GET /api/v0/auth/admin/idp-providers",
	"GET /api/v0/auth/admin/role-assignments",
	"GET /api/v0/auth/admin/roles",
	"GET /api/v0/auth/local/invitations",
	"GET /api/v0/auth/admin/audit/events",
	"GET /api/v0/auth/admin/audit/summary",
	"GET /api/v0/auth/admin/sign-in-policy",
}

// g3ProviderConfigReads are the three reads that select sealed_secret and
// belong to G6c; G3 never serves them.
var g3ProviderConfigReads = []string{
	"/api/v0/auth/admin/provider-configs",
	"/api/v0/auth/admin/provider-configs/p",
	"/api/v0/auth/admin/provider-configs/p/revisions",
}

// g3Probes lists every G3 spelling: the nine exact paths and their
// trailing-slash twins.
func g3Probes() []g2Probe {
	var out []g2Probe
	for _, route := range g3Want {
		_, path, _ := strings.Cut(route, " ")
		family := classifyFamily(path)
		out = append(out, g2Probe{http.MethodGet, path, family}, g2Probe{http.MethodGet, path + "/", family})
	}
	return out
}

// TestAuthG3RouteTableIsTheNineReads pins the wave table to exactly the
// nine G3 patterns: eight d3Wave rows and the admin sign-in-policy family
// row, the two registration sites the seam sits on. No provider-config
// read is in it.
func TestAuthG3RouteTableIsTheNineReads(t *testing.T) {
	got, ok := authG3RouteTable().([]string)
	if !ok {
		t.Fatalf("authG3RouteTable() = %T, want []string", authG3RouteTable())
	}
	if strings.Join(got, "|") != strings.Join(g3Want, "|") {
		t.Fatalf("authG3RouteTable() = %v, want %v", got, g3Want)
	}
	registered := map[string]bool{}
	for _, e := range d3Wave {
		registered[e.Method+" "+e.Path] = true
	}
	for _, e := range adminSignInPolicyReadWave {
		registered[e.Method+" "+e.Path] = true
	}
	for _, r := range got {
		if !registered[r] {
			t.Errorf("G3 route %q is not on a seam registration site; the seam would never see it", r)
		}
		if strings.Contains(r, "provider-configs") {
			t.Errorf("G3 route %q selects sealed_secret and belongs to G6", r)
		}
	}
}

// TestAuthG3FlagOffKeepsLegacyLanes pins the dark default: with the flag
// off and a G3 library attached, every G3 spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG3FlagOffKeepsLegacyLanes(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	withLib := NewServer(core.srv.URL, skeletonTestKey).WithAuthG3Library(lib)
	plain := NewServer(core.srv.URL, skeletonTestKey)
	for _, p := range g3Probes() {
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

// TestAuthG3FlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no G3 mux (even with the G2 mux wired)
// answers the G1 local 503 bytes for every spelling and credential class,
// never the relay, with zero core calls.
func TestAuthG3FlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	g2 := &recordingLibrary{}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(g2)
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g3Probes() {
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
	if served := g2.served(); len(served) != 0 {
		t.Fatalf("the G2 library served G3 routes %v, want none", served)
	}
}

// TestAuthG3FlagOnNilCoreAnswersG1NilCore503 mirrors the G1 nil-core leg.
func TestAuthG3FlagOnNilCoreAnswersG1NilCore503(t *testing.T) {
	srv := NewServer("", skeletonTestKey).WithAuthCompute(true).WithAuthG3Library(&recordingLibrary{})
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	for _, p := range g3Probes() {
		got := g2Serve(srv, p.method, p.path, func(*http.Request) {})
		if got.Code != http.StatusServiceUnavailable || got.Body.String() != g1.Body.String() {
			t.Errorf("%s %s = %d %q, want the G1 nil-core 503 %q", p.method, p.path, got.Code, got.Body.String(), g1.Body.String())
		}
	}
}

// TestAuthG3FlagOnServesLibraryVerbatim pins the mount: every spelling and
// credential class reaches the G3 library (the legacy gates bypassed, so
// even a credential-less request does), its status, headers, and bytes
// come back unmodified, the G2 library never sees a G3 route, and core is
// never contacted.
func TestAuthG3FlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib, g2 := &recordingLibrary{}, &recordingLibrary{}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(g2).WithAuthG3Library(lib)
	want := 0
	for _, p := range g3Probes() {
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
	if served := g2.served(); len(served) != 0 {
		t.Fatalf("the G2 library served G3 routes %v, want none", served)
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG3FlagOnMountsNoOtherRoute pins the mount scope: with the flag
// on, no other d3, LeafB, d8, or G2 route, no write on a G3 path, and no
// unrelated route ever reaches the G3 library.
func TestAuthG3FlagOnMountsNoOtherRoute(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(&recordingLibrary{}).WithAuthG3Library(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	routes := append([]string(nil), d8Routes...)
	routes = append(routes, authG2Routes...)
	for _, e := range d3Wave {
		routes = append(routes, e.Method+" "+e.Path)
	}
	for _, e := range leafbWave {
		routes = append(routes, e.Method+" "+e.Path)
	}
	routes = append(routes, adminIdentityRoutes...)
	routes = append(routes, "PATCH /api/v0/auth/admin/sign-in-policy", "POST /api/v0/auth/admin/roles",
		"GET /api/v0/auth/local/api-tokens", "GET /api/v0/repositories")
	for _, route := range routes {
		if authG3RouteSet[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		g2Serve(srv, method, path, key)
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("the G3 library served non-G3 routes %v, want none", served)
	}
}

// TestAuthG3ProviderConfigReadsStayRelayed pins the sealed-column ruling:
// G3 never serves a provider-config read. Since the auth-G6c L1
// (eshu-hq/eshu-api#600) the three GETs belong to the G6c class, so with
// the flag on, both G2 and G3 muxes wired, and no G6c mux, every
// credential class gets the G1 local 503, never core, and neither the G2
// nor the G3 library serves one. The flag-off positive control proves the
// core counter fires.
func TestAuthG3ProviderConfigReadsStayRelayed(t *testing.T) {
	core := newCountingCore(t)
	g2, g3 := &recordingLibrary{}, &recordingLibrary{}
	on := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(g2).WithAuthG3Library(g3)
	off := NewServer(core.srv.URL, skeletonTestKey)
	for _, path := range g3ProviderConfigReads {
		for _, spelled := range []string{path, path + "/"} {
			for _, c := range g2Credentials() {
				got := g2Serve(on, http.MethodGet, spelled, c.apply)
				if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "auth compute store is not configured") {
					t.Errorf("GET %s [%s] flag on without a G6c mux = %d %q, want the G1 local 503",
						spelled, c.name, got.Code, got.Body.String())
				}
			}
		}
	}
	if n := len(g2.served()) + len(g3.served()); n != 0 {
		t.Fatalf("library calls = %d (G2 %v, G3 %v), want 0", n, g2.served(), g3.served())
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d with the flag on, want 0", n)
	}
	g2Serve(off, http.MethodGet, g3ProviderConfigReads[0], func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	})
	if core.calls.Load() == 0 {
		t.Fatal("positive control: the flag-off provider-config read never reached core")
	}
}

// TestAuthG3FlagOnFilesLocalOutcomes pins the dispatch signal: a library
// answer files local_ok (or local_503 / local_retryable_503 when the
// library itself answers 503), the unconfigured lane files local_503, and
// no core latency is ever recorded.
func TestAuthG3FlagOnFilesLocalOutcomes(t *testing.T) {
	core := newCountingCore(t)
	tel := NewTelemetry(discardLogger())
	const path = "/api/v0/auth/admin/roles"
	family := classifyFamily(path)
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).WithAuthG3Library(&recordingLibrary{})
	g2Serve(srv, http.MethodGet, path, func(*http.Request) {})
	srv.WithAuthG3Library(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	g2Serve(srv, http.MethodGet, path, func(*http.Request) {})
	srv.WithAuthG3Library(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	g2Serve(srv, http.MethodGet, path, func(*http.Request) {})
	srv.WithAuthG3Library(nil)
	g2Serve(srv, http.MethodGet, path, func(*http.Request) {})
	native := tel.snapshot().dispatches[family]["native"]
	for outcome, want := range map[string]uint64{outcomeLocalOK: 1, outcomeLocalRetryable: 1, outcomeLocal503: 2} {
		if got := native[outcome]; got != want {
			t.Errorf("dispatches[%s][native][%s] = %d, want %d (all: %v)", family, outcome, got, want, native)
		}
	}
	for outcome := range native {
		if strings.HasPrefix(outcome, "core") {
			t.Errorf("flag-on lane filed core outcome %q", outcome)
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG3BudgetExpiryAnswersLaneRetryable503 pins that the G2 request
// budget bounds the G3 lane too: a G3 library that first commits after the
// budget answers the lane's retryable 503, never its false 401.
func TestAuthG3BudgetExpiryAnswersLaneRetryable503(t *testing.T) {
	for _, route := range g3Want {
		_, path, _ := strings.Cut(route, " ")
		var logs bytes.Buffer
		srv := g2BudgetServer(t, nil, &logs).WithAuthG3Library(&stallingLibrary{})
		rec := g2Serve(srv, http.MethodGet, path, func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "valid"})
		})
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != authG2BudgetRetryAfter ||
			!strings.Contains(rec.Body.String(), authG2BudgetMessage) {
			t.Errorf("GET %s after expiry = %d %q, want the lane retryable 503", path, rec.Code, rec.Body.String())
		}
		if line := g2RequestLine(t, &logs); line["outcome"] != outcomeLocalRetryable || line["failure"] != reasonTimeout {
			t.Errorf("GET %s log outcome=%v failure=%v, want %s %s", path, line["outcome"], line["failure"], outcomeLocalRetryable, reasonTimeout)
		}
	}
}
