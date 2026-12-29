// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	sdkotel "github.com/eshu-hq/eshu-sdk/otel"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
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

// otelHTTPPropagator extracts inbound W3C traceparent, tracestate,
// and baggage headers, matching the composite the boot installs as
// the otel global (internal/otelsdk.InstallTextMapPropagator).
var otelHTTPPropagator = sdkotel.NewPropagator()

// otelHTTPInstrumented reports whether the HTTP server middleware
// records a server span and HTTP server metrics for r. Only a GET or
// HEAD on the cleaned probe path is excluded: unclean spellings
// (//metrics, /./healthz, /a/../readyz) still resolve onto the probe,
// while any other method on a probe path is real traffic the mux
// answers 405. A request without a URL cannot name a probe, so it is
// instrumented rather than dereferenced.
func otelHTTPInstrumented(r *http.Request) bool {
	if r.URL == nil {
		return true
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return true
	}
	return !otelHTTPExcludedPaths[path.Clean(r.URL.Path)]
}

// otelHTTPDurationBuckets are the explicit histogram boundaries (in
// seconds) of the http.server.request.duration semantic convention,
// identical to the ones the previous otelhttp handler recorded with.
var otelHTTPDurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}

// newOtelHTTPDuration builds the HTTP server request-duration
// histogram on the otel global meter provider current at Handler
// construction time — the same capture timing the previous otelhttp
// handler used, so the boot (which installs its meter before calling
// Handler) and flag-off builds (which never do) behave exactly as
// before. The instrumentation scope keeps the otelhttp name and
// version so exported scope identity is unchanged. No series exist
// until the first instrumented request records, so probe-only
// traffic never mints the histogram on /metrics.
func newOtelHTTPDuration() metric.Float64Histogram {
	meter := otel.GetMeterProvider().Meter(otelhttp.ScopeName, metric.WithInstrumentationVersion(otelhttp.Version))
	hist, err := meter.Float64Histogram(
		"http.server.request.duration",
		metric.WithDescription("Duration of HTTP server requests."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(otelHTTPDurationBuckets...),
	)
	if err != nil {
		otel.Handle(err)
		return nil
	}
	return hist
}

// otelHTTPStandardMethod bounds a request method to the closed
// semantic-convention vocabulary: the nine standard methods keep
// their (upper-cased) name and everything else collapses to _OTHER,
// so a client-chosen method token can never reach a span attribute
// or a metric label.
func otelHTTPStandardMethod(method string) string {
	switch strings.ToUpper(method) {
	case http.MethodConnect, http.MethodDelete, http.MethodGet, http.MethodHead,
		http.MethodOptions, http.MethodPatch, http.MethodPost, http.MethodPut, http.MethodTrace:
		return strings.ToUpper(method)
	default:
		return "_OTHER"
	}
}

// otelHTTPSpanMethod bounds a request method for a span name: a
// standard method keeps its name and anything else collapses to the
// generic HTTP token.
func otelHTTPSpanMethod(method string) string {
	if std := otelHTTPStandardMethod(method); std != "_OTHER" {
		return std
	}
	return "HTTP"
}

// otelHTTPScheme bounds the URL scheme to the value implied by the
// connection's TLS state; no request bytes reach it.
func otelHTTPScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// otelHTTPRouteFromPattern returns the route portion of a ServeMux
// pattern: everything from its first slash. The pattern is a
// registered route template, so wildcard segments stay in their
// {name} form and no raw path value can reach it.
func otelHTTPRouteFromPattern(pattern string) string {
	if idx := strings.IndexByte(pattern, '/'); idx >= 0 {
		return pattern[idx:]
	}
	return ""
}

// otelHTTPRouteKey carries the per-request route capture from the
// outer server-span middleware to the route middleware wrapped
// around the mux.
type otelHTTPRouteKey struct{}

// otelHTTPRouteCapture holds the matched route for one request. The
// route middleware records it after the mux runs; the server-span
// middleware reads it after the handler returns, to label the
// duration metric.
type otelHTTPRouteCapture struct {
	mu    sync.Mutex
	route string
}

// record stores route when none is recorded yet, so the innermost
// matched route wins, and reports whether it stored it.
func (c *otelHTTPRouteCapture) record(route string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.route != "" {
		return false
	}
	c.route = route
	return true
}

// recorded returns the captured route, or "" when no route matched.
func (c *otelHTTPRouteCapture) recorded() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.route
}

// otelHTTPRouteMiddleware stamps the matched route onto the server
// span: after the mux runs it reads the pattern the mux set on the
// request, renames the span to "<method> <route>", sets the
// http.route attribute, and records the route for the duration
// metric. It wraps the route mux inside the /api/v1 alias rewrite on
// purpose (see Handler): the alias clones the request, so a capture
// outside it would read the pre-rewrite request, whose Pattern the
// mux never sets — /api/v1/* spans would lose their route name,
// http.route attribute, and http_route metric label (#943 F1). The
// stamp runs in a defer so a panicking handler still leaves a routed
// span name behind. Without an enclosing server span (probes, direct
// unit calls) it is a pass-through.
func otelHTTPRouteMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capture, _ := r.Context().Value(otelHTTPRouteKey{}).(*otelHTTPRouteCapture)
		if capture == nil {
			next.ServeHTTP(w, r)
			return
		}
		defer func() {
			route := otelHTTPRouteFromPattern(r.Pattern)
			if route == "" || !capture.record(route) {
				return
			}
			span := trace.SpanFromContext(r.Context())
			span.SetName(otelHTTPSpanMethod(r.Method) + " " + route)
			span.SetAttributes(attribute.String("http.route", route))
		}()
		next.ServeHTTP(w, r)
	})
}

// otelHTTPStatusWriter captures the response status for the server
// span and the duration metric without touching the relayed bytes.
type otelHTTPStatusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

// WriteHeader records the first status and forwards every call
// untouched, so superfluous-header handling stays with net/http.
func (w *otelHTTPStatusWriter) WriteHeader(status int) {
	if !w.wroteHeader {
		w.status = status
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write marks the implicit 200 a first write sends, then forwards.
func (w *otelHTTPStatusWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(b)
}

// ReadFrom forwards to the underlying writer when it can splice,
// and otherwise copies through Write.
func (w *otelHTTPStatusWriter) ReadFrom(r io.Reader) (int64, error) {
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		w.wroteHeader = true
		return rf.ReadFrom(r)
	}
	return io.Copy(struct{ io.Writer }{w}, r)
}

// Flush forwards a flush when the underlying writer supports it; a
// flush sends the implicit 200 first.
func (w *otelHTTPStatusWriter) Flush() {
	w.wroteHeader = true
	if fw, ok := w.ResponseWriter.(http.Flusher); ok {
		fw.Flush()
	}
}

// Hijack forwards a hijack to the underlying writer so a relay can
// abort a truncated mid-body response on HTTP/1.x connections.
func (w *otelHTTPStatusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := w.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, errors.New("api: underlying writer does not support hijacking")
}

// Unwrap exposes the underlying writer so http.NewResponseController
// can traverse this middleware.
func (w *otelHTTPStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// otelHTTPSpanHasErrorStatus reports whether the inner handler already
// marked span with codes.Error (for example through
// tracing.WriteServerFailure), so the middleware's 5xx fallback
// preserves that bounded description instead of overwriting it with
// an empty string.
func otelHTTPSpanHasErrorStatus(span trace.Span) bool {
	ro, ok := span.(sdktrace.ReadOnlySpan)
	return ok && ro.Status().Code == codes.Error
}

// otelHTTPMiddleware wraps the production handler chain in the HTTP
// server tracing for issue #943: inbound W3C traceparent, tracestate,
// and baggage headers extract as the remote parent of a server span
// named for the matched route, so downstream store spans and the
// trace-correlated "api request" log line stitch into the caller's
// trace. The span uses the otel global tracer provider the binary
// installs at boot (no-op when no OTLP endpoint is configured, so
// flag-off traces stay silent), and probe/scrape traffic is filtered
// out before any span or metric is recorded, so the flag-off
// /metrics bytes never gain HTTP server series.
//
// This is a local middleware, not otelhttp.NewHandler, for one
// security reason: otelhttp v0.73.0 unconditionally stamps url.path,
// url.query (redacting only a handful of cloud signature keys),
// user_agent.original, client.address (from X-Forwarded-For),
// server.address/port (from Host), network peer attributes, and
// http.request.method_original onto every server span, with no
// option to suppress them (PR #944 live-fixture canary failures).
// Those attributes can carry query-string, path-segment, header,
// and body secrets into trace storage. Here a server span and the
// http.server.request.duration metric carry only bounded values —
// the standardized method, the URL scheme, the matched route
// pattern, and the response status — and never the raw path, the
// query string, or any header value.
func otelHTTPMiddleware(next http.Handler) http.Handler {
	duration := newOtelHTTPDuration()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !otelHTTPInstrumented(r) {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		ctx := otelHTTPPropagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		capture := &otelHTTPRouteCapture{}
		ctx = context.WithValue(ctx, otelHTTPRouteKey{}, capture)

		// Resolve the tracer the way the previous otelhttp handler
		// did: a valid span already in the incoming context lends
		// its provider, otherwise the otel global current at
		// request time opens the span, so a provider installed
		// after Handler was built still records.
		provider := otel.GetTracerProvider()
		if span := trace.SpanFromContext(r.Context()); span.SpanContext().IsValid() {
			provider = span.TracerProvider()
		}
		tracer := provider.Tracer(otelhttp.ScopeName, trace.WithInstrumentationVersion(otelhttp.Version))

		method := otelHTTPStandardMethod(r.Method)
		scheme := otelHTTPScheme(r)
		ctx, span := tracer.Start(ctx, otelHTTPSpanMethod(r.Method),
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("http.request.method", method),
				attribute.String("url.scheme", scheme),
			),
		)
		defer span.End()

		sw := &otelHTTPStatusWriter{ResponseWriter: w, status: http.StatusOK}
		rCtx := r.WithContext(ctx)
		next.ServeHTTP(sw, rCtx)

		route := capture.recorded()
		if route == "" {
			// No route middleware stamped this span (the mux ran
			// on the request this middleware holds): fall back to
			// the pattern on it, exactly as the capture would.
			if fallback := otelHTTPRouteFromPattern(rCtx.Pattern); fallback != "" {
				route = fallback
				span.SetName(otelHTTPSpanMethod(r.Method) + " " + route)
				span.SetAttributes(attribute.String("http.route", route))
			}
		}
		span.SetAttributes(attribute.Int("http.response.status_code", sw.status))
		switch {
		case sw.status < 100 || sw.status >= 600:
			span.SetStatus(codes.Error, fmt.Sprintf("Invalid HTTP status code %d", sw.status))
		case sw.status >= 500:
			if !otelHTTPSpanHasErrorStatus(span) {
				span.SetStatus(codes.Error, "")
			}
		default:
			span.SetStatus(codes.Unset, "")
		}

		if duration != nil {
			attrs := []attribute.KeyValue{
				attribute.String("http.request.method", method),
				attribute.String("url.scheme", scheme),
				attribute.Int("http.response.status_code", sw.status),
			}
			if route != "" {
				attrs = append(attrs, attribute.String("http.route", route))
			}
			duration.Record(ctx, float64(time.Since(start))/float64(time.Second), metric.WithAttributes(attrs...))
		}
	})
}
