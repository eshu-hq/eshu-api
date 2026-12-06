// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var servicesRouteTargets = []string{
	"/api/v0/services/payments/api-surface/endpoints",
	"/api/v0/services/payments/context",
	"/api/v0/services/payments/downstream-consumers",
	"/api/v0/services/payments/story",
}

// TestZeroCore_ServicesClaim is the static AST zero-core proof for
// #277, #278, #279, and #281: Server.serveServicesLocal reaches zero
// core sinks.
func TestZeroCore_ServicesClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/services/{service_name}/api-surface/endpoints", Handler: "Server.serveServicesLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/services/{service_name}/context", Handler: "Server.serveServicesLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/services/{service_name}/downstream-consumers", Handler: "Server.serveServicesLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/services/{service_name}/story", Handler: "Server.serveServicesLocal", Credential: "shared-key"},
	})
}

func TestServicesComputeEnabledParsing(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"":       false,
		"0":      false,
		"false":  false,
		"yes":    false,
		"1":      true,
		"true":   true,
		" TRUE ": true,
		" 1 ":    true,
	} {
		got := ServicesComputeEnabled(func(k string) string {
			if k == ServicesComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("ServicesComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
	if ServicesComputeEnabled(nil) {
		t.Error("ServicesComputeEnabled(nil) = true in clean test env, want false")
	}
}

func TestServicesRequestBudgetMatchesDispatchTimeout(t *testing.T) {
	t.Parallel()
	if ServicesRequestBudget != dispatchTimeout {
		t.Fatalf("ServicesRequestBudget = %v, want dispatchTimeout %v", ServicesRequestBudget, dispatchTimeout)
	}
}

func TestServicesReadinessGateFailsClosed(t *testing.T) {
	t.Parallel()
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	})

	cases := []struct {
		name       string
		coreURL    string
		lib        http.Handler
		graphReady bool
		dbReady    bool
	}{
		{"nil core origin", "", lib, true, true},
		{"nil library", "placeholder", nil, true, true},
		{"graph not ready", "placeholder", lib, false, true},
		{"db not ready", "placeholder", lib, true, false},
		{"neither ready", "placeholder", lib, false, false},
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
			srv := NewServer(coreURL, skeletonTestKey).
				WithServicesCompute(true).
				WithServicesLibrary(tc.lib).
				WithServicesGraphReady(tc.graphReady).
				WithServicesDBReady(tc.dbReady)
			h := srv.Handler(DefaultV0Sunset)

			for _, target := range servicesRouteTargets {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, authedRequest(http.MethodGet, target))
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s: status = %d, want 503", target, rec.Code)
				}
				if ra := rec.Header().Get("Retry-After"); ra != "" {
					t.Errorf("%s: Retry-After = %q, want empty on permanent local 503", target, ra)
				}
			}
			if got := core.hits; got != 0 {
				t.Errorf("core hits = %d, want 0", got)
			}
		})
	}
}

func TestServicesDenyBranchShapePinned(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()
	tel := NewTelemetry(nil)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithServicesCompute(true).
		WithServicesLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("library must not run on deny branch")
		})).
		WithServicesGraphReady(true).
		WithServicesDBReady(true)

	rec := httptest.NewRecorder()
	srv.serveServicesLocalAs(rec, authedRequest(http.MethodGet, servicesRouteTargets[1]), false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), entityFamilyDenyMessage) {
		t.Errorf("body = %q, want %q", rec.Body.String(), entityFamilyDenyMessage)
	}
	if got := core.hits; got != 0 {
		t.Errorf("core hits = %d, want 0", got)
	}
}

func TestServicesBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	slowLib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithServicesCompute(true).
		WithServicesLibrary(slowLib).
		WithServicesGraphReady(true).
		WithServicesDBReady(true).
		WithServicesRequestBudget(15 * time.Millisecond)
	h := srv.Handler(DefaultV0Sunset)

	for _, accept := range []string{"", EnvelopeMIME} {
		req := authedRequest(http.MethodGet, servicesRouteTargets[1])
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("accept=%q: status = %d, want 503", accept, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != servicesBudgetRetryAfter {
			t.Errorf("accept=%q: Retry-After = %q, want %q", accept, got, servicesBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), servicesBudgetMessage) {
			t.Errorf("accept=%q: body = %q, want budget message", accept, rec.Body.String())
		}
	}
	if got := core.hits; got != 0 {
		t.Errorf("core hits = %d, want 0", got)
	}

	// Restoring default budget via non-positive duration.
	srv.WithServicesRequestBudget(0)
	if got := srv.servicesRequestBudget(); got != ServicesRequestBudget {
		t.Errorf("restored budget = %v, want %v", got, ServicesRequestBudget)
	}

	// Already-written response stays untouched even if context expires after WriteHeader.
	writtenThenCancel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"partial":true}`)
		<-r.Context().Done()
	})
	srv.WithServicesLibrary(writtenThenCancel).WithServicesRequestBudget(15 * time.Millisecond)
	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, servicesRouteTargets[0]))
	if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Errorf("already-written status=%d Retry-After=%q, want 200 and no Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestServicesAuthMatrixAndSiblingIsolation(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	var localHits int
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		localHits++
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})
	h := NewServer(upstream.URL, skeletonTestKey).
		WithServicesCompute(true).
		WithServicesLibrary(lib).
		WithServicesGraphReady(true).
		WithServicesDBReady(true).
		Handler(DefaultV0Sunset)

	// 1. Missing credential and junk cookie answer 401 locally with zero core and zero library hits.
	for _, target := range servicesRouteTargets {
		for _, cookie := range []string{"", "junk=1"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s cookie=%q: status = %d, want 401", target, cookie, rec.Code)
			}
		}
	}
	if localHits != 0 || core.hits != 0 {
		t.Fatalf("after unauth/junk: localHits=%d coreHits=%d, want 0/0", localHits, core.hits)
	}

	// 2. Foreign bearer (scoped token) and session cookie relay explicitly to core.
	beforeCore := core.hits
	for _, target := range servicesRouteTargets {
		reqScoped := httptest.NewRequest(http.MethodGet, target, nil)
		reqScoped.Header.Set("Authorization", "Bearer sc_foreign_token")
		recScoped := httptest.NewRecorder()
		h.ServeHTTP(recScoped, reqScoped)
		if recScoped.Code != http.StatusOK || !strings.Contains(recScoped.Body.String(), `"relayed":true`) {
			t.Errorf("%s scoped: status=%d body=%s, want relay", target, recScoped.Code, recScoped.Body.String())
		}

		reqCookie := httptest.NewRequest(http.MethodGet, target, nil)
		reqCookie.Header.Set("Cookie", "eshu_session=opaque-session")
		recCookie := httptest.NewRecorder()
		h.ServeHTTP(recCookie, reqCookie)
		if recCookie.Code != http.StatusOK || !strings.Contains(recCookie.Body.String(), `"relayed":true`) {
			t.Errorf("%s session cookie: status=%d body=%s, want relay", target, recCookie.Code, recCookie.Body.String())
		}
	}
	if localHits != 0 || core.hits != beforeCore+2*len(servicesRouteTargets) {
		t.Fatalf("foreign creds: localHits=%d coreHits=%d", localHits, core.hits)
	}

	// 3. Untouched 5 sibling entityWave routes + #280 intelligence-report still forward to core when flag is ON.
	siblings := []struct{ method, path string }{
		{http.MethodPost, "/api/v0/entities/resolve"},
		{http.MethodGet, "/api/v0/entities/ent-1/context"},
		{http.MethodGet, "/api/v0/workloads/wl-1/context"},
		{http.MethodGet, "/api/v0/workloads/wl-1/story"},
		{http.MethodGet, "/api/v0/investigations/services/payments"},
		{http.MethodGet, "/api/v0/services/payments/intelligence-report"},
	}
	beforeCore = core.hits
	for _, sib := range siblings {
		req := authedRequest(sib.method, sib.path)
		if sib.method == http.MethodPost {
			req.Body = io.NopCloser(strings.NewReader(`{"name":"foo"}`))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("sibling %s %s: status=%d body=%s, want core relay", sib.method, sib.path, rec.Code, rec.Body.String())
		}
	}
	if localHits != 0 || core.hits != beforeCore+len(siblings) {
		t.Fatalf("siblings: localHits=%d coreHits=%d (want 0 local, +%d core)", localHits, core.hits, len(siblings))
	}
}

// TestServicesOnUsesNoCoreAndFlagOffForwards is the runtime zero-core
// proof: http.DefaultTransport tripwire stays 0, stub core hits = 0 on
// flag ON across v0, v1, and trailing-slash spellings, and flag OFF
// forwards to core. Not parallel: swaps http.DefaultTransport.
func TestServicesOnUsesNoCoreAndFlagOffForwards(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Deadline(); !ok {
			t.Errorf("%s: request missing ServicesRequestBudget deadline", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})

	onHandler := NewServer(upstream.URL, skeletonTestKey).
		WithServicesCompute(true).
		WithServicesLibrary(lib).
		WithServicesGraphReady(true).
		WithServicesDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range servicesRouteTargets {
		for _, spelling := range []string{
			target,
			target + "/",
			strings.Replace(target, "/api/v0/", "/api/v1/", 1),
			strings.Replace(target, "/api/v0/", "/api/v1/", 1) + "/",
		} {
			rec := httptest.NewRecorder()
			onHandler.ServeHTTP(rec, authedRequest(http.MethodGet, spelling).WithContext(context.Background()))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"local":true`) {
				t.Errorf("ON %s: status=%d body=%s, want local 200", spelling, rec.Code, rec.Body.String())
			}
		}
	}
	if core.hits != 0 {
		t.Errorf("flag ON core hits = %d, want 0", core.hits)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Errorf("DefaultTransport tripwire = %d, want 0", got)
	}
	http.DefaultTransport = original

	offHandler := NewServer(upstream.URL, skeletonTestKey).
		WithServicesCompute(false).
		WithServicesLibrary(lib).
		WithServicesGraphReady(true).
		WithServicesDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range servicesRouteTargets {
		rec := httptest.NewRecorder()
		offHandler.ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("OFF %s: status=%d body=%s, want core relay 200", target, rec.Code, rec.Body.String())
		}
	}
	if got := core.hits; got != len(servicesRouteTargets) {
		t.Errorf("flag OFF core hits = %d, want %d", got, len(servicesRouteTargets))
	}
}
