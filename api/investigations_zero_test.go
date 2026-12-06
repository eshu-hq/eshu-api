// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type investigationsZeroCase struct {
	name   string
	lane   WaveComputeLane
	target string
}

var investigationsZeroCases = []investigationsZeroCase{
	{"deployable_unit", WaveLaneInvestigationsDeployableUnit, "/api/v0/investigations/deployable-unit/packet?scope_id=scope-1&generation_id=gen-1"},
	{"drift", WaveLaneInvestigationsDrift, "/api/v0/investigations/drift/packet?scope_id=aws-account-1"},
	{"services", WaveLaneInvestigationsServices, "/api/v0/investigations/services/payments"},
	{"supply_chain_impact", WaveLaneInvestigationsSupplyChainImpact, "/api/v0/investigations/supply-chain/impact/packet?finding_id=finding-1"},
}

// TestZeroCore_InvestigationsClaim is the static AST zero-core proof for
// #240, #241, #242, and #243: Server.serveWaveComputeLocalAs reaches zero
// core sinks.
func TestZeroCore_InvestigationsClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/investigations/deployable-unit/packet", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET /api/v0/investigations/drift/packet", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET /api/v0/investigations/services/{service_name}", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET /api/v0/investigations/supply-chain/impact/packet", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

func TestInvestigationsAuthMatrixAndCredentials(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	var localHits atomic.Int64
	local := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		localHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})
	h := wireAllInvestigationsLanes(NewServer(core.URL, skeletonTestKey), true, local).Handler(DefaultV0Sunset)

	// 1. Keyless and junk cookie answer 401 locally with zero core and zero local hits.
	for _, tc := range investigationsZeroCases {
		for _, cookie := range []string{"", "theme=dark"} {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s cookie=%q: status = %d, want 401", tc.name, cookie, rec.Code)
			}
		}
	}
	if coreHits.Load() != 0 || localHits.Load() != 0 {
		t.Fatalf("after keyless/junk: coreHits=%d localHits=%d, want 0/0", coreHits.Load(), localHits.Load())
	}

	// 2. Empty server apiKey returns 401 locally with zero core and zero local hits.
	emptyH := wireAllInvestigationsLanes(NewServer(core.URL, ""), true, local).Handler(DefaultV0Sunset)
	for _, tc := range investigationsZeroCases {
		rec := httptest.NewRecorder()
		emptyH.ServeHTTP(rec, authedRequest(http.MethodGet, tc.target))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s empty apiKey: status = %d, want 401", tc.name, rec.Code)
		}
	}
	if coreHits.Load() != 0 || localHits.Load() != 0 {
		t.Fatalf("after empty apiKey: coreHits=%d localHits=%d, want 0/0", coreHits.Load(), localHits.Load())
	}

	// 3. Foreign bearer and session cookie explicitly relay to core (local handler untouched).
	for _, tc := range investigationsZeroCases {
		reqScoped := httptest.NewRequest(http.MethodGet, tc.target, nil)
		reqScoped.Header.Set("Authorization", "Bearer sc_foreign_token")
		recScoped := httptest.NewRecorder()
		h.ServeHTTP(recScoped, reqScoped)
		if recScoped.Code != http.StatusOK || !strings.Contains(recScoped.Body.String(), `"relayed":true`) {
			t.Errorf("%s foreign bearer: status=%d body=%q, want core relay", tc.name, recScoped.Code, recScoped.Body.String())
		}

		reqCookie := httptest.NewRequest(http.MethodGet, tc.target, nil)
		reqCookie.Header.Set("Cookie", "eshu_session=opaque-session")
		recCookie := httptest.NewRecorder()
		h.ServeHTTP(recCookie, reqCookie)
		if recCookie.Code != http.StatusOK || !strings.Contains(recCookie.Body.String(), `"relayed":true`) {
			t.Errorf("%s session cookie: status=%d body=%q, want core relay", tc.name, recCookie.Code, recCookie.Body.String())
		}
	}
	wantRelays := int64(2 * len(investigationsZeroCases))
	if localHits.Load() != 0 || coreHits.Load() != wantRelays {
		t.Fatalf("after foreign creds: localHits=%d coreHits=%d, want 0/%d", localHits.Load(), coreHits.Load(), wantRelays)
	}
}

func TestInvestigationsBudgetExpiryRetryable503(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	slowLib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	srv := wireAllInvestigationsLanes(NewServer(core.URL, skeletonTestKey), true, slowLib)
	for _, tc := range investigationsZeroCases {
		srv.WithWaveComputeRequestBudget(tc.lane, 15*time.Millisecond)
	}
	h := srv.Handler(DefaultV0Sunset)

	for _, tc := range investigationsZeroCases {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveInvestigationsRequest(h, http.MethodGet, tc.target, accept)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s accept=%q: status = %d, want 503", tc.name, accept, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != waveComputeBudgetRetryAfter {
				t.Errorf("%s accept=%q: Retry-After = %q, want %q", tc.name, accept, got, waveComputeBudgetRetryAfter)
			}
			if !strings.Contains(rec.Body.String(), `"reason":"timeout"`) {
				t.Errorf("%s accept=%q: body = %q, want reason=timeout", tc.name, accept, rec.Body.String())
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("budget expiry contacted core: hits=%d", coreHits.Load())
	}

	// Already-written response stays 200 without Retry-After even if budget expires after write.
	writtenThenWait := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"partial":true}`)
		<-r.Context().Done()
	})
	srvWritten := wireAllInvestigationsLanes(NewServer(core.URL, skeletonTestKey), true, writtenThenWait)
	for _, tc := range investigationsZeroCases {
		srvWritten.WithWaveComputeRequestBudget(tc.lane, 15*time.Millisecond)
	}
	rec := serveInvestigationsRequest(srvWritten.Handler(DefaultV0Sunset), http.MethodGet, investigationsZeroCases[0].target, "")
	if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("already-written status=%d Retry-After=%q, want 200 and empty Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
}

// TestInvestigationsZeroCoreDefaultTransportTripwire proves that flag ON
// makes zero http.DefaultTransport calls and zero core hits across v0, v1,
// HEAD, and unready-503 paths, while flag OFF forwards to core.
// Not parallel: swaps http.DefaultTransport.
func TestInvestigationsZeroCoreDefaultTransportTripwire(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	local := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Deadline(); !ok {
			t.Errorf("%s: missing WaveComputeRequestBudget deadline", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, `{"local":true}`)
		}
	})

	onH := wireAllInvestigationsLanes(NewServer(core.URL, skeletonTestKey), true, local).Handler(DefaultV0Sunset)
	for _, tc := range investigationsZeroCases {
		v1Target := strings.Replace(tc.target, "/api/v0/", "/api/v1/", 1)
		for _, req := range []*http.Request{
			authedRequest(http.MethodGet, tc.target).WithContext(context.Background()),
			authedRequest(http.MethodGet, v1Target).WithContext(context.Background()),
			authedRequest(http.MethodHead, tc.target).WithContext(context.Background()),
		} {
			rec := httptest.NewRecorder()
			onH.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("ON %s %s = %d, want 200", req.Method, req.URL.RequestURI(), rec.Code)
			}
		}
	}

	// Unready fails closed 503 with no Retry-After and zero core / DefaultTransport calls.
	unreadySrv := NewServer(core.URL, skeletonTestKey)
	for _, tc := range investigationsZeroCases {
		unreadySrv.WithWaveCompute(tc.lane, true).
			WithWaveComputeHandler(tc.lane, local).
			WithWaveComputeReady(tc.lane, false)
	}
	unreadyH := unreadySrv.Handler(DefaultV0Sunset)
	for _, tc := range investigationsZeroCases {
		rec := serveInvestigationsRequest(unreadyH, http.MethodGet, tc.target, "")
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Errorf("unready %s = (%d, Retry-After=%q), want 503 without Retry-After", tc.name, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	if coreHits.Load() != 0 || tripwire.calls.Load() != 0 {
		t.Fatalf("ON/unready contacted core: coreHits=%d defaultTransport=%d, want 0/0", coreHits.Load(), tripwire.calls.Load())
	}

	// Restore transport and confirm flag OFF forwards all four to core.
	http.DefaultTransport = orig
	offH := wireAllInvestigationsLanes(NewServer(core.URL, skeletonTestKey), false, local).Handler(DefaultV0Sunset)
	for _, tc := range investigationsZeroCases {
		rec := serveInvestigationsRequest(offH, http.MethodGet, tc.target, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("OFF %s = %d %q, want core forward", tc.name, rec.Code, rec.Body.String())
		}
	}
	if coreHits.Load() != int64(len(investigationsZeroCases)) {
		t.Fatalf("OFF coreHits = %d, want %d", coreHits.Load(), len(investigationsZeroCases))
	}
}
