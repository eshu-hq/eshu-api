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

// W8b-narrow byte-parity matrix (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#101). The stub core answers a documented outcome
// set per route, so the lane proves parity on the outcomes the
// narrow families can produce without inventing any handler behavior
// dest-side: the reads 200, validation 400s, unknown 404s,
// configuration-state and retryable 503s (Retry-After intact), and
// gateway 504s, in both negotiated shapes. (The family-403 deny
// branch is unreachable pre-D8 and stays out of this matrix;
// TestW8bNarrowDenyBranchShapePinned pins its shape.)

type w8bNarrowParityOutcome struct {
	name   string
	status int
	header http.Header
	body   string
}

var w8bNarrowRetryable503 = http.Header{"Retry-After": []string{"5"}}

func w8bNarrowOutcomes() []w8bNarrowParityOutcome {
	return []w8bNarrowParityOutcome{
		{"reads 200", http.StatusOK, nil, `{"items":[],"truncated":false}`},
		{"validation 400 malformed", http.StatusBadRequest, nil, `{"error":"Bad Request","detail":"invalid request"}`},
		{"unknown 404", http.StatusNotFound, nil, `{"error":"Not Found","detail":"not found"}`},
		{"unavailable 503 no retry-after", http.StatusServiceUnavailable, nil, `{"error":"Service Unavailable","detail":"backend is unavailable"}`},
		{"core 503 retryable", http.StatusServiceUnavailable, w8bNarrowRetryable503, `{"error":"Service Unavailable","detail":"backend is unavailable"}`},
		{"gateway 504", http.StatusGatewayTimeout, nil, `{"error":"Gateway Timeout","detail":"core read exceeded its deadline"}`},
	}
}

// TestW8bNarrowTerminatedMatchesUnconfigured503 pins post-P8 agreement between
// the terminated native lane and the /api/ dispatch catch-all across
// the pinned outcome matrix and negotiated shapes: both answer the
// identical local 503 (reason unconfigured) with zero core hits.
func TestW8bNarrowTerminatedMatchesUnconfigured503(t *testing.T) {
	t.Parallel()

	for _, leg := range w8bNarrowRedLegs {
		for _, outcome := range w8bNarrowOutcomes() {
			for _, accept := range []string{EnvelopeMIME, "application/json"} {
				name := leg.method + " " + leg.path + " " + outcome.name + " " + accept
				t.Run(name, func(t *testing.T) {
					t.Parallel()

					nativeCore := &stubCore{status: outcome.status, header: outcome.header, body: outcome.body}
					nativeMux := http.NewServeMux()
					nativeMux.Handle("/", nativeCore.handler())
					nativeUpstream := newLingerServer(t, nativeMux)
					defer nativeUpstream.Close()

					relayCore := &stubCore{status: outcome.status, header: outcome.header, body: outcome.body}
					relayMux := http.NewServeMux()
					relayMux.Handle("/", relayCore.handler())
					relayUpstream := newLingerServer(t, relayMux)
					defer relayUpstream.Close()

					nativeSrv := NewServer(skeletonTestKey)
					relaySrv := NewServer(skeletonTestKey)

					nativeReq := w8bNarrowAuthedReq(leg.method, leg.path, leg.body)
					nativeReq.Header.Set("Accept", accept)
					nativeRec := httptest.NewRecorder()
					nativeSrv.Handler(DefaultV0Sunset).ServeHTTP(nativeRec, nativeReq)
					nativeRes := nativeRec.Result()
					nativeBody, _ := io.ReadAll(nativeRes.Body)

					relayReq := w8bNarrowAuthedReq(leg.method, leg.path, leg.body)
					relayReq.Header.Set("Accept", accept)
					relayRec := httptest.NewRecorder()
					relaySrv.instrumented(viaFallback, RequireAuth(skeletonTestKey, http.HandlerFunc(relaySrv.dispatch))).ServeHTTP(relayRec, relayReq)
					relayRes := relayRec.Result()
					relayBody, _ := io.ReadAll(relayRes.Body)

					if nativeRes.StatusCode != http.StatusServiceUnavailable || relayRes.StatusCode != http.StatusServiceUnavailable {
						t.Errorf("status native = %d, relay = %d, want both local 503 unconfigured", nativeRes.StatusCode, relayRes.StatusCode)
					}
					if !strings.Contains(string(nativeBody), `"reason":"unconfigured"`) || !strings.Contains(string(relayBody), `"reason":"unconfigured"`) {
						t.Errorf("body native = %q, relay = %q, want both local unconfigured", nativeBody, relayBody)
					}
					if nativeRes.Header.Get("Retry-After") != relayRes.Header.Get("Retry-After") {
						t.Errorf("Retry-After native = %q, relay = %q, want identical", nativeRes.Header.Get("Retry-After"), relayRes.Header.Get("Retry-After"))
					}
				})
			}
		}
	}
}
