// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package metrics

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestTimeSeriesUnconfiguredNamesReasonAndOmissions pins #13600: an
// unconfigured metrics source still answers 200 with empty points, and
// now names the cause machine-readably so an operator can tell
// "not wired" from "no data" without reading prose.
func TestTimeSeriesUnconfiguredNamesReasonAndOmissions(t *testing.T) {
	t.Parallel()
	handler := &Handler{} // Source nil
	w := requestTimeSeries(t, handler, "/api/v0/metrics/timeseries?metric=graph_nodes", true)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	var env querycontract.ResponseEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	data := env.Data.(map[string]any)
	if pts := data["points"].([]any); len(pts) != 0 {
		t.Fatalf("points = %d, want 0 when no source configured", len(pts))
	}
	if got := data["reason"]; got != "metrics_source_unconfigured" {
		t.Fatalf("reason = %#v, want metrics_source_unconfigured", got)
	}
	omissions, ok := data["omissions"].([]any)
	if !ok || len(omissions) != 1 {
		t.Fatalf("omissions = %#v, want one entry", data["omissions"])
	}
	first, _ := omissions[0].(map[string]any)
	if first["code"] != "metrics_source_unconfigured" {
		t.Fatalf("omissions[0].code = %#v, want metrics_source_unconfigured", first["code"])
	}
	detail, _ := first["detail"].(string)
	if !strings.Contains(detail, "ESHU_METRICS_PROMETHEUS_BASE_URL") {
		t.Fatalf("omissions[0].detail = %q, want it to name the direct env var", detail)
	}
}

// TestTimeSeriesConfiguredOmitsUnconfiguredReason pins that a served
// series carries neither the unconfigured reason nor its omission.
func TestTimeSeriesConfiguredOmitsUnconfiguredReason(t *testing.T) {
	t.Parallel()
	handler := &Handler{Source: fakeMetricsSource{points: []Point{{T: "2026-06-01T00:00:00Z", V: 3}}}}
	w := requestTimeSeries(t, handler, "/api/v0/metrics/timeseries?metric=graph_nodes", true)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	var env querycontract.ResponseEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	data := env.Data.(map[string]any)
	if _, present := data["reason"]; present {
		t.Fatalf("reason = %#v, want absent on a served series", data["reason"])
	}
	if _, present := data["omissions"]; present {
		t.Fatalf("omissions = %#v, want absent on a served series", data["omissions"])
	}
}

// TestTimeSeriesEmptySeriesNamesReasonAndOmissions pins #13600: when a
// configured metrics source returns zero samples, the response still answers
// 200 with building freshness and surfaces machine-readable reason/omissions
// distinct from metrics_source_unconfigured.
func TestTimeSeriesEmptySeriesNamesReasonAndOmissions(t *testing.T) {
	t.Parallel()
	handler := &Handler{Source: fakeMetricsSource{points: []Point{}}}
	w := requestTimeSeries(t, handler, "/api/v0/metrics/timeseries?metric=query_p95&window=1h", true)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	var env querycontract.ResponseEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	data := env.Data.(map[string]any)
	if got := data["reason"]; got != "metrics_series_empty" {
		t.Fatalf("reason = %#v, want metrics_series_empty", got)
	}
	omissions, ok := data["omissions"].([]any)
	if !ok || len(omissions) != 1 {
		t.Fatalf("omissions = %#v, want one entry", data["omissions"])
	}
	first, _ := omissions[0].(map[string]any)
	if first["code"] != "metrics_series_empty" {
		t.Fatalf("omissions[0].code = %#v, want metrics_series_empty", first["code"])
	}
	detail, _ := first["detail"].(string)
	if !strings.Contains(detail, "query_p95") {
		t.Fatalf("omissions[0].detail = %q, want it to name the metric", detail)
	}
}
