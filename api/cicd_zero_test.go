// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

var cicdRouteTargets = []string{
	"/api/v0/ci-cd/run-correlations?repository_id=payments&limit=10",
	"/api/v0/ci-cd/run-correlations/count",
	"/api/v0/ci-cd/run-correlations/inventory",
}

type cicdCountingMux struct {
	http.Handler
	calls atomic.Int64
}

func (m *cicdCountingMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.calls.Add(1)
	m.Handler.ServeHTTP(w, r)
}

// TestZeroCore_CICDClaim is the static AST zero-core proof for #199,
// #200, and #201: Server.serveCICDLocal reaches zero core sinks.
func TestZeroCore_CICDClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/ci-cd/run-correlations", Handler: "Server.serveCICDLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/ci-cd/run-correlations/count", Handler: "Server.serveCICDLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/ci-cd/run-correlations/inventory", Handler: "Server.serveCICDLocal", Credential: "shared-key"},
	})
}

func TestCICDComputeEnabledParsing(t *testing.T) {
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
		got := CICDComputeEnabled(func(k string) string {
			if k == CICDComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("CICDComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
	if CICDComputeEnabled(nil) {
		t.Error("CICDComputeEnabled(nil) = true in clean test env, want false")
	}
}

func TestCICDRequestBudgetMatchesDispatchTimeout(t *testing.T) {
	t.Parallel()
	if CICDRequestBudget != dispatchTimeout {
		t.Fatalf("CICDRequestBudget = %v, want dispatchTimeout %v", CICDRequestBudget, dispatchTimeout)
	}
}

func TestCICDWaveTerminalSelectsOnlyThreeRoutes(t *testing.T) {
	t.Parallel()
	srv := NewServer("http://core.invalid", skeletonTestKey)
	claimed := 0
	for _, entry := range d4Wave {
		got := srv.d4FamilyTerminal(entry)
		if entry.Family == "cicd" {
			claimed++
			if reflect.ValueOf(got).Pointer() != reflect.ValueOf(srv.serveCICDRouted).Pointer() {
				t.Errorf("%s %s: d4FamilyTerminal did not pick serveCICDRouted", entry.Method, entry.Path)
			}
		} else if reflect.ValueOf(got).Pointer() == reflect.ValueOf(srv.serveCICDRouted).Pointer() {
			t.Errorf("%s %s (family %s): d4FamilyTerminal leaked serveCICDRouted", entry.Method, entry.Path, entry.Family)
		}
	}
	if claimed != 3 {
		t.Fatalf("d4Wave cicd entries = %d, want 3", claimed)
	}
	fallback := srv.cicdWaveTerminal(d4Route{Method: http.MethodGet, Path: "/api/v0/ci-cd/other"})
	if reflect.ValueOf(fallback).Pointer() != reflect.ValueOf(srv.serveD4Terminated).Pointer() {
		t.Error("non-census path passed to cicdWaveTerminal did not fall back to serveD4Terminated")
	}
}

func TestCICDReadinessGateFailsClosed(t *testing.T) {
	t.Parallel()
	var calls atomic.Int64
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	})

	// Nil-DB coreserve leaks 500/404 instead of 503 on PG-only CI/CD routes;
	// verify the premise the dbReady gate guards against.
	nilDBMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		Getenv: func(string) string { return "" },
		APIKey: skeletonTestKey, AuthEnforcementConfigured: true,
		Profile: coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux(nil DB): %v", err)
	}
	for _, target := range cicdRouteTargets {
		rec := httptest.NewRecorder()
		nilDBMux.ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code == http.StatusServiceUnavailable {
			t.Errorf("%s nil-DB returned %d, expected non-503 (500/404) confirming the nil-DB premise", target, rec.Code)
		}
	}

	cases := []struct {
		name    string
		hasCore bool
		lib     http.Handler
		dbReady bool
	}{
		{"nil core origin", false, lib, true},
		{"nil library", true, nil, true},
		{"db not ready", true, lib, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(t, core.handler())
			defer upstream.Close()
			coreURL := ""
			if tc.hasCore {
				coreURL = upstream.URL
			}
			tel := NewTelemetry(nil)
			srv := NewServer(coreURL, skeletonTestKey).
				WithTelemetry(tel).
				WithCICDCompute(true).
				WithCICDLibrary(tc.lib).
				WithCICDDBReady(tc.dbReady)
			h := srv.Handler(DefaultV0Sunset)

			beforeLib := calls.Load()
			for _, target := range cicdRouteTargets {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, authedRequest(http.MethodGet, target))
				if rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s: status = %d, want 503", target, rec.Code)
				}
				if ra := rec.Header().Get("Retry-After"); ra != "" {
					t.Errorf("%s: Retry-After = %q, want empty on non-retryable 503", target, ra)
				}
			}
			if got := core.hits; got != 0 {
				t.Errorf("core hits = %d, want 0", got)
			}
			if got := calls.Load(); got != beforeLib {
				t.Errorf("library calls = %d, want 0", got-beforeLib)
			}
			if got := tel.snapshot().dispatches["cicd"][viaNative][outcomeLocal503]; got != uint64(len(cicdRouteTargets)) {
				t.Errorf("local_503 = %d, want %d", got, len(cicdRouteTargets))
			}
		})
	}
}

func TestCICDDenyBranchAndAuthMatrix(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	var localHits atomic.Int64
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		localHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})
	tel := NewTelemetry(nil)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithCICDCompute(true).
		WithCICDLibrary(lib).
		WithCICDDBReady(true)

	recDeny := httptest.NewRecorder()
	srv.serveCICDLocalAs(recDeny, authedRequest(http.MethodGet, cicdRouteTargets[0]), false)
	if recDeny.Code != http.StatusForbidden {
		t.Fatalf("deny status = %d, want 403", recDeny.Code)
	}
	if !strings.Contains(recDeny.Body.String(), d4FamilyDenyMessage) {
		t.Errorf("deny body = %q, want %q", recDeny.Body.String(), d4FamilyDenyMessage)
	}
	if got := tel.snapshot().authorizer["cicd"][decisionDeny]; got != 1 {
		t.Errorf("authorizer deny = %d, want 1", got)
	}
	if core.hits != 0 || localHits.Load() != 0 {
		t.Fatalf("after 403: core=%d local=%d, want 0/0", core.hits, localHits.Load())
	}

	h := srv.Handler(DefaultV0Sunset)
	for _, target := range cicdRouteTargets {
		path, query, hasQuery := strings.Cut(target, "?")
		spellings := []string{path, path + "/", strings.Replace(path, "/api/v0/", "/api/v1/", 1)}
		for _, sp := range spellings {
			u := sp
			if hasQuery {
				u += "?" + query
			}
			for _, cookie := range []string{"", "junk=1"} {
				req := httptest.NewRequest(http.MethodGet, u, nil)
				if cookie != "" {
					req.Header.Set("Cookie", cookie)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s cookie=%q: status = %d, want 401", u, cookie, rec.Code)
				}
			}
		}
	}
	if core.hits != 0 || localHits.Load() != 0 {
		t.Fatalf("after 401: core=%d local=%d, want 0/0", core.hits, localHits.Load())
	}

	beforeCore := core.hits
	for _, target := range cicdRouteTargets {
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
			t.Errorf("%s session: status=%d body=%s, want relay", target, recCookie.Code, recCookie.Body.String())
		}
	}
	if localHits.Load() != 0 || core.hits != beforeCore+2*len(cicdRouteTargets) {
		t.Fatalf("foreign creds: local=%d core=%d", localHits.Load(), core.hits)
	}
}

func TestCICDBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	slowLib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	tel := NewTelemetry(nil)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithCICDCompute(true).
		WithCICDLibrary(slowLib).
		WithCICDDBReady(true).
		WithCICDRequestBudget(15 * time.Millisecond)
	h := srv.Handler(DefaultV0Sunset)

	for _, accept := range []string{"", EnvelopeMIME} {
		req := authedRequest(http.MethodGet, cicdRouteTargets[0])
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("accept=%q: status = %d, want 503", accept, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != cicdBudgetRetryAfter {
			t.Errorf("accept=%q: Retry-After = %q, want %q", accept, got, cicdBudgetRetryAfter)
		}
		if !strings.Contains(rec.Body.String(), cicdBudgetMessage) {
			t.Errorf("accept=%q: body = %q, want budget message", accept, rec.Body.String())
		}
	}
	if got := tel.snapshot().dispatches["cicd"][viaNative][outcomeLocalRetryable]; got != 2 {
		t.Errorf("local_retryable_503 = %d, want 2", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}

	srv.WithCICDRequestBudget(0)
	if got := srv.cicdRequestBudget(); got != CICDRequestBudget {
		t.Errorf("restored budget = %v, want %v", got, CICDRequestBudget)
	}
}

// TestCICDOnUsesNoCoreAndFlagOffForwards is the runtime zero-core proof:
// http.DefaultTransport tripwire stays 0, stub core hits = 0 on flag ON,
// and flag OFF forwards all three CI/CD routes to core.
func TestCICDOnUsesNoCoreAndFlagOffForwards(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	lib := &cicdCountingMux{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := r.Context().Deadline(); !ok {
				t.Errorf("%s: missing CICDRequestBudget deadline", r.URL.Path)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"local":true}`)
		}),
	}

	tel := NewTelemetry(nil)
	onHandler := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithCICDCompute(true).
		WithCICDLibrary(lib).
		WithCICDDBReady(true).
		Handler(DefaultV0Sunset)

	countON := 0
	for _, target := range cicdRouteTargets {
		path, query, hasQuery := strings.Cut(target, "?")
		for _, p := range []string{
			path,
			path + "/",
			strings.Replace(path, "/api/v0/", "/api/v1/", 1),
			strings.Replace(path, "/api/v0/", "/api/v1/", 1) + "/",
		} {
			u := p
			if hasQuery {
				u += "?" + query
			}
			rec := httptest.NewRecorder()
			onHandler.ServeHTTP(rec, authedRequest(http.MethodGet, u).WithContext(context.Background()))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"local":true`) {
				t.Errorf("ON %s: status=%d body=%s, want local 200", u, rec.Code, rec.Body.String())
			}
			countON++
		}
	}
	if core.hits != 0 {
		t.Errorf("flag ON core hits = %d, want 0", core.hits)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Errorf("DefaultTransport tripwire = %d, want 0", got)
	}
	if got := tel.snapshot().dispatches["cicd"][viaNative][outcomeLocalOK]; got != uint64(countON) {
		t.Errorf("local_ok = %d, want %d", got, countON)
	}
	http.DefaultTransport = original

	beforeLib := lib.calls.Load()
	offHandler := NewServer(upstream.URL, skeletonTestKey).
		WithCICDCompute(false).
		WithCICDLibrary(lib).
		WithCICDDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range cicdRouteTargets {
		rec := httptest.NewRecorder()
		offHandler.ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("OFF %s: status=%d body=%s, want core relay 200", target, rec.Code, rec.Body.String())
		}
	}
	if got := core.hits; got != len(cicdRouteTargets) {
		t.Errorf("flag OFF core hits = %d, want %d", got, len(cicdRouteTargets))
	}
	if got := lib.calls.Load(); got != beforeLib {
		t.Errorf("flag OFF called library %d times, want 0", got-beforeLib)
	}
}
