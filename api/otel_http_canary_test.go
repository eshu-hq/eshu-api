// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// canarySpanText flattens every ended span (name, status description,
// attributes, events and their attributes, links and their
// attributes) into one searchable string.
func canarySpanText(spans []sdktrace.ReadOnlySpan) string {
	var b strings.Builder
	for _, s := range spans {
		fmt.Fprintf(&b, "%s|%s|", s.Name(), s.Status().Description)
		for _, kv := range s.Attributes() {
			fmt.Fprintf(&b, "%s=%s|", kv.Key, kv.Value.String())
		}
		for _, ev := range s.Events() {
			fmt.Fprintf(&b, "%s|", ev.Name)
			for _, kv := range ev.Attributes {
				fmt.Fprintf(&b, "%s=%s|", kv.Key, kv.Value.String())
			}
		}
		for _, link := range s.Links() {
			for _, kv := range link.Attributes {
				fmt.Fprintf(&b, "%s=%s|", kv.Key, kv.Value.String())
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// TestHandlerOtelHTTPSpansCarryNoRequestCanaries pins the live-fixture
// security failures on PR #944 (auth-g6a/g6b/g6c/g7a): the upstream
// otelhttp handler stamps url.path, url.query, user_agent.original,
// client.address (X-Forwarded-For), and server.address (Host) onto
// every server span, so a query-string or path-segment secret lands
// in trace storage. Server spans (and the duration metric) may carry
// only bounded values: the standardized method, the matched route
// pattern, the URL scheme, and the response status. This test drives
// canaries through every request vector — query, raw path segment,
// a non-standard method, User-Agent, Authorization, X-Forwarded-For,
// Host, Referer, Cookie, a custom header, and the body — on both the
// /api/v0/* and /api/v1/* spellings and asserts no canary reaches any
// span name, attribute, event, or metric label, and that the
// request-derived attribute keys never appear at all.
func TestHandlerOtelHTTPSpansCarryNoRequestCanaries(t *testing.T) {
	recorder, reader := otelHTTPTestProviders(t)
	var logs bytes.Buffer
	handler := otelHTTPTracedHandler(t, &logs)

	canaries := []string{
		"canary-query-value", "canary-path-segment", "CANARY-METHOD-TOKEN",
		"canary-user-agent", "canary-bearer-token", "canary-forwarded-for",
		"canary-host-name", "canary-referer-value", "canary-cookie-value",
		"canary-body-secret", skeletonTestKey,
	}
	const query = "?code=canary-query-value&state=canary-query-value"

	legs := []struct {
		name       string
		method     string
		target     string
		traceID    string
		bearer     string
		wantName   string
		wantRoute  string
		wantStatus int
	}{
		{
			name: "v0 matched", method: http.MethodPost, bearer: skeletonTestKey,
			target:   "/api/v0/admin/work-items/query" + query,
			traceID:  "9bf92f3577b34da6a3ce929d0e0e4741",
			wantName: "POST /api/v0/admin/work-items/query", wantRoute: "/api/v0/admin/work-items/query",
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name: "v1 matched", method: http.MethodPost, bearer: skeletonTestKey,
			target:   "/api/v1/admin/work-items/query" + query,
			traceID:  "abf92f3577b34da6a3ce929d0e0e4742",
			wantName: "POST /api/v0/admin/work-items/query", wantRoute: "/api/v0/admin/work-items/query",
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name: "v0 raw path segment", method: http.MethodGet, bearer: "canary-bearer-token",
			target:   "/api/v0/canary-path-segment/also-canary-path-segment" + query,
			traceID:  "bbf92f3577b34da6a3ce929d0e0e4743",
			wantName: "GET /api/", wantRoute: "/api/",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "v1 raw path segment", method: http.MethodGet, bearer: "canary-bearer-token",
			target:   "/api/v1/canary-path-segment" + query,
			traceID:  "cbf92f3577b34da6a3ce929d0e0e4744",
			wantName: "GET /api/", wantRoute: "/api/",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "canary method", method: "CANARY-METHOD-TOKEN", bearer: skeletonTestKey,
			target:   "/api/v0/canary-path-segment" + query,
			traceID:  "dbf92f3577b34da6a3ce929d0e0e4745",
			wantName: "HTTP /api/", wantRoute: "/api/",
			wantStatus: http.StatusServiceUnavailable,
		},
	}
	for _, leg := range legs {
		req := httptest.NewRequest(leg.method, leg.target, strings.NewReader(`{"secret":"canary-body-secret"}`))
		req.Host = "canary-host-name.example:8443"
		req.Header.Set("Authorization", "Bearer "+leg.bearer)
		req.Header.Set("User-Agent", "canary-user-agent/1.0")
		req.Header.Set("X-Forwarded-For", "canary-forwarded-for")
		req.Header.Set("Referer", "https://referer.example/?q=canary-referer-value")
		req.Header.Set("X-Canary-Header", "canary-referer-value")
		req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "canary-cookie-value"})
		req.Header.Set("Traceparent", "00-"+leg.traceID+"-"+otelHTTPTestParentID+"-01")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if leg.wantStatus != 0 && rec.Code != leg.wantStatus {
			t.Fatalf("%s: %s = %d, want %d", leg.name, leg.target, rec.Code, leg.wantStatus)
		}
		span := serverSpanForTrace(recorder.Ended(), leg.traceID)
		if span == nil {
			t.Fatalf("%s: no ended server span for trace %s; the canary scan would be vacuous", leg.name, leg.traceID)
		}
		if got := span.Name(); got != leg.wantName {
			t.Errorf("%s: server span name = %q, want the bounded %q", leg.name, got, leg.wantName)
		}
		if got := spanRouteAttr(span); got != leg.wantRoute {
			t.Errorf("%s: http.route = %q, want %q", leg.name, got, leg.wantRoute)
		}
	}

	ended := recorder.Ended()
	if len(ended) == 0 {
		t.Fatal("no spans recorded; the canary scan would be vacuous")
	}
	spanText := canarySpanText(ended)
	for i, canary := range canaries {
		if strings.Contains(spanText, canary) {
			t.Errorf("the spans carry canary #%d (of %d)", i, len(canaries))
		}
	}
	// The request-derived attribute keys must never appear, whatever
	// value a future change might put under them.
	forbiddenKeys := []string{
		"url.path", "url.query", "url.full", "user_agent.original",
		"client.address", "server.address", "server.port",
		"network.peer.address", "network.peer.port",
		"http.request.method_original",
	}
	for _, span := range ended {
		for _, kv := range span.Attributes() {
			key := string(kv.Key)
			for _, forbidden := range forbiddenKeys {
				if key == forbidden {
					t.Errorf("span %q carries forbidden request-derived attribute %q", span.Name(), key)
				}
			}
			if strings.HasPrefix(key, "http.request.header.") || strings.HasPrefix(key, "http.response.header.") {
				t.Errorf("span %q carries header attribute %q", span.Name(), key)
			}
		}
	}
	// The duration metric labels obey the same bound.
	var metricText strings.Builder
	for _, p := range durationPoints(t, reader) {
		for _, kv := range p.Attributes.ToSlice() {
			fmt.Fprintf(&metricText, "%s=%s|", kv.Key, kv.Value.String())
		}
	}
	if metricText.Len() == 0 {
		t.Fatal("no duration points recorded; the metric canary scan would be vacuous")
	}
	for i, canary := range canaries {
		if strings.Contains(metricText.String(), canary) {
			t.Errorf("the duration metric carries canary #%d (of %d)", i, len(canaries))
		}
	}
}

// TestHandlerOtelHTTP500SpanErrorMarking pins server-span error
// marking on 5xx responses (PR #944 auth-g6d-fixtures):
//  1. When an inner handler marks the active server span with
//     codes.Error + a bounded description + RecordError (the exact
//     pattern tracing.WriteServerFailure uses on 500/504), the
//     middleware preserves both the error status description and
//     the recorded exception event instead of clobbering the
//     description with "".
//  2. When an inner handler writes 500 (or the production Handler
//     answers 503 backend_unavailable) without touching the span,
//     the middleware still marks codes.Error with an empty
//     description.
//  3. Across every 5xx leg, no query, path, header, cookie, or body
//     canary reaches any span attribute, status, or event.
func TestHandlerOtelHTTP500SpanErrorMarking(t *testing.T) {
	recorder, _ := otelHTTPTestProviders(t)

	const boundedDesc = "failed to test provider connection"
	const causeText = "ERROR: permission denied for table identity_provider_config_revisions (SQLSTATE 42501)"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v0/test/marked-500", func(w http.ResponseWriter, r *http.Request) {
		span := trace.SpanFromContext(r.Context())
		span.RecordError(errors.New(causeText))
		span.SetStatus(codes.Error, boundedDesc)
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("POST /api/v0/test/bare-500", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	wrapped := otelHTTPMiddleware(otelHTTPRouteMiddleware(mux))

	var logs bytes.Buffer
	prodHandler := otelHTTPTracedHandler(t, &logs)

	canaries := []string{
		"canary-500-query", "canary-500-bearer", "canary-500-cookie",
		"canary-500-body", "canary-500-ua",
	}
	send := func(h http.Handler, target, traceID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, target+"?secret=canary-500-query", strings.NewReader(`{"secret":"canary-500-body"}`))
		req.Header.Set("Authorization", "Bearer canary-500-bearer")
		req.Header.Set("User-Agent", "canary-500-ua/1.0")
		req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "canary-500-cookie"})
		req.Header.Set("Traceparent", "00-"+traceID+"-"+otelHTTPTestParentID+"-01")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	const markedTrace = "1bf92f3577b34da6a3ce929d0e0e4751"
	if rec := send(wrapped, "/api/v0/test/marked-500", markedTrace); rec.Code != http.StatusInternalServerError {
		t.Fatalf("marked-500 status = %d, want 500", rec.Code)
	}
	markedSpan := serverSpanForTrace(recorder.Ended(), markedTrace)
	if markedSpan == nil {
		t.Fatalf("no ended server span for marked-500 trace %s", markedTrace)
	}
	if markedSpan.Status().Code != codes.Error {
		t.Errorf("marked-500 status code = %v, want codes.Error", markedSpan.Status().Code)
	}
	if got := markedSpan.Status().Description; got != boundedDesc {
		t.Errorf("marked-500 status description = %q, want preserved %q", got, boundedDesc)
	}
	if len(markedSpan.Events()) == 0 {
		t.Errorf("marked-500 span carries 0 events, want the recorded exception event")
	}

	const bareTrace = "2bf92f3577b34da6a3ce929d0e0e4752"
	if rec := send(wrapped, "/api/v0/test/bare-500", bareTrace); rec.Code != http.StatusInternalServerError {
		t.Fatalf("bare-500 status = %d, want 500", rec.Code)
	}
	bareSpan := serverSpanForTrace(recorder.Ended(), bareTrace)
	if bareSpan == nil {
		t.Fatalf("no ended server span for bare-500 trace %s", bareTrace)
	}
	if bareSpan.Status().Code != codes.Error {
		t.Errorf("bare-500 status code = %v, want codes.Error", bareSpan.Status().Code)
	}
	if got := bareSpan.Status().Description; got != "" {
		t.Errorf("bare-500 status description = %q, want empty bounded description", got)
	}

	const unavailTrace = "3bf92f3577b34da6a3ce929d0e0e4753"
	unavailReq := httptest.NewRequest(http.MethodPost, "/api/v0/admin/work-items/query?secret=canary-500-query", strings.NewReader(`{"secret":"canary-500-body"}`))
	unavailReq.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	unavailReq.Header.Set("User-Agent", "canary-500-ua/1.0")
	unavailReq.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "canary-500-cookie"})
	unavailReq.Header.Set("Traceparent", "00-"+unavailTrace+"-"+otelHTTPTestParentID+"-01")
	unavailRec := httptest.NewRecorder()
	prodHandler.ServeHTTP(unavailRec, unavailReq)
	if unavailRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured 503 status = %d, want 503", unavailRec.Code)
	}
	unavailSpan := serverSpanForTrace(recorder.Ended(), unavailTrace)
	if unavailSpan == nil {
		t.Fatalf("no ended server span for 503 trace %s", unavailTrace)
	}
	if unavailSpan.Status().Code != codes.Error {
		t.Errorf("503 status code = %v, want codes.Error", unavailSpan.Status().Code)
	}
	if got := unavailSpan.Status().Description; got != "" {
		t.Errorf("503 status description = %q, want empty bounded description", got)
	}

	spanText := canarySpanText(recorder.Ended())
	for i, canary := range canaries {
		if strings.Contains(spanText, canary) {
			t.Errorf("the 5xx spans carry canary #%d (of %d)", i, len(canaries))
		}
	}
}
