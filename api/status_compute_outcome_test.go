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

// TestStatusLocalAsNeedsStoreGate pins both sides of the
// needsStore=true half of the store gate in serveStatusLocalAs
// (reviewd P3, PR #652): not-ready answers the local 503 without
// touching the library, ready hands the request to the library and
// its answer passes through. This branch already behaves this way;
// the test pins it directly so a later leaf wiring needsStore=true
// cannot silently reach a DB-nil mux.
func TestStatusLocalAsNeedsStoreGate(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("http://core.invalid", skeletonTestKey).WithStatusCompute(true).WithStatusLibrary(library)

	// Not ready (zero value): local 503, library untouched.
	rec := httptest.NewRecorder()
	srv.serveStatusLocalAs(rec, authedRequest(http.MethodGet, "/api/v0/status/ingesters"), true, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("not-ready = %d, want the local 503", rec.Code)
	}
	if got := library.callCount(); got != 0 {
		t.Fatalf("not-ready library calls = %d, want 0", got)
	}

	// Ready: the library answers and its body passes through.
	srv.WithStatusStoreReady(true)
	rec = httptest.NewRecorder()
	srv.serveStatusLocalAs(rec, authedRequest(http.MethodGet, "/api/v0/status/ingesters"), true, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("ready = %d, want the library 200", rec.Code)
	}
	if got := library.callCount(); got != 1 {
		t.Fatalf("ready library calls = %d, want 1", got)
	}
	if got := rec.Body.String(); got != `{"local":true}` {
		t.Fatalf("ready body = %q, want the library answer verbatim", got)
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
