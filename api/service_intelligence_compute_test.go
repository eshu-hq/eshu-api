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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const serviceIntelTarget = "/api/v0/services/payments/intelligence-report"

func newReadyServiceIntelServer(coreURL string, lib http.Handler) *Server {
	return NewServer(coreURL, skeletonTestKey).
		WithServiceIntelligenceReportCompute(true).
		WithServiceIntelligenceReportLibrary(lib).
		WithServiceIntelligenceReportServicesDBReady(true).
		WithServiceIntelligenceReportSupplyChainDBReady(true).
		WithServiceIntelligenceReportGraphReady(true)
}

func TestServiceIntelligenceReportComputeEnabledParsing(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]bool{
		"":       false,
		"0":      false,
		"false":  false,
		"FALSE":  false,
		"yes":    false,
		"on":     false,
		"1":      true,
		"true":   true,
		" TRUE ": true,
		" 1 ":    true,
		"\ttRuE": true,
	} {
		got := ServiceIntelligenceReportComputeEnabled(func(k string) string {
			if k == ServiceIntelligenceReportComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("ServiceIntelligenceReportComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
	if ServiceIntelligenceReportComputeEnabled(nil) {
		t.Error("ServiceIntelligenceReportComputeEnabled(nil) = true in clean test env, want false")
	}
}

func TestServiceIntelligenceReportRequestBudgetMatchesDispatchTimeout(t *testing.T) {
	t.Parallel()
	if ServiceIntelligenceReportRequestBudget != dispatchTimeout {
		t.Fatalf("ServiceIntelligenceReportRequestBudget = %v, want dispatchTimeout %v",
			ServiceIntelligenceReportRequestBudget, dispatchTimeout)
	}
}

func TestServiceIntelligenceReportThreeStoreReadinessFailsClosed(t *testing.T) {
	t.Parallel()

	var libHits atomic.Int32
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		libHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	})

	cases := []struct {
		name               string
		coreURL            string
		lib                http.Handler
		servicesDBReady    bool
		supplyChainDBReady bool
		graphReady         bool
	}{
		{"nil core origin", "", lib, true, true, true},
		{"nil library", "placeholder", nil, true, true, true},
		{"services DB not ready", "placeholder", lib, false, true, true},
		{"supply-chain DB not ready", "placeholder", lib, true, false, true},
		{"graph not ready", "placeholder", lib, true, true, false},
		{"only services DB ready", "placeholder", lib, true, false, false},
		{"only supply-chain DB ready", "placeholder", lib, false, true, false},
		{"only graph ready", "placeholder", lib, false, false, true},
		{"no stores ready", "placeholder", lib, false, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(t, core.handler())
			defer upstream.Close()
			coreURL := tc.coreURL
			if coreURL == "placeholder" {
				coreURL = upstream.URL
			}
			tel := NewTelemetry(nil)
			srv := NewServer(coreURL, skeletonTestKey).
				WithTelemetry(tel).
				WithServiceIntelligenceReportCompute(true).
				WithServiceIntelligenceReportLibrary(tc.lib).
				WithServiceIntelligenceReportServicesDBReady(tc.servicesDBReady).
				WithServiceIntelligenceReportSupplyChainDBReady(tc.supplyChainDBReady).
				WithServiceIntelligenceReportGraphReady(tc.graphReady)
			h := srv.Handler(DefaultV0Sunset)

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authedRequest(http.MethodGet, serviceIntelTarget))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body.String())
			}
			if ra := rec.Header().Get("Retry-After"); ra != "" {
				t.Errorf("Retry-After = %q, want empty on permanent local 503", ra)
			}
			if !strings.Contains(rec.Body.String(), backendUnavailableCode) {
				t.Errorf("body = %q, want %q", rec.Body.String(), backendUnavailableCode)
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			snap := tel.snapshot()
			if got := snap.dispatches["service_intel"][viaNative][outcomeLocal503]; got != 1 {
				t.Errorf("native local_503 = %d, want 1", got)
			}
		})
	}
	if got := libHits.Load(); got != 0 {
		t.Errorf("libHits = %d, want 0 when readiness gates fail closed", got)
	}
}

func TestServiceIntelligenceReportDenyBranchShapePinned(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()
	tel := NewTelemetry(nil)
	srv := newReadyServiceIntelServer(upstream.URL, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("library must not run on deny branch")
	})).WithTelemetry(tel)

	rec := httptest.NewRecorder()
	srv.serveServiceIntelligenceReportLocalAs(rec, authedRequest(http.MethodGet, serviceIntelTarget), false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), leafbFamilyDenyMessage) {
		t.Errorf("body = %q, want %q", rec.Body.String(), leafbFamilyDenyMessage)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	snap := tel.snapshot()
	if got := snap.authorizer["service_intel"][decisionDeny]; got != 1 {
		t.Errorf("authorizer deny = %d, want 1", got)
	}
	if got := snap.dispatches["service_intel"][viaNative][outcomeDenied]; got != 1 {
		t.Errorf("native denied = %d, want 1", got)
	}
}

func TestServiceIntelligenceReportBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	slowLib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	tel := NewTelemetry(nil)
	srv := newReadyServiceIntelServer(upstream.URL, slowLib).
		WithTelemetry(tel).
		WithServiceIntelligenceReportRequestBudget(15 * time.Millisecond)
	h := srv.Handler(DefaultV0Sunset)

	for _, accept := range []string{"", EnvelopeMIME} {
		req := authedRequest(http.MethodGet, serviceIntelTarget)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("accept=%q: status = %d, want 503", accept, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != serviceIntelligenceReportBudgetRetryAfter {
			t.Errorf("accept=%q: Retry-After = %q, want %q", accept, got, serviceIntelligenceReportBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), serviceIntelligenceReportBudgetMessage) {
			t.Errorf("accept=%q: body = %q, want budget message", accept, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	if got := tel.snapshot().dispatches["service_intel"][viaNative][outcomeLocalRetryable]; got != 2 {
		t.Errorf("local_retryable_503 = %d, want 2", got)
	}

	srv.WithServiceIntelligenceReportRequestBudget(0)
	if got := srv.serviceIntelligenceReportRequestBudget(); got != ServiceIntelligenceReportRequestBudget {
		t.Errorf("restored budget = %v, want %v", got, ServiceIntelligenceReportRequestBudget)
	}

	writtenThenCancel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"partial":true}`)
		<-r.Context().Done()
	})
	srv.WithServiceIntelligenceReportLibrary(writtenThenCancel).
		WithServiceIntelligenceReportRequestBudget(15 * time.Millisecond)
	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, serviceIntelTarget))
	if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Errorf("already-written status=%d Retry-After=%q, want 200 and empty", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestServiceIntelligenceReportAuthMatrixTrailingSlashAndSiblingIsolation(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	var localHits atomic.Int32
	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		localHits.Add(1)
		authCtx, ok := coreserve.AuthContextFromContext(r.Context())
		if !ok || authCtx.Mode != coreserve.AuthModeShared || !authCtx.AllScopes {
			t.Errorf("missing shared auth context inside mounted library: ok=%v ctx=%+v", ok, authCtx)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})

	tel := NewTelemetry(nil)
	h := newReadyServiceIntelServer(upstream.URL, lib).
		WithTelemetry(tel).
		Handler(DefaultV0Sunset)

	// 1. Missing credentials, basic auth, junk cookie, and CSRF-only cookie -> local 401 with zero core/lib hits.
	for _, tc := range []struct {
		name   string
		header string
		value  string
	}{
		{"keyless", "", ""},
		{"basic auth", "Authorization", "Basic dXNlcjpwYXNz"},
		{"junk cookie", "Cookie", "other_cookie=ignored"},
		{"csrf only cookie", "Cookie", "eshu_csrf=tok-123"},
	} {
		req := httptest.NewRequest(http.MethodGet, serviceIntelTarget, nil)
		if tc.header != "" {
			req.Header.Set(tc.header, tc.value)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", tc.name, rec.Code)
		}
	}
	if localHits.Load() != 0 || core.hits != 0 {
		t.Fatalf("after 401s: localHits=%d coreHits=%d, want 0/0", localHits.Load(), core.hits)
	}

	// Empty server apiKey fails closed at leafbWaveGate with 401 and zero core/lib hits.
	emptyKeyH := newReadyServiceIntelServer(upstream.URL, lib)
	emptyKeyH.apiKey = ""
	recEmptyKey := httptest.NewRecorder()
	emptyKeyH.Handler(DefaultV0Sunset).ServeHTTP(recEmptyKey, authedRequest(http.MethodGet, serviceIntelTarget))
	if recEmptyKey.Code != http.StatusUnauthorized || core.hits != 0 || localHits.Load() != 0 {
		t.Fatalf("empty apiKey: status=%d coreHits=%d localHits=%d, want 401/0/0", recEmptyKey.Code, core.hits, localHits.Load())
	}

	// 2. Foreign credentials relay explicitly on viaRelay without touching library.
	for i, tc := range []struct {
		name   string
		header string
		value  string
	}{
		{"scoped bearer", "Authorization", "Bearer sc_foreign_token"},
		{"OIDC JWT", "Authorization", "Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1In0.sig"},
		{"eshu_session cookie", "Cookie", "eshu_session=opaque-session"},
		{"__Host-eshu_session cookie", "Cookie", "__Host-eshu_session=opaque-host"},
	} {
		req := httptest.NewRequest(http.MethodGet, serviceIntelTarget, nil)
		req.Header.Set(tc.header, tc.value)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Fatalf("%s: status=%d body=%s, want relay 200", tc.name, rec.Code, rec.Body.String())
		}
		if core.hits != i+1 {
			t.Fatalf("%s: core.hits=%d, want %d", tc.name, core.hits, i+1)
		}
	}
	if localHits.Load() != 0 {
		t.Fatalf("foreign creds touched local library: localHits=%d", localHits.Load())
	}

	// 3. Trailing-slash and subtree probes answer 404 locally without hitting library or core.
	coreBefore404 := core.hits
	for _, bad := range []string{
		serviceIntelTarget + "/",
		serviceIntelTarget + "/probe",
		"/api/v1/services/payments/intelligence-report/",
		"/api/v1/services/payments/intelligence-report/probe",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authedRequest(http.MethodGet, bad))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", bad, rec.Code)
		}
	}
	if core.hits != coreBefore404 || localHits.Load() != 0 {
		t.Fatalf("trailing/subtree hit core (%d != %d) or library (%d)", core.hits, coreBefore404, localHits.Load())
	}

	// 4. Shared key on v0 and v1 hits local library with shared auth context injected.
	for _, good := range []string{
		serviceIntelTarget,
		"/api/v1/services/payments/intelligence-report",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authedRequest(http.MethodGet, good))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"local":true`) {
			t.Errorf("GET %s: status=%d body=%s, want local 200", good, rec.Code, rec.Body.String())
		}
	}
	if localHits.Load() != 2 || core.hits != coreBefore404 {
		t.Fatalf("shared-key ON: localHits=%d (want 2) coreHits=%d (want %d)", localHits.Load(), core.hits, coreBefore404)
	}

	// 5. Sibling routes (Wave 1 services + other Leaf B routes) stay on core relay when only #280 is ON.
	beforeSibs := core.hits
	siblings := []struct{ method, path string }{
		{http.MethodGet, "/api/v0/services/payments/story"},
		{http.MethodGet, "/api/v0/services/payments/context"},
		{http.MethodGet, "/api/v0/capabilities"},
		{http.MethodPost, "/api/v0/service/report/compose"},
	}
	for _, sib := range siblings {
		req := authedRequest(sib.method, sib.path)
		if sib.method == http.MethodPost {
			req.Body = io.NopCloser(strings.NewReader(`{}`))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("sibling %s %s: status=%d body=%s, want relay", sib.method, sib.path, rec.Code, rec.Body.String())
		}
	}
	if core.hits != beforeSibs+len(siblings) || localHits.Load() != 2 {
		t.Fatalf("siblings: coreHits=%d localHits=%d", core.hits, localHits.Load())
	}
}

// TestServiceIntelligenceReportOnUsesNoCoreAndFlagOffForwards pins the runtime
// zero-core proof via DefaultTransport tripwire and verifies flag-OFF byte-identical
// core relay (even when ESHU_API_SERVICES_COMPUTE is ON). Not parallel: swaps DefaultTransport.
func TestServiceIntelligenceReportOnUsesNoCoreAndFlagOffForwards(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Deadline(); !ok {
			t.Errorf("%s: missing request budget deadline", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})

	onHandler := newReadyServiceIntelServer(upstream.URL, lib).Handler(DefaultV0Sunset)
	for _, target := range []string{serviceIntelTarget, "/api/v1/services/payments/intelligence-report"} {
		rec := httptest.NewRecorder()
		onHandler.ServeHTTP(rec, authedRequest(http.MethodGet, target).WithContext(context.Background()))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"local":true`) {
			t.Errorf("ON %s: status=%d body=%s, want local 200", target, rec.Code, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("flag ON core hits = %d, want 0", core.hits)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Errorf("DefaultTransport tripwire = %d, want 0", got)
	}
	http.DefaultTransport = original

	// Flag OFF with ServicesCompute ON still forwards #280 to core.
	offHandler := NewServer(upstream.URL, skeletonTestKey).
		WithServicesCompute(true).
		WithServicesLibrary(lib).
		WithServicesGraphReady(true).
		WithServicesDBReady(true).
		WithServiceIntelligenceReportCompute(false).
		WithServiceIntelligenceReportLibrary(lib).
		WithServiceIntelligenceReportServicesDBReady(true).
		WithServiceIntelligenceReportSupplyChainDBReady(true).
		WithServiceIntelligenceReportGraphReady(true).
		Handler(DefaultV0Sunset)

	recOff := httptest.NewRecorder()
	offHandler.ServeHTTP(recOff, authedRequest(http.MethodGet, serviceIntelTarget))
	if recOff.Code != http.StatusOK || !strings.Contains(recOff.Body.String(), `"relayed":true`) || core.hits != 1 {
		t.Errorf("flag OFF: status=%d body=%s coreHits=%d, want 200 relay and 1 hit",
			recOff.Code, recOff.Body.String(), core.hits)
	}
}
