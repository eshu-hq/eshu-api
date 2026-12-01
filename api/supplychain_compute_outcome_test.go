// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Direct-call outcome filing for the supply-chain lane (eshu-hq/eshu-api
// #311, epic #69): the dispatch outcome filed from the answer actually
// written when the request carries no dispatch note (outside the
// instrumented chain), in both negotiated shapes, and the status
// writer's Unwrap. Mirrors the admin-mutation direct-call leg
// (TestAdminMutationDirectCallFilesDispatch).

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// retryableSupplyLibrary answers every input with a 503 carrying
// Retry-After, so the dispatch filing leg proves the retryable split
// without a budget expiry.
type retryableSupplyLibrary struct{}

func (retryableSupplyLibrary) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Retry-After", "1")
	w.WriteHeader(http.StatusServiceUnavailable)
}

// TestSupplyChainDirectCallFilesDispatchWithoutNote pins the
// telemetry fallback in fileSupplyChainOutcome: a bare request (no
// dispatch record) files from the real answer — a Retry-After 503
// files local_retryable_503, a 200 files local_ok — with zero core
// contact.
func TestSupplyChainDirectCallFilesDispatchWithoutNote(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).WithSupplyChainCompute(true)

	srv.WithSupplyChainLibrary(retryableSupplyLibrary{})
	rec := httptest.NewRecorder()
	srv.serveSupplyChainScannerLocalAs(rec, authedRequest(http.MethodGet, scannerContractTarget), true)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("retryable = %d Retry-After %q, want the lane 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}

	srv.WithSupplyChainLibrary(&countingLibrary{body: `{"local":true}`})
	rec = httptest.NewRecorder()
	srv.serveSupplyChainScannerLocalAs(rec, authedRequest(http.MethodGet, scannerContractTarget), true)
	if rec.Code != http.StatusOK {
		t.Fatalf("ok = %d, want the local 200", rec.Code)
	}

	snap := tel.snapshot()
	if got := snap.dispatches["supply_chain"]["native"][outcomeLocalRetryable]; got != 1 {
		t.Errorf("retryable rows = %v, want 1 native local_retryable_503", snap.dispatches["supply_chain"])
	}
	if got := snap.dispatches["supply_chain"]["native"][outcomeLocalOK]; got != 1 {
		t.Errorf("ok rows = %v, want 1 native local_ok", snap.dispatches["supply_chain"])
	}
}

// TestSupplyChainStatusWriterUnwrap pins that the status writer
// exposes the client writer, so http.ResponseController operations
// (Flush) pass through to the real connection.
func TestSupplyChainStatusWriterUnwrap(t *testing.T) {
	t.Parallel()

	under := httptest.NewRecorder()
	sw := &supplyChainStatusWriter{ResponseWriter: under}
	if sw.Unwrap() != under {
		t.Fatal("Unwrap must return the wrapped writer")
	}
	if err := http.NewResponseController(sw).Flush(); err != nil || !under.Flushed {
		t.Fatalf("flush through Unwrap: err %v, flushed %v", err, under.Flushed)
	}
}
