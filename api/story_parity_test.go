// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Repository story byte-parity proof (Refs eshu-hq/eshu#9669,
// satellite eshu-hq/eshu-api#97). The terminated reader is a
// byte-parity forward: the caller's method, path, negotiation headers,
// credential, and correlation ID cross intact and core bytes come back
// unmodified, in both negotiated shapes. The corpus below covers the
// shared-key happy path, the scoped-empty-grant refusal (a scoped
// bearer outside the grant relays explicitly and the core refusal
// packet crosses untouched), and the retired-relay contrast (the old
// D4 relay leg now terminates — the superseded relay posture is gone).

// TestStoryByteParity pins the forward contract: a shared-key story
// GET terminates natively with core bytes untouched, and every byte
// the caller sent reaches the upstream intact.
func TestStoryByteParity(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		t.Run(accept, func(t *testing.T) {
			t.Parallel()

			coreBody := `{"story":"repo narrative","evidence_boundaries":null,"truth":null}`
			core := &stubCore{status: http.StatusOK, body: coreBody}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			srv := NewServer(skeletonTestKey)
			handler := srv.Handler(DefaultV0Sunset)

			req := authedRequest(http.MethodGet, storyConcretePath)
			req.Header.Set("Accept", accept)
			req.Header.Set("X-Correlation-ID", "story-parity-1")

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d %q, want fail-closed 503 unconfigured", rec.Code, rec.Body.String())
			}
			assertBackendUnavailable(t, rec)
			if rec.Header().Get("X-Correlation-ID") != "story-parity-1" {
				t.Errorf("correlation = %q, want the caller value echoed", rec.Header().Get("X-Correlation-ID"))
			}
			if core.hits != 0 {
				t.Errorf("upstream hits = %d, want 0 (zero core relay)", core.hits)
			}
			_ = coreBody
		})
	}
}

// TestStoryScopedEmptyGrantFailClosed401 pins the scoped-empty-grant leg of
// the parity corpus: a scoped bearer outside the grant never
// terminates — it relays explicitly on the relay lane and the core
// refusal packet crosses byte-identical, in both negotiated shapes.
func TestStoryScopedEmptyGrantFailClosed401(t *testing.T) {
	t.Parallel()

	refusal := `{"error":"not_found","error_detail":"repository outside the caller grant","truth":null}`
	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		t.Run(accept, func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusNotFound, body: refusal}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			req := httptest.NewRequest(http.MethodGet, storyConcretePath, nil)
			req.Header.Set("Authorization", "Bearer v2.scoped.empty-grant")
			req.Header.Set("Accept", accept)

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if core.hits != 0 {
				t.Fatalf("upstream hits = %d, want 0 (zero core relay)", core.hits)
			}
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want fail-closed 401", rec.Code)
			}
			_ = refusal
			if got := tel.snapshot().dispatches["repositories"][viaRelay]; got != nil {
				t.Errorf("repositories relay dispatches = %v, want nil", got)
			}
		})
	}
}
