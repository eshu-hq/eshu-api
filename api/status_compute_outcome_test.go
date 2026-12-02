// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Direct-call outcome filing for the status lane (eshu-hq/eshu-api
// #289, epic #69): the dispatch outcome filed from the answer
// actually written when the request carries no dispatch note
// (outside the instrumented chain), and the status writer's
// Unwrap. Mirrors the supply-chain direct-call leg
// (TestSupplyChainDirectCallFilesDispatchWithoutNote).

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// retryableStatusLibrary answers every input with a 503 carrying
// Retry-After, so the dispatch filing leg proves the retryable
// split without a budget expiry.
type retryableStatusLibrary struct{}

func (retryableStatusLibrary) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Retry-After", "1")
	w.WriteHeader(http.StatusServiceUnavailable)
}

// plainStatusLibrary answers every input with a bare 503, so the
// dispatch filing leg proves the non-retryable split.
type plainStatusLibrary struct{}

func (plainStatusLibrary) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusServiceUnavailable)
}

// TestStatusDirectCallFilesDispatchWithoutNote pins the telemetry
// fallback in fileStatusOutcome: a bare request (no dispatch
// record) files from the real answer — a Retry-After 503 files
// local_retryable_503, a bare 503 files local_503, a 200 files
// local_ok.
func TestStatusDirectCallFilesDispatchWithoutNote(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).WithStatusCompute(true)

	srv.WithStatusLibrary(retryableStatusLibrary{})
	rec := httptest.NewRecorder()
	srv.serveStatusIngestersLocalAs(rec, authedRequest(http.MethodGet, "/api/v0/status/ingesters"), true)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("retryable = %d Retry-After %q, want the lane 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}

	srv.WithStatusLibrary(plainStatusLibrary{})
	rec = httptest.NewRecorder()
	srv.serveStatusIngestersLocalAs(rec, authedRequest(http.MethodGet, "/api/v0/status/ingesters"), true)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("plain = %d Retry-After %q, want the bare lane 503", rec.Code, rec.Header().Get("Retry-After"))
	}

	srv.WithStatusLibrary(&countingLibrary{body: `{"local":true}`})
	rec = httptest.NewRecorder()
	srv.serveStatusIngestersLocalAs(rec, authedRequest(http.MethodGet, "/api/v0/status/ingesters"), true)
	if rec.Code != http.StatusOK {
		t.Fatalf("ok = %d, want the local 200", rec.Code)
	}

	snap := tel.snapshot()
	if got := snap.dispatches["status"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("retryable rows = %v, want 1 native local_retryable_503", snap.dispatches["status"])
	}
	if got := snap.dispatches["status"][viaNative][outcomeLocal503]; got != 1 {
		t.Errorf("plain rows = %v, want 1 native local_503", snap.dispatches["status"])
	}
	if got := snap.dispatches["status"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("ok rows = %v, want 1 native local_ok", snap.dispatches["status"])
	}
}

// TestStatusStatusWriterUnwrap pins that the status writer exposes
// the client writer, so http.ResponseController operations
// (Flush) pass through to the real connection.
func TestStatusStatusWriterUnwrap(t *testing.T) {
	t.Parallel()

	under := httptest.NewRecorder()
	sw := &statusStatusWriter{ResponseWriter: under}
	if sw.Unwrap() != under {
		t.Fatal("Unwrap must return the wrapped writer")
	}
	if err := http.NewResponseController(sw).Flush(); err != nil || !under.Flushed {
		t.Fatalf("flush through Unwrap: err %v, flushed %v", err, under.Flushed)
	}
}
