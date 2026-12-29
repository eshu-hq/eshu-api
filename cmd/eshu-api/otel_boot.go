// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"

	"github.com/eshu-hq/eshu-api/internal/otelsdk"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"
)

// otelProvidersCloser is the drain closer name of the OTEL providers,
// in the closed vocabulary of the "pool close timed out" log line.
const otelProvidersCloser = "otel_providers"

// otelShutdownTimeout is the telemetry closer's own bound inside the
// shared poolCloseTimeout. closePools runs its closers in order under
// one bound, so a collector that never answers would otherwise starve
// every pool after it; this leaves the pools at least the remainder.
const otelShutdownTimeout = 2 * time.Second

// telemetry is the flag-ON OTEL state the boot holds (issue #513): the
// providers and the local telemetry Instruments built on their meter.
type telemetry struct {
	providers   *otelsdk.Providers
	instruments *localtelemetry.Instruments
	log         *slog.Logger
}

// telemetryBuilder is buildTelemetry; the unwind test wraps it to see
// the telemetry a refused boot built.
var telemetryBuilder = buildTelemetry

// buildTelemetry builds the providers from the standard OTEL_* trace
// environment and the library Instruments on their meter. It never
// dials and sets no otel global (installGlobals does, after the whole
// wiring succeeded).
func buildTelemetry(getenv func(string) string, log *slog.Logger) (*telemetry, error) {
	p, err := otelsdk.New(context.Background(), otelsdk.Config{Getenv: getenv, Logger: log})
	if err != nil {
		return nil, err
	}
	return telemetryFrom(p, log)
}

// telemetryFrom builds the library Instruments on p's meter provider.
// On failure it shuts p down, so nothing leaks.
func telemetryFrom(p *otelsdk.Providers, log *slog.Logger) (*telemetry, error) {
	meter := p.MeterProvider().Meter(localtelemetry.DefaultSignalName)
	instruments, err := localtelemetry.NewInstruments(meter)
	if err != nil {
		_ = p.Shutdown(context.Background())
		return nil, err
	}
	if err := localtelemetry.RecordGOMEMLIMIT(meter); err != nil {
		_ = p.Shutdown(context.Background())
		return nil, err
	}
	return &telemetry{
		providers:   p,
		instruments: instruments,
		log:         log,
	}, nil
}

// traceExport reports whether spans leave the process.
func (t *telemetry) traceExport() bool { return t.providers.TracerProvider() != nil }

// writeMetrics is the GET /metrics appender.
func (t *telemetry) writeMetrics(w io.Writer) { t.providers.WriteMetrics(w) }

// installGlobals points the otel global tracer and meter at the built
// providers, when they exist, because the library's store spans use the
// global tracer and the OIDC session refresh worker registers its
// counters on the global meter; without the meter install those series
// would never reach the /metrics registry WriteMetrics serves. It also
// installs the standard W3C TraceContext + Baggage global propagator
// (issue #943), so inbound traceparent headers stitch into the
// otelhttp server spans and outbound calls propagate the same fields
// even when no tracer provider is configured. SDK errors (a dead
// collector, a dropped batch) log at WARN.
func (t *telemetry) installGlobals() {
	otelsdk.InstallTextMapPropagator()
	if tp := t.providers.TracerProvider(); tp != nil {
		otel.SetTracerProvider(tp)
	}
	if mp := t.providers.MeterProvider(); mp != nil {
		otel.SetMeterProvider(mp)
	}
	log := t.log
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		log.Warn("eshu-api otel sdk error", "error", err.Error())
	}))
}

// shutdown flushes queued spans and stops the providers within
// otelShutdownTimeout of ctx. An incomplete shutdown logs one WARN with
// a closed reason (deadline, other) and never the SDK error text, which
// can carry the collector address.
func (t *telemetry) shutdown(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, otelShutdownTimeout)
	defer cancel()
	if err := t.providers.Shutdown(ctx); err != nil {
		reason := "other"
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "deadline"
		}
		t.log.Warn("eshu-api otel providers shutdown incomplete", "closer", otelProvidersCloser, "reason", reason)
	}
}

// closers is what the drain and the boot unwind close, in order: the
// OTEL providers first (flush before the process exits), then every
// pool in reverse open order. Flag off it is exactly b.pools.
func (b *boot) closers() []poolCloser {
	if b.libraryAuth == nil || b.libraryAuth.telemetry == nil {
		return b.pools
	}
	if b.pgPools != nil && b.pgPools.tel == b.libraryAuth.telemetry {
		return b.pools
	}
	tel := b.libraryAuth.telemetry
	return append([]poolCloser{{name: otelProvidersCloser, close: tel.shutdown}}, b.pools...)
}
