// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package coreserveconsumer_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// fixtureSharedKey is the shared bearer the authed-mux proof configures.
const fixtureSharedKey = "fixture-shared-key"

// runtimeDEKEnv returns a getenv carrying a provider-config DEK generated
// at test time (32 random bytes, standard base64), so no key material is
// committed and the library keyring resolves the way it does in core-api.
func runtimeDEKEnv(t *testing.T) func(string) string {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate DEK: %v", err)
	}
	vars := map[string]string{
		"ESHU_AUTH_SECRET_ENC_KEY": base64.StdEncoding.EncodeToString(key),
	}
	return func(name string) string { return vars[name] }
}

// serveAuthedMux builds the authed library mux from the exported builders
// (exported since v0.2.0) only: BuildAuthWiring (nil DB, so DB-backed routes fail closed
// at request time), BuildScopedTokenAuth (shared key), and the governance
// posture from GovernanceStatusConfigFromEnv. The provider list keeps the
// fixture store so the public read stays observable without a database.
func serveAuthedMux(t *testing.T) http.Handler {
	t.Helper()
	getenv := runtimeDEKEnv(t)
	wiring, err := coreserve.BuildAuthWiring(coreserve.AuthWiringDeps{
		Getenv:       getenv,
		CookieSecure: coreserve.CookieSecureAuto,
	})
	if err != nil {
		t.Fatalf("BuildAuthWiring: %v", err)
	}
	if wiring == nil || wiring.BrowserSessions == nil || wiring.SessionList == nil || wiring.AuthProviders == nil {
		t.Fatalf("BuildAuthWiring wiring = %+v, want the session and provider handlers built", wiring)
	}
	scoped, err := coreserve.BuildScopedTokenAuth(context.Background(), coreserve.ScopedTokenDeps{
		Getenv: getenv,
		APIKey: fixtureSharedKey,
	})
	if err != nil {
		t.Fatalf("BuildScopedTokenAuth: %v", err)
	}
	if !scoped.EnforcementConfigured {
		t.Fatal("BuildScopedTokenAuth EnforcementConfigured = false, want true with a shared key")
	}
	wiring.AuthProviders = &coreserve.AuthProviderListHandler{Store: fixtureProviderStore{}}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		APIKey:                    fixtureSharedKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, true),
		CookieSecure:              coreserve.CookieSecureAuto,
		Getenv:                    getenv,
		Auth:                      wiring,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// serveAuthed issues one GET against mux with an optional bearer.
func serveAuthed(mux http.Handler, path, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// TestAuthedMuxViaLibraryBuilders is the #508 acceptance: an external
// consumer builds the authed library mux from coreserve exported names
// only (exported since v0.2.0), the auth chain gates the session routes, the nil-DB session
// store fails closed, and the public provider read still answers, all with
// zero outbound HTTP on the default transport.
func TestAuthedMuxViaLibraryBuilders(t *testing.T) {
	var hits atomic.Int64
	installHTTPGuard(t, &hits)

	mux := serveAuthedMux(t)

	cases := []struct {
		name     string
		path     string
		bearer   string
		wantCode int
		wantBody string
	}{
		{"sessions anonymous", "/api/v0/auth/sessions", "", http.StatusUnauthorized, "unauthenticated"},
		{"sessions wrong bearer", "/api/v0/auth/sessions", "not-the-key", http.StatusUnauthorized, ""},
		{"sessions shared key", "/api/v0/auth/sessions", fixtureSharedKey, http.StatusServiceUnavailable, "session store unavailable"},
		{"browser-session shared key", "/api/v0/auth/browser-session", fixtureSharedKey, http.StatusBadRequest, ""},
	}
	for _, tc := range cases {
		rec := serveAuthed(mux, tc.path, tc.bearer)
		if rec.Code != tc.wantCode {
			t.Fatalf("%s: GET %s = %d, want %d (body %s)", tc.name, tc.path, rec.Code, tc.wantCode, rec.Body.String())
		}
		if tc.wantBody != "" && !strings.Contains(rec.Body.String(), tc.wantBody) {
			t.Fatalf("%s: body = %s, want it to name %q", tc.name, rec.Body.String(), tc.wantBody)
		}
	}

	providers := serveAuthed(mux, "/api/v0/auth/providers?tenant_id=t1", "")
	if providers.Code != http.StatusOK {
		t.Fatalf("GET /api/v0/auth/providers anonymous = %d, want 200 (body %s)", providers.Code, providers.Body.String())
	}
	assertAuthSafeShape(t, providers.Body.Bytes())

	if got := hits.Load(); got != 0 {
		t.Fatalf("outbound HTTP calls = %d, want 0", got)
	}
}

// TestBuildAuthWiringStartsWithoutDEK pins the v0.9.7 (#12273) contract:
// an unset provider-config DEK builds degraded wiring with a nil keyring
// instead of refusing startup, while a malformed DEK still refuses with
// "configure provider secret keyring".
func TestBuildAuthWiringStartsWithoutDEK(t *testing.T) {
	wiring, err := coreserve.BuildAuthWiring(coreserve.AuthWiringDeps{
		Getenv: func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("BuildAuthWiring with empty env = %v, want degraded startup without error", err)
	}
	if wiring == nil || wiring.BrowserSessions == nil || wiring.SessionList == nil || wiring.AuthProviders == nil {
		t.Fatalf("BuildAuthWiring with empty env = %+v, want the session and provider handlers built", wiring)
	}
}

// TestBuildAuthWiringRefusesMalformedDEK is the negative control: a
// malformed provider-config DEK still refuses startup, the same failure
// core-api has.
func TestBuildAuthWiringRefusesMalformedDEK(t *testing.T) {
	_, err := coreserve.BuildAuthWiring(coreserve.AuthWiringDeps{
		Getenv: func(name string) string {
			if name == "ESHU_AUTH_SECRET_ENC_KEY" {
				return "not-base64!"
			}
			return ""
		},
	})
	if err == nil {
		t.Fatal("BuildAuthWiring with malformed DEK = nil error, want the keyring refusal")
	}
	if !strings.Contains(err.Error(), "configure provider secret keyring") {
		t.Fatalf("BuildAuthWiring error = %v, want it to name configure provider secret keyring", err)
	}
}
