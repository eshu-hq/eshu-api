// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Providers holds the initialized OTEL SDK providers, their Prometheus scrape
// handler, and their combined Shutdown hook.
type Providers struct {
	TracerProvider    *sdktrace.TracerProvider
	MeterProvider     *sdkmetric.MeterProvider
	PrometheusHandler http.Handler
	Shutdown          func(context.Context) error
}

// ProviderOption configures NewProviders.
type ProviderOption func(*providerConfig)

type providerConfig struct {
	getenv       func(string) string
	logger       *slog.Logger
	spanExporter sdktrace.SpanExporter
}

// WithGetenv overrides environment lookups in NewProviders.
func WithGetenv(getenv func(string) string) ProviderOption {
	return func(c *providerConfig) { c.getenv = getenv }
}

// WithLogger sets the logger passed to internal/otelsdk.
func WithLogger(logger *slog.Logger) ProviderOption {
	return func(c *providerConfig) { c.logger = logger }
}

// WithSpanExporter injects a trace SpanExporter (typically for tests).
func WithSpanExporter(exporter sdktrace.SpanExporter) ProviderOption {
	return func(c *providerConfig) { c.spanExporter = exporter }
}

// NewProviders validates b and constructs OTel providers backed by
// internal/otelsdk without mutating package-global otel providers.
func NewProviders(ctx context.Context, b Bootstrap, opts ...ProviderOption) (*Providers, error) {
	if err := b.Validate(); err != nil {
		return nil, fmt.Errorf("telemetry: invalid bootstrap: %w", err)
	}
	cfg := providerConfig{getenv: os.Getenv}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return NewProvidersFromOTelSDK(ctx, otelsdk.Config{
		Getenv:       cfg.getenv,
		Logger:       cfg.logger,
		SpanExporter: cfg.spanExporter,
	})
}

// NewProvidersFromOTelSDK builds Providers directly from internal/otelsdk.
func NewProvidersFromOTelSDK(ctx context.Context, cfg otelsdk.Config) (*Providers, error) {
	sdkProviders, err := otelsdk.New(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("telemetry: build otelsdk providers: %w", err)
	}
	return &Providers{
		TracerProvider: sdkProviders.TracerProvider(),
		MeterProvider:  sdkProviders.MeterProvider(),
		PrometheusHandler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			sdkProviders.WriteMetrics(w)
		}),
		Shutdown: sdkProviders.Shutdown,
	}, nil
}
