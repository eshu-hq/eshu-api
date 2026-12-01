// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// TestSupplyAndCollectorReadersShareOwnedTelemetry pins F1: with auth
// compute off and no admin writer, the collector-failure lane builds
// lane-owned telemetry and installs it as the /metrics appender; the
// supply-chain lane, booting after it, must reuse that same set
// instead of building a second owned set whose appender would
// replace the collector lane's (api.WithMetricsAppender replaces),
// vanishing its eshu_api_db_pool_* series. It runs with the
// delta-union reader's published demand both unset (flag off) and set
// (pool open above): the delta lane owns no providers —
// delta_union_reader_boot.go opens its pool with no telemetry — so the
// reachable owned-state combos differ only in the joint sum, never in
// the consult order, and both must keep both series.
func TestSupplyAndCollectorReadersShareOwnedTelemetry(t *testing.T) {
	t.Parallel()

	for name, delta := range map[string]int{
		"delta unset": 0,
		"delta open":  3,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			log, _ := bootLog()
			srv := api.NewServer("http://core.invalid", "key")
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			// The delta-union reader opened above publishes its demand
			// here; the collector and supply joint checks sum it.
			b.deltaUnionPerReplicaConns = delta

			collector := newCollectorFailureReaderRuntime(b, srv, readerEnv(nil), log)
			b.collectorFailureReader = collector
			collector.probe = (&readerProbeCalls{}).wrap(fixedProbe(compatibleReport, nil))
			store, missing, err := collector.source()
			if err != nil || len(missing) != 0 || store == nil {
				t.Fatalf("collector source = (%v, %v, %v), want a store", store, missing, err)
			}

			supply := newSupplyChainReaderRuntime(b, srv, supplyReaderEnv(nil), log)
			b.supplyChainReader = supply
			supply.probe = (&supplyProbeCalls{report: supplyread.Report{Verdict: supplyread.VerdictCompatible}}).probe
			reader, missing, err := supply.source()
			if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
				t.Fatalf("supply source = (%v, %v, %v), want a reader", reader, missing, err)
			}

			// One owned telemetry set only: exactly one otel providers closer.
			if n := strings.Count(strings.Join(closerNames(b), ","), otelProvidersCloser); n != 1 {
				t.Fatalf("otel closers = %d in %v, want exactly one owned set", n, closerNames(b))
			}
			rec := httptest.NewRecorder()
			srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			for series, want := range map[string]int{
				`eshu_api_db_pool_max_open_connections{|pool="collector_failure_read"`: 2,
				`eshu_api_db_pool_max_open_connections{|pool="supply_chain_read"`:      2,
			} {
				name, label, _ := strings.Cut(series, "|")
				if got := ackMetric(rec.Body.String(), name, label); got != want {
					t.Errorf("GET /metrics %s%s = %d, want %d (both pools must publish)", name, label, got, want)
				}
			}
		})
	}
}
