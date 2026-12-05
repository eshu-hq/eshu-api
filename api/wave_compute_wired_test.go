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

func TestWaveComputeSeam_FlagOnWiredInvokesHandlerAndReadyGate(t *testing.T) {
	t.Parallel()
	for _, tc := range waveSeamCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			t.Parallel()
			core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
			var localHits atomic.Int64
			local := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				localHits.Add(1)
				if r.Header.Get("X-Retry-Test") == "1" {
					w.Header().Set("Retry-After", "5")
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if r.Header.Get("X-503-Test") == "1" {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"local":true}`))
			})

			tel := NewTelemetry(nil)
			srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel)
			tc.withCompute(srv, true)
			tc.withHandler(srv, local)
			h := srv.Handler(DefaultV0Sunset)

			// Wired without explicit WithReady(true) works; exact, slash, v1 all invoke handler.
			for _, path := range []string{tc.concretePath, tc.concretePath + "/", tc.v1Path} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(tc.method, path, tc.body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
					t.Fatalf("wired %s = %d %q, want 200 local", path, rec.Code, rec.Body.String())
				}
			}
			// Handler 503 and retryable 503 file respective telemetry outcomes.
			for _, hdr := range []string{"X-503-Test", "X-Retry-Test"} {
				req := waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, "")
				req.Header.Set(hdr, "1")
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("%s status = %d, want 503", hdr, rec.Code)
				}
			}
			// Ready(false) blocks wired handler with local 503 and zero handler/core calls.
			tc.withReady(srv, false)
			before := localHits.Load()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusServiceUnavailable || localHits.Load() != before {
				t.Fatalf("unready wired lane = %d localHits=%d (was %d), want 503 and 0 new handler hits",
					rec.Code, localHits.Load(), before)
			}
			// Ready(true) restores serving; toggling compute OFF restores core forward.
			tc.withReady(srv, true)
			rec = httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
				t.Fatalf("re-readied status = %d %q, want 200 local", rec.Code, rec.Body.String())
			}
			if coreHits.Load() != 0 {
				t.Fatalf("core hits while flag ON = %d, want 0", coreHits.Load())
			}
			tc.withCompute(srv, false)
			rec = httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || coreHits.Load() != 1 {
				t.Fatalf("toggled OFF = %d %q coreHits=%d, want core forward", rec.Code, rec.Body.String(), coreHits.Load())
			}

			snap := tel.snapshot()
			if got := snap.dispatches[tc.family][viaNative][outcomeLocalOK]; got != 4 {
				t.Errorf("local_ok = %d, want 4", got)
			}
			if got := snap.dispatches[tc.family][viaNative][outcomeLocal503]; got != 2 {
				t.Errorf("local_503 = %d, want 2", got)
			}
			if got := snap.dispatches[tc.family][viaNative][outcomeLocalRetryable]; got != 1 {
				t.Errorf("local_retryable_503 = %d, want 1", got)
			}
		})
	}
}

func TestWaveComputeSeam_BudgetOriginDenyAndSiblings(t *testing.T) {
	t.Parallel()

	// 1. Budget expiry answers retryable 503 with Retry-After: 1 and reason timeout.
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	tel := NewTelemetry(nil)
	srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel).
		WithKubernetesCompute(true).
		WithWaveComputeRequestBudget(WaveLaneKubernetes, 20*time.Millisecond).
		WithKubernetesHandler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
	if got := srv.waveCompute.lanes[mustWaveComputeLaneIndex(WaveLaneKubernetes)].requestBudget(); got != 20*time.Millisecond {
		t.Fatalf("configured budget = %v, want 20ms", got)
	}
	start := time.Now()
	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec, waveReq(http.MethodGet, "/api/v0/kubernetes/correlations", "", "Bearer "+skeletonTestKey, ""))
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Errorf("budget expiry took %v, want < 2s (20ms override must be honored)", elapsed)
	}
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("budget expiry = %d Retry-After=%q, want 503 with Retry-After 1", rec.Code, rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), `"reason":"timeout"`) {
		t.Errorf("budget expiry body = %q, want reason timeout", rec.Body.String())
	}
	if got := tel.snapshot().dispatches["kubernetes"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("budget expiry local_retryable_503 = %d, want 1", got)
	}

	// Non-positive budget restores default 30s without panic.
	srv.WithWaveComputeRequestBudget(WaveLaneKubernetes, 0)
	if got := srv.waveCompute.lanes[mustWaveComputeLaneIndex(WaveLaneKubernetes)].requestBudget(); got != WaveComputeRequestBudget {
		t.Errorf("zero budget = %v, want %v", got, WaveComputeRequestBudget)
	}

	// 2. Unconfigured core origin and deny branch fail closed without touching handler.
	for _, tc := range waveSeamCases {
		var hits atomic.Int64
		h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) })
		noOrigin := NewServer("", skeletonTestKey)
		tc.withCompute(noOrigin, true).WithWaveComputeHandler(tc.lane, h)
		req := waveReq(tc.method, tc.concretePath, tc.body, "Bearer "+skeletonTestKey, "")
		rec := httptest.NewRecorder()
		noOrigin.Handler(DefaultV0Sunset).ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") {
			t.Errorf("%s unset origin = %d %q, want core-unset 503", tc.lane, rec.Code, rec.Body.String())
		}

		idx := mustWaveComputeLaneIndex(tc.lane)
		denySrv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel)
		tc.withCompute(denySrv, true).WithWaveComputeHandler(tc.lane, h)
		denyRec := httptest.NewRecorder()
		denySrv.serveWaveComputeLocalAs(denyRec, req, false, idx, tc.authorize, tc.denyMessage)
		if denyRec.Code != http.StatusForbidden || !strings.Contains(denyRec.Body.String(), tc.denyMessage) {
			t.Errorf("%s deny = %d %q, want 403 %q", tc.lane, denyRec.Code, denyRec.Body.String(), tc.denyMessage)
		}
		if hits.Load() != 0 {
			t.Errorf("%s handler called %d times on unset-origin/deny, want 0", tc.lane, hits.Load())
		}
	}

	// 3. Sibling routes in each wave still forward even when all 7 Wave 2 flags are ON.
	allOn := NewServer(core.URL, skeletonTestKey)
	for _, lane := range WaveComputeLanes() {
		allOn.WithWaveCompute(lane, true)
	}
	handler := allOn.Handler(DefaultV0Sunset)
	for _, sib := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v0/surface-inventory", ""},
		{http.MethodGet, "/api/v0/dependencies", ""},
		{http.MethodGet, "/api/v0/status/answer-narration", ""},
		{http.MethodGet, "/api/v0/capabilities", ""},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, waveReq(sib.method, sib.path, sib.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Errorf("sibling %s %s = %d %q, want untouched core forward", sib.method, sib.path, rec.Code, rec.Body.String())
		}
	}
	if coreHits.Load() != 4 {
		t.Errorf("sibling core hits = %d, want 4", coreHits.Load())
	}

	// 4. Unknown WaveComputeLane panics on setters.
	for name, fn := range map[string]func(){
		"WithWaveCompute":              func() { srv.WithWaveCompute("nope", true) },
		"WithWaveComputeHandler":       func() { srv.WithWaveComputeHandler("nope", nil) },
		"WithWaveComputeReady":         func() { srv.WithWaveComputeReady("nope", true) },
		"WithWaveComputeRequestBudget": func() { srv.WithWaveComputeRequestBudget("nope", time.Second) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s(nope) did not panic", name)
				}
			}()
			fn()
		}()
	}
}
