// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code quality-inspect lane telemetry and proof (satellite
// eshu-hq/eshu-api#389, epic #69): the budget expiry shape, the
// dispatch-outcome filing, and the P-READ proof. Shape mirrors the
// complexity lane (api/code_complexity_compute_test.go).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestCodeQualityInspectBudgetExpiryAnswersRetryable503 pins the
// 30 s budget divergence: a library that returns without writing
// after the request budget expired gets the retryable 503 carrying
// the quality-inspect fixed message (never an implicit empty
// 200), and files local_retryable_503. An already-expired parent
// context makes the budget expire deterministically.
func TestCodeQualityInspectBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	silent := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	tel := NewTelemetry(nil)
	srv, core, _ := qualityInspectLaneServer(t, silent, tel)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := qualityInspectRequest(codeQualityInspectPath, qualityInspectCanonicalBody, "").WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.serveCodeQualityInspectLocalAs(rec, req, true)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expiry = %d %q, want the lane retryable 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != codeFlowLocalBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, codeFlowLocalBudgetRetryAfter)
	}
	if body := rec.Body.String(); !strings.Contains(body, codeQualityInspectBudgetMessage) ||
		!strings.Contains(body, `"reason":"`+reasonTimeout+`"`) {
		t.Errorf("expiry body = %q, want the quality-inspect budget message with reason timeout", body)
	}
	if got := tel.snapshot().dispatches["code_scan"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("code_scan native local_retryable_503 = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeQualityInspectOnFilesLocalOutcome pins the telemetry
// filing: the ON success files local_ok on the native lane for the
// code_scan family (core latency 0 by construction of the local
// filing), never a core outcome.
func TestCodeQualityInspectOnFilesLocalOutcome(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	graph := &qualityInspectGraphFake{rows: qualityInspectRows}
	handler := qualityInspectHandler(t, graph)
	srv, _, _ := qualityInspectLaneServer(t, handler, tel)
	chain := qualityInspectLaneChain(srv, nil)
	rec := serveQualityInspect(chain, codeQualityInspectPath, qualityInspectCanonicalBody, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["code_scan"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_scan native local_ok = %d, want 1", got)
	}
	if got := snap.dispatches["code_scan"][viaNative][outcomeCoreOK]; got != 0 {
		t.Errorf("code_scan native core_ok = %d, want 0", got)
	}
}

// TestCodeQualityInspectProofRead is the P-READ proof for the
// quality-inspect lane: the shared-key ON success emits one
// (neo4j, read) span from the bounded inspect scan and every leg
// has zero core-origin calls.
func TestCodeQualityInspectProofRead(t *testing.T) {
	t.Parallel()

	graph := &qualityInspectGraphFake{rows: qualityInspectRows}
	handler := qualityInspectHandler(t, graph)
	srv, _, _ := qualityInspectLaneServer(t, handler, nil)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	chain := qualityInspectLaneChain(srv, rec)

	RunProof(t, chain, counter, rec, []ProofCase{
		{
			Name: "quality-inspect local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeQualityInspectPath, Credential: "valid", Body: qualityInspectCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "quality-inspect denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeQualityInspectPath, Credential: "missing", Body: qualityInspectCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeQualityInspectUnconfiguredMessageText pins the lane's own
// unconfigured-503 message text (not a sibling lane's).
func TestCodeQualityInspectUnconfiguredMessageText(t *testing.T) {
	t.Parallel()

	srv, _, _ := qualityInspectLaneServer(t, nil, nil)
	chain := qualityInspectLaneChain(srv, nil)
	rec := serveQualityInspect(chain, codeQualityInspectPath, qualityInspectCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code quality-inspect compute is not configured") {
		t.Errorf("no handler body = %q, want the quality-inspect unconfigured message", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "code complexity compute is not configured") ||
		strings.Contains(rec.Body.String(), "code-flow taint-path compute is not configured") {
		t.Errorf("no handler body carries a sibling lane message: %q", rec.Body.String())
	}
}

// TestCodeQualityInspectSharedPrincipalRequired pins that the lane
// injects core's shared principal before the library: the
// reference answer used for parity is built the same way.
func TestCodeQualityInspectSharedPrincipalRequired(t *testing.T) {
	t.Parallel()

	fake := &qualityInspectGraphFake{rows: qualityInspectRows}
	handler := qualityInspectHandler(t, fake)
	req := qualityInspectRequest(codeQualityInspectPath, qualityInspectCanonicalBody, "")
	req = req.WithContext(coreserve.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("direct mount with shared principal = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if got := fake.calls.Load(); got != 1 {
		t.Errorf("bounded reads = %d, want 1", got)
	}
}
