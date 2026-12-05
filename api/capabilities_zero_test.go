// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Capabilities #197 zero-core proof (docs/decisions/capabilities-census.md):
//   1. Static AST census claim under AssertNoCorePath for
//      Server.serveCapabilitiesLocal (shared-key credential class).
//   2. http.DefaultTransport tripwire proving the real coreserve mux
//      performs zero outbound HTTP calls.
//   3. stubCore + InstallCoreCallCounter zero-hit proof on flag ON.
//   4. Positive control proving the same counter increments on a
//      foreign-bearer explicit relay.
// Also pins foreign credential relay preservation, unauth/junk/CSRF/
// empty-key local 401s, fail-closed 503s (nil core, nil library),
// family-authorizer deny branch, and flag-OFF core-forward identity.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestZeroCore_CapabilitiesClaim is Layer 1 (static AST census):
// Server.serveCapabilitiesLocal reaches no core sink.
func TestZeroCore_CapabilitiesClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{
			Pattern:    "GET /api/v0/capabilities",
			Handler:    "Server.serveCapabilitiesLocal",
			Credential: "shared-key",
		},
	})
}

// TestCapabilitiesOnUsesNoDefaultClient is Layers 2 & 3 (runtime
// DefaultTransport tripwire + stubCore + CoreCallCounter): serving the
// real coreserve mux over /api/v0/capabilities and its trailing-slash
// twin performs zero outbound HTTP calls. Not parallel: swaps
// http.DefaultTransport.
func TestCapabilitiesOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := capabilitiesLibraryMux(t)
	_, handler, core, counter := capabilitiesServer(t, library, true, NewTelemetry(nil))

	for _, tc := range []struct {
		target     string
		wantStatus int
	}{
		{"/api/v0/capabilities", http.StatusOK},
		{"/api/v0/capabilities?view=full&include_authorization=true", http.StatusOK},
		{"/api/v0/capabilities/", http.StatusNotFound},
	} {
		rec := serveCapabilitiesIdentical(handler, tc.target, "")
		if rec.Code != tc.wantStatus {
			t.Errorf("%s: status = %d, want %d (body=%q)", tc.target, rec.Code, tc.wantStatus, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", tc.target, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core.hits = %d, want 0", tc.target, core.hits)
		}
		counter.AssertZero(t, "capabilities "+tc.target+" real-library serve")
	}
}

// TestCapabilitiesPositiveControl is Layer 4: proves the zero-core
// counter is live — on the exact same flag-ON server, a foreign Bearer
// relays through leafbWaveGate and counts exactly 1 core call with the
// library untouched.
func TestCapabilitiesPositiveControl(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := capabilitiesServer(t, library, true, NewTelemetry(nil))

	req := authedRequest(http.MethodGet, "/api/v0/capabilities")
	req.Header.Set("Authorization", "Bearer scoped-token-abc")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
		t.Fatalf("foreign relay = %d %q, want 200 relayed", rec.Code, rec.Body.String())
	}
	if counter.Calls() != 1 || core.hits != 1 || library.callCount() != 0 {
		t.Fatalf("counter=%d core.hits=%d library=%d, want 1, 1, 0",
			counter.Calls(), core.hits, library.callCount())
	}
}

// TestCapabilitiesFlagOnRelayPreservation pins the auth matrix under
// flag ON: non-key Bearers and session cookies relay explicitly on
// viaRelay while the library stays untouched; credential-less, junk
// cookie, CSRF-only cookie, and empty session cookie callers get the
// standing dest 401 with zero core contact.
func TestCapabilitiesFlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, target := range []string{"/api/v0/capabilities", "/api/v0/capabilities/"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			tel := NewTelemetry(nil)
			library := &countingLibrary{body: `{"local":true}`}
			_, handler, core, _ := capabilitiesServer(t, library, true, tel)

			serve := func(headers map[string]string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodGet, target, nil)
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}

			relayCases := []struct {
				name    string
				headers map[string]string
			}{
				{"scoped bearer", map[string]string{"Authorization": "Bearer scoped-token-abc"}},
				{"oidc bearer", map[string]string{"Authorization": "Bearer oidc-jwt.def.ghi"}},
				{"wrong key", map[string]string{"Authorization": "Bearer wrong-key"}},
				{"browser session", map[string]string{"Cookie": "eshu_session=sess_123"}},
				{"host-prefixed session", map[string]string{"Cookie": "__Host-eshu_session=secure_123"}},
			}
			for _, tc := range relayCases {
				before := core.hits
				rec := serve(tc.headers)
				if rec.Code != http.StatusOK || core.hits != before+1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Errorf("%s: status=%d body=%q core.hits %d->%d, want explicit relay",
						tc.name, rec.Code, rec.Body.String(), before, core.hits)
				}
			}

			unauthCases := []struct {
				name    string
				headers map[string]string
			}{
				{"no auth", nil},
				{"junk cookie", map[string]string{"Cookie": "tracking=abc"}},
				{"csrf only cookie", map[string]string{"Cookie": "eshu_csrf=tok123"}},
				{"empty session cookie", map[string]string{"Cookie": "eshu_session="}},
			}
			for _, tc := range unauthCases {
				before := core.hits
				rec := serve(tc.headers)
				if rec.Code != http.StatusUnauthorized || core.hits != before {
					t.Errorf("%s: status=%d core.hits %d->%d, want local 401 with zero core contact",
						tc.name, rec.Code, before, core.hits)
				}
			}

			if got := library.callCount(); got != 0 {
				t.Errorf("library calls = %d, want 0: gate judges before terminal", got)
			}
			snap := tel.snapshot()
			if got := snap.dispatches["capabilities"][viaRelay][outcomeCoreOK]; got != uint64(len(relayCases)) {
				t.Errorf("relay core_ok = %d, want %d", got, len(relayCases))
			}
		})
	}
}

// TestCapabilitiesEmptyAPIKeyFailsClosed pins the empty-key gate row:
// flag ON with an empty apiKey answers local 401 with zero core
// contact and an untouched library.
func TestCapabilitiesEmptyAPIKeyFailsClosed(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("http://core.invalid", "").
		WithCapabilitiesCompute(true).
		WithCapabilitiesLibrary(library)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	for _, target := range []string{"/api/v0/capabilities", "/api/v0/capabilities/"} {
		for _, auth := range []string{"", "Bearer anything"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s (auth=%q): status = %d, want 401", target, auth, rec.Code)
			}
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
	counter.AssertZero(t, "capabilities empty api key")
}

// TestCapabilitiesFailClosed503 pins fail-closed behavior under flag
// ON: s.core == nil answers local 503 (no Retry-After), nil library
// answers local 503 (no Retry-After, zero core contact), and the
// allScopes=false authorizer branch answers 403 without touching the
// library or core.
func TestCapabilitiesFailClosed503(t *testing.T) {
	t.Parallel()

	t.Run("nil core origin", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		library := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("", skeletonTestKey).
			WithTelemetry(tel).
			WithCapabilitiesCompute(true).
			WithCapabilitiesLibrary(library)

		rec := serveCapabilitiesIdentical(srv.Handler(DefaultV0Sunset), "/api/v0/capabilities", "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Errorf("Retry-After = %q, want empty", got)
		}
		if library.callCount() != 0 {
			t.Errorf("library calls = %d, want 0", library.callCount())
		}
		snap := tel.snapshot()
		if got := snap.dispatches["capabilities"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("native local_503 = %d, want 1", got)
		}
	})

	t.Run("nil library", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		_, handler, core, counter := capabilitiesServer(t, nil, true, tel)

		rec := serveCapabilitiesIdentical(handler, "/api/v0/capabilities", "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Errorf("Retry-After = %q, want empty", got)
		}
		if core.hits != 0 {
			t.Errorf("core.hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "capabilities nil library")
		snap := tel.snapshot()
		if got := snap.dispatches["capabilities"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("native local_503 = %d, want 1", got)
		}
		if got := snap.authorizer["capabilities"][decisionAllow]; got != 1 {
			t.Errorf("authorizer allow = %d, want 1", got)
		}
	})

	t.Run("authorizer deny branch", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		library := &countingLibrary{body: `{"local":true}`}
		srv, _, core, counter := capabilitiesServer(t, library, true, tel)

		req := authedRequest(http.MethodGet, "/api/v0/capabilities")
		rec := httptest.NewRecorder()
		srv.serveCapabilitiesLocalAs(rec, req, false)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), leafbFamilyDenyMessage) {
			t.Errorf("body = %q, want %q", rec.Body.String(), leafbFamilyDenyMessage)
		}
		if library.callCount() != 0 || core.hits != 0 {
			t.Errorf("library=%d core.hits=%d, want 0, 0", library.callCount(), core.hits)
		}
		counter.AssertZero(t, "capabilities deny branch")
		snap := tel.snapshot()
		if got := snap.authorizer["capabilities"][decisionDeny]; got != 1 {
			t.Errorf("authorizer deny = %d, want 1", got)
		}
		if got := snap.dispatches["capabilities"][viaNative][outcomeDenied]; got != 1 {
			t.Errorf("native denied = %d, want 1", got)
		}
	})
}

// TestCapabilitiesFlagOffIdentity pins the dark default: with flag OFF
// (even when a library is attached), shared-key calls forward to core
// on viaNative and never touch the library.
func TestCapabilitiesFlagOffIdentity(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := capabilitiesServer(t, library, false, tel)

	rec := serveCapabilitiesIdentical(handler, "/api/v0/capabilities", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
		t.Fatalf("OFF serve = %d %q, want 200 forwarded", rec.Code, rec.Body.String())
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
	if core.hits != 1 || counter.Calls() != 1 {
		t.Errorf("core.hits=%d counter=%d, want 1, 1", core.hits, counter.Calls())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["capabilities"][viaNative][outcomeCoreOK]; got != 1 {
		t.Errorf("native core_ok = %d, want 1", got)
	}
}
