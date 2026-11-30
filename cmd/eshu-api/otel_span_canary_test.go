// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// spanCanary is one canary's span sink: a fresh in-memory exporter that
// both the recording otel global and the boot's own providers feed.
type spanCanary struct{ exp *tracetest.InMemoryExporter }

// recordCanarySpans is the shared span sink of every real-library canary
// (issue #618). Call it before the boot. It installs a fresh recording
// tracer provider as the otel global, so the tracers the library takes
// from the global while its wiring is built (before installGlobals) bind
// to this test's sink and not to whichever provider the process set first:
// the otel global's default tracers delegate only once, to the first
// provider ever set. It also points telemetryBuilder at the same exporter,
// so a tracer taken after installGlobals lands here as well. Cleanup
// restores telemetryBuilder and the previous global tracer provider.
//
// Callers must not run in parallel: the helper mutates the otel global
// and the telemetryBuilder variable. Call it before any boot or wiring
// build in the test, so every captured tracer binds to this sink.
func recordCanarySpans(t *testing.T) *spanCanary {
	t.Helper()
	prevTracer := otel.GetTracerProvider()
	exp := tracetest.NewInMemoryExporter()
	global := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	otel.SetTracerProvider(global)
	orig := telemetryBuilder
	telemetryBuilder = func(getenv func(string) string, log *slog.Logger) (*telemetry, error) {
		p, err := otelsdk.New(context.Background(), otelsdk.Config{Getenv: getenv, Logger: log, SpanExporter: exp})
		if err != nil {
			return nil, err
		}
		return telemetryFrom(p, log)
	}
	t.Cleanup(func() {
		telemetryBuilder = orig
		otel.SetTracerProvider(prevTracer)
		_ = global.Shutdown(context.Background())
	})
	return &spanCanary{exp: exp}
}

// ended flushes the boot's providers and returns every span recorded so
// far. The recording global exports synchronously and needs no flush.
func (c *spanCanary) ended(t *testing.T, tel *telemetry) tracetest.SpanStubs {
	t.Helper()
	if c == nil || c.exp == nil {
		t.Fatalf("ended: no canary sink; call recordCanarySpans before the boot")
	}
	if tel == nil || tel.providers == nil {
		t.Fatalf("ended: no boot telemetry; build the telemetry before reading spans")
	}
	if tp := tel.providers.TracerProvider(); tp != nil {
		if err := tp.ForceFlush(context.Background()); err != nil {
			t.Fatalf("flush spans: %v", err)
		}
	}
	return c.exp.GetSpans()
}
