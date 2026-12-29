// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

const otelHTTPTestTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"

const otelHTTPTestParentID = "00f067aa0ba902b7"

// serverSpanForTrace returns the ended server span carrying traceID,
// or nil. Spans from other traces never satisfy it, so unrelated
// traffic cannot make the assertions pass vacuously.
func serverSpanForTrace(spans []sdktrace.ReadOnlySpan, traceID string) sdktrace.ReadOnlySpan {
	var found sdktrace.ReadOnlySpan
	for _, span := range spans {
		if span.SpanKind() == trace.SpanKindServer && span.SpanContext().TraceID().String() == traceID {
			found = span
		}
	}
	return found
}

// TestHandlerOtelHTTPStitchesInboundTrace pins issue #943 at the
// production Handler chain: an inbound W3C traceparent header becomes
// the remote parent of a child server span with the same trace ID,
// that server span's IDs stamp the canonical "api request" log line,
// and the probes (/health, /healthz, /readyz, /metrics) stay
// uninstrumented even when they carry a traceparent.
//
// The test installs otel globals the way the binary boot does
// (installGlobals: SDK tracer provider plus the standard propagator),
// so it must not run in parallel with other tests.
func TestHandlerOtelHTTPStitchesInboundTrace(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder), sdktrace.WithoutPanicRecording())
	prevTP := otel.GetTracerProvider()
	prevProp := otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otelsdk.InstallTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
		_ = tp.Shutdown(context.Background())
	})

	bootstrap, err := telemetrycontract.NewBootstrap("eshu-api")
	if err != nil {
		t.Fatalf("NewBootstrap: %v", err)
	}
	var logs bytes.Buffer
	logger := telemetrycontract.NewLoggerWithWriter(bootstrap, "api", "api", &logs)
	srv := NewServer(skeletonTestKey).WithTelemetry(NewTelemetry(logger))
	handler := srv.Handler("")

	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/work-items/query", strings.NewReader(`{"limit":1}`))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Traceparent", "00-"+otelHTTPTestTraceID+"-"+otelHTTPTestParentID+"-01")
	req.Header.Set("Tracestate", "eshu=abc")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST work-items/query without a store = %d, want the local 503", rec.Code)
	}

	serverSpan := serverSpanForTrace(recorder.Ended(), otelHTTPTestTraceID)
	if serverSpan == nil {
		t.Fatalf("no ended server span for inbound trace %s in %v", otelHTTPTestTraceID, recorder.Ended())
	}
	if got, want := serverSpan.Name(), "POST /api/v0/admin/work-items/query"; got != want {
		t.Fatalf("server span name = %q, want the matched route %q", got, want)
	}
	parent := serverSpan.Parent()
	if parent.SpanID().String() != otelHTTPTestParentID || !parent.IsRemote() {
		t.Fatalf("server span parent = %+v, want the remote inbound span %s", parent, otelHTTPTestParentID)
	}
	if got := parent.TraceState().Get("eshu"); got != "abc" {
		t.Fatalf("server span parent tracestate eshu = %q, want abc", got)
	}

	var requestLine map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var line map[string]any
		if json.Unmarshal([]byte(raw), &line) == nil && line["message"] == "api request" {
			requestLine = line
		}
	}
	if requestLine == nil {
		t.Fatalf("no canonical api request line in logs:\n%s", logs.String())
	}
	if got := requestLine["trace_id"]; got != otelHTTPTestTraceID {
		t.Fatalf("api request trace_id = %v, want the inbound trace %s (line %#v)", got, otelHTTPTestTraceID, requestLine)
	}
	if want := serverSpan.SpanContext().SpanID().String(); requestLine["span_id"] != want {
		t.Fatalf("api request span_id = %v, want the server span %s (line %#v)", requestLine["span_id"], want, requestLine)
	}

	var healthBody string
	for _, path := range []string{"/health", "/healthz", "/readyz", "/metrics"} {
		before := len(recorder.Ended())
		probeReq := httptest.NewRequest(http.MethodGet, path, nil)
		probeReq.Header.Set("Traceparent", "00-"+otelHTTPTestTraceID+"-"+otelHTTPTestParentID+"-01")
		probeRec := httptest.NewRecorder()
		handler.ServeHTTP(probeRec, probeReq)
		if probeRec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, probeRec.Code)
		}
		if span := serverSpanForTrace(recorder.Ended()[before:], otelHTTPTestTraceID); span != nil {
			t.Fatalf("GET %s created a server span %q, want probes uninstrumented", path, span.Name())
		}
		switch path {
		case "/health":
			healthBody = probeRec.Body.String()
		case "/healthz":
			if got := probeRec.Body.String(); got != healthBody {
				t.Fatalf("GET /healthz body = %q, want the exact /health body %q", got, healthBody)
			}
		}
	}
}

// otelHTTPTestProviders installs the SDK tracer and meter providers
// plus the standard propagator the way the binary boot does, so the
// otelhttp handler built afterwards records both spans and the
// http.server.request.duration histogram into the returned readers.
// It touches otel globals, so callers must not run in parallel.
func otelHTTPTestProviders(t *testing.T) (*tracetest.SpanRecorder, *sdkmetric.ManualReader) {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder), sdktrace.WithoutPanicRecording())
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	prevTP := otel.GetTracerProvider()
	prevMP := otel.GetMeterProvider()
	prevProp := otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otelsdk.InstallTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
		otel.SetTextMapPropagator(prevProp)
		_ = tp.Shutdown(context.Background())
		_ = mp.Shutdown(context.Background())
	})
	return recorder, reader
}

// otelHTTPTracedHandler builds the production Handler chain over a
// canonical-logger server whose records land in logs.
func otelHTTPTracedHandler(t *testing.T, logs *bytes.Buffer) http.Handler {
	t.Helper()
	bootstrap, err := telemetrycontract.NewBootstrap("eshu-api")
	if err != nil {
		t.Fatalf("NewBootstrap: %v", err)
	}
	logger := telemetrycontract.NewLoggerWithWriter(bootstrap, "api", "api", logs)
	return NewServer(skeletonTestKey).WithTelemetry(NewTelemetry(logger)).Handler("")
}

// otelHTTPDo serves one request carrying traceID as its inbound W3C
// parent; authed adds the shared-key bearer.
func otelHTTPDo(handler http.Handler, method, target, traceID string, authed bool) *httptest.ResponseRecorder {
	var body *strings.Reader
	if method == http.MethodPost {
		body = strings.NewReader(`{"limit":1}`)
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, body)
	if authed {
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	}
	req.Header.Set("Traceparent", "00-"+traceID+"-"+otelHTTPTestParentID+"-01")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// spanRouteAttr returns the http.route span attribute, or "".
func spanRouteAttr(span sdktrace.ReadOnlySpan) string {
	for _, kv := range span.Attributes() {
		if kv.Key == "http.route" {
			return kv.Value.AsString()
		}
	}
	return ""
}

// durationPoints collects every http.server.request.duration
// histogram data point recorded so far.
func durationPoints(t *testing.T, reader *sdkmetric.ManualReader) []metricdata.HistogramDataPoint[float64] {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	var points []metricdata.HistogramDataPoint[float64]
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "http.server.request.duration" {
				continue
			}
			hist, ok := m.Data.(metricdata.Histogram[float64])
			if !ok {
				t.Fatalf("http.server.request.duration data = %T, want Histogram[float64]", m.Data)
			}
			points = append(points, hist.DataPoints...)
		}
	}
	return points
}

// findDurationPoint returns the first duration point whose attributes
// satisfy match, or nil.
func findDurationPoint(points []metricdata.HistogramDataPoint[float64], match func(metricdata.HistogramDataPoint[float64]) bool) *metricdata.HistogramDataPoint[float64] {
	for i := range points {
		if match(points[i]) {
			return &points[i]
		}
	}
	return nil
}

// apiRequestLine returns the canonical "api request" log record
// stamped with traceID, or nil.
func apiRequestLine(logs *bytes.Buffer, traceID string) map[string]any {
	for _, raw := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var line map[string]any
		if json.Unmarshal([]byte(raw), &line) == nil && line["message"] == "api request" && line["trace_id"] == traceID {
			return line
		}
	}
	return nil
}

// TestHandlerOtelHTTPRouteAcrossV0AndV1 pins review finding F1 on
// issue #943: the matched route reaches the server span name, the
// http.route span attribute, and the http_route metric label on BOTH
// version spellings. /api/v1/* is rewritten to /api/v0/* by
// v1PrefixAliasMiddleware (which clones the request), so without
// route tracking captured inside the alias the v1 leg loses all
// three, and the span attribute is missing on the v0 leg too.
func TestHandlerOtelHTTPRouteAcrossV0AndV1(t *testing.T) {
	recorder, reader := otelHTTPTestProviders(t)
	var logs bytes.Buffer
	handler := otelHTTPTracedHandler(t, &logs)

	const wantRoute = "/api/v0/admin/work-items/query"
	legs := []struct {
		name    string
		target  string
		traceID string
	}{
		{"v0", "/api/v0/admin/work-items/query", "4bf92f3577b34da6a3ce929d0e0e4736"},
		{"v1", "/api/v1/admin/work-items/query", "5bf92f3577b34da6a3ce929d0e0e4737"},
	}
	for _, leg := range legs {
		rec := otelHTTPDo(handler, http.MethodPost, leg.target, leg.traceID, true)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: POST %s = %d, want the local 503", leg.name, leg.target, rec.Code)
		}
		span := serverSpanForTrace(recorder.Ended(), leg.traceID)
		if span == nil {
			t.Fatalf("%s: no ended server span for trace %s", leg.name, leg.traceID)
		}
		if got, want := span.Name(), "POST "+wantRoute; got != want {
			t.Errorf("%s: server span name = %q, want the matched route %q", leg.name, got, want)
		}
		if got := spanRouteAttr(span); got != wantRoute {
			t.Errorf("%s: http.route span attribute = %q, want %q", leg.name, got, wantRoute)
		}
		line := apiRequestLine(&logs, leg.traceID)
		if line == nil {
			t.Fatalf("%s: no trace-correlated api request line for %s in:\n%s", leg.name, leg.traceID, logs.String())
		}
		if want := span.SpanContext().SpanID().String(); line["span_id"] != want {
			t.Errorf("%s: api request span_id = %v, want the server span %s", leg.name, line["span_id"], want)
		}
	}
	point := findDurationPoint(durationPoints(t, reader), func(p metricdata.HistogramDataPoint[float64]) bool {
		route, _ := p.Attributes.Value("http.route")
		method, _ := p.Attributes.Value("http.request.method")
		return route.AsString() == wantRoute && method.AsString() == http.MethodPost
	})
	if point == nil {
		t.Fatalf("no http.server.request.duration point with http.route=%q (the http_route label) in %v", wantRoute, durationPoints(t, reader))
	}
	if point.Count < 2 {
		t.Fatalf("duration point for %q counted %d requests, want both the v0 and v1 legs", wantRoute, point.Count)
	}
}

// TestHandlerOtelHTTPProbeFilter pins review finding F2 on issue
// #943: probes stay uninstrumented only for GET/HEAD on the cleaned
// path. Unclean spellings of a probe are still probes, non-probe
// methods on a probe path are traced, and HEAD /healthz behaves
// exactly like HEAD /health.
func TestHandlerOtelHTTPProbeFilter(t *testing.T) {
	recorder, _ := otelHTTPTestProviders(t)
	var logs bytes.Buffer
	handler := otelHTTPTracedHandler(t, &logs)

	serve := func(method, rawPath, traceID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/health", nil)
		req.URL.Path = rawPath
		req.RequestURI = rawPath
		req.Header.Set("Traceparent", "00-"+traceID+"-"+otelHTTPTestParentID+"-01")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	spanned := func(before int, traceID string) bool {
		return serverSpanForTrace(recorder.Ended()[before:], traceID) != nil
	}

	// HEAD on every probe: uninstrumented, and /healthz answers
	// exactly like /health.
	headCodes := map[string]int{}
	for i, path := range []string{"/health", "/healthz", "/readyz", "/metrics"} {
		traceID := strings.Repeat("a", 31) + string(rune('1'+i))
		before := len(recorder.Ended())
		rec := serve(http.MethodHead, path, traceID)
		headCodes[path] = rec.Code
		if rec.Code != http.StatusOK {
			t.Errorf("HEAD %s = %d, want 200", path, rec.Code)
		}
		if spanned(before, traceID) {
			t.Errorf("HEAD %s created a server span, want probes uninstrumented", path)
		}
	}
	if headCodes["/healthz"] != headCodes["/health"] {
		t.Errorf("HEAD /healthz = %d, want parity with HEAD /health = %d", headCodes["/healthz"], headCodes["/health"])
	}

	// Unclean spellings clean onto a probe path, so they stay
	// uninstrumented (the mux itself redirects them).
	for i, rawPath := range []string{"//metrics", "/./healthz", "/a/../readyz"} {
		traceID := strings.Repeat("b", 31) + string(rune('1'+i))
		before := len(recorder.Ended())
		serve(http.MethodGet, rawPath, traceID)
		if spanned(before, traceID) {
			t.Errorf("GET %s created a server span, want the cleaned probe path excluded", rawPath)
		}
	}

	// Non-probe methods on a probe path are real traffic: traced
	// even though the mux answers 405.
	for _, tc := range []struct {
		method  string
		path    string
		traceID string
	}{
		{http.MethodPost, "/metrics", strings.Repeat("c", 31) + "1"},
		{http.MethodDelete, "/health", strings.Repeat("c", 31) + "2"},
	} {
		before := len(recorder.Ended())
		rec := serve(tc.method, tc.path, tc.traceID)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s = %d, want 405", tc.method, tc.path, rec.Code)
		}
		if !spanned(before, tc.traceID) {
			t.Errorf("%s %s created no server span, want non-probe methods traced", tc.method, tc.path)
		}
	}
}

// TestHandlerOtelHTTPCardinalityBounds pins review finding F3
// (a)-(b) on issue #943: unmatched high-cardinality paths and
// non-standard methods collapse onto bounded span names and metric
// labels, so a client-chosen UUID or method can never mint a series.
func TestHandlerOtelHTTPCardinalityBounds(t *testing.T) {
	recorder, reader := otelHTTPTestProviders(t)
	var logs bytes.Buffer
	handler := otelHTTPTracedHandler(t, &logs)

	const uuid = "3f6b2a90-4c1d-4e2f-9a8b-0123456789ab"

	// (a) An unknown /api/v0/* path falls to the /api/ fallback, so
	// the span and series name the fallback route, never the UUID.
	const fallbackTrace = "6bf92f3577b34da6a3ce929d0e0e4738"
	otelHTTPDo(handler, http.MethodGet, "/api/v0/nonexistent-"+uuid, fallbackTrace, true)
	span := serverSpanForTrace(recorder.Ended(), fallbackTrace)
	if span == nil {
		t.Fatalf("no server span for the /api/ fallback trace %s", fallbackTrace)
	}
	if got, want := span.Name(), "GET /api/"; got != want {
		t.Errorf("fallback span name = %q, want the bounded %q", got, want)
	}
	if got := spanRouteAttr(span); got != "/api/" {
		t.Errorf("fallback http.route = %q, want /api/", got)
	}
	if strings.Contains(span.Name(), uuid) || strings.Contains(spanRouteAttr(span), uuid) {
		t.Errorf("fallback span leaked the request UUID: name=%q route=%q", span.Name(), spanRouteAttr(span))
	}

	// (a) An unknown root path matches nothing: the span is the bare
	// method and neither the span nor the series carries a route.
	const rootTrace = "7bf92f3577b34da6a3ce929d0e0e4739"
	rec := otelHTTPDo(handler, http.MethodGet, "/nonexistent-"+uuid, rootTrace, false)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /nonexistent-<uuid> = %d, want 404", rec.Code)
	}
	span = serverSpanForTrace(recorder.Ended(), rootTrace)
	if span == nil {
		t.Fatalf("no server span for the unmatched root trace %s", rootTrace)
	}
	if got, want := span.Name(), "GET"; got != want {
		t.Errorf("unmatched span name = %q, want the bare %q", got, want)
	}
	if got := spanRouteAttr(span); got != "" {
		t.Errorf("unmatched http.route = %q, want none", got)
	}

	// (b) A non-standard method on an /api/v0/* path bounds the span
	// name to HTTP and the metric method label to _OTHER.
	const customTrace = "8bf92f3577b34da6a3ce929d0e0e4740"
	otelHTTPDo(handler, "CUSTOMMETHOD", "/api/v0/health", customTrace, true)
	span = serverSpanForTrace(recorder.Ended(), customTrace)
	if span == nil {
		t.Fatalf("no server span for the custom-method trace %s", customTrace)
	}
	if got, want := span.Name(), "HTTP /api/"; got != want {
		t.Errorf("custom-method span name = %q, want the bounded %q", got, want)
	}

	points := durationPoints(t, reader)
	for _, p := range points {
		if route, ok := p.Attributes.Value("http.route"); ok && strings.Contains(route.AsString(), uuid) {
			t.Errorf("duration point leaked the request UUID in http.route=%q", route.AsString())
		}
		if method, _ := p.Attributes.Value("http.request.method"); method.AsString() == "CUSTOMMETHOD" {
			t.Errorf("duration point leaked the raw custom method label: %v", p.Attributes.ToSlice())
		}
	}
	fallbackPoint := findDurationPoint(points, func(p metricdata.HistogramDataPoint[float64]) bool {
		route, _ := p.Attributes.Value("http.route")
		method, _ := p.Attributes.Value("http.request.method")
		return route.AsString() == "/api/" && method.AsString() == http.MethodGet
	})
	if fallbackPoint == nil {
		t.Errorf("no duration point with http_route=/api/ for the fallback request in %v", points)
	}
	routelessPoint := findDurationPoint(points, func(p metricdata.HistogramDataPoint[float64]) bool {
		_, hasRoute := p.Attributes.Value("http.route")
		status, _ := p.Attributes.Value("http.response.status_code")
		return !hasRoute && status.AsInt64() == http.StatusNotFound
	})
	if routelessPoint == nil {
		t.Errorf("no route-less duration point for the unmatched 404 in %v", points)
	}
	otherPoint := findDurationPoint(points, func(p metricdata.HistogramDataPoint[float64]) bool {
		method, _ := p.Attributes.Value("http.request.method")
		route, _ := p.Attributes.Value("http.route")
		return method.AsString() == "_OTHER" && route.AsString() == "/api/"
	})
	if otherPoint == nil {
		t.Errorf("no duration point with http_request_method=_OTHER and http_route=/api/ in %v", points)
	}
}

// TestOtelHTTPInstrumentedNilURL pins the F2 nil guard: a request
// without a URL cannot name a probe, so the filter instruments it
// instead of panicking on the dereference.
func TestOtelHTTPInstrumentedNilURL(t *testing.T) {
	t.Parallel()
	if !otelHTTPInstrumented(&http.Request{Method: http.MethodGet}) {
		t.Fatal("nil-URL GET excluded from instrumentation, want it traced")
	}
	if otelHTTPInstrumented(httptest.NewRequest(http.MethodGet, "/health", nil)) {
		t.Fatal("GET /health instrumented, want the probe excluded")
	}
}
