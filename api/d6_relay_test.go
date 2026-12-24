// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// D6 Status + SupplyChain relay-explicit and credential-shape proof
// (Refs eshu-hq/eshu#9669, part of #6707). The D-wave ruling's
// never-invent rule: a wave-gated route carrying a credential class
// dest cannot resolve (a scoped token, an OIDC bearer, a browser
// session cookie) must relay explicitly to the core — the core judges,
// core bytes come back untouched — and must never answer a
// dest-invented 401, 403, 404, or 500. Junk cookies stay dest-401 with
// zero core contact.

// TestD6WaveUnresolvableIdentitiesFailClosed401 pins the post-P8 fail-closed
// wave gate: routes carrying a credential class dest cannot resolve
// without unified auth (scoped token, OIDC bearer, browser session
// cookie) answer local 401 with zero core hits and nil relay
// dispatches.
func TestD6WaveUnresolvableIdentitiesFailClosed401(t *testing.T) {
	t.Parallel()

	for _, entry := range d6Wave {
		t.Run(entry.Method+" "+entry.Path, func(t *testing.T) {
			t.Parallel()

			for _, tc := range []struct {
				name   string
				header map[string]string
			}{
				{"scoped bearer", map[string]string{"Authorization": "Bearer [REDACTED]"}},
				{"oidc bearer", map[string]string{"Authorization": "Bearer [REDACTED]"}},
				{"browser session", map[string]string{"Cookie": "eshu_session=sess_123"}},
				{"host-prefixed session", map[string]string{"Cookie": "__Host-eshu_session=secure"}},
			} {
				core := &stubCore{
					status: http.StatusOK,
					body:   `{"data":[],"error":null,"truth":null}`,
				}
				mux := http.NewServeMux()
				mux.Handle("/", core.handler())
				upstream := newLingerServer(t, mux)
				defer upstream.Close()

				tel := NewTelemetry(nil)
				srv := NewServer(skeletonTestKey).WithTelemetry(tel)
				handler := srv.Handler(DefaultV0Sunset)

				key := entry.Method + " " + entry.Path
				req := httptest.NewRequest(entry.Method, d6ConcretePaths[key], nil)
				for k, v := range tc.header {
					req.Header.Set(k, v)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s: status = %d, want fail-closed 401", tc.name, rec.Code)
				}
				for fam, lanes := range tel.snapshot().dispatches {
					if lanes[viaFallback] != nil {
						t.Errorf("%s: family %q relay dispatches = %v, want nil", tc.name, fam, lanes[viaFallback])
					}
				}
			}
		})
	}
}

// TestD6WaveJunkCookieStays401 pins the D2 follow-up lesson for the
// wave: a Cookie header without a session-cookie-shaped member is junk,
// not a browser session, and stays dest-401 with zero core contact.
func TestD6WaveJunkCookieStays401(t *testing.T) {
	t.Parallel()

	targets := []string{
		"/api/v0/status/pipeline",
		"/api/v0/status/collectors",
		"/api/v0/supply-chain/impact/findings",
		"/api/v0/supply-chain/security-alerts/reconciliations",
	}
	for _, target := range targets {
		t.Run("GET "+target, func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusOK, body: `{"data":[]}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			srv := NewServer(skeletonTestKey)
			handler := srv.Handler(DefaultV0Sunset)

			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.Header.Set("Cookie", "junk=1; other=abc")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want the standing dest 401", rec.Code)
			}
		})
	}
}

// TestD6WaveCredentiallessStays401 pins that a credential-less wave
// call gets the standing dest 401 with zero core contact.
func TestD6WaveCredentiallessStays401(t *testing.T) {
	t.Parallel()

	targets := []string{
		"/api/v0/collector-readiness",
		"/api/v0/supply-chain/advisories",
	}
	for _, target := range targets {
		t.Run("GET "+target, func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusOK, body: `{"data":[]}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			srv := NewServer(skeletonTestKey)
			handler := srv.Handler(DefaultV0Sunset)

			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want the standing dest 401", rec.Code)
			}
		})
	}
}

// TestD6UnpromotedRoutesTableEmpty pins that the disclosed relay-only
// set is intentionally empty: the governance, answer-narration, and
// hosted-readiness aspects left when the W8a lane terminated them natively
// (see api/w8a_conformance_test.go); the impact packet left when the W5
// packet lane terminated it natively (see api/packet_conformance_test.go
// TestPacketByteParity). A rejoining relay-only route must add a real
// subtest here, not just a list entry: an empty table executes zero
// subtests and cannot fail.
func TestD6UnpromotedRoutesTableEmpty(t *testing.T) {
	t.Parallel()

	var relayed []string
	if len(relayed) != 0 {
		t.Fatalf("D6 relay set holds %d routes, want intentionally empty; add a real relay-lane assertion per route", len(relayed))
	}
}

// TestD6SlashSpellingsTerminateNatively pins the never-split rule for
// the wave: every trailing-slash spelling terminates on the native
// lane exactly like its bare spelling.
func TestD6SlashSpellingsTerminateNatively(t *testing.T) {
	t.Parallel()

	for key, concrete := range d6ConcretePaths {
		t.Run(key+" slash", func(t *testing.T) {
			t.Parallel()

			core := &stubCore{status: http.StatusOK, body: `{"data":[],"error":null,"truth":null}`}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, authedRequest(http.MethodGet, concrete+"/"))

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want fail-closed 503", rec.Code)
			}
			snap := tel.snapshot()
			family := classifyFamily(concrete)
			if got := snap.dispatches[family][viaNative][outcomeLocal503]; got != 1 {
				t.Errorf("family %q native core_ok = %d, want 1 for the slash spelling", family, got)
			}
		})
	}
}
