// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package metrics

import "testing"

// TestPrometheusMetricExpressionsMatchLiveSeries pins #13600: graph and
// query-latency series are read from the series the data plane and API
// actually emit today, with the legacy names kept behind PromQL `or` so
// older deployments still resolve.
func TestPrometheusMetricExpressionsMatchLiveSeries(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"ingest_rate":  "sum(rate(eshu_dp_facts_committed_total[5m])) * 60",
		"queue_depth":  `sum(max by (queue, status) (eshu_dp_queue_depth{status=~"pending|in_flight|retrying"}))`,
		"dead_letters": "sum(eshu_runtime_queue_dead_letter)",
		"graph_nodes":  "sum(eshu_dp_graph_id_anchor_id_bearing_nodes) or sum(eshu_dp_canonical_nodes_written_total)",
		"graph_edges":  "sum(eshu_dp_edges_by_source_tool) or sum(eshu_dp_canonical_edges_written_total)",
		"query_p50":    "histogram_quantile(0.50, sum(rate(eshu_api_request_duration_seconds_bucket[5m])) by (le)) * 1000 or histogram_quantile(0.50, sum(rate(eshu_http_request_duration_seconds_bucket[5m])) by (le)) * 1000",
		"query_p95":    "histogram_quantile(0.95, sum(rate(eshu_api_request_duration_seconds_bucket[5m])) by (le)) * 1000 or histogram_quantile(0.95, sum(rate(eshu_http_request_duration_seconds_bucket[5m])) by (le)) * 1000",
		"query_p99":    "histogram_quantile(0.99, sum(rate(eshu_api_request_duration_seconds_bucket[5m])) by (le)) * 1000 or histogram_quantile(0.99, sum(rate(eshu_http_request_duration_seconds_bucket[5m])) by (le)) * 1000",
	}
	if len(prometheusMetricExpressions) != len(want) {
		t.Fatalf("expression count = %d, want %d", len(prometheusMetricExpressions), len(want))
	}
	for metric, expression := range want {
		if got := prometheusMetricExpressions[metric]; got != expression {
			t.Errorf("%s expression = %q, want %q", metric, got, expression)
		}
	}
}
