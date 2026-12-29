// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"

	sdkotel "github.com/eshu-hq/eshu-sdk/otel"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// otelHTTPExcludedPaths are the public probe and scrape paths that
// never take a server span: health, its /healthz alias, readiness,
// and the metrics exposition. The set is closed and exact on
// purpose — a probe gains instrumentation only by leaving this map
// in a reviewed change.
var otelHTTPExcludedPaths = map[string]bool{
	"/health":  true,
	"/healthz": true,
	"/readyz":  true,
	"/metrics": true,
}

// otelHTTPMiddleware wraps the production handler chain in the
// eshu-sdk/otel HTTP server instrumentation (issue #943): inbound W3C
// traceparent, tracestate, and baggage headers extract as the remote
// parent of a server span named for the matched route, so downstream
// store spans and the trace-correlated "api request" log line stitch
// into the caller's trace. The span uses the otel global tracer
// provider the binary installs at boot (no-op when no OTLP endpoint
// is configured, so flag-off traces stay silent), and probe/scrape
// traffic is filtered out before any span or metric is recorded, so
// the flag-off /metrics bytes never gain HTTP server series.
func otelHTTPMiddleware(next http.Handler) http.Handler {
	return sdkotel.WrapHTTPHandler(next, "eshu-api.http",
		otelhttp.WithFilter(func(r *http.Request) bool {
			return !otelHTTPExcludedPaths[r.URL.Path]
		}),
	)
}
