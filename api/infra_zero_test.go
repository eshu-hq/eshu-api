// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type infraRouteSpec struct {
	lane   WaveComputeLane
	method string
	path   string
	body   string
}

var infraWaveRoutes = []infraRouteSpec{
	{WaveLaneInfraResourcesCount, http.MethodGet, "/api/v0/infra/resources/count", ""},
	{WaveLaneInfraResourcesInventory, http.MethodGet, "/api/v0/infra/resources/inventory", ""},
	{WaveLaneInfraRelationships, http.MethodPost, "/api/v0/infra/relationships", `{"entity_id":"ent-vpc-1"}`},
	{WaveLaneInfraResourcesSearch, http.MethodPost, "/api/v0/infra/resources/search", `{"query":"vpc"}`},
}

func infraReq(method, target, body, auth, accept string) *http.Request {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// TestInfraLocalZeroCoreAndTelemetry proves that all four Wave 2C infra
// routes (#235, #236, #428, #429) execute locally with zero core-origin
// HTTP hits, zero DefaultTransport calls, via="native", outcome="local_ok",
// and core_latency_ms=0 (including /api/v1 aliases and HEAD on GET routes),
// while flag OFF forwards unchanged to core.
// Not parallel: swaps http.DefaultTransport.
func TestInfraLocalZeroCoreAndTelemetry(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	aggMux, graphMux := newInfraParityMuxes(t)

	var logBuf bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	srv := NewServer(core.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneInfraResourcesCount, true).
		WithWaveComputeHandler(WaveLaneInfraResourcesCount, aggMux).
		WithWaveComputeReady(WaveLaneInfraResourcesCount, true).
		WithWaveCompute(WaveLaneInfraResourcesInventory, true).
		WithWaveComputeHandler(WaveLaneInfraResourcesInventory, aggMux).
		WithWaveComputeReady(WaveLaneInfraResourcesInventory, true).
		WithWaveCompute(WaveLaneInfraRelationships, true).
		WithWaveComputeHandler(WaveLaneInfraRelationships, graphMux).
		WithWaveComputeReady(WaveLaneInfraRelationships, true).
		WithWaveCompute(WaveLaneInfraResourcesSearch, true).
		WithWaveComputeHandler(WaveLaneInfraResourcesSearch, graphMux).
		WithWaveComputeReady(WaveLaneInfraResourcesSearch, true)
	h := srv.Handler(DefaultV0Sunset)

	expectedLocal := 0
	for _, rt := range infraWaveRoutes {
		v1Path := strings.Replace(rt.path, "/api/v0/", "/api/v1/", 1)
		for _, target := range []string{rt.path, v1Path} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, infraReq(rt.method, target, rt.body, "Bearer "+skeletonTestKey, "").WithContext(context.Background()))
			if rec.Code != http.StatusOK {
				t.Fatalf("ON %s %s = %d body=%s, want 200", rt.method, target, rec.Code, rec.Body.String())
			}
			expectedLocal++
		}
		if rt.method == http.MethodGet {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, infraReq(http.MethodHead, rt.path, "", "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusOK {
				t.Fatalf("ON HEAD %s = %d, want 200", rt.path, rec.Code)
			}
			expectedLocal++
		}
	}
	if coreHits.Load() != 0 || tripwire.calls.Load() != 0 {
		t.Fatalf("ON coreHits=%d defaultTransport=%d, want 0/0", coreHits.Load(), tripwire.calls.Load())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["infra"][viaNative][outcomeLocalOK]; got != uint64(expectedLocal) {
		t.Errorf("telemetry infra/native/local_ok = %d, want %d", got, expectedLocal)
	}
	logs := logBuf.String()
	for _, want := range []string{`"via":"native"`, `"outcome":"local_ok"`, `"core_latency_ms":0`} {
		if !strings.Contains(logs, want) {
			t.Errorf("request logs missing %s:\n%s", want, logs)
		}
	}
	http.DefaultTransport = original

	// Flag OFF forwards every route to core.
	offSrv := NewServer(core.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneInfraResourcesCount, false).
		WithWaveComputeHandler(WaveLaneInfraResourcesCount, aggMux).
		WithWaveCompute(WaveLaneInfraResourcesInventory, false).
		WithWaveComputeHandler(WaveLaneInfraResourcesInventory, aggMux).
		WithWaveCompute(WaveLaneInfraRelationships, false).
		WithWaveComputeHandler(WaveLaneInfraRelationships, graphMux).
		WithWaveCompute(WaveLaneInfraResourcesSearch, false).
		WithWaveComputeHandler(WaveLaneInfraResourcesSearch, graphMux)
	offH := offSrv.Handler(DefaultV0Sunset)
	for _, rt := range infraWaveRoutes {
		rec := httptest.NewRecorder()
		offH.ServeHTTP(rec, infraReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Fatalf("OFF %s %s = %d %q, want 200 core relay", rt.method, rt.path, rec.Code, rec.Body.String())
		}
	}
	if coreHits.Load() != int64(len(infraWaveRoutes)) {
		t.Fatalf("OFF coreHits = %d, want %d", coreHits.Load(), len(infraWaveRoutes))
	}
}

func TestInfraAuthBoundariesBudgetAndSiblingIsolation(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	var localHits atomic.Int64
	okLocal := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		localHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})

	srv := NewServer(core.URL, skeletonTestKey)
	for _, rt := range infraWaveRoutes {
		srv.WithWaveCompute(rt.lane, true).
			WithWaveComputeHandler(rt.lane, okLocal).
			WithWaveComputeReady(rt.lane, true)
	}
	h := srv.Handler(DefaultV0Sunset)

	// 1. Keyless and junk cookie return 401 with zero core and zero local hits.
	for _, rt := range infraWaveRoutes {
		for _, cookie := range []string{"", "junk=1"} {
			req := infraReq(rt.method, rt.path, rt.body, "", "")
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("unauth %s %s cookie=%q: got %d, want 401", rt.method, rt.path, cookie, rec.Code)
			}
		}
	}
	if coreHits.Load() != 0 || localHits.Load() != 0 {
		t.Fatalf("after 401s: core=%d local=%d, want 0/0", coreHits.Load(), localHits.Load())
	}

	// 2. Foreign bearer and session cookies explicitly relay to core.
	for _, rt := range infraWaveRoutes {
		for _, req := range []*http.Request{
			infraReq(rt.method, rt.path, rt.body, "Bearer sc_foreign_token", ""),
			func() *http.Request {
				r := infraReq(rt.method, rt.path, rt.body, "", "")
				r.Header.Set("Cookie", "eshu_session=sess-1")
				return r
			}(),
			func() *http.Request {
				r := infraReq(rt.method, rt.path, rt.body, "", "")
				r.Header.Set("Cookie", "__Host-eshu_session=sess-2")
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
				t.Errorf("foreign relay %s %s: got %d %q, want 200 core relay", rt.method, rt.path, rec.Code, rec.Body.String())
			}
		}
	}
	if localHits.Load() != 0 || coreHits.Load() != int64(3*len(infraWaveRoutes)) {
		t.Fatalf("after foreign relay: local=%d core=%d", localHits.Load(), coreHits.Load())
	}

	// 3. Sibling D4 infra routes stay on untouched core forward.
	siblings := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v0/ecosystem/overview", ""},
		{http.MethodPost, "/api/v0/ecosystem/graph-summary", `{}`},
		{http.MethodPost, "/api/v0/relationships/catalog", `{}`},
		{http.MethodPost, "/api/v0/relationships/edges", `{}`},
	}
	before := coreHits.Load()
	for _, sib := range siblings {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, infraReq(sib.method, sib.path, sib.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Errorf("sibling %s %s = %d %q, want core forward", sib.method, sib.path, rec.Code, rec.Body.String())
		}
	}
	if coreHits.Load() != before+int64(len(siblings)) || localHits.Load() != 0 {
		t.Fatalf("siblings mutated localHits=%d coreHits=%d", localHits.Load(), coreHits.Load())
	}

	// 4. Budget expiry answers retryable 503 + Retry-After: 1 on all 4 routes.
	slow := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	budgetCore, budgetCoreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	budgetTel := NewTelemetry(nil)
	budgetSrv := NewServer(budgetCore.URL, skeletonTestKey).WithTelemetry(budgetTel)
	for _, rt := range infraWaveRoutes {
		budgetSrv.WithWaveCompute(rt.lane, true).
			WithWaveComputeHandler(rt.lane, slow).
			WithWaveComputeReady(rt.lane, true).
			WithWaveComputeRequestBudget(rt.lane, 15*time.Millisecond)
	}
	bh := budgetSrv.Handler(DefaultV0Sunset)
	for _, rt := range infraWaveRoutes {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := httptest.NewRecorder()
			bh.ServeHTTP(rec, infraReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, accept))
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("budget %s %s accept=%q: status=%d, want 503", rt.method, rt.path, accept, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != "1" {
				t.Errorf("budget %s %s accept=%q: Retry-After=%q, want 1", rt.method, rt.path, accept, got)
			}
		}
	}
	if budgetCoreHits.Load() != 0 {
		t.Errorf("budget expiry hit core %d times, want 0", budgetCoreHits.Load())
	}
	if got := budgetTel.snapshot().dispatches["infra"][viaNative][outcomeLocalRetryable]; got != uint64(2*len(infraWaveRoutes)) {
		t.Errorf("budget outcome local_retryable_503 = %d, want %d", got, 2*len(infraWaveRoutes))
	}
}

func BenchmarkInfraResourcesCountLocal(b *testing.B) {
	aggMux, _ := newInfraParityMuxes(b)
	h := NewServer("http://core.invalid", skeletonTestKey).
		WithWaveCompute(WaveLaneInfraResourcesCount, true).
		WithWaveComputeHandler(WaveLaneInfraResourcesCount, aggMux).
		WithWaveComputeReady(WaveLaneInfraResourcesCount, true).
		Handler(DefaultV0Sunset)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, infraReq(http.MethodGet, "/api/v0/infra/resources/count", "", "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

func BenchmarkInfraResourcesSearchLocal(b *testing.B) {
	_, graphMux := newInfraParityMuxes(b)
	h := NewServer("http://core.invalid", skeletonTestKey).
		WithWaveCompute(WaveLaneInfraResourcesSearch, true).
		WithWaveComputeHandler(WaveLaneInfraResourcesSearch, graphMux).
		WithWaveComputeReady(WaveLaneInfraResourcesSearch, true).
		Handler(DefaultV0Sunset)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, infraReq(http.MethodPost, "/api/v0/infra/resources/search", `{"query":"vpc"}`, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}
