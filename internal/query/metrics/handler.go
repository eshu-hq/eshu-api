// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package metrics

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/tracing"
)

const (
	timeSeriesDefaultWindow = "24h"
	timeSeriesDefaultStep   = "30m"
	timeSeriesDefaultLimit  = 500
	timeSeriesMaxLimit      = 500
)

var errInvalidMetricsRange = errors.New("invalid metrics time-series range")

// metricsSourceUnconfiguredReason is the machine-readable reason an
// unconfigured metrics source reports beside its empty points.
const (
	metricsSourceUnconfiguredReason = "metrics_source_unconfigured"
	metricsSeriesEmptyReason        = "metrics_series_empty"
)

// metricsQueryFailedMessage is the fixed body for a failed time-series read.
// The source error is recorded on the request span, never written to the
// client (#7674).
const metricsQueryFailedMessage = "metrics query failed"

// Point is one timestamped sample in a metric series.
type Point struct {
	T string  `json:"t"`
	V float64 `json:"v"`
}

// RangeQuery bounds a single time-series read.
type RangeQuery struct {
	Metric string
	Window string
	Step   string
}

// TimeSeriesSource reads historical metric series, typically backed by the
// Prometheus/Mimir collector. It is defined here because the query layer is its
// only consumer; an implementation is wired in at the API command. When no source
// is configured the endpoint returns empty points rather than failing.
type TimeSeriesSource interface {
	RangeQuery(ctx context.Context, query RangeQuery) ([]Point, error)
}

// metricUnits maps each supported logical metric to its display unit. The key set
// is also the allow-list of metrics this endpoint serves.
var metricUnits = map[string]string{
	"ingest_rate":  "facts/min",
	"queue_depth":  "items",
	"dead_letters": "items",
	"graph_nodes":  "count",
	"graph_edges":  "count",
	"query_p50":    "ms",
	"query_p95":    "ms",
	"query_p99":    "ms",
}

// Handler serves historical time-series for dashboard and operations
// charts. Source may be nil when no Prometheus/Mimir collector is configured, in
// which case the endpoint returns empty points with unavailable freshness.
type Handler struct {
	Source  TimeSeriesSource
	Profile querycontract.QueryProfile
}

func (h *Handler) profile() querycontract.QueryProfile {
	if h == nil {
		return querycontract.ProfileProduction
	}
	return querycontract.NormalizeQueryProfile(string(h.Profile))
}

// Mount registers the metrics time-series route.
func (h *Handler) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v0/metrics/timeseries", h.getTimeSeries)
}

// getTimeSeries returns an ordered point series for one metric over a window.
// GET /api/v0/metrics/timeseries?metric=&window=&step=
func (h *Handler) getTimeSeries(w http.ResponseWriter, r *http.Request) {
	metric := querycontract.QueryParam(r, "metric")
	if metric == "" {
		querycontract.WriteError(w, http.StatusBadRequest, "metric is required")
		return
	}
	unit, ok := metricUnits[metric]
	if !ok {
		querycontract.WriteError(w, http.StatusBadRequest, fmt.Sprintf("unsupported metric %q", metric))
		return
	}

	limit, offset, errMsg := parseTimeSeriesPageParams(r)
	if errMsg != "" {
		querycontract.WriteError(w, http.StatusBadRequest, errMsg)
		return
	}

	query := RangeQuery{
		Metric: metric,
		Window: queryParamOrDefault(r, "window", timeSeriesDefaultWindow),
		Step:   queryParamOrDefault(r, "step", timeSeriesDefaultStep),
	}

	if h == nil || h.Source == nil {
		// No metrics collector configured: empty points, not an error.
		// The reason and omission name the cause machine-readably so
		// "not wired" is distinguishable from "no data yet" (#13600).
		h.writeSeries(w, r, query, unit, []Point{}, limit, offset, querycontract.FreshnessUnavailable,
			"no metrics time-series source configured; configure the Prometheus/Mimir collector to enable trends",
			map[string]any{
				"reason": metricsSourceUnconfiguredReason,
				"omissions": []map[string]any{{
					"code":   metricsSourceUnconfiguredReason,
					"detail": "configure ESHU_METRICS_PROMETHEUS_BASE_URL or a prometheus_mimir collector instance in ESHU_COLLECTOR_INSTANCES_JSON",
				}},
			})
		return
	}

	points, err := h.Source.RangeQuery(r.Context(), query)
	if err != nil {
		if querycontract.WriteGraphReadError(w, r, err, Capability) {
			return
		}
		if errors.Is(err, errInvalidMetricsRange) {
			querycontract.WriteError(w, http.StatusBadRequest, fmt.Sprintf("invalid metrics range: %v", err))
			return
		}
		tracing.WriteServerFailure(w, r, err, http.StatusInternalServerError, metricsQueryFailedMessage)
		return
	}
	if points == nil {
		points = []Point{}
	}
	freshness := querycontract.FreshnessFresh
	reason := "resolved from the metrics time-series source"
	var extra map[string]any
	if len(points) == 0 {
		// History not yet available for this metric — building, not an error.
		// Surface machine-readable reason and omissions so callers can
		// distinguish an empty query_range from an unconfigured source (#13600).
		freshness = querycontract.FreshnessBuilding
		reason = "metric has no history yet"
		extra = map[string]any{
			"reason": metricsSeriesEmptyReason,
			"omissions": []map[string]any{{
				"code":   metricsSeriesEmptyReason,
				"detail": fmt.Sprintf("metrics source returned no samples for %q in window %q; verify Prometheus scrape targets and metric emission", query.Metric, query.Window),
			}},
		}
	}
	h.writeSeries(w, r, query, unit, points, limit, offset, freshness, reason, extra)
}

func (h *Handler) writeSeries(
	w http.ResponseWriter,
	r *http.Request,
	query RangeQuery,
	unit string,
	points []Point,
	limit int,
	offset int,
	freshness querycontract.FreshnessState,
	reason string,
	extra map[string]any,
) {
	level := querycontract.TruthLevelDerived
	if freshness == querycontract.FreshnessUnavailable {
		level = querycontract.TruthLevelFallback
	}
	truth := querycontract.BuildTruthEnvelope(h.profile(), Capability, querycontract.TruthBasisSemanticFacts, reason)
	truth.Level = level
	truth.Freshness = querycontract.TruthFreshness{State: freshness}
	// Attach a freshness cause only on the proven branch. This handler holds the
	// evidence for exactly two non-fresh states: an unavailable series means the
	// Prometheus/Mimir collector is not reporting (missing collector completion),
	// and a building series means the metric has no indexed history yet (content
	// coverage unavailable). No other cause is provable here, so none is guessed.
	switch freshness {
	case querycontract.FreshnessUnavailable:
		querycontract.WithFreshnessCause(truth, querycontract.FreshnessCauseMissingCollectorCompletion)
	case querycontract.FreshnessBuilding:
		querycontract.WithFreshnessCause(truth, querycontract.FreshnessCauseContentCoverageUnavailable)
	}
	total := len(points)
	start := min(offset, total)
	end := min(start+limit, total)
	page := points[start:end]
	if page == nil {
		page = []Point{}
	}
	truncated := end < total
	var nextOffset *int
	if truncated && len(page) > 0 {
		next := offset + len(page)
		nextOffset = &next
	}
	body := map[string]any{
		"metric":      query.Metric,
		"unit":        unit,
		"window":      query.Window,
		"step":        query.Step,
		"points":      page,
		"count":       len(page),
		"limit":       limit,
		"offset":      offset,
		"truncated":   truncated,
		"next_offset": nextOffset,
		"pagination":  pagination.OffsetExact(len(page), limit, offset, total, truncated, ""),
	}
	for key, value := range extra {
		body[key] = value
	}
	querycontract.WriteSuccess(w, r, http.StatusOK, body, truth)
}

func parseTimeSeriesPageParams(r *http.Request) (int, int, string) {
	limit := timeSeriesDefaultLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 || v > timeSeriesMaxLimit {
			return 0, 0, fmt.Sprintf("limit must be an integer between 1 and %d", timeSeriesMaxLimit)
		}
		limit = v
	}
	offset := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			return 0, 0, "offset must be a non-negative integer"
		}
		offset = v
	}
	return limit, offset, ""
}

func queryParamOrDefault(r *http.Request, name, fallback string) string {
	if v := querycontract.QueryParam(r, name); v != "" {
		return v
	}
	return fallback
}
