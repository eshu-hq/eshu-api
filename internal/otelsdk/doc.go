// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package otelsdk builds the OpenTelemetry providers eshu-api runs at
// boot (issue eshu-hq/eshu-api#513), so the
// coreserve library's Instruments are non-nil and its store spans and
// eshu_dp_* series reach the operator.
//
// New builds one SDK MeterProvider over a private Prometheus registry,
// mirroring core's provider (resource service.name and
// service.namespace as constant labels, and a view that drops the
// point-level copies of those keys so a scrape never fails on a label
// collision). WriteMetrics renders that registry in Prometheus text
// format for the api package's GET /metrics tail; the hand-rolled
// series ahead of it are untouched.
//
// A TracerProvider is built only when OTEL_EXPORTER_OTLP_TRACES_ENDPOINT
// or OTEL_EXPORTER_OTLP_ENDPOINT is set, or a test injects an exporter.
// The OTLP gRPC exporter reads the rest of the standard OTEL_EXPORTER_*
// environment itself. It speaks gRPC only and never reads the protocol
// variables, so New refuses a non-grpc OTEL_EXPORTER_OTLP[_TRACES]_PROTOCOL
// instead of exporting over a protocol the operator did not ask for.
// The provider records no SDK panic exception event on any span, so a
// library span ending under a panic carries no SDK-recorded panic value.
//
// RegisterDBStats publishes database/sql pool statistics for one named
// pool. RegisterConnectFailures exports a zero-baseline
// connect-failure counter for one named pool and a closed reason set,
// and returns the function that counts one failure. Shutdown flushes queued spans and stops both providers within
// the caller's context; the drain calls it before the pools close.
//
// The package installs no otel global provider on its own: the boot
// does that once the whole flag-ON wiring has succeeded.
// InstallTextMapPropagator is the one global install this package
// owns — the standard W3C TraceContext + Baggage propagator
// (eshu-sdk/otel.NewPropagator) — and the boot calls it from
// installGlobals alongside the provider installs.
package otelsdk
