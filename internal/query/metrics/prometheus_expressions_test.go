// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package metrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestPrometheusRangeQueryEmitsLiveMetricExpressionsAndGuardsZeroRateNaN
// exercises the production RangeQuery HTTP path against a stub Prometheus
// server, verifying the wire PromQL for updated metric series names,
// zero-rate histogram guards (so idle periods return empty vectors instead of
// NaN blocking PromQL `or` fallback), and response decoding.
func TestPrometheusRangeQueryEmitsLiveMetricExpressionsAndGuardsZeroRateNaN(t *testing.T) {
	t.Parallel()

	var capturedQueries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedQueries = append(capturedQueries, r.URL.Query().Get("query"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[1700000000,"42.5"]]}]}}`))
	}))
	defer server.Close()

	source, err := NewPrometheusTimeSeriesSource(PrometheusTimeSeriesConfig{
		BaseURL: server.URL,
		Client:  server.Client(),
		Now:     func() time.Time { return time.Unix(1700003600, 0).UTC() },
	})
	if err != nil {
		t.Fatalf("NewPrometheusTimeSeriesSource: %v", err)
	}

	cases := []struct {
		metric   string
		contains []string
	}{
		{
			metric: "graph_nodes",
			contains: []string{
				"eshu_dp_graph_id_anchor_id_bearing_nodes",
				" or ",
				"eshu_dp_canonical_nodes_written_total",
			},
		},
		{
			metric: "graph_edges",
			contains: []string{
				"eshu_dp_edges_by_source_tool",
				" or ",
				"eshu_dp_canonical_edges_written_total",
			},
		},
		{
			metric: "query_p50",
			contains: []string{
				"histogram_quantile(0.50,",
				"eshu_api_request_duration_seconds_bucket",
				" and (sum(rate(eshu_api_request_duration_seconds_count[5m])) > 0)",
				" or ",
				"eshu_http_request_duration_seconds_bucket",
				" and (sum(rate(eshu_http_request_duration_seconds_count[5m])) > 0)",
			},
		},
		{
			metric: "query_p95",
			contains: []string{
				"histogram_quantile(0.95,",
				"eshu_api_request_duration_seconds_bucket",
				" and (sum(rate(eshu_api_request_duration_seconds_count[5m])) > 0)",
				" or ",
				"eshu_http_request_duration_seconds_bucket",
				" and (sum(rate(eshu_http_request_duration_seconds_count[5m])) > 0)",
			},
		},
		{
			metric: "query_p99",
			contains: []string{
				"histogram_quantile(0.99,",
				"eshu_api_request_duration_seconds_bucket",
				" and (sum(rate(eshu_api_request_duration_seconds_count[5m])) > 0)",
				" or ",
				"eshu_http_request_duration_seconds_bucket",
				" and (sum(rate(eshu_http_request_duration_seconds_count[5m])) > 0)",
			},
		},
	}

	for _, tc := range cases {
		before := len(capturedQueries)
		points, err := source.RangeQuery(context.Background(), RangeQuery{
			Metric: tc.metric,
			Window: "1h",
			Step:   "5m",
		})
		if err != nil {
			t.Fatalf("RangeQuery(%q) error = %v", tc.metric, err)
		}
		if len(points) != 1 || points[0].V != 42.5 {
			t.Fatalf("RangeQuery(%q) points = %+v, want single point 42.5", tc.metric, points)
		}
		if len(capturedQueries) != before+1 {
			t.Fatalf("RangeQuery(%q) sent %d queries, want 1", tc.metric, len(capturedQueries)-before)
		}
		wireQuery := capturedQueries[before]
		for _, want := range tc.contains {
			if !strings.Contains(wireQuery, want) {
				t.Errorf("RangeQuery(%q) wire query missing %q:\n%s", tc.metric, want, wireQuery)
			}
		}
	}
}
