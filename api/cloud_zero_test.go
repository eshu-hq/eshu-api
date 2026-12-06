// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type cloudZeroRoute struct {
	lane   WaveComputeLane
	method string
	path   string
	v1Path string
	body   string
	family string
}

var cloudZeroRoutes = []cloudZeroRoute{
	{WaveLaneCloudInventory, http.MethodGet, "/api/v0/cloud/inventory", "/api/v1/cloud/inventory", "", "cloud_inventory"},
	{WaveLaneCloudResources, http.MethodGet, "/api/v0/cloud/resources", "/api/v1/cloud/resources", "", "infra"},
	{WaveLaneCloudSSMHostInventory, http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "/api/v1/cloud/ssm-host-inventory", "", "cloud_inventory"},
	{WaveLaneCloudRuntimeDrift, http.MethodPost, "/api/v0/cloud/runtime-drift/findings", "/api/v1/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012"}`, "iac"},
}

// TestCloudZeroCoreAndTelemetry verifies that all four flag-ON cloud routes
// execute locally with zero core-origin HTTP hits, emit via="native",
// outcome="local_ok", core_latency_ms=0, reject keyless/junk-cookie requests
// with 401, and explicitly relay foreign bearer tokens and session cookies
// with via="relay".
func TestCloudZeroCoreAndTelemetry(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	var pgQueries atomic.Int64
	graph := &cloudFakeGraph{}
	pgMux := newCloudParityMux(t, false, &pgQueries, nil)
	dualMux := newCloudParityMux(t, false, &pgQueries, graph)
	ssmMux := newCloudParityMux(t, true, &pgQueries, graph)

	var logBuf bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	srv := newCloudParityServer(t, core.URL, true, pgMux, dualMux, ssmMux, tel)
	h := srv.Handler(DefaultV0Sunset)

	// 1. Flag ON local serve -> 200, zero core hits, via=native outcome=local_ok core_latency_ms=0.
	localSrv := newLingerServer(t, h)
	defer localSrv.Close()
	for _, rt := range cloudZeroRoutes {
		for _, target := range []string{rt.path, rt.v1Path} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(rt.method, target, rt.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d %q, want 200 local", rt.method, target, rec.Code, rec.Body.String())
			}
		}
		if rt.method == http.MethodGet {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, localSrv.URL+rt.path, nil)
			if err != nil {
				t.Fatalf("new HEAD %s: %v", rt.path, err)
			}
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			resp, err := localSrv.Client().Do(req)
			if err != nil {
				t.Fatalf("HEAD %s: %v", rt.path, err)
			}
			var headBody bytes.Buffer
			_, _ = headBody.ReadFrom(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || headBody.Len() != 0 {
				t.Fatalf("HEAD %s = %d len=%d, want 200 empty body", rt.path, resp.StatusCode, headBody.Len())
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("local serve coreHits = %d, want 0", coreHits.Load())
	}

	// Verify structured telemetry logs carry via="native", outcome="local_ok", core_latency_ms=0.
	lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(lines) < len(cloudZeroRoutes)*2 {
		t.Fatalf("telemetry log lines = %d, want at least %d", len(lines), len(cloudZeroRoutes)*2)
	}
	for _, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		if entry["via"] != viaNative || entry["outcome"] != outcomeLocalOK {
			t.Errorf("log entry = %v, want via=native outcome=local_ok", entry)
		}
		if ms, ok := entry["core_latency_ms"].(float64); !ok || ms != 0 {
			t.Errorf("log entry core_latency_ms = %v, want 0", entry["core_latency_ms"])
		}
	}

	snap := tel.snapshot()
	if got := snap.dispatches["cloud_inventory"][viaNative][outcomeLocalOK]; got != 6 {
		t.Errorf("cloud_inventory native local_ok = %d, want 6 (2 routes x v0/v1/HEAD)", got)
	}
	if got := snap.dispatches["infra"][viaNative][outcomeLocalOK]; got != 3 {
		t.Errorf("infra native local_ok = %d, want 3 (v0/v1/HEAD)", got)
	}
	if got := snap.dispatches["iac"][viaNative][outcomeLocalOK]; got != 2 {
		t.Errorf("iac native local_ok = %d, want 2 (v0/v1)", got)
	}

	// 2. Keyless and junk cookie return 401 with zero core hits.
	for _, rt := range cloudZeroRoutes {
		for _, bad := range []*http.Request{
			waveReq(rt.method, rt.path, rt.body, "", ""),
			func() *http.Request {
				r := waveReq(rt.method, rt.path, rt.body, "", "")
				r.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, bad)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthed %s %s = %d, want 401", rt.method, rt.path, rec.Code)
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("after 401s coreHits = %d, want 0", coreHits.Load())
	}

	// 3. Foreign bearer and session cookie explicitly relay to core with via="relay".
	for _, rt := range cloudZeroRoutes {
		for _, rel := range []*http.Request{
			waveReq(rt.method, rt.path, rt.body, "Bearer foreign-scoped-token", ""),
			func() *http.Request {
				r := waveReq(rt.method, rt.path, rt.body, "", "")
				r.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess_1"})
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, rel)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
				t.Fatalf("relay %s %s = %d %q, want 200 core relay", rt.method, rt.path, rec.Code, rec.Body.String())
			}
		}
	}
	if want := int64(len(cloudZeroRoutes) * 2); coreHits.Load() != want {
		t.Fatalf("relay coreHits = %d, want %d", coreHits.Load(), want)
	}
	afterRelay := tel.snapshot()
	if got := afterRelay.dispatches["cloud_inventory"][viaRelay][outcomeCoreOK]; got != 4 {
		t.Errorf("cloud_inventory relay core_ok = %d, want 4", got)
	}
	if got := afterRelay.dispatches["infra"][viaRelay][outcomeCoreOK]; got != 2 {
		t.Errorf("infra relay core_ok = %d, want 2", got)
	}
	if got := afterRelay.dispatches["iac"][viaRelay][outcomeCoreOK]; got != 2 {
		t.Errorf("iac relay core_ok = %d, want 2", got)
	}
}

func TestCloudBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	slow := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	srv := NewServer(core.URL, skeletonTestKey)
	for _, rt := range cloudZeroRoutes {
		srv.WithWaveCompute(rt.lane, true).
			WithWaveComputeHandler(rt.lane, slow).
			WithWaveComputeReady(rt.lane, true).
			WithWaveComputeRequestBudget(rt.lane, 15*time.Millisecond)
	}
	h := srv.Handler(DefaultV0Sunset)

	for _, rt := range cloudZeroRoutes {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, accept))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s accept=%q status = %d, want 503", rt.path, accept, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != waveComputeBudgetRetryAfter {
				t.Errorf("%s accept=%q Retry-After = %q, want %q", rt.path, accept, got, waveComputeBudgetRetryAfter)
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("budget expiry coreHits = %d, want 0", coreHits.Load())
	}
}

func BenchmarkCloudLocalDispatch(b *testing.B) {
	var pgQueries atomic.Int64
	graph := &cloudFakeGraph{}
	pgMux := newCloudParityMux(b, false, &pgQueries, nil)
	dualMux := newCloudParityMux(b, false, &pgQueries, graph)
	ssmMux := newCloudParityMux(b, true, &pgQueries, graph)
	h := newCloudParityServer(b, "http://127.0.0.1:1", true, pgMux, dualMux, ssmMux, nil).Handler(DefaultV0Sunset)

	for _, rt := range cloudZeroRoutes {
		b.Run(string(rt.lane), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != http.StatusOK {
					b.Fatalf("status = %d", rec.Code)
				}
			}
		})
	}
}
