// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type evidenceZeroCase struct {
	lane   WaveComputeLane
	method string
	target string
	v1     string
	body   string
}

var evidenceZeroCases = []evidenceZeroCase{
	{
		lane:   WaveLaneEvidenceAdmissionDecisions,
		method: http.MethodGet,
		target: "/api/v0/evidence/admission-decisions?domain=deployable_unit&scope_id=repo-pay&generation_id=gen-1",
		v1:     "/api/v1/evidence/admission-decisions?domain=deployable_unit&scope_id=repo-pay&generation_id=gen-1",
	},
	{
		lane:   WaveLaneEvidenceBundle,
		method: http.MethodGet,
		target: "/api/v0/evidence/bundle",
		v1:     "/api/v1/evidence/bundle",
	},
	{
		lane:   WaveLaneEvidenceRelationships,
		method: http.MethodGet,
		target: "/api/v0/evidence/relationships/rel-42",
		v1:     "/api/v1/evidence/relationships/rel-42",
	},
	{
		lane:   WaveLaneEvidenceCitations,
		method: http.MethodPost,
		target: "/api/v0/evidence/citations",
		v1:     "/api/v1/evidence/citations",
		body:   evidenceCitationValidBody(),
	},
}

// TestZeroCore_EvidenceClaim is the static AST zero-core proof for all four
// Wave 2B evidence routes (#221, #222, #223, #409): Server.serveWaveComputeLocalAs
// reaches zero core sinks.
func TestZeroCore_EvidenceClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/evidence/admission-decisions", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET /api/v0/evidence/bundle", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET /api/v0/evidence/relationships/{resolved_id}", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "POST /api/v0/evidence/citations", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

// TestEvidenceZeroCoreDefaultTransportAndRollback proves runtime zero-core
// execution on flag ON (http.DefaultTransport tripwire = 0, CoreCallCounter = 0,
// stub core hits = 0, via="native", outcome="local_ok", core_latency_ms=0) and
// flag-OFF rollback restores core forwarding. Not parallel: swaps DefaultTransport.
func TestEvidenceZeroCoreDefaultTransportAndRollback(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	pgMux, bundleMux := newEvidenceParityMuxes(t)

	var logBuf bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	srv := wireAllEvidenceLanes(NewServer(core.URL, skeletonTestKey).WithTelemetry(tel), pgMux, bundleMux)
	counter := InstallCoreCallCounter(srv)
	onHandler := srv.Handler(DefaultV0Sunset)

	localRequests := 0
	for _, tc := range evidenceZeroCases {
		for _, target := range []string{tc.target, tc.v1} {
			rec := httptest.NewRecorder()
			onHandler.ServeHTTP(rec, waveReq(tc.method, target, tc.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusOK {
				t.Fatalf("ON %s %s = %d %q, want 200", tc.method, target, rec.Code, rec.Body.String())
			}
			localRequests++
		}
		if tc.method == http.MethodGet {
			rec := httptest.NewRecorder()
			onHandler.ServeHTTP(rec, waveReq(http.MethodHead, tc.target, "", "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusOK {
				t.Fatalf("ON HEAD %s = %d, want 200", tc.target, rec.Code)
			}
			localRequests++
		}
	}

	if coreHits.Load() != 0 {
		t.Fatalf("flag ON core hits = %d, want 0", coreHits.Load())
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("DefaultTransport calls = %d, want 0", got)
	}
	counter.AssertZero(t, "evidence zero-core runtime")

	snap := tel.snapshot()
	fam := classifyFamily("/api/v0/evidence/bundle")
	if got := snap.dispatches[fam][viaNative][outcomeLocalOK]; got != uint64(localRequests) {
		t.Fatalf("dispatches[%s][native][local_ok] = %d, want %d", fam, got, localRequests)
	}
	if got := snap.authorizer[fam][decisionAllow]; got != uint64(localRequests) {
		t.Fatalf("authorizer[%s][allow] = %d, want %d", fam, got, localRequests)
	}

	// Verify every structured request log line reports via=native, outcome=local_ok, core_latency_ms=0.
	lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(lines) != localRequests {
		t.Fatalf("log lines = %d, want %d", len(lines), localRequests)
	}
	for i, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("line %d json: %v", i, err)
		}
		if entry["via"] != string(viaNative) || entry["outcome"] != string(outcomeLocalOK) || entry["core_latency_ms"] != float64(0) {
			t.Fatalf("line %d = %v, want via=native outcome=local_ok core_latency_ms=0", i, entry)
		}
	}

	// Restore DefaultTransport and verify flag-OFF rollback forwards all 4 routes to core.
	http.DefaultTransport = original
	offHandler := NewServer(core.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	for _, tc := range evidenceZeroCases {
		rec := httptest.NewRecorder()
		offHandler.ServeHTTP(rec, waveReq(tc.method, tc.target, tc.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Fatalf("OFF %s %s = %d %q, want 200 core forward", tc.method, tc.target, rec.Code, rec.Body.String())
		}
	}
	if coreHits.Load() != int64(len(evidenceZeroCases)) {
		t.Fatalf("OFF core hits = %d, want %d", coreHits.Load(), len(evidenceZeroCases))
	}
}

func TestEvidenceAuthMatrixAndFailClosed(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	var localHits atomic.Int64
	local := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		localHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})

	tel := NewTelemetry(nil)
	srv := wireAllEvidenceLanes(NewServer(core.URL, skeletonTestKey).WithTelemetry(tel), local, local)
	h := srv.Handler(DefaultV0Sunset)

	// 1. Keyless and junk cookie return 401 with zero core and zero local hits.
	for _, tc := range evidenceZeroCases {
		for _, cookie := range []string{"", "junk=1"} {
			req := waveReq(tc.method, tc.target, tc.body, "", "")
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s cookie=%q = %d, want 401", tc.lane, cookie, rec.Code)
			}
		}
	}
	if coreHits.Load() != 0 || localHits.Load() != 0 {
		t.Fatalf("after 401 checks: core=%d local=%d, want 0/0", coreHits.Load(), localHits.Load())
	}

	// 2. Foreign bearer and session cookies relay explicitly to core (zero local hits).
	for _, tc := range evidenceZeroCases {
		for _, req := range []*http.Request{
			waveReq(tc.method, tc.target, tc.body, "Bearer foreign-scoped-token", ""),
			func() *http.Request {
				r := waveReq(tc.method, tc.target, tc.body, "", "")
				r.Header.Set("Cookie", "eshu_session=opaque-session")
				return r
			}(),
			func() *http.Request {
				r := waveReq(tc.method, tc.target, tc.body, "", "")
				r.Header.Set("Cookie", "__Host-eshu_session=opaque-host-session")
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
				t.Fatalf("%s foreign relay = %d %q, want 200 core relay", tc.lane, rec.Code, rec.Body.String())
			}
		}
	}
	wantRelays := int64(3 * len(evidenceZeroCases))
	if localHits.Load() != 0 || coreHits.Load() != wantRelays {
		t.Fatalf("after foreign relays: local=%d core=%d, want 0/%d", localHits.Load(), coreHits.Load(), wantRelays)
	}

	// 3. Unready lanes fail closed local 503 (no Retry-After) with zero core/local hits.
	unreadySrv := NewServer(core.URL, skeletonTestKey)
	for _, tc := range evidenceZeroCases {
		unreadySrv.WithWaveCompute(tc.lane, true).WithWaveComputeHandler(tc.lane, local).WithWaveComputeReady(tc.lane, false)
	}
	unreadyH := unreadySrv.Handler(DefaultV0Sunset)
	for _, tc := range evidenceZeroCases {
		rec := httptest.NewRecorder()
		unreadyH.ServeHTTP(rec, waveReq(tc.method, tc.target, tc.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("unready %s = %d Retry-After=%q, want 503 with empty Retry-After", tc.lane, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	if localHits.Load() != 0 || coreHits.Load() != wantRelays {
		t.Fatalf("after unready 503: local=%d core=%d, want 0/%d", localHits.Load(), coreHits.Load(), wantRelays)
	}
}

func TestEvidenceBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	slow := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})

	tel := NewTelemetry(nil)
	srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(tel)
	for _, tc := range evidenceZeroCases {
		srv.WithWaveCompute(tc.lane, true).
			WithWaveComputeHandler(tc.lane, slow).
			WithWaveComputeReady(tc.lane, true).
			WithWaveComputeRequestBudget(tc.lane, 15*time.Millisecond)
	}
	h := srv.Handler(DefaultV0Sunset)

	for _, tc := range evidenceZeroCases {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(tc.method, tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s accept=%q: status = %d, want 503", tc.lane, accept, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != waveComputeBudgetRetryAfter {
				t.Fatalf("%s accept=%q: Retry-After = %q, want %q", tc.lane, accept, got, waveComputeBudgetRetryAfter)
			}
			if !strings.Contains(rec.Body.String(), `"reason":"timeout"`) {
				t.Fatalf("%s accept=%q: body = %s, want reason=timeout", tc.lane, accept, rec.Body.String())
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("budget expiry core hits = %d, want 0", coreHits.Load())
	}
	fam := classifyFamily("/api/v0/evidence/bundle")
	if got := tel.snapshot().dispatches[fam][viaNative][outcomeLocalRetryable]; got != uint64(2*len(evidenceZeroCases)) {
		t.Fatalf("local_retryable = %d, want %d", got, 2*len(evidenceZeroCases))
	}

	// Already-written response stays 200 without Retry-After even if context expires afterwards.
	writtenThenWait := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"partial":true}`)
		<-r.Context().Done()
	})
	srv.WithWaveComputeHandler(WaveLaneEvidenceBundle, writtenThenWait)
	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec, waveReq(http.MethodGet, "/api/v0/evidence/bundle", "", "Bearer "+skeletonTestKey, ""))
	if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("already-written = %d Retry-After=%q, want 200 and empty Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
}
