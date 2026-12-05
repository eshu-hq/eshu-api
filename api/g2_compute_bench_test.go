// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func g2PureLoopbackPair(b *testing.B, body string) (*httptest.Server, *httptest.Server, *atomic.Int64) {
	b.Helper()

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		b.Fatalf("NewCoreServeMux: %v", err)
	}

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	b.Cleanup(core.Close)

	localEdge := httptest.NewServer(NewServer(core.URL, skeletonTestKey).
		WithSurfaceInventoryCompute(true).
		WithSurfaceInventoryLibrary(mux).
		WithVisualizationsCompute(true).
		WithVisualizationsLibrary(mux).
		Handler(""))
	b.Cleanup(localEdge.Close)

	relayEdge := httptest.NewServer(NewServer(core.URL, skeletonTestKey).Handler(""))
	b.Cleanup(relayEdge.Close)

	return localEdge, relayEdge, &coreHits
}

func runLoopbackBench(b *testing.B, targetURL, method, payload string) {
	b.Helper()
	client := &http.Client{}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var bodyReader io.Reader
		if payload != "" {
			bodyReader = strings.NewReader(payload)
		}
		req, err := http.NewRequest(method, targetURL, bodyReader)
		if err != nil {
			b.Fatalf("NewRequest: %v", err)
		}
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		resp, err := client.Do(req)
		if err != nil {
			b.Fatalf("Do: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	}
}

func BenchmarkSurfaceInventoryLocalVsRelay(b *testing.B) {
	localEdge, relayEdge, coreHits := g2PureLoopbackPair(b, `{"version":"v0","surfaces":[]}`)

	b.Run("local", func(b *testing.B) {
		before := coreHits.Load()
		runLoopbackBench(b, localEdge.URL+g2SurfaceInventoryPath, http.MethodGet, "")
		if got := coreHits.Load() - before; got != 0 {
			b.Fatalf("local mode hit core %d times", got)
		}
	})
	b.Run("relay", func(b *testing.B) {
		before := coreHits.Load()
		runLoopbackBench(b, relayEdge.URL+g2SurfaceInventoryPath, http.MethodGet, "")
		if got := coreHits.Load() - before; got != int64(b.N) {
			b.Fatalf("relay mode core hits = %d, want %d", got, b.N)
		}
	})
}

func BenchmarkVisualizationsLocalVsRelay(b *testing.B) {
	const reqBody = `{"view":"service_story","source_response":{"service":"payments"}}`
	localEdge, relayEdge, coreHits := g2PureLoopbackPair(b, `{"view":"service_story","packet":{}}`)

	b.Run("local", func(b *testing.B) {
		before := coreHits.Load()
		runLoopbackBench(b, localEdge.URL+g2VisualizationsDerivePath, http.MethodPost, reqBody)
		if got := coreHits.Load() - before; got != 0 {
			b.Fatalf("local mode hit core %d times", got)
		}
	})
	b.Run("relay", func(b *testing.B) {
		before := coreHits.Load()
		runLoopbackBench(b, relayEdge.URL+g2VisualizationsDerivePath, http.MethodPost, reqBody)
		if got := coreHits.Load() - before; got != int64(b.N) {
			b.Fatalf("relay mode core hits = %d, want %d", got, b.N)
		}
	})
}
