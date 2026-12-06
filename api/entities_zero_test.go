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

type entitiesRouteTarget struct {
	method string
	path   string
	body   string
}

var entitiesRouteTargets = []entitiesRouteTarget{
	{http.MethodPost, "/api/v0/entities/resolve", `{"name":"handleWire","entity_type":"Function"}`},
	{http.MethodGet, "/api/v0/entities/ent-1/context", ""},
}

func newEntitiesTargetRequest(t *testing.T, target entitiesRouteTarget, altPath string) *http.Request {
	t.Helper()
	p := target.path
	if altPath != "" {
		p = altPath
	}
	req := authedRequest(target.method, p)
	if target.body != "" {
		req.Body = io.NopCloser(strings.NewReader(target.body))
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

// TestZeroCore_EntitiesClaim is the static AST zero-core proof for
// #220 and #408: Server.serveEntitiesLocal reaches zero core sinks.
func TestZeroCore_EntitiesClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/entities/resolve", Handler: "Server.serveEntitiesLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/entities/{entity_id}/context", Handler: "Server.serveEntitiesLocal", Credential: "shared-key"},
	})
}

func TestEntitiesComputeEnabledParsing(t *testing.T) {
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
		got := EntitiesComputeEnabled(func(k string) string {
			if k == EntitiesComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("EntitiesComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
	if EntitiesComputeEnabled(nil) {
		t.Error("EntitiesComputeEnabled(nil) = true in clean test env, want false")
	}
}

func TestEntitiesRequestBudgetMatchesDispatchTimeout(t *testing.T) {
	t.Parallel()
	if EntitiesRequestBudget != dispatchTimeout {
		t.Fatalf("EntitiesRequestBudget = %v, want dispatchTimeout %v", EntitiesRequestBudget, dispatchTimeout)
	}
}

func TestEntitiesReadinessGateFailsClosed(t *testing.T) {
	t.Parallel()
	var localHits int
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		localHits++
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	})

	cases := []struct {
		name           string
		withCoreOrigin bool
		lib            http.Handler
		graphReady     bool
		dbReady        bool
	}{
		{"nil core origin", false, lib, true, true},
		{"nil library", true, nil, true, true},
		{"graph not ready", true, lib, false, true},
		{"db not ready", true, lib, true, false},
		{"neither ready", true, lib, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(t, core.handler())
			defer upstream.Close()

			coreURL := ""
			if tc.withCoreOrigin {
				coreURL = upstream.URL
			}
			h := NewServer(coreURL, skeletonTestKey).
				WithEntitiesCompute(true).
				WithEntitiesLibrary(tc.lib).
				WithEntitiesGraphReady(tc.graphReady).
				WithEntitiesDBReady(tc.dbReady).
				Handler(DefaultV0Sunset)

			for _, target := range entitiesRouteTargets {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, newEntitiesTargetRequest(t, target, ""))
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s %s: status = %d, want 503 (body=%s)", target.method, target.path, rec.Code, rec.Body.String())
				}
				if got := rec.Header().Get("Retry-After"); got != "" {
					t.Errorf("%s %s: Retry-After = %q, want empty on unconfigured 503", target.method, target.path, got)
				}
			}
			if core.hits != 0 {
				t.Fatalf("core hit %d times, want 0 (never silent fallback)", core.hits)
			}
		})
	}
	if localHits != 0 {
		t.Fatalf("localHits = %d, want 0", localHits)
	}
}

func TestEntitiesRequestBudgetExpiryReturns503WithRetryAfter(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	slowLib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	h := NewServer(upstream.URL, skeletonTestKey).
		WithEntitiesCompute(true).
		WithEntitiesLibrary(slowLib).
		WithEntitiesGraphReady(true).
		WithEntitiesDBReady(true).
		WithEntitiesRequestBudget(20 * time.Millisecond).
		Handler(DefaultV0Sunset)

	for _, target := range entitiesRouteTargets {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newEntitiesTargetRequest(t, target, ""))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s: status = %d, want 503", target.method, target.path, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != entitiesBudgetRetryAfter {
			t.Fatalf("%s %s: Retry-After = %q, want %q", target.method, target.path, got, entitiesBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), entitiesBudgetMessage) {
			t.Fatalf("%s %s: body %q lacks %q", target.method, target.path, rec.Body.String(), entitiesBudgetMessage)
		}
	}
	if core.hits != 0 {
		t.Fatalf("core hits = %d, want 0", core.hits)
	}
}

func TestEntitiesLimitedScopeAndZeroingBudget(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	srv := NewServer(upstream.URL, skeletonTestKey).
		WithEntitiesCompute(true).
		WithEntitiesRequestBudget(0)
	if srv.entitiesRequestBudget() != EntitiesRequestBudget {
		t.Fatalf("budget = %v, want %v", srv.entitiesRequestBudget(), EntitiesRequestBudget)
	}
	rec := httptest.NewRecorder()
	srv.serveEntitiesLocalAs(rec, authedRequest(http.MethodGet, "/api/v0/entities/ent-1/context"), false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestEntitiesAuthDenialsAndUntouchedSiblings(t *testing.T) {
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
		WithEntitiesCompute(true).
		WithEntitiesLibrary(lib).
		WithEntitiesGraphReady(true).
		WithEntitiesDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range entitiesRouteTargets {
		for _, cookie := range []string{"", "junk=1"} {
			req := httptest.NewRequest(target.method, target.path, nil)
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s cookie=%q: status = %d, want 401", target.path, cookie, rec.Code)
			}
		}
	}
	if localHits != 0 || core.hits != 0 {
		t.Fatalf("after unauth/junk: localHits=%d coreHits=%d, want 0/0", localHits, core.hits)
	}

	beforeCore := core.hits
	for _, target := range entitiesRouteTargets {
		reqScoped := httptest.NewRequest(target.method, target.path, nil)
		reqScoped.Header.Set("Authorization", "Bearer sc_foreign_token")
		recScoped := httptest.NewRecorder()
		h.ServeHTTP(recScoped, reqScoped)
		if recScoped.Code != http.StatusOK || !strings.Contains(recScoped.Body.String(), `"relayed":true`) {
			t.Errorf("%s scoped: status=%d body=%s, want relay", target.path, recScoped.Code, recScoped.Body.String())
		}

		reqCookie := httptest.NewRequest(target.method, target.path, nil)
		reqCookie.Header.Set("Cookie", "eshu_session=opaque-session")
		recCookie := httptest.NewRecorder()
		h.ServeHTTP(recCookie, reqCookie)
		if recCookie.Code != http.StatusOK || !strings.Contains(recCookie.Body.String(), `"relayed":true`) {
			t.Errorf("%s session cookie: status=%d body=%s, want relay", target.path, recCookie.Code, recCookie.Body.String())
		}
	}
	if localHits != 0 || core.hits != beforeCore+2*len(entitiesRouteTargets) {
		t.Fatalf("foreign creds: localHits=%d coreHits=%d", localHits, core.hits)
	}

	siblings := []struct{ method, path string }{
		{http.MethodGet, "/api/v0/services/payments/context"},
		{http.MethodGet, "/api/v0/services/payments/story"},
		{http.MethodGet, "/api/v0/services/payments/api-surface/endpoints"},
		{http.MethodGet, "/api/v0/services/payments/downstream-consumers"},
		{http.MethodGet, "/api/v0/services/payments/intelligence-report"},
		{http.MethodGet, "/api/v0/workloads/wl-1/context"},
		{http.MethodGet, "/api/v0/workloads/wl-1/story"},
		{http.MethodGet, "/api/v0/investigations/services/payments"},
	}
	beforeCore = core.hits
	for _, sib := range siblings {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authedRequest(sib.method, sib.path))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("sibling %s %s: status=%d body=%s, want core relay", sib.method, sib.path, rec.Code, rec.Body.String())
		}
	}
	if localHits != 0 || core.hits != beforeCore+len(siblings) {
		t.Fatalf("siblings: localHits=%d coreHits=%d", localHits, core.hits)
	}
}

func TestEntitiesOnUsesNoCoreAndFlagOffForwards(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	var localHits int
	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		localHits++
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":"`+r.URL.Path+`"}`)
	})

	on := NewServer(upstream.URL, skeletonTestKey).
		WithEntitiesCompute(true).
		WithEntitiesLibrary(lib).
		WithEntitiesGraphReady(true).
		WithEntitiesDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range entitiesRouteTargets {
		v1Path := strings.Replace(target.path, "/api/v0/", "/api/v1/", 1)
		for _, path := range []string{target.path, v1Path, target.path + "/"} {
			rec := httptest.NewRecorder()
			on.ServeHTTP(rec, newEntitiesTargetRequest(t, target, path))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"local":`) {
				t.Fatalf("flag ON %s %s: status=%d body=%s", target.method, path, rec.Code, rec.Body.String())
			}
		}
	}
	if core.hits != 0 || tripwire.calls.Load() != 0 {
		t.Fatalf("flag ON touched core (%d) or DefaultTransport (%d)", core.hits, tripwire.calls.Load())
	}
	http.DefaultTransport = original

	off := NewServer(upstream.URL, skeletonTestKey).
		WithEntitiesLibrary(lib).
		WithEntitiesGraphReady(true).
		WithEntitiesDBReady(true).
		Handler(DefaultV0Sunset)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, target := range entitiesRouteTargets {
		rec := httptest.NewRecorder()
		off.ServeHTTP(rec, newEntitiesTargetRequest(t, target, "").WithContext(ctx))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Fatalf("flag OFF %s %s: status=%d body=%s", target.method, target.path, rec.Code, rec.Body.String())
		}
	}
	if core.hits != len(entitiesRouteTargets) {
		t.Fatalf("flag OFF core.hits = %d, want %d", core.hits, len(entitiesRouteTargets))
	}
}
