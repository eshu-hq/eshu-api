// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestZeroCore_InvestigationWorkflowsClaim is Layer 1 (static AST census):
// Server.serveWaveComputeLocalAs reaches no core sink for either
// investigation-workflows route under the shared-key credential class.
func TestZeroCore_InvestigationWorkflowsClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{
			Pattern:    "GET /api/v0/investigation-workflows",
			Handler:    "Server.serveWaveComputeLocalAs",
			Credential: "shared-key",
		},
		{
			Pattern:    "POST /api/v0/investigation-workflows/resolve",
			Handler:    "Server.serveWaveComputeLocalAs",
			Credential: "shared-key",
		},
	})
}

// TestInvestigationWorkflowsZeroEgressTripwire proves Layers 2 & 3:
// flag-ON serving of #239 and #430 (and local 401 rejections) makes zero
// outbound HTTP calls on srv's core client (CoreCallCounter == 0), hits a
// screaming core zero times, and makes zero http.DefaultTransport calls.
// Not parallel: swaps http.DefaultTransport.
func TestInvestigationWorkflowsZeroEgressTripwire(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	screaming := newInvestigationWorkflowsScreamingCore(t)
	defer screaming.Close()

	mux := newInvestigationWorkflowsMux(t)
	sample := pickInvestigationWorkflowSample(t, mux)

	srv := NewServer(screaming.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneInvestigationWorkflows, true).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflows, mux).
		WithWaveComputeReady(WaveLaneInvestigationWorkflows, true).
		WithWaveCompute(WaveLaneInvestigationWorkflowsResolve, true).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflowsResolve, mux).
		WithWaveComputeReady(WaveLaneInvestigationWorkflowsResolve, true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	for _, tc := range []struct {
		method, target, body, auth, accept string
		wantCode                           int
	}{
		{http.MethodGet, invWorkflowsListPath, "", "Bearer " + skeletonTestKey, "", http.StatusOK},
		{http.MethodGet, invWorkflowsListV1Path + "?view=full", "", "Bearer " + skeletonTestKey, EnvelopeMIME, http.StatusOK},
		{http.MethodGet, invWorkflowsListPath + "?limit=0", "", "Bearer " + skeletonTestKey, EnvelopeMIME, http.StatusBadRequest},
		{http.MethodGet, invWorkflowsListPath + "/", "", "Bearer " + skeletonTestKey, "", http.StatusNotFound},
		{http.MethodPost, invWorkflowsResolvePath, sample.validBody, "Bearer " + skeletonTestKey, "", http.StatusOK},
		{http.MethodPost, invWorkflowsResolveV1Path, sample.validBody, "Bearer " + skeletonTestKey, EnvelopeMIME, http.StatusOK},
		{http.MethodPost, invWorkflowsResolvePath, `{"workflow_id":"missing"}`, "Bearer " + skeletonTestKey, EnvelopeMIME, http.StatusNotFound},
		{http.MethodPost, invWorkflowsResolvePath + "/", sample.validBody, "Bearer " + skeletonTestKey, "", http.StatusNotFound},
		{http.MethodGet, invWorkflowsListPath, "", "", "", http.StatusUnauthorized},
		{http.MethodPost, invWorkflowsResolvePath, sample.validBody, "", "", http.StatusUnauthorized},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, invWorkflowsParityReq(tc.method, tc.target, tc.body, tc.auth, tc.accept))
		if rec.Code != tc.wantCode {
			t.Fatalf("%s %s = %d %q, want %d", tc.method, tc.target, rec.Code, rec.Body.String(), tc.wantCode)
		}
	}

	counter.AssertZero(t, "investigation workflows zero egress")
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
}

// TestInvestigationWorkflowsAuthMatrixAndPositiveControl proves Layer 4
// (CoreCallCounter increments on explicit foreign-credential relay) plus the
// full D4 auth matrix: local 401 (keyless, junk cookie, CSRF-only cookie,
// empty session cookie, empty apiKey), authorizer deny 403, and viaRelay
// telemetry on foreign bearers and browser session cookies.
func TestInvestigationWorkflowsAuthMatrixAndPositiveControl(t *testing.T) {
	t.Parallel()

	mux := newInvestigationWorkflowsMux(t)
	sample := pickInvestigationWorkflowSample(t, mux)
	relayCore, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)

	tel := NewTelemetry(nil)
	srv := NewServer(relayCore.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneInvestigationWorkflows, true).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflows, mux).
		WithWaveComputeReady(WaveLaneInvestigationWorkflows, true).
		WithWaveCompute(WaveLaneInvestigationWorkflowsResolve, true).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflowsResolve, mux).
		WithWaveComputeReady(WaveLaneInvestigationWorkflowsResolve, true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	routes := []struct {
		lane               WaveComputeLane
		method, path, body string
	}{
		{WaveLaneInvestigationWorkflows, http.MethodGet, invWorkflowsListPath, ""},
		{WaveLaneInvestigationWorkflowsResolve, http.MethodPost, invWorkflowsResolvePath, sample.validBody},
	}

	// 1. Shared-key local compute executes with 0 core calls.
	for _, rt := range routes {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, invWorkflowsParityReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Fatalf("shared-key %s = %d %q, want local 200", rt.path, rec.Code, rec.Body.String())
		}
	}
	counter.AssertZero(t, "shared-key local serve")
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits after local serve = %d, want 0", coreHits.Load())
	}

	// 2. Local 401 on missing auth, junk cookie, and CSRF-only cookie.
	unauthHeaders := []map[string]string{
		nil,
		{"Cookie": "junk=1"},
		{"Cookie": "eshu_csrf=tok123"},
	}
	for _, rt := range routes {
		for _, hdrs := range unauthHeaders {
			req := invWorkflowsParityReq(rt.method, rt.path, rt.body, "", "")
			for k, v := range hdrs {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("unauth %s headers=%v status=%d, want 401", rt.path, hdrs, rec.Code)
			}
		}
	}
	counter.AssertZero(t, "local 401 rejections")

	// 3. Empty apiKey fails closed with local 401 and zero core contact.
	emptySrv := NewServer(relayCore.URL, "").
		WithWaveCompute(WaveLaneInvestigationWorkflows, true).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflows, mux).
		WithWaveCompute(WaveLaneInvestigationWorkflowsResolve, true).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflowsResolve, mux)
	emptyCounter := InstallCoreCallCounter(emptySrv)
	emptyH := emptySrv.Handler(DefaultV0Sunset)
	for _, rt := range routes {
		for _, auth := range []string{"", "Bearer " + skeletonTestKey} {
			rec := httptest.NewRecorder()
			emptyH.ServeHTTP(rec, invWorkflowsParityReq(rt.method, rt.path, rt.body, auth, ""))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("empty apiKey %s auth=%q status=%d, want 401", rt.path, auth, rec.Code)
			}
		}
	}
	emptyCounter.AssertZero(t, "empty apiKey rejections")

	// 4. Authorizer deny branch returns 403 without touching core.
	for _, rt := range routes {
		denyRec := httptest.NewRecorder()
		idx := mustWaveComputeLaneIndex(rt.lane)
		srv.serveWaveComputeLocalAs(denyRec, invWorkflowsParityReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""), false, idx, authorizeD4SharedKey, d4FamilyDenyMessage)
		if denyRec.Code != http.StatusForbidden {
			t.Fatalf("deny %s status=%d, want 403", rt.path, denyRec.Code)
		}
	}
	counter.AssertZero(t, "authorizer deny branch")

	// 5. Foreign bearers and browser session cookies explicitly relay viaRelay (positive control).
	relayHeaders := []map[string]string{
		{"Authorization": "Bearer foreign-scoped-token"},
		{"Authorization": "Bearer wrong-shared-key"},
		{"Cookie": "eshu_session=sess-1"},
		{"Cookie": "__Host-eshu_session=sess-2"},
	}
	var wantRelays int64
	for _, rt := range routes {
		for _, hdrs := range relayHeaders {
			req := invWorkflowsParityReq(rt.method, rt.path, rt.body, "", "")
			for k, v := range hdrs {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			wantRelays++
			if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
				t.Fatalf("relay %s headers=%v = %d %q, want 200 relayed", rt.path, hdrs, rec.Code, rec.Body.String())
			}
		}
	}
	if int64(counter.Calls()) != wantRelays || coreHits.Load() != wantRelays {
		t.Fatalf("positive control counter=%d coreHits=%d, want %d", counter.Calls(), coreHits.Load(), wantRelays)
	}
	snap := tel.snapshot()
	if got := snap.dispatches["investigation_workflows"][viaRelay][outcomeCoreOK]; got != uint64(wantRelays) {
		t.Errorf("telemetry viaRelay core_ok = %d, want %d", got, wantRelays)
	}
	if got := snap.dispatches["investigation_workflows"][viaNative][outcomeLocalOK]; got != 2 {
		t.Errorf("telemetry viaNative local_ok = %d, want 2", got)
	}
}

// TestInvestigationWorkflowsRollbackAndFailClosed503 proves byte-identical
// flag-OFF rollback (including independent per-lane rollback), local 503 when
// unwired/unready/nil-origin (no Retry-After, 0 core calls), and retryable 503
// with Retry-After: 1 on local request budget expiry.
func TestInvestigationWorkflowsRollbackAndFailClosed503(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"from":"core"}`)
	var localHits atomic.Int64
	local := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		localHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"from":"local"}`))
	})

	routes := []struct {
		lane               WaveComputeLane
		method, path, body string
	}{
		{WaveLaneInvestigationWorkflows, http.MethodGet, invWorkflowsListPath, ""},
		{WaveLaneInvestigationWorkflowsResolve, http.MethodPost, invWorkflowsResolvePath, `{"workflow_id":"w1"}`},
	}

	// Flag OFF forwards byte-identically to core and never touches local handler.
	offSrv := NewServer(core.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneInvestigationWorkflows, false).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflows, local).
		WithWaveCompute(WaveLaneInvestigationWorkflowsResolve, false).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflowsResolve, local)
	offH := offSrv.Handler(DefaultV0Sunset)
	for _, rt := range routes {
		rec := httptest.NewRecorder()
		offH.ServeHTTP(rec, invWorkflowsParityReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"from":"core"}` {
			t.Fatalf("OFF %s = %d %q, want 200 core", rt.path, rec.Code, rec.Body.String())
		}
	}
	if localHits.Load() != 0 || coreHits.Load() != 2 {
		t.Fatalf("OFF hits local=%d core=%d, want 0 and 2", localHits.Load(), coreHits.Load())
	}

	// Unwired (nil handler) and unready (ready=false) fail closed 503 (no Retry-After, 0 core hits).
	for _, rt := range routes {
		unwired := NewServer(core.URL, skeletonTestKey).WithWaveCompute(rt.lane, true)
		rec := httptest.NewRecorder()
		unwired.Handler(DefaultV0Sunset).ServeHTTP(rec, invWorkflowsParityReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unwired %s = %d retry=%q %q, want 503 unconfigured no Retry-After", rt.path, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}

		unready := NewServer(core.URL, skeletonTestKey).
			WithWaveCompute(rt.lane, true).
			WithWaveComputeHandler(rt.lane, local).
			WithWaveComputeReady(rt.lane, false)
		uRec := httptest.NewRecorder()
		unready.Handler(DefaultV0Sunset).ServeHTTP(uRec, invWorkflowsParityReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, EnvelopeMIME))
		if uRec.Code != http.StatusServiceUnavailable || uRec.Header().Get("Retry-After") != "" || !strings.Contains(uRec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unready %s = %d retry=%q %q, want 503 unconfigured no Retry-After", rt.path, uRec.Code, uRec.Header().Get("Retry-After"), uRec.Body.String())
		}

		// Local budget expiry returns 503 with Retry-After: 1 and zero core hits.
		slow := NewServer(core.URL, skeletonTestKey).
			WithWaveCompute(rt.lane, true).
			WithWaveComputeRequestBudget(rt.lane, 10*time.Millisecond).
			WithWaveComputeHandler(rt.lane, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			}))
		for _, accept := range []string{"", EnvelopeMIME} {
			bRec := httptest.NewRecorder()
			slow.Handler(DefaultV0Sunset).ServeHTTP(bRec, invWorkflowsParityReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, accept))
			if bRec.Code != http.StatusServiceUnavailable || bRec.Header().Get("Retry-After") != waveComputeBudgetRetryAfter {
				t.Fatalf("budget %s accept=%q = %d retry=%q, want 503 Retry-After=%q", rt.path, accept, bRec.Code, bRec.Header().Get("Retry-After"), waveComputeBudgetRetryAfter)
			}
		}
	}
	if coreHits.Load() != 2 || localHits.Load() != 0 {
		t.Fatalf("503 paths touched core=%d or local=%d, want 2 and 0", coreHits.Load(), localHits.Load())
	}
}
