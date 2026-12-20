// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Supply-chain L-SECALERT latency evidence (#307, #308, #309).
// Metric boundary: dest-side cost only, through the full production
// chain (Handler → D6 wave gate → family authorizer → terminal)
// over a fixed-body fake library; store latency, core time, and
// network time are excluded and no production wall-time claim rides
// these numbers (the advisory bench states the same boundary).

// BenchmarkSupplyChainSecurityAlertsLocalRead measures the flag-ON
// local lane per reconciliation route.
func BenchmarkSupplyChainSecurityAlertsLocalRead(b *testing.B) {
	handler := advisoryBenchServer(b)
	if rec := serveScanner(handler, "/api/v0/supply-chain/security-alerts/reconciliations/count", ""); rec.Code != http.StatusOK {
		b.Fatalf("warmup count = %d, want the local 200", rec.Code)
	}
	for _, leg := range []struct{ name, target string }{
		{"list", "/api/v0/supply-chain/security-alerts/reconciliations?limit=10&cve_id=CVE-2026-0001"},
		{"count", "/api/v0/supply-chain/security-alerts/reconciliations/count"},
		{"inventory", "/api/v0/supply-chain/security-alerts/reconciliations/inventory?group_by=provider"},
	} {
		b.Run(leg.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, authedRequest(http.MethodGet, leg.target))
			}
		})
	}
}
