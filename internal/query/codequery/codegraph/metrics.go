// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"context"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Closed telemetry endpoint and outcome labels for hosted codegraph metrics.
const (
	MetricEndpointDetectChanges = "detect_changes"
	MetricEndpointRepoMap       = "repo_map"

	MetricOutcomeOK                 = "ok"
	MetricOutcomeInvalidArgument    = "invalid_argument"
	MetricOutcomeSelectorRejected   = "selector_rejected"
	MetricOutcomeAuthzDenied        = "authz_denied"
	MetricOutcomeUnsupportedProfile = "unsupported_profile"
	MetricOutcomeUnavailable        = "unavailable"
	MetricOutcomeError              = "error"
)

type instruments struct {
	duration        metric.Float64Histogram
	byteBudgetTrims metric.Int64Counter
	authzDenials    metric.Int64Counter
	symbolsObserved metric.Int64Histogram
}

var (
	metricsOnce sync.Once
	metricsInst instruments
)

func codegraphMetrics() instruments {
	metricsOnce.Do(func() {
		meter := otel.Meter("eshu/go/internal/query/codequery/codegraph")
		buckets := []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
		if h, err := meter.Float64Histogram(
			"eshu_dp_codegraph_request_duration_seconds",
			metric.WithDescription("Hosted codegraph (detect-changes, repo-map) handler duration"),
			metric.WithUnit("s"),
			metric.WithExplicitBucketBoundaries(buckets...),
		); err == nil {
			metricsInst.duration = h
		}
		if c, err := meter.Int64Counter(
			"eshu_dp_codegraph_byte_budget_trims_total",
			metric.WithDescription("Total repo-map responses trimmed to satisfy max_bytes budget"),
		); err == nil {
			metricsInst.byteBudgetTrims = c
		}
		if c, err := meter.Int64Counter(
			"eshu_dp_codegraph_authz_denials_total",
			metric.WithDescription("Total hosted codegraph requests denied by repository or tenant scope"),
		); err == nil {
			metricsInst.authzDenials = c
		}
		if h, err := meter.Int64Histogram(
			"eshu_dp_codegraph_symbols_observed",
			metric.WithDescription("Number of attributed symbols or hub symbols returned by hosted codegraph"),
		); err == nil {
			metricsInst.symbolsObserved = h
		}
	})
	return metricsInst
}

// RecordRequest emits bounded duration and optional symbol-count metrics.
func RecordRequest(ctx context.Context, endpoint, outcome string, seconds float64, symbolCount int) {
	m := codegraphMetrics()
	if m.duration != nil {
		m.duration.Record(ctx, seconds, metric.WithAttributes(
			attribute.String("endpoint", endpoint),
			attribute.String("outcome", outcome),
		))
	}
	if m.symbolsObserved != nil && symbolCount >= 0 {
		m.symbolsObserved.Record(ctx, int64(symbolCount), metric.WithAttributes(
			attribute.String("endpoint", endpoint),
		))
	}
}

// RecordByteBudgetTrim increments the repo-map byte-budget trim counter.
func RecordByteBudgetTrim(ctx context.Context) {
	if c := codegraphMetrics().byteBudgetTrims; c != nil {
		c.Add(ctx, 1, metric.WithAttributes(attribute.String("endpoint", MetricEndpointRepoMap)))
	}
}

// RecordAuthzDenial increments the hosted codegraph authz denial counter.
func RecordAuthzDenial(ctx context.Context, endpoint string) {
	if c := codegraphMetrics().authzDenials; c != nil {
		c.Add(ctx, 1, metric.WithAttributes(attribute.String("endpoint", endpoint)))
	}
}
