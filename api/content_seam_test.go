// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// contentRouteFlipped records, per route, whether its leaf has flipped
// the route-switch line to contentLocalTerminal. A leaf sets its own
// rows to true in the same change that flips its switch line; the rows
// sit on separate lines so parallel leaves merge cleanly.
var contentRouteFlipped = map[string]bool{
	// Point reads (leaf PR-2: #404, #403, #401).
	contentFilesReadPath: false,

	contentFilesLinesPath: false,

	contentEntitiesReadPath: false,

	// Files and entities search (leaf PR-3a: #405, #402).
	contentFilesSearchPath: false,

	contentEntitiesSearchPath: false,

	// Dockerfile-installs and php-config search (leaf PR-3b: #400, #406).
	contentDockerfileInstallsSearchPath: false,

	contentPHPConfigSearchPath: false,
}

// TestContentSeamFlippedRoutesOnly drives the production handler with
// every content flag on and a built library: a flipped route answers
// from the library with zero core calls; an unflipped route keeps the
// forward byte for byte with zero library calls. Both spellings (exact
// and the wave's trailing-slash twin) take the same terminal.
func TestContentSeamFlippedRoutesOnly(t *testing.T) {
	t.Parallel()

	if len(contentRouteFlipped) != len(contentComputeRoutes) {
		t.Fatalf("flip table has %d rows, want one per route (%d)", len(contentRouteFlipped), len(contentComputeRoutes))
	}
	for _, route := range contentComputeRoutes {
		for _, path := range []string{route.path, route.path + "/"} {
			f := newContentComputeFixture(t, contentFixtureOptions{flags: allContentFlagsOn()})
			rec := f.post(path, `{"repo_id":"r"}`)
			libraryHits := len(f.library.hits())
			if contentRouteFlipped[route.path] {
				if libraryHits != 1 || f.core.hits != 0 || rec.Body.String() != `{"from":"library"}` {
					t.Fatalf("%s (flipped): library %d core %d body %q, want the library only", path, libraryHits, f.core.hits, rec.Body.String())
				}
				continue
			}
			if libraryHits != 0 || f.core.hits != 1 || rec.Code != http.StatusOK || rec.Body.String() != `{"from":"core"}` {
				t.Fatalf("%s (not flipped): library %d core %d = %d %q, want the forward only", path, libraryHits, f.core.hits, rec.Code, rec.Body.String())
			}
		}
	}
}

// TestContentSeamOnlyTheSevenPathsReachTheLibrary sweeps the production
// handler with every content flag on and asserts the library sees only
// POSTs on the seven content paths (or their registered trailing-slash
// twins), whatever the route switches currently select. It holds as
// leaves flip routes: no other method, path, or family can reach it.
func TestContentSeamOnlyTheSevenPathsReachTheLibrary(t *testing.T) {
	t.Parallel()

	allowed := map[string]bool{}
	var targets []string
	for _, route := range contentComputeRoutes {
		allowed[route.path], allowed[route.path+"/"] = true, true
		targets = append(targets, route.path, route.path+"/", route.path+"/x", route.path+"//")
	}
	targets = append(targets,
		"/api/v0/content", "/api/v0/content/", "/api/v0/content/files", "/api/v0/content/entities",
		"/api/v0/content/files/list", "/api/v0/content/entities/list", "/api/v0/content/search",
		"/api/v0/code/search", "/api/v0/repositories", "/api/v0/status/index", "/readyz", "/healthz",
	)
	f := newContentComputeFixture(t, contentFixtureOptions{flags: allContentFlagsOn()})
	for _, path := range targets {
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodHead} {
			req := contentAuthedPost(path, `{}`, "application/json")
			req.Method = method
			f.handler.ServeHTTP(httptest.NewRecorder(), req)
		}
	}
	for _, hit := range f.library.hits() {
		if hit.method != http.MethodPost || !allowed[hit.path] {
			t.Errorf("library reached by %s %s: only the seven content POSTs may reach it", hit.method, hit.path)
		}
	}
}

// TestContentSeamFlagOffIsByteIdentical pins that with every flag off a
// built library changes nothing: each route answers exactly what a
// server with no content wiring answers (status, headers, body), the
// core is called once per request, and the library never.
func TestContentSeamFlagOffIsByteIdentical(t *testing.T) {
	t.Parallel()

	for _, route := range contentComputeRoutes {
		wired := newContentComputeFixture(t, contentFixtureOptions{})
		bare := newContentComputeFixture(t, contentFixtureOptions{noLibrary: true})
		for _, path := range []string{route.path, route.path + "/"} {
			got := wired.post(path, `{"repo_id":"r"}`)
			want := bare.post(path, `{"repo_id":"r"}`)
			if got.Code != want.Code || got.Body.String() != want.Body.String() || !sameHeaders(got.Header(), want.Header()) {
				t.Fatalf("%s OFF = %d %v %q, want %d %v %q", path, got.Code, got.Header(), got.Body.String(), want.Code, want.Header(), want.Body.String())
			}
		}
		if len(wired.library.hits()) != 0 || wired.core.hits != 2 {
			t.Fatalf("%s OFF: library %d core %d, want 0 and 2", route.path, len(wired.library.hits()), wired.core.hits)
		}
	}
}

// sameHeaders compares two header sets, ignoring Date (wall clock).
func sameHeaders(a, b http.Header) bool {
	a, b = a.Clone(), b.Clone()
	a.Del("Date")
	b.Del("Date")
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv := b[k]
		if len(av) != len(bv) {
			return false
		}
		for i := range av {
			if av[i] != bv[i] {
				return false
			}
		}
	}
	return true
}
