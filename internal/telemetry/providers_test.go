// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestNewProvidersValidationAndOptions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	if _, err := NewProviders(ctx, Bootstrap{}); err == nil {
		t.Fatal("expected error for invalid bootstrap")
	}

	b, err := NewBootstrap("eshu-api")
	if err != nil {
		t.Fatal(err)
	}
	// Unsupported OTLP protocol fails through internal/otelsdk.
	_, err = NewProviders(ctx, b, WithGetenv(func(k string) string {
		switch k {
		case "OTEL_EXPORTER_OTLP_ENDPOINT":
			return "http://127.0.0.1:4317"
		case "OTEL_EXPORTER_OTLP_PROTOCOL":
			return "http/protobuf"
		default:
			return ""
		}
	}))
	if err == nil || !strings.Contains(err.Error(), "otelsdk") {
		t.Fatalf("expected otelsdk protocol error, got %v", err)
	}

	exp := tracetest.NewInMemoryExporter()
	p, err := NewProviders(ctx, b,
		nil,
		WithGetenv(func(string) string { return "" }),
		WithLogger(slog.New(slog.DiscardHandler)),
		WithSpanExporter(exp),
	)
	if err != nil {
		t.Fatalf("NewProviders: %v", err)
	}
	if p.MeterProvider == nil || p.TracerProvider == nil || p.PrometheusHandler == nil || p.Shutdown == nil {
		t.Fatalf("providers incomplete: %+v", p)
	}
	_, span := p.TracerProvider.Tracer(DefaultSignalName).Start(ctx, SpanQueryReadCache)
	span.End()
	if err := p.TracerProvider.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush: %v", err)
	}
	if got := exp.GetSpans(); len(got) != 1 || got[0].Name != SpanQueryReadCache {
		t.Fatalf("recorded spans = %+v", got)
	}
	var _ sdktrace.SpanExporter = exp
	if err := p.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}
