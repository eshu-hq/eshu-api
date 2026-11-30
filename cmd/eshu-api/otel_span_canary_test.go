// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"log/slog"
	"reflect"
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
// restores telemetryBuilder and the previous global tracer provider and
// text-map propagator.
func recordCanarySpans(t *testing.T) *spanCanary {
	t.Helper()
	prevTracer := otel.GetTracerProvider()
	prevPropagator := otel.GetTextMapPropagator()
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
		if !sameOtelGlobal(otel.GetTextMapPropagator(), prevPropagator) {
			otel.SetTextMapPropagator(prevPropagator)
		}
		_ = global.Shutdown(context.Background())
	})
	return &spanCanary{exp: exp}
}

// sameOtelGlobal reports whether a and b are the same otel global value.
// Setting the default delegating propagator to itself makes otel log an
// error, so an unchanged propagator is left in place. A value whose type
// cannot be compared (a composite propagator is a slice) counts as changed.
func sameOtelGlobal(a, b any) bool {
	return reflect.TypeOf(a) == reflect.TypeOf(b) && reflect.TypeOf(a).Comparable() && a == b
}

// ended flushes the boot's providers and returns every span recorded so
// far. The recording global exports synchronously and needs no flush.
func (c *spanCanary) ended(t *testing.T, tel *telemetry) tracetest.SpanStubs {
	t.Helper()
	if tp := tel.providers.TracerProvider(); tp != nil {
		if err := tp.ForceFlush(context.Background()); err != nil {
			t.Fatalf("flush spans: %v", err)
		}
	}
	return c.exp.GetSpans()
}
