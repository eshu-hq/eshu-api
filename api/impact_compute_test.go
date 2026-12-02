// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact L3 vehicle matrix (epic #69, census
// docs/decisions/impact-census.md): the flag, the per-route
// selector (the mux is handed only the flipped routes), and the
// local lane's testable core (unconfigured origin, family deny,
// graph-ready gate, budget expiry). The differential byte-parity
// proof against the pinned coreserve library mux and the
// zero-core census claim for the pilot route live in
// api/impact_blast_parity_test.go.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// impactTestBudget is the short budget the expiry unit test runs
// with, mirroring supplyChainTestBudget.
const impactTestBudget = 40 * time.Millisecond

// silentImpactLibrary blocks until the lane budget ends and writes
// nothing, the way a stalled library graph call would.
type silentImpactLibrary struct{}

func (silentImpactLibrary) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
}

// serveImpactPost sends one shared-key impact POST through handler.
func serveImpactPost(handler http.Handler, target, body string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodPost, target)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestImpactComputeFlagParses pins the flag forms and name.
func TestImpactComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if ImpactComputeEnvVar != "ESHU_API_IMPACT_COMPUTE" {
		t.Fatalf("flag name = %q", ImpactComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := ImpactComputeEnabled(func(key string) string {
			if key == ImpactComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	if ImpactComputeEnabled(nil) {
		t.Error("nil getenv with the flag unset must stay off")
	}
	if ImpactRequestBudget != 30*time.Second {
		t.Errorf("budget = %v, want the relay-bound 30s", ImpactRequestBudget)
	}
}

// TestImpactVehicleFlagOnStillForwardsUnflipped pins the vehicle
// state: with the flag ON, a ready library attached, and the
// graph ready, every route the selector has not flipped still
// forwards to core and never touches the library. The pilot
// commit narrows this to the twelve unflipped routes.
func TestImpactVehicleFlagOnStillForwardsUnflipped(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithImpactCompute(true).WithImpactLibrary(library).WithImpactGraphReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	// flippedPaths names the selector entries serving locally at
	// this commit; each leaf adds its paths here as it flips them,
	// and the flipped routes are proven in their parity suites.
	flippedPaths := map[string]bool{
		impactBlastRadiusPath:               true,
		impactEntityMapPath:                 true,
		impactContractsPath:                 true,
		impactExplainDependencyPath:         true,
		impactTraceResourceToCodePath:       true,
		impactResourceInvestigationPath:     true,
		impactChangeSurfacePath:             true,
		impactChangeSurfaceInvestigatePath:  true,
		impactPreChangePath:                 true,
		impactDeveloperChangePlanPath:       true,
		impactTraceExposurePathPath:         true,
		impactTraceDeploymentChainPath:      true,
		impactDeploymentConfigInfluencePath: true,
	}
	for _, entry := range impactWave {
		if flippedPaths[entry.Path] {
			continue
		}
		before := core.hits
		rec := serveImpactPost(handler, entry.Path, `{}`)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("%s: %d %s, want the forwarded core answer", entry.Path, rec.Code, rec.Body.String())
		}
		if core.hits != before+1 {
			t.Errorf("%s: core hits %d -> %d, want one forward", entry.Path, before, core.hits)
		}
	}
	if got := library.callCount(); got != 0 {
		t.Errorf("library calls = %d, want 0 for unflipped routes", got)
	}
}

// TestImpactLocalAsMatrix pins the local lane's order: origin,
// authorizer, graph-ready gate, library under budget.
func TestImpactLocalAsMatrix(t *testing.T) {
	t.Parallel()

	newReq := func() *http.Request {
		req := authedRequest(http.MethodPost, impactBlastRadiusPath)
		req.Body = io.NopCloser(strings.NewReader(`{"target":"api","target_type":"repository"}`))
		return req
	}

	t.Run("unconfigured origin", func(t *testing.T) {
		t.Parallel()
		srv := NewServer("", skeletonTestKey).WithImpactCompute(true).
			WithImpactLibrary(&countingLibrary{body: `{"local":true}`}).WithImpactGraphReady(true)
		rec := httptest.NewRecorder()
		srv.serveImpactLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") {
			t.Errorf("got %d %s, want the unconfigured-origin 503", rec.Code, rec.Body.String())
		}
	})

	t.Run("family deny never reaches the library", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithImpactCompute(true).
			WithImpactLibrary(library).WithImpactGraphReady(true)
		rec := httptest.NewRecorder()
		srv.serveImpactLocalAs(rec, newReq(), false, false)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), impactFamilyDenyMessage) {
			t.Errorf("got %d %s, want the documented family 403", rec.Code, rec.Body.String())
		}
		if got := library.callCount(); got != 0 {
			t.Errorf("library calls = %d, want 0 on a deny", got)
		}
	})

	t.Run("no library is the not-configured 503", func(t *testing.T) {
		t.Parallel()
		srv := NewServer("http://core.invalid", skeletonTestKey).WithImpactCompute(true).WithImpactGraphReady(true)
		rec := httptest.NewRecorder()
		srv.serveImpactLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "impact compute is not configured") {
			t.Errorf("got %d %s, want the not-configured 503", rec.Code, rec.Body.String())
		}
	})

	t.Run("graph not ready stops before the library", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithImpactCompute(true).
			WithImpactLibrary(library).WithImpactGraphReady(false)
		rec := httptest.NewRecorder()
		srv.serveImpactLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "impact compute is not configured") {
			t.Errorf("got %d %s, want the not-configured 503", rec.Code, rec.Body.String())
		}
		if got := library.callCount(); got != 0 {
			t.Errorf("library calls = %d, want 0 while the graph is unready", got)
		}
	})

	t.Run("ready serves the library", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithImpactCompute(true).
			WithImpactLibrary(library).WithImpactGraphReady(true)
		rec := httptest.NewRecorder()
		srv.serveImpactLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
			t.Errorf("got %d %s, want the library answer", rec.Code, rec.Body.String())
		}
		if got := library.callCount(); got != 1 {
			t.Errorf("library calls = %d, want 1", got)
		}
	})

	t.Run("budget expiry is the retryable 503", func(t *testing.T) {
		t.Parallel()
		srv := NewServer("http://core.invalid", skeletonTestKey).WithImpactCompute(true).
			WithImpactLibrary(silentImpactLibrary{}).WithImpactGraphReady(true)
		srv.impactBudget = impactTestBudget
		rec := httptest.NewRecorder()
		srv.serveImpactLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d %s, want the expiry 503", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != impactBudgetRetryAfter {
			t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), impactBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), "did not answer within the request budget") {
			t.Errorf("body = %s, want the fixed expiry message", rec.Body.String())
		}
	})
}

// TestImpactLocalAsDBReadyGate pins the split readiness (ruling
// Q2.2): a PG-legged route (needsDB) stops on the local 503 while
// the impact reader is unready even when the graph is ready, and
// serves once both are ready; a graph-only route never waits on
// the reader.
func TestImpactLocalAsDBReadyGate(t *testing.T) {
	t.Parallel()

	newReq := func() *http.Request {
		req := authedRequest(http.MethodPost, impactBlastRadiusPath)
		req.Body = io.NopCloser(strings.NewReader(`{"repo_id":"r","topic":"x"}`))
		return req
	}

	t.Run("PG route stops before the library while the reader is unready", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithImpactCompute(true).
			WithImpactLibrary(library).WithImpactGraphReady(true).WithImpactDBReady(false)
		rec := httptest.NewRecorder()
		srv.serveImpactLocalAs(rec, newReq(), true, true)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "impact compute is not configured") {
			t.Errorf("got %d %s, want the not-configured 503", rec.Code, rec.Body.String())
		}
		if got := library.callCount(); got != 0 {
			t.Errorf("library calls = %d, want 0 while the reader is unready", got)
		}
	})

	t.Run("PG route serves with graph and reader ready", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithImpactCompute(true).
			WithImpactLibrary(library).WithImpactGraphReady(true).WithImpactDBReady(true)
		rec := httptest.NewRecorder()
		srv.serveImpactLocalAs(rec, newReq(), true, true)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
			t.Errorf("got %d %s, want the library answer", rec.Code, rec.Body.String())
		}
	})

	t.Run("graph-only route never waits on the reader", func(t *testing.T) {
		t.Parallel()
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("http://core.invalid", skeletonTestKey).WithImpactCompute(true).
			WithImpactLibrary(library).WithImpactGraphReady(true).WithImpactDBReady(false)
		rec := httptest.NewRecorder()
		srv.serveImpactLocalAs(rec, newReq(), true, false)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
			t.Errorf("got %d %s, want the library answer", rec.Code, rec.Body.String())
		}
	})
}

// TestImpactBlastRadiusRoutedSwitch pins the flag switch itself:
// OFF forwards through the terminated reader; ON answers from
// the library with zero core contact.
func TestImpactBlastRadiusRoutedSwitch(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithImpactLibrary(library).WithImpactGraphReady(true)
	counter := InstallCoreCallCounter(srv)

	newReq := func() *http.Request {
		req := authedRequest(http.MethodPost, impactBlastRadiusPath)
		req.Body = io.NopCloser(strings.NewReader(`{"target":"api","target_type":"repository"}`))
		return req
	}

	srv.WithImpactCompute(false)
	rec := httptest.NewRecorder()
	srv.serveImpactBlastRadiusRouted(rec, newReq())
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) || core.hits != 1 {
		t.Fatalf("OFF: %d %s with %d core hits, want the forward", rec.Code, rec.Body.String(), core.hits)
	}
	if got := library.callCount(); got != 0 {
		t.Fatalf("OFF library calls = %d, want 0", got)
	}

	srv.WithImpactCompute(true)
	rec = httptest.NewRecorder()
	srv.serveImpactBlastRadiusRouted(rec, newReq())
	if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
		t.Fatalf("ON: %d %s, want the library answer", rec.Code, rec.Body.String())
	}
	if core.hits != 1 {
		t.Fatalf("ON core hits = %d, want no new forward", core.hits)
	}
	if got := counter.Calls(); got != 1 {
		t.Fatalf("core-origin calls = %d, want only the OFF forward", got)
	}
}
