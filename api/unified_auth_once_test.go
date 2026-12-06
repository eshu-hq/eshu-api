// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type countingScopedResolver struct {
	calls atomic.Int64
	inner coreserve.ScopedTokenResolver
}

func (c *countingScopedResolver) ResolveScopedToken(ctx context.Context, token string) (coreserve.AuthContext, bool, error) {
	c.calls.Add(1)
	return c.inner.ResolveScopedToken(ctx, token)
}

type countingSessionResolver struct {
	calls atomic.Int64
	inner coreserve.BrowserSessionResolver
}

func (c *countingSessionResolver) ResolveBrowserSession(ctx context.Context, sessionHash, csrfHash string, requireCSRF bool, now time.Time) (coreserve.AuthContext, bool, error) {
	c.calls.Add(1)
	return c.inner.ResolveBrowserSession(ctx, sessionHash, csrfHash, requireCSRF, now)
}

// TestUnifiedAuthResolvesCredentialOncePerRequest pins the single-evaluation
// invariant across standalone mounted handlers (code search) and
// NewCoreServeMux lanes (capabilities): each HTTP request resolves a scoped
// token or browser session exactly once, with zero cross-request caching.
func TestUnifiedAuthResolvesCredentialOncePerRequest(t *testing.T) {
	t.Parallel()

	const sharedKey = "shared-once-key"
	const scopedToken = "eshu_scoped_once_tok"
	const sessionCookie = "sess-once-cookie"
	const csrfToken = "csrf-once-tok"

	scopedCounter := &countingScopedResolver{
		inner: standaloneScopedResolver{
			tokens: map[string]coreserve.AuthContext{
				scopedToken: {
					Mode:        coreserve.AuthModeScoped,
					TenantID:    "t-once",
					WorkspaceID: "w-once",
					AllScopes:   true,
				},
			},
		},
	}
	sessionCounter := &countingSessionResolver{
		inner: standaloneSessionResolver{
			sessHash: testSecretHash(sessionCookie),
			csrfHash: testSecretHash(csrfToken),
			ctx: coreserve.AuthContext{
				Mode:        coreserve.AuthModeBrowserSession,
				TenantID:    "t-once",
				WorkspaceID: "w-once",
				AllScopes:   true,
			},
		},
	}
	deps := MemoizeUnifiedAuthDeps(coreserve.CoreServeDeps{
		APIKey:                    sharedKey,
		ScopedTokenResolver:       scopedCounter,
		BrowserSessionResolver:    sessionCounter,
		AuthEnforcementConfigured: true,
	})

	capsMux, err := coreserve.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := coreserve.AuthContextFromContext(r.Context()); !ok {
			t.Errorf("missing AuthContext on %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	})

	srv := NewServer("", sharedKey).
		WithTelemetry(nil).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(deps).
		WithCapabilitiesCompute(true).
		WithCapabilitiesLibrary(capsMux).
		WithCodeSearchCompute(true).
		WithCodeSearchHandler(okHandler)
	h := srv.Handler(DefaultV0Sunset)

	// 1. Standalone mounted lane (POST /api/v0/code/search) with scoped token: 1 resolution.
	req1 := httptest.NewRequest(http.MethodPost, "/api/v0/code/search", strings.NewReader(`{}`))
	req1.Header.Set("Authorization", "Bearer "+scopedToken)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("code search scoped = %d %q, want 200", rec1.Code, rec1.Body.String())
	}
	if got := scopedCounter.calls.Load(); got != 1 {
		t.Fatalf("code search scoped resolver calls = %d, want 1", got)
	}

	// 2. NewCoreServeMux lane (GET /api/v0/capabilities) with scoped token: 1 resolution (total 2).
	req2 := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req2.Header.Set("Authorization", "Bearer "+scopedToken)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("capabilities scoped = %d %q, want 200", rec2.Code, rec2.Body.String())
	}
	if got := scopedCounter.calls.Load(); got != 2 {
		t.Fatalf("capabilities scoped resolver calls = %d, want 2 (+1)", got)
	}

	// 3. Second separate request to capabilities resolves freshly (no cross-request memo): total 3.
	req3 := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req3.Header.Set("Authorization", "Bearer "+scopedToken)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("capabilities second scoped = %d, want 200", rec3.Code)
	}
	if got := scopedCounter.calls.Load(); got != 3 {
		t.Fatalf("second capabilities request scoped resolver calls = %d, want 3 (+1)", got)
	}

	// 4. Browser session on NewCoreServeMux lane (GET /api/v0/capabilities): 1 resolution.
	req4 := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req4.AddCookie(&http.Cookie{Name: "eshu_session", Value: sessionCookie})
	rec4 := httptest.NewRecorder()
	h.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK {
		t.Fatalf("capabilities session = %d %q, want 200", rec4.Code, rec4.Body.String())
	}
	if got := sessionCounter.calls.Load(); got != 1 {
		t.Fatalf("capabilities session resolver calls = %d, want 1", got)
	}

	// 5. Browser session on standalone mounted lane (POST /api/v0/code/search with CSRF): 1 resolution (total 2).
	req5 := httptest.NewRequest(http.MethodPost, "/api/v0/code/search", strings.NewReader(`{}`))
	req5.AddCookie(&http.Cookie{Name: "eshu_session", Value: sessionCookie})
	req5.Header.Set("X-Eshu-CSRF", csrfToken)
	rec5 := httptest.NewRecorder()
	h.ServeHTTP(rec5, req5)
	if rec5.Code != http.StatusOK {
		t.Fatalf("code search session = %d %q, want 200", rec5.Code, rec5.Body.String())
	}
	if got := sessionCounter.calls.Load(); got != 2 {
		t.Fatalf("code search session resolver calls = %d, want 2 (+1)", got)
	}

	// 6. Direct NewCoreServeMux invocation (outside serveUnifiedGate) still resolves once: total 4.
	req6 := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req6.Header.Set("Authorization", "Bearer "+scopedToken)
	rec6 := httptest.NewRecorder()
	capsMux.ServeHTTP(rec6, req6)
	if rec6.Code != http.StatusOK {
		t.Fatalf("direct capabilities mux = %d, want 200", rec6.Code)
	}
	if got := scopedCounter.calls.Load(); got != 4 {
		t.Fatalf("direct capabilities mux scoped resolver calls = %d, want 4 (+1)", got)
	}

	// 7. Direct NewCoreServeMux invocation with browser session resolves once: total 3.
	req7 := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req7.AddCookie(&http.Cookie{Name: "eshu_session", Value: sessionCookie})
	rec7 := httptest.NewRecorder()
	capsMux.ServeHTTP(rec7, req7)
	if rec7.Code != http.StatusOK {
		t.Fatalf("direct capabilities mux session = %d, want 200", rec7.Code)
	}
	if got := sessionCounter.calls.Load(); got != 3 {
		t.Fatalf("direct capabilities mux session resolver calls = %d, want 3 (+1)", got)
	}
}
