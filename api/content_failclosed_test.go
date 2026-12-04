// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Wave-2 Content fail-closed branches (Refs eshu-hq/eshu#9669, D13
// tracker eshu-hq/eshu#10491, satellite eshu-hq/eshu-api#72). The
// zero-hit blocks in content_terminate.go are all fail-closed guards:
// nil core origin and empty configured key must answer locally without
// touching core. These tests pin those guards and the unreachable deny
// branch so the coverage floor holds as the wave grows.

// TestContentPointReadsTerminatedAs_NilCore503 pins that a native
// route with no core origin answers permanent 503 with zero core
// contact.
func TestContentPointReadsTerminatedAs_NilCore503(t *testing.T) {
	t.Parallel()

	srv := NewServer("", skeletonTestKey)
	req := httptest.NewRequest(http.MethodPost, contentFilesReadPath, strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	srv.serveContentTerminatedAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("nil core status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil core Retry-After = %q, want empty (permanent, never retry)", rec.Header().Get("Retry-After"))
	}
}

// TestContentPointReadsTerminatedAs_Deny403 pins the unreachable deny
// branch: with allScopes false the terminated reader files the denied
// outcome on the native lane and never dispatches, even with a core
// configured (no request leaves dest).
func TestContentPointReadsTerminatedAs_Deny403(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://127.0.0.1:1", skeletonTestKey)
	req := httptest.NewRequest(http.MethodPost, contentFilesLinesPath, strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	srv.serveContentTerminatedAs(rec, req, false)
	if rec.Code != http.StatusForbidden {
		t.Errorf("deny status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

// TestContentPointReadsGate_EmptyKey401 pins that an empty configured
// key fails closed like RequireAuth: every request gets the standing
// 401 with zero core contact.
func TestContentPointReadsGate_EmptyKey401(t *testing.T) {
	t.Parallel()

	srv := NewServer("", "")
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("next handler ran with empty configured key")
	})
	req := httptest.NewRequest(http.MethodPost, contentEntitiesReadPath, strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	rec := httptest.NewRecorder()
	srv.contentReadGate(next).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("empty key status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

// TestContentPointReadsRelayExplicit_NilCore503 pins that the explicit
// relay with no core origin answers permanent 503 with zero core
// contact.
func TestContentPointReadsRelayExplicit_NilCore503(t *testing.T) {
	t.Parallel()

	srv := NewServer("", skeletonTestKey)
	req := httptest.NewRequest(http.MethodPost, contentFilesReadPath, strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	srv.contentRelayExplicit(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("nil core relay status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil core relay Retry-After = %q, want empty (permanent, never retry)", rec.Header().Get("Retry-After"))
	}
}

// TestContentWaveGatesEmptyKey401EveryRoute pins what a boot with no
// shared key serves: with every content flag on and no library, all
// seven routes (exact and trailing-slash) answer the wave gate's 401
// to every credential class, with zero core calls. No route answers the
// local 503 and none forwards, flipped or not.
func TestContentWaveGatesEmptyKey401EveryRoute(t *testing.T) {
	t.Parallel()

	credentials := map[string][2]string{
		"bearer":         {"Authorization", "Bearer " + skeletonTestKey},
		"session cookie": {"Cookie", "eshu_session=sess_123"},
		"none":           {},
	}
	core := &stubCore{t: t, status: http.StatusOK, body: `{"from":"core"}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, "").WithContentComputeFlags(contentEnvOf(allContentFlagsOn()))
	handler := srv.Handler(DefaultV0Sunset)

	for _, route := range contentComputeRoutes {
		for _, path := range []string{route.path, route.path + "/"} {
			for name, header := range credentials {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"repo_id":"r"}`))
				if header[0] != "" {
					req.Header.Set(header[0], header[1])
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusUnauthorized || core.hits != 0 {
					t.Fatalf("%s %s: status %d core %d, want 401 with zero core calls", path, name, rec.Code, core.hits)
				}
			}
		}
	}
}
