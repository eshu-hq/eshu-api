// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// metricsFlagOffGolden is the GET /metrics body a freshly built server
// serves before any traffic and with no appender (issue #513). It was
// captured at the base commit, before the OTEL tail existed, so every
// hand-rolled series stays byte-identical with the compute flag off.
const metricsFlagOffGolden = "testdata/metrics_flag_off.golden"

// scrapeMetrics serves one GET /metrics through the full handler chain.
func scrapeMetrics(t *testing.T, srv *Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler("").ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("GET /metrics Content-Type = %q, want the 0.0.4 text type", got)
	}
	return rec.Body.String()
}

// TestMetricsFlagOffGolden pins the zero-traffic /metrics bytes of a
// server with no appender. Regenerate only with UPDATE_METRICS_GOLDEN=1,
// and only for a deliberate change to a hand-rolled series.
func TestMetricsFlagOffGolden(t *testing.T) {
	got := scrapeMetrics(t, NewServer("https://core:8443", "key"))
	if os.Getenv("UPDATE_METRICS_GOLDEN") == "1" {
		if err := os.WriteFile(metricsFlagOffGolden, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(metricsFlagOffGolden)
	if err != nil {
		t.Fatalf("read golden (regenerate with UPDATE_METRICS_GOLDEN=1): %v", err)
	}
	if got != string(want) {
		t.Fatalf("GET /metrics drifted from %s:\n got %q\nwant %q", metricsFlagOffGolden, got, want)
	}
}
