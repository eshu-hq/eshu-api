// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	sdkotel "github.com/eshu-hq/eshu-sdk/otel"
	"go.opentelemetry.io/otel"
)

// InstallTextMapPropagator installs Eshu's standard composite W3C
// TraceContext + Baggage propagator (eshu-sdk/otel.NewPropagator) as
// the otel global text-map propagator, so inbound traceparent,
// tracestate, and baggage headers stitch into local spans and
// outbound propagation uses the same fields (issue #943). The boot
// calls it from installGlobals alongside the tracer and meter
// provider installs; it only sets the propagator, never a provider.
func InstallTextMapPropagator() {
	otel.SetTextMapPropagator(sdkotel.NewPropagator())
}
