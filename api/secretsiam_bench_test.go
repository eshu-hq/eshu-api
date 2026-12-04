// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Secrets/IAM latency evidence (findings drive PR1; docs/findings-latency.md).
// Metric boundary: dest-side cost only, through the full production
// chain (Handler → W8a wave gate → findings seam → terminal). The
// local leg runs the real pinned library mux over the in-process
// scripted database (handler, store, JSON decode and encode, no
// network, no PG); the relay leg is the flag-OFF forward to an
// in-process stub core. PG, core, and network time are excluded, so no
// production wall-time claim rides these numbers.

func secretsIAMBenchGet(b *testing.B, handler http.Handler, path string) *httptest.ResponseRecorder {
	b.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
	return rec
}

// BenchmarkSecretsIAMLocalRead measures the flag-ON local lane per
// flipped route.
func BenchmarkSecretsIAMLocalRead(b *testing.B) {
	for _, p := range secretsIAMFlippedPaths {
		b.Run(p[len("/api/v0/secrets-iam/"):], func(b *testing.B) {
			_, handler, core, _ := secretsIAMServer(b, secretsIAMSeededMux(b, secretsIAMSeed()), true)
			target := p + "?scope_id=S&limit=10"
			if rec := secretsIAMBenchGet(b, handler, target); rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				secretsIAMBenchGet(b, handler, target)
			}
		})
	}
}

// BenchmarkSecretsIAMRelayRead measures the flag-OFF forward for the
// same routes through the same chain: the baseline the lane replaces.
func BenchmarkSecretsIAMRelayRead(b *testing.B) {
	for _, p := range secretsIAMFlippedPaths {
		b.Run(p[len("/api/v0/secrets-iam/"):], func(b *testing.B) {
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(b, core.handler())
			b.Cleanup(upstream.Close)
			handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			target := p + "?scope_id=S&limit=10"
			if rec := secretsIAMBenchGet(b, handler, target); rec.Code != http.StatusOK || core.hits != 1 {
				b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				secretsIAMBenchGet(b, handler, target)
			}
		})
	}
}

// BenchmarkSecretsIAMSummaryLocalRead measures the flag-ON summary
// (#271): five GROUP BY statements on the scripted database and five
// grant statements through the real graphread QueryRunner (scanner,
// slot, span) on fake sessions. Graph server time is excluded like PG
// time.
func BenchmarkSecretsIAMSummaryLocalRead(b *testing.B) {
	library := secretsIAMSummaryMux(b, secretsIAMSummarySeed(), &secretsIAMGraphFake{})
	_, handler, core, _ := secretsIAMServer(b, library, true)
	if rec := secretsIAMBenchGet(b, handler, secretsIAMPostureSummaryTarget); rec.Code != http.StatusOK || core.hits != 0 {
		b.Fatalf("warmup local = %d with %d core hits, want the local 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		secretsIAMBenchGet(b, handler, secretsIAMPostureSummaryTarget)
	}
}

// BenchmarkSecretsIAMSummaryRelayRead measures the flag-OFF summary
// forward through the same chain.
func BenchmarkSecretsIAMSummaryRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(b, core.handler())
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := secretsIAMBenchGet(b, handler, secretsIAMPostureSummaryTarget); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want the forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		secretsIAMBenchGet(b, handler, secretsIAMPostureSummaryTarget)
	}
}
