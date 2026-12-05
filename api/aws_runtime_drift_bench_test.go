// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"testing"
)

// AWS runtime-drift latency evidence (eshu-hq/eshu-api#369;
// docs/findings-latency.md "AWS runtime drift"). Metric boundary:
// dest-side cost only, through the full production chain
// (Server.Handler -> w8aReadGate -> findingsTerminal ->
// serveAWSRuntimeDriftFindingsRouted). The local leg runs the real
// pinned library mux over the in-process scripted database (four drift
// findings, two SQL statements, JSON decode/encode, outcome grouping;
// no PG, no Neo4j, no network); the relay leg is the flag-OFF W8a
// forward to an in-process stub core over loopback HTTP.

// BenchmarkAWSRuntimeDriftLocalRead measures the flag-ON local lane for
// POST /api/v0/aws/runtime-drift/findings.
func BenchmarkAWSRuntimeDriftLocalRead(b *testing.B) {
	_, handler, core, _ := awsRuntimeDriftServer(b, awsRuntimeDriftSeededMux(b, awsRuntimeDriftSeed()), true, false)
	if rec := serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil); rec.Code != http.StatusOK || core.hits != 0 {
		b.Fatalf("warmup local = %d with %d core hits, want local 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	}
}

// BenchmarkAWSRuntimeDriftRelayRead measures the flag-OFF W8a forward
// for POST /api/v0/aws/runtime-drift/findings through the same chain.
func BenchmarkAWSRuntimeDriftRelayRead(b *testing.B) {
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(b, core.handler())
	b.Cleanup(upstream.Close)
	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	if rec := serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil); rec.Code != http.StatusOK || core.hits != 1 {
		b.Fatalf("warmup relay = %d with %d core hits, want forwarded 200", rec.Code, core.hits)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	}
}
