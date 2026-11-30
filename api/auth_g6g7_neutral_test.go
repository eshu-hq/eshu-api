// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAuthG6G7SeamEmptySetsAreByteIdentical pins behavior neutrality. For
// every route the seven seamed sites register outside the G6 and G7 sets
// (every route, while the sets are empty), authG6Seam and authG7Seam return
// the legacy handler itself, so the chain is exactly the pre-seam chain.
// Then, flag off and flag on, every registered pattern (exact path,
// trailing-slash twin, and subtree probe) but GET /metrics, under every
// credential class, answers a server with all six class libraries attached
// exactly as a server without them, and no library ever runs.
// TestRouteTableGolden and TestMetricsFlagOffGolden pin the registered
// patterns and the /metrics bytes unchanged.
func TestAuthG6G7SeamEmptySetsAreByteIdentical(t *testing.T) {
	srv := NewServer("http://core.invalid", "k")
	for name, site := range authG6G7SeamSites() {
		for _, route := range site.table {
			if inAuthG6G7Wave(route) {
				continue
			}
			legacy := &legacyMarker{name: route}
			if got := srv.authG6Seam(route, legacy); got != http.Handler(legacy) {
				t.Errorf("%s %q: authG6Seam returned %T, want the legacy handler itself", name, route, got)
			}
			if got := srv.authG7Seam(route, legacy); got != http.Handler(legacy) {
				t.Errorf("%s %q: authG7Seam returned %T, want the legacy handler itself", name, route, got)
			}
		}
	}
	for _, flag := range []bool{false, true} {
		core := newCountingCore(t)
		withLib := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(flag)
		var libs []*recordingLibrary
		for _, c := range authG6G7Classes() {
			lib := &recordingLibrary{}
			libs = append(libs, lib)
			c.attach(withLib, lib)
		}
		plain := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(flag)
		mux := plain.routes()
		withLibHandler, plainHandler := withLib.Handler(""), plain.Handler("")
		probed := 0
		for _, pattern := range routeTablePatterns(t) {
			if pattern == "GET /metrics" {
				// The body is each server's own request counters and
				// latency buckets; TestMetricsFlagOffGolden pins it.
				continue
			}
			method, path, ok := strings.Cut(pattern, " ")
			if !ok {
				method, path = http.MethodGet, pattern
			}
			path = routeTableWildcard.ReplaceAllString(path, "p")
			for _, probe := range []string{path, path + "/", path + "/probe"} {
				if _, resolved := mux.Handler(httptest.NewRequest(method, probe, nil)); inAuthG6G7Wave(strings.TrimSuffix(resolved, "/")) {
					continue
				}
				for _, c := range g2Credentials() {
					got := g5Serve(withLibHandler, method, probe, c.apply)
					want := g5Serve(plainHandler, method, probe, c.apply)
					probed++
					if got.Code != want.Code || got.Body.String() != want.Body.String() {
						t.Errorf("flag %v %s %s [%s] = %d %q, want the pre-seam answer %d %q",
							flag, method, probe, c.name, got.Code, got.Body.String(), want.Code, want.Body.String())
					}
					if g, w := g2HeadersSansDate(got.Header()), g2HeadersSansDate(want.Header()); g != w {
						t.Errorf("flag %v %s %s [%s] headers = %s, want the pre-seam %s", flag, method, probe, c.name, g, w)
					}
				}
			}
		}
		if probed == 0 {
			t.Fatalf("flag %v: no route probed", flag)
		}
		for i, lib := range libs {
			if served := lib.served(); len(served) != 0 {
				t.Fatalf("flag %v: the %s library served %v, want none while the sets are empty", flag, authG6G7Classes()[i].name, served)
			}
		}
	}
}

// TestAuthG6G7RoutedSwitch pins the switch every G6 and G7 route will ride,
// the positive pair of the neutrality test: flag off serves legacy and
// never the library; flag on serves the attached class library and never
// legacy; flag on with no library answers the G1 local 503.
func TestAuthG6G7RoutedSwitch(t *testing.T) {
	core := newCountingCore(t)
	legacy := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	routed := func(srv *Server, seam string) func(http.ResponseWriter, *http.Request, http.Handler, *http.Handler) {
		if seam == "G7" {
			return srv.serveAuthG7Routed
		}
		return srv.serveAuthG6Routed
	}
	fields := func(srv *Server) map[string]*http.Handler {
		return map[string]*http.Handler{
			"G6a": &srv.authG6aLibrary, "G6b": &srv.authG6bLibrary, "G6c": &srv.authG6cLibrary,
			"G6d": &srv.authG6dLibrary, "G7a": &srv.authG7aLibrary, "G7b": &srv.authG7bLibrary,
		}
	}
	for _, c := range authG6G7Classes() {
		serve := func(srv *Server) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			routed(srv, c.seam)(rec, httptest.NewRequest(http.MethodPost, "/api/v0/auth/admin/role-assignments", nil), legacy, fields(srv)[c.name])
			return rec
		}
		lib := &recordingLibrary{}
		off := c.attach(NewServer(core.srv.URL, skeletonTestKey), lib)
		if rec := serve(off); rec.Code != http.StatusTeapot {
			t.Errorf("%s flag off = %d, want the legacy %d", c.name, rec.Code, http.StatusTeapot)
		}
		if served := lib.served(); len(served) != 0 {
			t.Errorf("%s flag off: library served %v, want none", c.name, served)
		}
		on := c.attach(NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true), lib)
		if rec := serve(on); rec.Code != http.StatusAccepted || rec.Body.String() != g2LibraryBody {
			t.Errorf("%s flag on with library = %d %q, want the library %d %q", c.name, rec.Code, rec.Body.String(), http.StatusAccepted, g2LibraryBody)
		}
		if served := lib.served(); len(served) != 1 {
			t.Errorf("%s flag on: library served %v, want one call", c.name, served)
		}
		unset := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true)
		if rec := serve(unset); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
			t.Errorf("%s flag on, no library = %d %q, want the G1 local 503", c.name, rec.Code, rec.Body.String())
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG6G7SeamIsAtEveryRegistrationSite pins that each of the seven
// registration sites really calls its seam, so the six L1 leaves only fill
// their route sets and never edit the registration files. It seeds one
// route per site (two at the provider-config loop, which carries G6b and
// G6d) so every class is seeded, builds a flag-on server with all six
// libraries attached, and requires every seeded exact path to reach its
// own class library with no core call: the G6 classes through the write
// lane except the G6c provider-config reads, which ride the read lane, and
// the G7 classes through the G7 lane (serveAuthG7Lane, auth_g7_budget.go):
// its writer for every G7 route but SAML metadata, which rides the read
// lane. Sites that
// register the slash twin on the seamed handler send the twin there too;
// the G7 loops register exact paths only, so their slash spelling stays
// off every library.
//
// It is sequential on purpose: it swaps the package route sets.
func TestAuthG6G7SeamIsAtEveryRegistrationSite(t *testing.T) {
	seeded := []struct {
		site  string
		class string
		route string
	}{
		{"adminIdentityRoutes", "G6a", adminIdentityGrantRoleRoute},
		{"signInPolicyRoute", "G6a", signInPolicyRoute},
		{"providerConfigRoutes", "G6b", providerConfigCreateRoute},
		{"leafbGatedPatterns", "G6c", "GET /api/v0/auth/admin/provider-configs"},
		{"providerConfigRoutes", "G6d", providerConfigEnableRoute},
		{"d9SAMLRoutes", "G7a", d9SAMLMetadata},
		{"d9Routes", "G7b", d9OIDCLogin},
		{"d9GitHubRoutes", "G7b", d9GitHubLogin},
	}
	seed := map[string]string{}
	for _, s := range seeded {
		seed[s.route] = s.class
	}
	seedAuthG6G7Sets(t, seed)

	core := newCountingCore(t)
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true)
	libs := map[string]*g7LaneLibrary{}
	for _, c := range authG6G7Classes() {
		libs[c.name] = &g7LaneLibrary{}
		c.attach(srv, libs[c.name])
	}
	h := srv.Handler("")
	noCred := func(*http.Request) {}
	totalServed := func() int {
		n := 0
		for _, lib := range libs {
			n += len(lib.served())
		}
		return n
	}

	sites := authG6G7SeamSites()
	for _, s := range seeded {
		lib := libs[s.class]
		method, path, _ := strings.Cut(s.route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		probes := []string{path}
		if sites[s.site].slash {
			probes = append(probes, path+"/")
		}
		for _, probe := range probes {
			before := len(lib.served())
			rec := g5Serve(h, method, probe, noCred)
			served := lib.served()
			if rec.Code != http.StatusAccepted || rec.Body.String() != g2LibraryBody || len(served) != before+1 || served[before] != method+" "+probe {
				t.Errorf("%s %s %s = %d %q (%s library served %v), want the seeded library through the seam",
					s.site, method, probe, rec.Code, rec.Body.String(), s.class, served)
				continue
			}
			// The G6c reads take the read lane; every other G6 class the
			// write lane. The G7 classes take the G7 lane's writer, except
			// SAML metadata, which takes the read lane.
			wantWrite := strings.HasPrefix(s.class, "G6") && s.class != "G6c"
			wantG7 := strings.HasPrefix(s.class, "G7") && s.route != d9SAMLMetadata
			if lanes := lib.lanes(); lanes[len(lanes)-1] != wantWrite {
				t.Errorf("%s %s %s reached the %s library with write lane = %v, want %v", s.site, method, probe, s.class, lanes[len(lanes)-1], wantWrite)
			}
			if g7 := lib.g7Lanes(); g7[len(g7)-1] != wantG7 {
				t.Errorf("%s %s %s reached the %s library with G7 lane = %v, want %v", s.site, method, probe, s.class, g7[len(g7)-1], wantG7)
			}
		}
		if !sites[s.site].slash {
			before := totalServed()
			rec := g5Serve(h, method, path+"/", noCred)
			if totalServed() != before || rec.Code == http.StatusAccepted {
				t.Errorf("slash spelling %s %s/ = %d, reached a library; %s registers exact paths only", method, path, rec.Code, s.site)
			}
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}
