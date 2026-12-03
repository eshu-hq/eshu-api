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

// TestRepositoriesVehicleFlagOnStillForwardsEverything pins the L0
// seam state: with the flag ON, a ready library attached, and both
// stores ready, every D4 row still forwards to core and never
// touches the library — the picker names no flipped route yet,
// and non-repositories families bypass the picker entirely.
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

	for _, entry := range d4Wave {
		if entry.Serve != d4ServeGated || entry.Method != http.MethodGet {
			// The D4 loop registers Method + Path patterns; POST
			// rows are untouched by construction.
			continue
		}
		// The d4SlashSkip twins ride the parent list-subtree
		// registration; the exact wave-table spelling still
		// terminates natively under it.
		before := core.hits
		rec := serveRepositoriesGet(handler, entry.Path)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("%s: %d %s, want the forwarded core answer", entry.Path, rec.Code, rec.Body.String())
		}
		if core.hits != before+1 {
			t.Errorf("%s: core hits %d -> %d, want one forward", entry.Path, before, core.hits)
		}
	}
	if got := library.callCount(); got != 0 {
		t.Errorf("library calls = %d, want 0 while no route is flipped", got)
	}
}

// TestRepositoriesVehicleFlagOffIsByteIdentical pins the rollback
// inverse: with the flag OFF the D4 loop serves every row,
// repositories or not, through the untouched forward.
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
	handler := srv.Handler(DefaultV0Sunset)

	for _, entry := range d4Wave {
		if entry.Serve != d4ServeGated || entry.Method != http.MethodGet {
			// The D4 loop registers Method + Path patterns; POST
			// rows are untouched by construction.
			continue
		}
		before := core.hits
		rec := serveRepositoriesGet(handler, entry.Path)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("%s: %d %s, want the forwarded core answer", entry.Path, rec.Code, rec.Body.String())
		}
		if core.hits != before+1 {
			t.Errorf("%s: core hits %d -> %d, want one forward", entry.Path, before, core.hits)
		}
	}
	if got := library.callCount(); got != 0 {
		t.Errorf("library calls = %d, want 0 with the flag off", got)
	}
}

// TestRepositoriesLocalAsMatrix pins the local lane's order:
// origin, authorizer, readiness gates, library under budget.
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
