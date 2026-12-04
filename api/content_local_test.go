// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// contentRouteAt returns the table entry for path.
func contentRouteAt(t *testing.T, path string) contentComputeRoute {
	t.Helper()
	i, ok := contentComputeIndex(path)
	if !ok {
		t.Fatalf("%s is not a content compute route", path)
	}
	return contentComputeRoutes[i]
}

// TestContentLocalServesThroughLibrary pins the allow branch for every
// route: the request reaches the library unchanged, under the request
// budget and core's shared principal, the library bytes come back, the
// native-lane dispatch files local_ok, and the core is never called.
func TestContentLocalServesThroughLibrary(t *testing.T) {
	t.Parallel()

	for _, route := range contentComputeRoutes {
		f := newContentComputeFixture(t, contentFixtureOptions{coreUnreachable: true})
		rec := httptest.NewRecorder()
		f.srv.serveContentLocalAs(rec, contentAuthedPost(route.path, `{}`, "application/json"), true, route)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"from":"library"}` {
			t.Fatalf("%s: local = %d %q, want the library answer", route.path, rec.Code, rec.Body.String())
		}
		hits := f.library.hits()
		if len(hits) != 1 || hits[0].method != http.MethodPost || hits[0].path != route.path {
			t.Fatalf("%s: library hits = %+v, want one POST on the route", route.path, hits)
		}
		if !hits[0].sharedAuth || !hits[0].deadline || hits[0].budget > ContentRequestBudget {
			t.Fatalf("%s: library request = %+v, want the shared principal under the request budget", route.path, hits[0])
		}
		if want := `eshu_api_dispatch_total{family="content",via="native",outcome="local_ok"} 1`; !strings.Contains(f.tel.render(), want) {
			t.Fatalf("%s: metrics lack %s\n%s", route.path, want, f.tel.render())
		}
		if f.core.hits != 0 {
			t.Fatalf("%s: core hits = %d, want 0", route.path, f.core.hits)
		}
	}
}

// TestContentLocalDenyBranch pins the family deny: the point and search
// routes keep their own lane's 403 text, file denied, and never reach
// the library.
func TestContentLocalDenyBranch(t *testing.T) {
	t.Parallel()

	for _, route := range contentComputeRoutes {
		f := newContentComputeFixture(t, contentFixtureOptions{})
		rec := httptest.NewRecorder()
		f.srv.serveContentLocalAs(rec, contentAuthedPost(route.path, `{}`, "application/json"), false, route)
		want := contentFamilyDenyMessage
		if route.search {
			want = contentSearchFamilyDenyMessage
		}
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("%s: deny = %d %q, want the family 403", route.path, rec.Code, rec.Body.String())
		}
		if n := len(f.library.hits()); n != 0 || f.core.hits != 0 {
			t.Fatalf("%s: deny reached library %d / core %d times, want 0 / 0", route.path, n, f.core.hits)
		}
	}
}

// TestContentLocalUnconfigured pins the nil-library lane: the local 503
// with the fixed message, no Retry-After, local_503, and no forward.
func TestContentLocalUnconfigured(t *testing.T) {
	t.Parallel()

	for _, route := range contentComputeRoutes {
		f := newContentComputeFixture(t, contentFixtureOptions{noLibrary: true})
		rec := httptest.NewRecorder()
		f.srv.serveContentLocalAs(rec, contentAuthedPost(route.path, `{}`, "application/json"), true, route)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "content "+route.op+" compute is not configured") {
			t.Fatalf("%s: unconfigured = %d %q, want the local 503", route.path, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != "" || f.core.hits != 0 {
			t.Fatalf("%s: unconfigured must not retry or forward (retry %q, core %d)", route.path, rec.Header().Get("Retry-After"), f.core.hits)
		}
		if want := `eshu_api_dispatch_total{family="content",via="native",outcome="local_503"} 1`; !strings.Contains(f.tel.render(), want) {
			t.Fatalf("%s: metrics lack %s", route.path, want)
		}
	}
}

// TestContentLocalWithoutOrigin pins the unconfigured-origin guard the
// OFF terminals share: the backend-unavailable 503, never the library.
func TestContentLocalWithoutOrigin(t *testing.T) {
	t.Parallel()

	srv := NewServer("", skeletonTestKey)
	library := &contentLibraryRecorder{}
	srv.WithContentLibrary(library)
	route := contentRouteAt(t, contentFilesReadPath)
	rec := httptest.NewRecorder()
	srv.serveContentLocalAs(rec, contentAuthedPost(route.path, `{}`, "application/json"), true, route)
	if rec.Code != http.StatusServiceUnavailable || len(library.hits()) != 0 {
		t.Fatalf("nil origin = %d (library %d), want the 503 and no library call", rec.Code, len(library.hits()))
	}
}

// TestContentLocalProviderProfilesRefuseSemanticSearch pins the env
// mirroring rule: with governed provider profiles in this process, the
// files and entities searches answer the local 503 (never the library,
// never a forward), while every other route still serves locally. The
// semantic set is the two literal paths, not the table's own flag, so
// flipping one route's semantic flag fails here.
func TestContentLocalProviderProfilesRefuseSemanticSearch(t *testing.T) {
	t.Parallel()

	wantSemantic := map[string]bool{
		"/api/v0/content/files/search":    true,
		"/api/v0/content/entities/search": true,
	}
	seen := 0
	for _, route := range contentComputeRoutes {
		semantic := wantSemantic[route.path]
		if route.semantic != semantic {
			t.Fatalf("%s: semantic = %v, want %v (only files and entities search rerank)", route.path, route.semantic, semantic)
		}
		if semantic {
			seen++
		}
		f := newContentComputeFixture(t, contentFixtureOptions{providerProfiles: true})
		rec := httptest.NewRecorder()
		f.srv.serveContentLocalAs(rec, contentAuthedPost(route.path, `{}`, "application/json"), true, route)
		if semantic {
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "semantic provider profiles") {
				t.Fatalf("%s: profiles = %d %q, want the local 503", route.path, rec.Code, rec.Body.String())
			}
			if len(f.library.hits()) != 0 || f.core.hits != 0 {
				t.Fatalf("%s: profiles reached library or core", route.path)
			}
			continue
		}
		if rec.Code != http.StatusOK || len(f.library.hits()) != 1 {
			t.Fatalf("%s: non-semantic route = %d, want the library answer", route.path, rec.Code)
		}
	}
	if seen != len(wantSemantic) {
		t.Fatalf("semantic routes in the table = %d, want %d", seen, len(wantSemantic))
	}
}

// TestContentLocalBudgetExpiry pins the budget: a library that returns
// without writing after the budget expired answers the retryable 503
// with Retry-After and files local_retryable_503.
func TestContentLocalBudgetExpiry(t *testing.T) {
	t.Parallel()

	f := newContentComputeFixture(t, contentFixtureOptions{budget: 20 * time.Millisecond})
	f.library.serve = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	route := contentRouteAt(t, contentEntitiesSearchPath)
	rec := httptest.NewRecorder()
	f.srv.serveContentLocalAs(rec, contentAuthedPost(route.path, `{}`, "application/json"), true, route)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("expiry = %d retry %q, want the retryable 503", rec.Code, rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), "content entities search compute library did not answer within the request budget") {
		t.Fatalf("expiry body = %q", rec.Body.String())
	}
	if want := `eshu_api_dispatch_total{family="content",via="native",outcome="local_retryable_503"} 1`; !strings.Contains(f.tel.render(), want) {
		t.Fatalf("metrics lack %s", want)
	}
}

// TestContentLocalRefusesForeignRequests pins the library guard: a
// route's local terminal hands the library only a POST on that route's
// own path (or its registered trailing-slash twin); anything else is a
// local 404 that reaches neither the library nor the core.
func TestContentLocalRefusesForeignRequests(t *testing.T) {
	t.Parallel()

	route := contentRouteAt(t, contentFilesReadPath)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, contentFilesLinesPath},
		{http.MethodPost, contentFilesReadPath + "/x"},
		{http.MethodPost, contentFilesReadPath + "//"},
		{http.MethodPost, "/api/v0/code/search"},
		{http.MethodGet, contentFilesReadPath},
		{http.MethodPut, contentFilesReadPath},
	} {
		f := newContentComputeFixture(t, contentFixtureOptions{})
		req := contentAuthedPost(tc.path, `{}`, "application/json")
		req.Method = tc.method
		rec := httptest.NewRecorder()
		f.srv.serveContentLocalAs(rec, req, true, route)
		if rec.Code != http.StatusNotFound || len(f.library.hits()) != 0 || f.core.hits != 0 {
			t.Fatalf("%s %s = %d (library %d, core %d), want a local 404 with no contact",
				tc.method, tc.path, rec.Code, len(f.library.hits()), f.core.hits)
		}
	}
	f := newContentComputeFixture(t, contentFixtureOptions{})
	rec := httptest.NewRecorder()
	f.srv.serveContentLocalAs(rec, contentAuthedPost(contentFilesReadPath+"/", `{}`, "application/json"), true, route)
	if rec.Code != http.StatusOK || len(f.library.hits()) != 1 {
		t.Fatalf("trailing-slash twin = %d, want the library (it answers the twin with core-api's own 404)", rec.Code)
	}
}

// TestContentLocalTerminalSwitchesOnTheFlag pins the routed terminal a
// leaf names in its switch line: OFF runs the forward terminal exactly
// (library never touched, even when built); ON runs the local lane and
// never the forward.
func TestContentLocalTerminalSwitchesOnTheFlag(t *testing.T) {
	t.Parallel()

	for _, route := range contentComputeRoutes {
		off := newContentComputeFixture(t, contentFixtureOptions{})
		forwards := 0
		h := off.srv.contentLocalTerminal(route.path, func(w http.ResponseWriter, _ *http.Request) {
			forwards++
			w.WriteHeader(http.StatusTeapot)
		})
		rec := httptest.NewRecorder()
		h(rec, contentAuthedPost(route.path, `{}`, "application/json"))
		if rec.Code != http.StatusTeapot || forwards != 1 || len(off.library.hits()) != 0 {
			t.Fatalf("%s OFF = %d (forwards %d, library %d), want the forward only", route.path, rec.Code, forwards, len(off.library.hits()))
		}

		on := newContentComputeFixture(t, contentFixtureOptions{flags: map[string]string{route.envVar: "true"}})
		forwards = 0
		h = on.srv.contentLocalTerminal(route.path, func(w http.ResponseWriter, _ *http.Request) {
			forwards++
		})
		rec = httptest.NewRecorder()
		h(rec, contentAuthedPost(route.path, `{}`, "application/json"))
		if rec.Code != http.StatusOK || forwards != 0 || len(on.library.hits()) != 1 {
			t.Fatalf("%s ON = %d (forwards %d, library %d), want the library only", route.path, rec.Code, forwards, len(on.library.hits()))
		}
	}
}

// TestContentLocalTerminalOutsideTheTable pins that a path outside the
// closed table can never be armed: the terminal is the forward itself.
func TestContentLocalTerminalOutsideTheTable(t *testing.T) {
	t.Parallel()

	f := newContentComputeFixture(t, contentFixtureOptions{flags: allContentFlagsOn()})
	forwards := 0
	h := f.srv.contentLocalTerminal("/api/v0/content/files/list", func(http.ResponseWriter, *http.Request) { forwards++ })
	h(httptest.NewRecorder(), contentAuthedPost("/api/v0/content/files/list", `{}`, "application/json"))
	if forwards != 1 || len(f.library.hits()) != 0 {
		t.Fatalf("foreign path: forwards %d, library %d, want the forward only", forwards, len(f.library.hits()))
	}
}

// TestContentLocalSubtreeAnswersCoreNotFound pins subtree parity for
// every route in the table: the wave registers each route's
// trailing-slash twin as a subtree pattern, so POST <route>/x and
// <route>/x/y reach the route's terminal. Core's mux has no pattern for
// them and answers net/http's standard 404, which the flag-off forward
// relays; the flag-on lane answers those same bytes locally and never
// reaches the library or the core. Every route's lane is driven
// directly (so a search leaf inherits the proof before it flips), and a
// flipped route is also driven through the production handler.
func TestContentLocalSubtreeAnswersCoreNotFound(t *testing.T) {
	t.Parallel()

	want := httptest.NewRecorder()
	http.NotFound(want, httptest.NewRequest(http.MethodPost, "/", nil))
	for _, route := range contentComputeRoutes {
		for _, path := range []string{route.path + "/x", route.path + "/x/y"} {
			f := newContentComputeFixture(t, contentFixtureOptions{flags: map[string]string{route.envVar: "true"}, coreUnreachable: true})
			lane := httptest.NewRecorder()
			f.srv.contentLocalTerminal(route.path, func(http.ResponseWriter, *http.Request) {
				t.Errorf("POST %s ran the forward with the flag on", path)
			})(lane, contentAuthedPost(path, `{}`, "application/json"))
			answers := map[string]*httptest.ResponseRecorder{"lane": lane}
			if contentRouteFlipped[route.path] {
				answers["handler"] = f.post(path, `{}`)
			}
			for via, rec := range answers {
				if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
					t.Fatalf("POST %s (%s) = %d %q, want core's %d %q", path, via, rec.Code, rec.Body.String(), want.Code, want.Body.String())
				}
				for _, h := range []string{"Content-Type", "X-Content-Type-Options"} {
					if got := rec.Header().Values(h); len(got) != 1 || got[0] != want.Header().Get(h) {
						t.Fatalf("POST %s (%s) %s = %v, want %q", path, via, h, got, want.Header().Get(h))
					}
				}
			}
			if n := len(f.library.hits()); n != 0 {
				t.Fatalf("POST %s reached the library %d times, want 0", path, n)
			}
		}
	}
}
