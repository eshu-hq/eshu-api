// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/auth"
	queryauth "github.com/eshu-hq/eshu-api/internal/query/auth"
)

type bootCountingScopedResolver struct {
	calls atomic.Int64
	token string
}

func (r *bootCountingScopedResolver) ResolveScopedToken(_ context.Context, cred string) (queryauth.AuthContext, bool, error) {
	r.calls.Add(1)
	if cred == r.token {
		return queryauth.AuthContext{
			Mode:        queryauth.AuthModeScoped,
			TenantID:    "t-boot-once",
			WorkspaceID: "w-boot-once",
			AllScopes:   true,
		}, true, nil
	}
	return queryauth.AuthContext{}, false, nil
}

type bootCountingSessionResolver struct {
	calls       atomic.Int64
	sessionHash string
	csrfHash    string
}

func (r *bootCountingSessionResolver) ResolveBrowserSession(_ context.Context, sessionHash, csrfHash string, requireCSRF bool, _ time.Time) (queryauth.AuthContext, bool, error) {
	r.calls.Add(1)
	if sessionHash == r.sessionHash && (!requireCSRF || csrfHash == r.csrfHash) {
		return queryauth.AuthContext{
			Mode:        queryauth.AuthModeBrowserSession,
			TenantID:    "t-boot-once",
			WorkspaceID: "w-boot-once",
			AllScopes:   true,
		}, true, nil
	}
	return queryauth.AuthContext{}, false, nil
}

// TestBootUnifiedAuthResolvesOnceAcrossLaneFamilies proves the boot wirers for
// standalone mounted lanes (applyCodeSearchCompute) and NewCoreServeMux lanes
// (applyCapabilitiesCompute via newCoreServeMuxWithUnified) each resolve a
// scoped token or browser session exactly once per HTTP request.
func TestBootUnifiedAuthResolvesOnceAcrossLaneFamilies(t *testing.T) {
	const sharedKey = "shared-boot-once-key"
	const scopedTok = "eshu_boot_once_tok"
	const sessCookie = "boot-once-sess"
	const csrfTok = "boot-once-csrf"

	sessSum := sha256.Sum256([]byte(sessCookie))
	csrfSum := sha256.Sum256([]byte(csrfTok))
	scopedRes := &bootCountingScopedResolver{token: scopedTok}
	sessRes := &bootCountingSessionResolver{
		sessionHash: "sha256:" + hex.EncodeToString(sessSum[:]),
		csrfHash:    "sha256:" + hex.EncodeToString(csrfSum[:]),
	}
	unified := &unifiedAuthBoot{
		apiKey: sharedKey,
		scoped: auth.ScopedTokenChain{
			Resolver:              scopedRes,
			EnforcementConfigured: true,
		},
		sessions: sessRes,
	}

	srv := api.NewServer(sharedKey).
		WithTelemetry(nil).
		WithUnifiedAuth(true).
		WithLocalUnifiedAuthDeps(unified.localAuthDeps())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	getenv := func(k string) string {
		switch k {
		case codeStoresGraphURIEnv:
			return "bolt://127.0.0.1:1"
		default:
			return ""
		}
	}

	// Wire code search via real boot wirer (standalone mounted handler family).
	pgDir := startStandaloneUnifiedFakePG(t)
	db, err := sql.Open("pgx", fmt.Sprintf("postgres://u:p@localhost/eshu?host=%s&sslmode=disable", pgDir))
	if err != nil {
		t.Fatalf("sql.Open fake pg: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := applyCodeSearchCompute(srv, getenv, func() (http.Handler, *codeStores, []string, error) {
		return nil, &codeStores{contentDB: db}, nil, nil
	}, log); err != nil {
		t.Fatalf("applyCodeSearchCompute: %v", err)
	}

	// Wire capabilities via newCoreServeMuxWithUnified (NewCoreServeMux family).
	capsMux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		APIKey: sharedKey,
		Logger: log,
	})
	if err != nil {
		t.Fatalf("newCoreServeMuxWithUnified(capabilities): %v", err)
	}
	srv.WithCapabilitiesLibrary(capsMux)

	h := srv.Handler(api.DefaultV0Sunset)

	// Standalone code-search boot lane (real coreserve mount): 1 scoped resolution.
	req1 := httptest.NewRequest(http.MethodPost, "/api/v0/code/search", strings.NewReader(`{}`))
	req1.Header.Set("Authorization", "Bearer "+scopedTok)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/v0/code/search scoped = %d %q, want 400 (reached handler after auth)", rec1.Code, rec1.Body.String())
	}
	if got := scopedRes.calls.Load(); got != 1 {
		t.Fatalf("code search scoped calls = %d, want 1", got)
	}

	// NewCoreServeMux capabilities boot lane: 1 scoped resolution (+1 = 2).
	req2 := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req2.Header.Set("Authorization", "Bearer "+scopedTok)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /api/v0/capabilities scoped = %d %q, want 200", rec2.Code, rec2.Body.String())
	}
	if got := scopedRes.calls.Load(); got != 2 {
		t.Fatalf("capabilities scoped calls = %d, want 2 (+1)", got)
	}

	// Browser session on capabilities boot lane: 1 session resolution.
	req3 := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req3.AddCookie(&http.Cookie{Name: "eshu_session", Value: sessCookie})
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("GET /api/v0/capabilities session = %d %q, want 200", rec3.Code, rec3.Body.String())
	}
	if got := sessRes.calls.Load(); got != 1 {
		t.Fatalf("capabilities session calls = %d, want 1", got)
	}

	// Browser session on code-search boot lane (with CSRF): 1 session resolution (+1 = 2).
	req4 := httptest.NewRequest(http.MethodPost, "/api/v0/code/search", strings.NewReader(`{}`))
	req4.AddCookie(&http.Cookie{Name: "eshu_session", Value: sessCookie})
	req4.Header.Set("X-Eshu-CSRF", csrfTok)
	rec4 := httptest.NewRecorder()
	h.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusBadRequest {
		t.Fatalf("POST /api/v0/code/search session = %d %q, want 400 (reached handler after auth)", rec4.Code, rec4.Body.String())
	}
	if got := sessRes.calls.Load(); got != 2 {
		t.Fatalf("code search session calls = %d, want 2 (+1)", got)
	}
}
