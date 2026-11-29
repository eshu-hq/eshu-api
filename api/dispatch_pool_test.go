// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Relay connection-pool ownership (Refs eshu-hq/eshu-api#490).
//
// The relay client must own its connection pool. When it shared
// http.DefaultTransport, any http.DefaultTransport.CloseIdleConnections
// call in the process tore down the relay's pooled connections. Every
// httptest.Server.Close makes that call, so parallel tests make it all
// the time. For a bodyless core answer (the 307 "redirect unfollowed"
// leg), net/http's readLoop puts the connection back in the idle pool
// before it hands the response to the waiting RoundTrip. A
// process-wide idle close in that window breaks the connection. The
// call then fails with "HTTP/1.x transport connection broken: http:
// CloseIdleConnections called", and forwardToCore answers the local
// 503 backend_unavailable (reason other) instead of relaying the
// core's 307. That was the intermittent native-503-versus-relay-307
// parity failure.

// TestDispatchPoolSurvivesProcessWideIdleClose pins the isolation
// deterministically. The relay answers one bodyless 307 and its
// connection goes idle. A process-wide DefaultTransport idle close,
// the call every httptest.Server.Close makes, must not reach that
// pooled connection: the next relay reuses it and opens nothing new.
// With the shared DefaultTransport the close kills the pooled
// connection, the second call dials again, and this test fails.
func TestDispatchPoolSurvivesProcessWideIdleClose(t *testing.T) {
	t.Parallel()

	var newConns atomic.Int64
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "/api/v0/auth/oidc/login")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	upstream.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			newConns.Add(1)
		}
	}
	upstream.Start()
	t.Cleanup(upstream.Close)

	handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	relay := func(step string) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v0/repositories"))
		if rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("%s: status = %d, want 307 relayed (body %q)", step, rec.Code, rec.Body.String())
		}
	}

	relay("first relay")
	if got := newConns.Load(); got != 1 {
		t.Fatalf("connections after first relay = %d, want 1", got)
	}

	// Exactly what httptest.Server.Close does for every parallel test.
	defaultTransport, ok := http.DefaultTransport.(interface{ CloseIdleConnections() })
	if !ok {
		t.Fatalf("http.DefaultTransport %T has no CloseIdleConnections", http.DefaultTransport)
	}
	defaultTransport.CloseIdleConnections()

	relay("second relay")
	if got := newConns.Load(); got != 1 {
		t.Fatalf("connections after process-wide idle close = %d, want 1 (relay pool must not be shared with http.DefaultTransport)", got)
	}
}
