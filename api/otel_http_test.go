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
