// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"sync/atomic"
	"testing"
)

// idleCloseCounter stands in for http.DefaultTransport and counts the
// CloseIdleConnections calls httptest.Server.Close makes on it.
type idleCloseCounter struct {
	http.RoundTripper
	closes atomic.Int32
}

// CloseIdleConnections records one process-wide idle close.
func (c *idleCloseCounter) CloseIdleConnections() { c.closes.Add(1) }

// TestLingerServerCleanupSkipsSecondClose pins the guard that keeps the
// helper from closing a server twice. Every httptest.Server.Close, even a
// repeat, calls http.DefaultTransport.CloseIdleConnections (the listener is
// only closed the first time, so the idle close is the only visible trace of
// a repeat), which can fail an in-flight bodyless DefaultTransport response
// in another test (eshu-hq/eshu-api#490). A test that closes its server
// explicitly must therefore cost exactly one idle close, with the cleanup
// adding none.
//
// Not parallel on purpose: it swaps the process-wide http.DefaultTransport,
// and Go runs every sequential test to completion before any parallel test
// resumes, so no other test closes a server while the counter is installed.
func TestLingerServerCleanupSkipsSecondClose(t *testing.T) {
	counter := &idleCloseCounter{RoundTripper: http.DefaultTransport}
	original := http.DefaultTransport
	http.DefaultTransport = counter
	t.Cleanup(func() { http.DefaultTransport = original })

	t.Run("closed by the test", func(t *testing.T) {
		srv := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		srv.Close()
	})
	if got := counter.closes.Load(); got != 1 {
		t.Fatalf("idle closes after an explicitly closed server = %d, want 1 (the cleanup must not close again)", got)
	}

	counter.closes.Store(0)
	t.Run("closed by cleanup", func(t *testing.T) {
		_ = newLingerServer(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	})
	if got := counter.closes.Load(); got != 1 {
		t.Fatalf("idle closes after an unclosed server = %d, want 1 (the cleanup must close it once)", got)
	}
}
