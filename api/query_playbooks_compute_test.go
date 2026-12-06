// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	queryPlaybooksPath          = "/api/v0/query-playbooks"
	queryPlaybooksV1Path        = "/api/v1/query-playbooks"
	queryPlaybooksResolvePath   = "/api/v0/query-playbooks/resolve"
	queryPlaybooksResolveV1Path = "/api/v1/query-playbooks/resolve"
)

func newQueryPlaybooksCoreMux(t testing.TB) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		GraphVerify:               nil,
		GraphDriven:               false,
		GraphBackend:              "",
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux(query-playbooks storeless): %v", err)
	}
	return mux
}

func newQueryPlaybooksServer(coreURL, apiKey string, on bool, h http.Handler, tel *Telemetry) *Server {
	srv := NewServer(coreURL, apiKey)
	if tel != nil {
		srv.WithTelemetry(tel)
	}
	return srv.
		WithWaveCompute(WaveLaneQueryPlaybooks, on).
		WithWaveComputeHandler(WaveLaneQueryPlaybooks, h).
		WithWaveComputeReady(WaveLaneQueryPlaybooks, h != nil).
		WithWaveCompute(WaveLaneQueryPlaybooksResolve, on).
		WithWaveComputeHandler(WaveLaneQueryPlaybooksResolve, h).
		WithWaveComputeReady(WaveLaneQueryPlaybooksResolve, h != nil)
}

// TestZeroCore_QueryPlaybooksClaim is Layer 1 (static AST census):
// Server.serveWaveComputeLocalAs reaches no core sink for either
// query-playbooks route under the shared-key credential class.
func TestZeroCore_QueryPlaybooksClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{
			Pattern:    "GET /api/v0/query-playbooks",
			Handler:    "Server.serveWaveComputeLocalAs",
			Credential: "shared-key",
		},
		{
			Pattern:    "POST /api/v0/query-playbooks/resolve",
			Handler:    "Server.serveWaveComputeLocalAs",
			Credential: "shared-key",
		},
	})
}

// TestQueryPlaybooksZeroCoreTripwireAndPositiveControl proves Layers 2-4:
//   - Layer 2: http.DefaultTransport tripwire stays at 0 on flag-ON serve and 401.
//   - Layer 3: InstallCoreCallCounter == 0 and screaming core untouched.
//   - Layer 4: positive control proves the same counter increments on foreign relay.
//
// Not parallel: swaps http.DefaultTransport.
func TestQueryPlaybooksZeroCoreTripwireAndPositiveControl(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	screamCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("flag-ON query-playbooks hit screaming core: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(screamCore.Close)

	mux := newQueryPlaybooksCoreMux(t)
	srv := newQueryPlaybooksServer(screamCore.URL, skeletonTestKey, true, mux, NewTelemetry(nil))
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	pb := discoverRealPlaybook(t, handler)
	validBody := pb.validResolveBody(t, false)

	for _, tc := range []struct {
		method, target, body, auth string
		wantCode                   int
	}{
		{http.MethodGet, queryPlaybooksPath, "", "Bearer " + skeletonTestKey, http.StatusOK},
		{http.MethodGet, queryPlaybooksV1Path + "?limit=5&offset=0&view=full", "", "Bearer " + skeletonTestKey, http.StatusOK},
		{http.MethodGet, queryPlaybooksPath + "?limit=0", "", "Bearer " + skeletonTestKey, http.StatusBadRequest},
		{http.MethodGet, queryPlaybooksPath + "/", "", "Bearer " + skeletonTestKey, http.StatusNotFound},
		{http.MethodPost, queryPlaybooksResolvePath, validBody, "Bearer " + skeletonTestKey, http.StatusOK},
		{http.MethodPost, queryPlaybooksResolveV1Path, validBody, "Bearer " + skeletonTestKey, http.StatusOK},
		{http.MethodPost, queryPlaybooksResolvePath, `{"playbook_id":"no_such_playbook"}`, "Bearer " + skeletonTestKey, http.StatusNotFound},
		{http.MethodPost, queryPlaybooksResolvePath + "/", validBody, "Bearer " + skeletonTestKey, http.StatusNotFound},
		{http.MethodGet, queryPlaybooksPath, "", "", http.StatusUnauthorized},
		{http.MethodPost, queryPlaybooksResolvePath, validBody, "", http.StatusUnauthorized},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, waveReq(tc.method, tc.target, tc.body, tc.auth, ""))
		if rec.Code != tc.wantCode {
			t.Fatalf("%s %s = %d %q, want %d", tc.method, tc.target, rec.Code, rec.Body.String(), tc.wantCode)
		}
		counter.AssertZero(t, tc.method+" "+tc.target)
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s %s: DefaultTransport calls = %d, want 0", tc.method, tc.target, got)
		}
	}

	// Layer 4 positive control: restore DefaultTransport and verify foreign bearer relays and increments CoreCallCounter.
	http.DefaultTransport = original
	relayCore, relayHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	posSrv := newQueryPlaybooksServer(relayCore.URL, skeletonTestKey, true, mux, NewTelemetry(nil))
	posCounter := InstallCoreCallCounter(posSrv)
	posH := posSrv.Handler(DefaultV0Sunset)

	for i, tc := range []struct{ method, path, body string }{
		{http.MethodGet, queryPlaybooksPath, ""},
		{http.MethodPost, queryPlaybooksResolvePath, validBody},
	} {
		rec := httptest.NewRecorder()
		posH.ServeHTTP(rec, waveReq(tc.method, tc.path, tc.body, "Bearer foreign-scoped-token", ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Fatalf("positive control %s %s = %d %q, want 200 relay", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if posCounter.Calls() != i+1 || relayHits.Load() != int64(i+1) {
			t.Fatalf("positive control counter=%d hits=%d, want %d", posCounter.Calls(), relayHits.Load(), i+1)
		}
	}
}

func TestQueryPlaybooksAuthMatrixAndRelayPreservation(t *testing.T) {
	t.Parallel()

	relayCore, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	tel := NewTelemetry(nil)
	localH := &countingLibrary{body: `{"local":true}`}
	srv := newQueryPlaybooksServer(relayCore.URL, skeletonTestKey, true, localH, tel)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	routes := []struct {
		lane   WaveComputeLane
		method string
		path   string
		body   string
	}{
		{WaveLaneQueryPlaybooks, http.MethodGet, queryPlaybooksPath, ""},
		{WaveLaneQueryPlaybooksResolve, http.MethodPost, queryPlaybooksResolvePath, `{"playbook_id":"service_story_citation"}`},
	}

	// 1. Keyless, junk cookie, CSRF-only cookie -> local 401 with 0 core calls.
	for _, rt := range routes {
		for _, hdr := range []map[string]string{
			nil,
			{"Cookie": "junk=1"},
			{"Cookie": "eshu_csrf=tok123"},
			{"Cookie": "tracking=abc"},
		} {
			req := waveReq(rt.method, rt.path, rt.body, "", "")
			for k, v := range hdr {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthed %s %s (%v) = %d, want 401", rt.method, rt.path, hdr, rec.Code)
			}
		}
	}
	if coreHits.Load() != 0 || localH.callCount() != 0 {
		t.Fatalf("after 401s coreHits=%d local=%d, want 0/0", coreHits.Load(), localH.callCount())
	}
	counter.AssertZero(t, "query-playbooks 401 matrix")

	// 2. Empty apiKey -> local 401 with 0 core calls.
	emptySrv := newQueryPlaybooksServer(relayCore.URL, "", true, localH, nil)
	emptyCounter := InstallCoreCallCounter(emptySrv)
	emptyH := emptySrv.Handler(DefaultV0Sunset)
	for _, rt := range routes {
		for _, auth := range []string{"", "Bearer " + skeletonTestKey} {
			rec := httptest.NewRecorder()
			emptyH.ServeHTTP(rec, waveReq(rt.method, rt.path, rt.body, auth, ""))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("empty apiKey %s %s auth=%q = %d, want 401", rt.method, rt.path, auth, rec.Code)
			}
		}
	}
	emptyCounter.AssertZero(t, "query-playbooks empty apiKey")

	// 3. Authorizer deny branch -> 403 with 0 core calls.
	for _, rt := range routes {
		denyRec := httptest.NewRecorder()
		idx := mustWaveComputeLaneIndex(rt.lane)
		srv.serveWaveComputeLocalAs(denyRec, waveReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""), false, idx, authorizeD4SharedKey, d4FamilyDenyMessage)
		if denyRec.Code != http.StatusForbidden || !strings.Contains(denyRec.Body.String(), d4FamilyDenyMessage) {
			t.Fatalf("deny %s = %d %q, want 403 %q", rt.lane, denyRec.Code, denyRec.Body.String(), d4FamilyDenyMessage)
		}
	}

	// 4. Foreign bearer and session cookies relay explicitly on viaRelay with local handler untouched.
	relayCreds := []map[string]string{
		{"Authorization": "Bearer foreign-scoped-token"},
		{"Authorization": "Bearer wrong-key"},
		{"Cookie": "eshu_session=sess_1"},
		{"Cookie": "__Host-eshu_session=secure_1"},
	}
	for _, rt := range routes {
		for _, hdr := range relayCreds {
			req := waveReq(rt.method, rt.path, rt.body, "", "")
			for k, v := range hdr {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
				t.Fatalf("relay %s %s (%v) = %d %q, want 200 core relay", rt.method, rt.path, hdr, rec.Code, rec.Body.String())
			}
		}
	}
	wantRelay := len(routes) * len(relayCreds)
	if coreHits.Load() != int64(wantRelay) || counter.Calls() != wantRelay || localH.callCount() != 0 {
		t.Fatalf("relay coreHits=%d counter=%d local=%d, want %d/%d/0", coreHits.Load(), counter.Calls(), localH.callCount(), wantRelay, wantRelay)
	}
	snap := tel.snapshot()
	if got := snap.dispatches["playbooks"][viaRelay][outcomeCoreOK]; got != uint64(wantRelay) {
		t.Errorf("playbooks viaRelay core_ok = %d, want %d", got, wantRelay)
	}
	if got := snap.authorizer["playbooks"][decisionDeny]; got != 2 {
		t.Errorf("playbooks authorizer deny = %d, want 2", got)
	}
}

func TestQueryPlaybooksFlagOffRollbackAndFailClosed503(t *testing.T) {
	t.Parallel()

	routes := []struct {
		lane   WaveComputeLane
		method string
		path   string
		body   string
	}{
		{WaveLaneQueryPlaybooks, http.MethodGet, queryPlaybooksPath, ""},
		{WaveLaneQueryPlaybooksResolve, http.MethodPost, queryPlaybooksResolvePath, `{"playbook_id":"service_story_citation"}`},
	}

	t.Run("flag OFF forwards byte-identically and never calls local handler", func(t *testing.T) {
		t.Parallel()
		core, coreHits := newTripwireCore(t, http.StatusOK, `{"from":"core"}`)
		localH := &countingLibrary{body: `{"from":"local"}`}
		tel := NewTelemetry(nil)
		srv := newQueryPlaybooksServer(core.URL, skeletonTestKey, false, localH, tel)
		h := srv.Handler(DefaultV0Sunset)

		for _, rt := range routes {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusOK || rec.Body.String() != `{"from":"core"}` {
				t.Fatalf("OFF %s %s = %d %q, want 200 core forward", rt.method, rt.path, rec.Code, rec.Body.String())
			}
		}
		if coreHits.Load() != 2 || localH.callCount() != 0 {
			t.Fatalf("OFF coreHits=%d local=%d, want 2/0", coreHits.Load(), localH.callCount())
		}
		if got := tel.snapshot().dispatches["playbooks"][viaNative][outcomeCoreOK]; got != 2 {
			t.Errorf("OFF native core_ok = %d, want 2", got)
		}
	})

	t.Run("flag ON unwired and unready fail closed 503 with zero core calls", func(t *testing.T) {
		t.Parallel()
		core, coreHits := newTripwireCore(t, http.StatusOK, `{"from":"core"}`)
		unwiredH := newQueryPlaybooksServer(core.URL, skeletonTestKey, true, nil, nil).Handler(DefaultV0Sunset)
		unreadySrv := newQueryPlaybooksServer(core.URL, skeletonTestKey, true, newQueryPlaybooksCoreMux(t), nil).
			WithWaveComputeReady(WaveLaneQueryPlaybooks, false).
			WithWaveComputeReady(WaveLaneQueryPlaybooksResolve, false)
		unreadyH := unreadySrv.Handler(DefaultV0Sunset)

		for _, h := range []http.Handler{unwiredH, unreadyH} {
			for _, rt := range routes {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Fatalf("%s %s = %d retry=%q body=%q, want 503 unconfigured", rt.method, rt.path, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
				}
			}
		}
		if coreHits.Load() != 0 {
			t.Fatalf("503 unconfigured hit core: %d", coreHits.Load())
		}
	})

	t.Run("flag ON budget expiry returns retryable 503 with Retry-After 1", func(t *testing.T) {
		t.Parallel()
		core, coreHits := newTripwireCore(t, http.StatusOK, `{"from":"core"}`)
		slow := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		})
		srv := newQueryPlaybooksServer(core.URL, skeletonTestKey, true, slow, nil).
			WithWaveComputeRequestBudget(WaveLaneQueryPlaybooks, 15*time.Millisecond).
			WithWaveComputeRequestBudget(WaveLaneQueryPlaybooksResolve, 15*time.Millisecond)
		h := srv.Handler(DefaultV0Sunset)

		for _, rt := range routes {
			for _, accept := range []string{"", EnvelopeMIME} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, accept))
				if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != waveComputeBudgetRetryAfter || !strings.Contains(rec.Body.String(), `"reason":"timeout"`) {
					t.Fatalf("budget %s %s accept=%q = %d retry=%q body=%q, want 503 Retry-After=1 timeout",
						rt.method, rt.path, accept, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
				}
			}
		}
		if coreHits.Load() != 0 {
			t.Fatalf("budget expiry hit core: %d", coreHits.Load())
		}
	})
}
