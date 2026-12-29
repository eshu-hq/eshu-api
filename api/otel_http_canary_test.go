// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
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
