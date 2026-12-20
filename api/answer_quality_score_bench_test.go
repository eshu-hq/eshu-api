// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Answer quality score #337 paired latency evidence (epic #69). Metric
// boundary: both legs run the real pinned coreserve.MountAnswerQualityScore
// mux over the full production Handler chain (deprecation -> v1 rewrite ->
// telemetry -> authG6Seam -> leafbWaveGate -> leafbWaveTerminal ->
// waveComputeSwitch). Local serves in-process (flag ON, 30s budget, panic
// containment, zero HTTP hops); Relay forwards over loopback to the identical
// library mux (flag OFF, one HTTP hop). Network transit outside loopback is
// excluded.

// BenchmarkAnswerQualityScoreLocalRead measures flag-ON local compute for
// POST /api/v0/answer-quality/score through the full production chain over
// the real pinned coreserve.MountAnswerQualityScore mux.
func BenchmarkAnswerQualityScoreLocalRead(b *testing.B) {
	library := answerQualityScoreMux(b)
	screamingCore := newLingerServer(b, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b.Fatal("local read unexpectedly contacted core origin")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	b.Cleanup(screamingCore.Close)

	srv := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, library).
		WithWaveComputeReady(WaveLaneAnswerQualityScore, true)
	handler := srv.Handler(DefaultV0Sunset)

	payload := []byte(mustMarshalAnswerQuality(b, answerQualitySampleEvidenceMap()))
	warmup := httptest.NewRecorder()
	handler.ServeHTTP(warmup, answerQualityBenchReq(payload))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, answerQualityBenchReq(payload))
		if rec.Code != http.StatusOK {
			b.Fatalf("local status = %d, want 200", rec.Code)
		}
	}
	b.StopTimer()
}

func answerQualityBenchReq(payload []byte) *http.Request {
	req := httptest.NewRequest(http.MethodPost, answerQualityScoreTestPath, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	return req
}
