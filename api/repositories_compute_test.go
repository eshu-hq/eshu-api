// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories L0 vehicle matrix (epic #69, census
// docs/decisions/repositories-census.md): the flag, the
// family-scoped terminal picker (the mux is handed no route yet),
// and the local lane's testable core (unconfigured origin, family
// deny, graph/db readiness gates, budget expiry). The per-route
// flips, their differential byte-parity proofs, and the zero-core
// census claims land per leaf (L1–L5); L0 flips nothing.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// repositoriesTestBudget is the short budget the expiry unit test
// runs with, mirroring impactTestBudget.
const repositoriesTestBudget = 40 * time.Millisecond

// silentRepositoriesLibrary blocks until the lane budget ends and
// writes nothing, the way a stalled library graph call would.
type silentRepositoriesLibrary struct{}

func (silentRepositoriesLibrary) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
}

// serveRepositoriesGet sends one shared-key repositories GET through
// handler.
func serveRepositoriesGet(handler http.Handler, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authedRequest(http.MethodGet, target))
	return rec
}

// serveRepositoriesRouted sends one routed D4 request of the given
// method, target, and credential class through handler. POST legs
// carry the empty JSON object the parity suites use. The classes
// mirror the D4 gate contract (api/d4_terminate.go): a non-key
// Bearer is the foreign class (scoped token, OIDC), an
// eshu_session cookie the session class, any other cookie junk,
// and no credential none.
func serveRepositoriesRouted(t *testing.T, handler http.Handler, method, target, class string) *httptest.ResponseRecorder {
	t.Helper()
	req := authedRequest(method, target)
	if method == http.MethodPost {
		req.Body = io.NopCloser(strings.NewReader(`{}`))
		req.ContentLength = 2
		req.Header.Set("Content-Type", "application/json")
	}
	switch class {
	case "shared-key":
	case "foreign":
		req.Header.Set("Authorization", "Bearer scoped-token-value")
	case "session":
		req.Header.Del("Authorization")
		req.Header.Set("Cookie", "eshu_session=abc")
	case "junk":
		req.Header.Del("Authorization")
		req.Header.Set("Cookie", "junk=1")
	case "none":
		req.Header.Del("Authorization")
	default:
		t.Fatalf("unknown credential class %q", class)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// repositoriesL1FlippedPaths are the L1 PG legs: their
// shared-key class answers locally behind the flag, so the
// routed-forward matrix below skips them (their routing is
// pinned per leaf by the parity and zero suites).
var repositoriesL1FlippedPaths = map[string]bool{
	repositoriesListPath:      true,
	repositoriesFreshnessPath: true,
}

// repositoriesL2FlippedPaths are the L2 graph legs: the
// flipped branches route, skipped by the routed-forward
// matrix for the same reason (pinned per leaf instead).
var repositoriesL2FlippedPaths = map[string]bool{
	repositoriesBranchesPath: true,
}

// repositoriesL3FlippedPaths are the L3 content-A legs: the
// flipped by-language, language-inventory, and tree routes,
// skipped by the routed-forward matrix for the same reason
// (pinned per leaf instead).
var repositoriesL3FlippedPaths = map[string]bool{
	repositoriesByLanguagePath:        true,
	repositoriesLanguageInventoryPath: true,
	repositoriesTreePath:              true,
}

// repositoriesL1LocalSubtreeTwins are the two d4SlashSkip
// spellings whose slash form rides the parent list-subtree
// registration (no exact twin is mounted): behind the flag they
// reach the flipped list terminal and answer the library, never
// core. Their equality is pinned per leaf by the parity suite.
var repositoriesL1LocalSubtreeTwins = map[string]bool{
	"/api/v0/repositories/by-language/":        true,
	"/api/v0/repositories/language-inventory/": true,
}

// checkRepositoriesRoutedStillForwards pins the routed
// guarantee every non-flipped gated D4 row meets identically in
// both flag states (OFF==ON routing, the proportionate form of
// the 450-case differential): each such row — GET and POST —
// still forwards to core on its exact spelling and its
// trailing-slash twin, and the five credential classes behave
// exactly as the untouched gate says (shared/foreign/session
// relay, junk/none dest-401 with zero core contact). The
// L1+L2+L3 flipped routes and their subtree twins are skipped
// here: their ON bytes are pinned per leaf, and their OFF
// forward is pinned by the dual differential's per-leg
// core-origin counting
// (runRepositoriesDualDifferentialWithSeed asserts exactly one
// core-origin forward per flipped input on the OFF leg and
// zero contact on the ON leg).
func checkRepositoriesRoutedStillForwards(t *testing.T, handler http.Handler, core *stubCore, library *countingLibrary) {
	t.Helper()

	// Baseline the attached library: callers may have served the
	// flipped routes through it already (the ON vehicle test
	// does), so the matrix asserts no new library contact, not
	// an absolute zero.
	base := library.callCount()
	for _, entry := range d4Wave {
		if entry.Serve != d4ServeGated {
			continue
		}
		if repositoriesL1FlippedPaths[entry.Path] || repositoriesL2FlippedPaths[entry.Path] || repositoriesL3FlippedPaths[entry.Path] {
			continue
		}
		for _, target := range []string{entry.Path, entry.Path + "/"} {
			if repositoriesL1LocalSubtreeTwins[target] {
				continue
			}
			before := core.hits
			rec := serveRepositoriesRouted(t, handler, entry.Method, target, "shared-key")
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("%s %s: %d %s, want the forwarded core answer", entry.Method, target, rec.Code, rec.Body.String())
			}
			if core.hits != before+1 {
				t.Errorf("%s %s: core hits %d -> %d, want one forward", entry.Method, target, before, core.hits)
			}
		}
	}

	// Credential classes on representative rows: a still-
	// forwarding repositories row, a parameterized row, the
	// catalog row that never flips, one POST row, and one
	// non-repositories row. The flipped routes' classes are
	// pinned per leaf (parity and zero suites); the two
	// d4SlashSkip exact spellings flipped in L3 are covered
	// there too, so no slash-skip row appears here.
	for _, row := range []string{
		"GET /api/v0/repositories/{repo_id}/content",
		"GET /api/v0/catalog",
		"POST /api/v0/relationships/edges",
		"GET /api/v0/ci-cd/run-correlations",
	} {
		method, path, _ := strings.Cut(row, " ")
		for _, class := range []string{"shared-key", "foreign", "session", "junk", "none"} {
			before := core.hits
			rec := serveRepositoriesRouted(t, handler, method, path, class)
			switch class {
			case "shared-key", "foreign", "session":
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Errorf("%s %s %s: %d %s, want the relayed core answer", method, path, class, rec.Code, rec.Body.String())
				}
				if core.hits != before+1 {
					t.Errorf("%s %s %s: core hits %d -> %d, want one forward", method, path, class, before, core.hits)
				}
			default: // junk, none
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s %s %s: %d %s, want the standing dest 401", method, path, class, rec.Code, rec.Body.String())
				}
				if core.hits != before {
					t.Errorf("%s %s %s: core hits %d -> %d, want zero core contact", method, path, class, before, core.hits)
				}
			}
		}
	}
	if got := library.callCount() - base; got != 0 {
		t.Errorf("library calls = %d new, want 0: only non-flipped rows reach this matrix", got)
	}
}

// TestRepositoriesComputeFlagParses pins the flag forms and name.
func TestRepositoriesComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if RepositoriesComputeEnvVar != "ESHU_API_REPOSITORIES_COMPUTE" {
		t.Fatalf("flag name = %q", RepositoriesComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := RepositoriesComputeEnabled(func(key string) string {
			if key == RepositoriesComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	if RepositoriesComputeEnabled(nil) {
		t.Error("nil getenv with the flag unset must stay off")
	}
	if RepositoriesRequestBudget != 30*time.Second {
		t.Errorf("budget = %v, want the relay-bound 30s", RepositoriesRequestBudget)
	}
}

// TestRepositoriesVehicleFlagOnStillForwardsEverything pins the
// L3 seam state: with the flag ON, a ready library attached, and
// both stores ready, the six flipped routes answer the library
// with zero core contact — exact spelling, trailing-slash twin,
// and the d4SlashSkip twins riding the flipped list subtree —
// while every other D4 row still forwards to core. The matrix is
// the ON half of the OFF==ON routing guarantee for the rows no
// leaf flipped.
func TestRepositoriesVehicleFlagOnStillForwardsEverything(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithRepositoriesCompute(true).WithRepositoriesLibrary(library).
		WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	flipped := []string{
		"/api/v0/repositories",
		"/api/v0/repositories/",
		"/api/v0/repositories/by-language",
		"/api/v0/repositories/by-language/",
		"/api/v0/repositories/language-inventory",
		"/api/v0/repositories/language-inventory/",
		"/api/v0/repositories/{repo_id}/freshness",
		"/api/v0/repositories/{repo_id}/freshness/",
		"/api/v0/repositories/{repo_id}/branches",
		"/api/v0/repositories/{repo_id}/branches/",
		"/api/v0/repositories/{repo_id}/tree",
		"/api/v0/repositories/{repo_id}/tree/",
	}
	for _, target := range flipped {
		before := core.hits
		rec := serveRepositoriesGet(handler, target)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
			t.Errorf("%s: %d %s, want the local library answer", target, rec.Code, rec.Body.String())
		}
		if core.hits != before {
			t.Errorf("%s: core hits %d -> %d, want zero core contact", target, before, core.hits)
		}
	}
	if got := library.callCount(); got != int64(len(flipped)) {
		t.Errorf("library calls = %d, want %d (one per flipped spelling)", got, len(flipped))
	}

	checkRepositoriesRoutedStillForwards(t, handler, core, library)
}

// TestRepositoriesVehicleFlagOffIsByteIdentical pins the rollback
// inverse: with the flag OFF the D4 loop serves every
// non-flipped row, repositories or not, through the untouched
// forward. The matrix is the OFF half of the OFF==ON routing
// guarantee for the rows no leaf flipped — the same
// non-flipped rows, spellings, and credential classes the ON
// test covers. The flipped routes stay skipped here by design
// (the ON vehicle test covers them as local); their OFF pin is
// the dual differential's per-leg core-origin forward counting,
// which the census rollback bullet cites.
func TestRepositoriesVehicleFlagOffIsByteIdentical(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithRepositoriesCompute(false).WithRepositoriesLibrary(library).
		WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	checkRepositoriesRoutedStillForwards(t, srv.Handler(DefaultV0Sunset), core, library)
}

// TestRepositoriesLocalAsMatrix pins the local lane's order:
// origin, authorizer, readiness gates, library under budget.
// Vehicle-level proof only, not routed behavior: these legs call
// serveRepositoriesLocalAs directly — the handler no route
// reaches in L0. The L1+ leaves inherit this matrix when they
// flip their routes.
func TestRepositoriesLocalAsMatrix(t *testing.T) {
	t.Parallel()

	newReq := func() *http.Request {
		return authedRequest(http.MethodGet, "/api/v0/repositories")
	}

	t.Run("unconfigured origin", func(t *testing.T) {
		t.Parallel()
		srv := NewServer("", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(&countingLibrary{body: `{"local":true}`}).
			WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") {
			t.Errorf("got %d %s, want the unconfigured-origin 503", rec.Code, rec.Body.String())
		}
	})

	t.Run("family deny never reaches the library", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, newReq(), false, false)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), d4FamilyDenyMessage) {
			t.Errorf("got %d %s, want the documented family 403", rec.Code, rec.Body.String())
		}
		if got := library.callCount(); got != 0 {
			t.Errorf("library calls = %d, want 0 on a deny", got)
		}
	})

	t.Run("no library is the not-configured 503", func(t *testing.T) {
		t.Parallel()
		srv := NewServer("http://core.invalid", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "repositories compute is not configured") {
			t.Errorf("got %d %s, want the not-configured 503", rec.Code, rec.Body.String())
		}
	})

	t.Run("graph not ready stops before the library", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(library).WithRepositoriesGraphReady(false).WithRepositoriesDBReady(true)
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "repositories compute is not configured") {
			t.Errorf("got %d %s, want the not-configured 503", rec.Code, rec.Body.String())
		}
		if got := library.callCount(); got != 0 {
			t.Errorf("library calls = %d, want 0 while the graph is unready", got)
		}
	})

	t.Run("ready serves the library", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
			t.Errorf("got %d %s, want the library answer", rec.Code, rec.Body.String())
		}
		if got := library.callCount(); got != 1 {
			t.Errorf("library calls = %d, want 1", got)
		}
	})

	t.Run("budget expiry is the retryable 503", func(t *testing.T) {
		t.Parallel()
		srv := NewServer("http://core.invalid", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(silentRepositoriesLibrary{}).
			WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		srv.repositoriesBudget = repositoriesTestBudget
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d %s, want the expiry 503", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != repositoriesBudgetRetryAfter {
			t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), repositoriesBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), "did not answer within the request budget") {
			t.Errorf("body = %s, want the fixed expiry message", rec.Body.String())
		}
	})
}

// TestRepositoriesLocalAsDBReadyGate pins the split readiness: a
// PG-legged route (needsDB) stops on the local 503 while the
// repositories reader is unready even when the graph is ready,
// and serves once both are ready; a graph-only route never waits
// on the reader.
func TestRepositoriesLocalAsDBReadyGate(t *testing.T) {
	t.Parallel()

	newReq := func() *http.Request {
		return authedRequest(http.MethodGet, "/api/v0/repositories")
	}

	t.Run("PG route stops before the library while the reader is unready", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(false)
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, newReq(), true, true)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "repositories compute is not configured") {
			t.Errorf("got %d %s, want the not-configured 503", rec.Code, rec.Body.String())
		}
		if got := library.callCount(); got != 0 {
			t.Errorf("library calls = %d, want 0 while the reader is unready", got)
		}
	})

	t.Run("PG route serves with graph and reader ready", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, newReq(), true, true)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
			t.Errorf("got %d %s, want the library answer", rec.Code, rec.Body.String())
		}
	})

	t.Run("graph-only route never waits on the reader", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithRepositoriesCompute(true).
			WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(false)
		rec := httptest.NewRecorder()
		srv.serveRepositoriesLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
			t.Errorf("got %d %s, want the library answer", rec.Code, rec.Body.String())
		}
	})
}

// TestRepositoriesD4TerminalSeamScope pins the picker scope with
// the flag ON and the library ready: non-repositories D4 rows
// bypass the picker entirely, and the catalog row — Family
// "repositories" but flipped by no leaf in this wave — still
// forwards. A picker regression diverting any of them would serve
// the library answer here.
func TestRepositoriesD4TerminalSeamScope(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithRepositoriesCompute(true).WithRepositoriesLibrary(library).
		WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	for _, target := range []string{
		"/api/v0/catalog",
		"/api/v0/ci-cd/run-correlations",
		"/api/v0/documentation/facts",
		"/api/v0/infra/resources/count",
	} {
		before := core.hits
		rec := serveRepositoriesGet(handler, target)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("%s: %d %s, want the forwarded core answer", target, rec.Code, rec.Body.String())
		}
		if core.hits != before+1 {
			t.Errorf("%s: core hits %d -> %d, want one forward", target, before, core.hits)
		}
	}
	if got := library.callCount(); got != 0 {
		t.Errorf("library calls = %d, want 0 outside flipped repositories routes", got)
	}
}
