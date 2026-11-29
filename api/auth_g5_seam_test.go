// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Auth-G5 L1-prep (eshu-hq/eshu-api#580, G5 ruling section 10): one
// behavior-neutral seam, authG5Seam, at the three registration sites the
// fifteen G5 routes ride (the setup trio loop, the d8 gated loop, and the
// d8 public loop). The G5a and G5b route sets are empty here; the two L1
// leaves fill them in their own wave files.

// authG5SeamSites are the route tables whose registration loop calls
// authG5Seam.
func authG5SeamSites() map[string][]string {
	return map[string][]string{
		"setupMutationRoutes": setupMutationRoutes,
		"d8GatedRoutes":       d8GatedRoutes,
		"d8PublicRoutes":      d8PublicRoutes,
	}
}

// inAuthG5Wave reports whether route is in either G5 route set.
func inAuthG5Wave(route string) bool {
	return authG5aRouteSet[route] || authG5bRouteSet[route]
}

// TestAuthG5NoRouteInTwoWaves pins that no pattern is served by two auth
// waves: the G2, G3, G4, G5a, and G5b seams own disjoint route sets.
func TestAuthG5NoRouteInTwoWaves(t *testing.T) {
	waves := []struct {
		name   string
		routes []string
	}{
		{"G2", authG2Routes},
		{"G3", authG3Routes},
		{"G4", authG4Routes},
		{"G5a", AuthG5aRoutes()},
		{"G5b", AuthG5bRoutes()},
	}
	owner := map[string]string{}
	total := 0
	for _, wave := range waves {
		total += len(wave.routes)
		for _, r := range wave.routes {
			if prev, dup := owner[r]; dup {
				t.Errorf("route %q is in both %s and %s", r, prev, wave.name)
			}
			owner[r] = wave.name
		}
	}
	if len(owner) != total {
		t.Fatalf("waves own %d distinct routes, want %d", len(owner), total)
	}
	if len(authG5aRouteSet) != len(authG5aRoutes) || len(authG5bRouteSet) != len(authG5bRoutes) {
		t.Fatalf("G5 route sets hold %d and %d routes, want the %d and %d of their tables",
			len(authG5aRouteSet), len(authG5bRouteSet), len(authG5aRoutes), len(authG5bRoutes))
	}
}

// TestAuthG5RoutesRideASeamSite pins the seam's assumptions for every G5
// route: it is a POST (the seam serves the write lane) and it is an entry
// of one of the three tables whose loop calls authG5Seam. It checks table
// membership only and has nothing to check while the sets are empty;
// TestAuthG5SeamIsAtEveryRegistrationSite proves each loop calls the seam.
func TestAuthG5RoutesRideASeamSite(t *testing.T) {
	sited := map[string]bool{}
	for _, table := range authG5SeamSites() {
		for _, route := range table {
			sited[route] = true
		}
	}
	for _, route := range append(AuthG5aRoutes(), AuthG5bRoutes()...) {
		if !strings.HasPrefix(route, http.MethodPost+" ") {
			t.Errorf("G5 route %q is not a POST; the seam serves the write lane", route)
		}
		if !sited[route] {
			t.Errorf("G5 route %q is in no seamed registration table", route)
		}
	}
}

// TestAuthG5RoutesReturnCopies pins that the exported lists cannot be used
// to edit the seam's sets.
func TestAuthG5RoutesReturnCopies(t *testing.T) {
	for name, get := range map[string]func() []string{"G5a": AuthG5aRoutes, "G5b": AuthG5bRoutes} {
		got := get()
		if len(got) == 0 {
			continue
		}
		got[0] = "POST /mutated"
		if get()[0] == "POST /mutated" {
			t.Errorf("Auth%sRoutes() shares its backing array with the seam's table", name)
		}
	}
}

// g5Serve runs one request through a full production handler chain built
// once per server (g2Serve rebuilds the mux on every request).
func g5Serve(h http.Handler, method, path string, cred func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Correlation-ID", "corr-g5")
	cred(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// legacyMarker is a pointer handler, so the seam's return can be compared
// by identity: the seam must hand back the very handler it was given.
type legacyMarker struct{ name string }

func (*legacyMarker) ServeHTTP(http.ResponseWriter, *http.Request) {}

// TestAuthG5SeamEmptySetsAreByteIdentical pins behavior neutrality. For
// every route the three seamed loops register outside the G5 sets (every
// route, while the sets are empty), authG5Seam returns the legacy handler
// itself, so the chain is exactly the pre-seam chain. Then, flag off and
// flag on, every registered pattern (exact path, trailing-slash twin, and
// subtree probe) but GET /metrics, under every credential class, answers
// a server with both
// G5 libraries attached exactly as a server without them, and neither
// library ever runs. TestRouteTableGolden and TestMetricsFlagOffGolden pin
// the registered patterns and the /metrics bytes unchanged.
func TestAuthG5SeamEmptySetsAreByteIdentical(t *testing.T) {
	srv := NewServer("http://core.invalid", "k")
	for site, table := range authG5SeamSites() {
		for _, route := range table {
			if inAuthG5Wave(route) {
				continue
			}
			legacy := &legacyMarker{name: route}
			if got := srv.authG5Seam(route, legacy); got != http.Handler(legacy) {
				t.Errorf("%s %q: authG5Seam returned %T, want the legacy handler itself", site, route, got)
			}
		}
	}
	for _, flag := range []bool{false, true} {
		core := newCountingCore(t)
		libA, libB := &recordingLibrary{}, &recordingLibrary{}
		withLib := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(flag).
			WithAuthG5aLibrary(libA).WithAuthG5bLibrary(libB)
		plain := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(flag)
		mux := plain.routes()
		withLibHandler, plainHandler := withLib.Handler(""), plain.Handler("")
		probed := 0
		for _, pattern := range routeTablePatterns(t) {
			if pattern == "GET /metrics" {
				// The body is each server's own request counters and
				// latency buckets, which move with the wall clock;
				// TestMetricsFlagOffGolden pins its bytes instead.
				continue
			}
			method, path, ok := strings.Cut(pattern, " ")
			if !ok {
				method, path = http.MethodGet, pattern
			}
			path = routeTableWildcard.ReplaceAllString(path, "p")
			for _, probe := range []string{path, path + "/", path + "/probe"} {
				if _, resolved := mux.Handler(httptest.NewRequest(method, probe, nil)); inAuthG5Wave(strings.TrimSuffix(resolved, "/")) {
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
		if served := append(libA.served(), libB.served()...); len(served) != 0 {
			t.Fatalf("flag %v: a G5 library served %v, want none while the G5 sets are empty", flag, served)
		}
	}
}

// TestAuthG5RoutedSwitch pins the switch every G5 route will ride, the
// positive pair of the neutrality test: flag off serves legacy and never
// the library; flag on serves the attached library through the write lane
// and never legacy; flag on with no library answers the G1 local 503.
func TestAuthG5RoutedSwitch(t *testing.T) {
	core := newCountingCore(t)
	legacy := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	serve := func(srv *Server, library *http.Handler) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.serveAuthG5Routed(rec, httptest.NewRequest(http.MethodPost, "/api/v0/auth/local/login", nil), legacy, library)
		return rec
	}

	lib := &recordingLibrary{}
	off := NewServer(core.srv.URL, skeletonTestKey).WithAuthG5aLibrary(lib)
	if rec := serve(off, &off.authG5aLibrary); rec.Code != http.StatusTeapot {
		t.Errorf("flag off = %d, want the legacy %d", rec.Code, http.StatusTeapot)
	}
	if served := lib.served(); len(served) != 0 {
		t.Errorf("flag off: library served %v, want none", served)
	}

	on := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithAuthG5bLibrary(lib)
	if rec := serve(on, &on.authG5bLibrary); rec.Code != http.StatusAccepted || rec.Body.String() != g2LibraryBody {
		t.Errorf("flag on with library = %d %q, want the library %d %q", rec.Code, rec.Body.String(), http.StatusAccepted, g2LibraryBody)
	}
	if served := lib.served(); len(served) != 1 {
		t.Errorf("flag on: library served %v, want one call", served)
	}

	unset := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true)
	for name, field := range map[string]*http.Handler{"G5a": &unset.authG5aLibrary, "G5b": &unset.authG5bLibrary} {
		rec := serve(unset, field)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
			t.Errorf("flag on, no %s library = %d %q, want the G1 local 503", name, rec.Code, rec.Body.String())
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// laneLibrary is a recordingLibrary that also records whether each request
// reached it through the write lane: serveAuthLibraryWrite hands the
// library its authG4WriteWriter, the read lane never does.
type laneLibrary struct {
	recordingLibrary
	writeLane []bool
}

func (l *laneLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, write := w.(*authG4WriteWriter)
	l.mu.Lock()
	l.writeLane = append(l.writeLane, write)
	l.mu.Unlock()
	l.recordingLibrary.ServeHTTP(w, r)
}

func (l *laneLibrary) lanes() []bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]bool(nil), l.writeLane...)
}

// TestAuthG5SeamIsAtEveryRegistrationSite pins that each of the three
// registration loops really calls authG5Seam, so the G5a and G5b L1 leaves
// only fill their route sets and never edit api/router_auth.go. It seeds
// one route from each loop (setup, d8 gated, d8 public) into the G5a set
// and one more gated route into the G5b set, builds a flag-on server with
// both libraries attached, and requires every seeded exact path to reach
// its own library through the write lane with no core call. The setup and
// gated loops register the slash twin on the same seamed handler, so the
// twin reaches the library too; the public loop registers exact paths
// only, so the public slash spelling stays off the library.
//
// It is sequential on purpose: it swaps the package route sets, and
// top-level parallel tests run only after every sequential one finishes.
func TestAuthG5SeamIsAtEveryRegistrationSite(t *testing.T) {
	prevA, prevB := authG5aRouteSet, authG5bRouteSet
	t.Cleanup(func() { authG5aRouteSet, authG5bRouteSet = prevA, prevB })
	authG5aRouteSet = map[string]bool{setupClaimRoute: true, d8Bootstrap: true, d8Login: true}
	authG5bRouteSet = map[string]bool{d8TOTPBegin: true}

	core := newCountingCore(t)
	libA, libB := &laneLibrary{}, &laneLibrary{}
	h := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).
		WithAuthG5aLibrary(libA).WithAuthG5bLibrary(libB).Handler("")
	noCred := func(*http.Request) {}

	seeded := []struct {
		site  string
		route string
		lib   *laneLibrary
		slash bool // the loop registers the slash twin on the seamed handler
	}{
		{"setupMutationRoutes", setupClaimRoute, libA, true},
		{"d8GatedRoutes", d8Bootstrap, libA, true},
		{"d8PublicRoutes", d8Login, libA, false},
		{"d8GatedRoutes", d8TOTPBegin, libB, true},
	}
	for _, s := range seeded {
		method, path, _ := strings.Cut(s.route, " ")
		probes := []string{path}
		if s.slash {
			probes = append(probes, path+"/")
		}
		for _, probe := range probes {
			before := len(s.lib.served())
			rec := g5Serve(h, method, probe, noCred)
			served := s.lib.served()
			if rec.Code != http.StatusAccepted || rec.Body.String() != g2LibraryBody || len(served) != before+1 || served[before] != method+" "+probe {
				t.Errorf("%s %s %s = %d %q (library served %v), want the seeded library through the seam",
					s.site, method, probe, rec.Code, rec.Body.String(), served)
				continue
			}
			if lanes := s.lib.lanes(); !lanes[len(lanes)-1] {
				t.Errorf("%s %s %s reached the library outside the write lane", s.site, method, probe)
			}
		}
	}

	method, path, _ := strings.Cut(d8Login, " ")
	before := len(libA.served()) + len(libB.served())
	rec := g5Serve(h, method, path+"/", noCred)
	if after := len(libA.served()) + len(libB.served()); after != before || rec.Code == http.StatusAccepted {
		t.Errorf("public slash spelling %s %s/ = %d, reached a G5 library; the public loop is exact paths only", method, path, rec.Code)
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}
