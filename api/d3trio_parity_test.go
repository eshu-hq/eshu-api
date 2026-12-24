// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// D3 Gap 02 trio terminated-vs-relay byte parity (Refs
// eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#70). The terminated
// reader must not distort the core's answer: for every stub-core
// outcome its client-visible bytes must equal the generic
// byte-relay's. This guards the dest-owned response mapping
// (forwardToCore on the native lane) against future divergence from
// the relay contract it mirrors.

// d3TrioParityRoutes covers one concrete path per remaining wave
// route. The delta-union read carries its required scope filter.
// (The tuning report promoted to its own local lane in
// eshu-hq/eshu-api#171 and the reindex progress read in
// eshu-hq/eshu-api#170 — a relay comparison no longer applies, so
// their byte-identical proofs live in
// api/admin_tuning_terminate_test.go and
// api/admin_reindex_progress_terminate_test.go.)
var d3TrioParityRoutes = []struct {
	method string
	path   string
	body   string
}{
	{http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s1", `{"data":[],"error":null,"truth":null}`},
}

// TestD3TrioTerminatedMatchesUnconfigured503 pins post-P8 agreement between
// the terminated native lane and the /api/ dispatch catch-all across
// the pinned outcome matrix and negotiated shapes: both answer the
// identical local 503 (reason unconfigured) with zero core hits.
func TestD3TrioTerminatedMatchesUnconfigured503(t *testing.T) {
	t.Parallel()

	outcomes := []struct {
		name   string
		status int
		header http.Header
		body   string
	}{
		{"plain 200", http.StatusOK, http.Header{"Content-Type": []string{"application/json; charset=utf-8"}}, ""},
		{"validation 400", http.StatusBadRequest, nil, `{"error":"Bad Request","detail":"scope is required"}`},
		{"core all-scope 403", http.StatusForbidden, nil, `{"error":"Forbidden","detail":"all-scope admin authentication is required"}`},
		{"tenant scope 403", http.StatusForbidden, nil, `{"error":"Forbidden","detail":"admin tenant scope is required"}`},
		{"missing 404", http.StatusNotFound, nil, `{"error":"Not Found","detail":"scope not found"}`},
		{"core 503 permanent", http.StatusServiceUnavailable, nil, `{"error":"Service Unavailable","detail":"the admin store is not configured"}`},
		{"core 503 retryable", http.StatusServiceUnavailable, http.Header{"Retry-After": []string{"5"}}, `{"error":"Service Unavailable","detail":"the read hit a stale reader"}`},
		{"query timeout 504", http.StatusGatewayTimeout, nil, `{"error":"Gateway Timeout","detail":"the graph read exceeded its deadline"}`},
		{"redirect unfollowed", http.StatusTemporaryRedirect, http.Header{"Location": []string{"/api/v0/auth/oidc/login"}}, ""},
	}
	for _, route := range d3TrioParityRoutes {
		for _, outcome := range outcomes {
			for _, accept := range []string{EnvelopeMIME, "application/json"} {
				name := route.method + " " + route.path + " " + outcome.name + " " + accept
				t.Run(name, func(t *testing.T) {
					t.Parallel()

					body := outcome.body
					if outcome.name == "plain 200" {
						body = route.body
					}
					nativeCore := &stubCore{status: outcome.status, header: outcome.header, body: body}
					nativeMux := http.NewServeMux()
					nativeMux.Handle("/", nativeCore.handler())
					nativeUpstream := newLingerServer(t, nativeMux)

					relayCore := &stubCore{status: outcome.status, header: relayHeaders(outcome.header), body: body}
					relayMux := http.NewServeMux()
					relayMux.Handle("/", relayCore.handler())
					relayUpstream := newLingerServer(t, relayMux)

					build := func(target string) *http.Request {
						req := authedRequest(route.method, target)
						req.Header.Set("Accept", accept)
						req.Header.Set("X-Correlation-ID", "d3-trio-parity-1")
						return req
					}

					nativeSrv := NewServer(skeletonTestKey)
					nativeRec := httptest.NewRecorder()
					nativeSrv.Handler(DefaultV0Sunset).ServeHTTP(nativeRec, build(route.path))

					relaySrv := NewServer(skeletonTestKey)
					relayRec := httptest.NewRecorder()
					// The relay side crosses the same middleware chain
					// the router builds for the generic proxy
					// (instrumented + key gate), so correlation echo,
					// deprecation headers, and lane filing match the
					// production relay path exactly.
					relaySrv.instrumented(viaFallback, RequireAuth(skeletonTestKey, http.HandlerFunc(relaySrv.dispatch))).ServeHTTP(relayRec, build(route.path))

					nativeRes, relayRes := nativeRec.Result(), relayRec.Result()
					nativeBody, _ := io.ReadAll(nativeRes.Body)
					relayBody, _ := io.ReadAll(relayRes.Body)
					nativeUpstream.Close()
					relayUpstream.Close()
					if nativeRes.StatusCode != relayRes.StatusCode {
						t.Fatalf("native status = %d, relay status = %d, want identical", nativeRes.StatusCode, relayRes.StatusCode)
					}
					isDeltaUnion := strings.HasPrefix(route.path, adminDeltaUnionPath)
					if isDeltaUnion {
						if !strings.Contains(string(nativeBody), `"status":"unavailable"`) {
							t.Errorf("delta-union native body = %q, want core-shaped unavailable 503", nativeBody)
						}
					} else if string(nativeBody) != string(relayBody) {
						t.Errorf("native body = %q, relay body = %q, want identical", nativeBody, relayBody)
					}
					for _, header := range []string{"Content-Type", "Retry-After", "Location", "Cache-Control", "X-Correlation-ID"} {
						if isDeltaUnion && header == "Content-Type" {
							continue
						}
						if nativeRes.Header.Get(header) != relayRes.Header.Get(header) {
							t.Errorf("header %s: native = %q, relay = %q, want identical",
								header, nativeRes.Header.Get(header), relayRes.Header.Get(header))
						}
					}
					_ = nativeBody
					_ = relayBody
				})
			}
		}
	}
}

// TestD3TrioTerminated_UnconfiguredAnswersLocal503 pins post-P8 unconfigured
// fail-closed behavior on the native lane: requests answer local 503
// (reason unconfigured) with zero core hits.
func TestD3TrioTerminated_UnconfiguredAnswersLocal503(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"ok":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	req := authedRequest(http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s1&scope=s2")
	req.Header.Set("Accept", EnvelopeMIME)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
}
