// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authhttp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"
)

// TestAuthMiddlewareDenialsClassifyByMethod proves unauthenticated mutating
// requests are audited as api_mcp_authentication denials, not
// read_authorization, while reads keep read_authorization
// (eshu-hq/eshu#13594).
func TestAuthMiddlewareDenialsClassifyByMethod(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		method string
		want   governanceaudit.EventType
	}{
		{method: http.MethodGet, want: governanceaudit.EventTypeReadAuthorization},
		{method: http.MethodHead, want: governanceaudit.EventTypeReadAuthorization},
		{method: http.MethodPost, want: governanceaudit.EventTypeAPIMCPAuthentication},
		{method: http.MethodPut, want: governanceaudit.EventTypeAPIMCPAuthentication},
		{method: http.MethodPatch, want: governanceaudit.EventTypeAPIMCPAuthentication},
		{method: http.MethodDelete, want: governanceaudit.EventTypeAPIMCPAuthentication},
	} {
		t.Run(tc.method, func(t *testing.T) {
			t.Parallel()

			audit := &fakeGovernanceAuditAppender{}
			handler := AuthMiddlewareWithGovernanceAudit("valid-secret-token", mockHandler(), audit)
			req := httptest.NewRequest(tc.method, "/api/v0/auth/admin/role-assignments", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
			}
			if len(audit.events) != 1 {
				t.Fatalf("audit events = %d, want 1", len(audit.events))
			}
			event := audit.events[0]
			if event.Type != tc.want {
				t.Fatalf("event.Type = %q, want %q", event.Type, tc.want)
			}
			if event.Decision != governanceaudit.DecisionDenied {
				t.Fatalf("event.Decision = %q, want %q", event.Decision, governanceaudit.DecisionDenied)
			}
			if _, err := governanceaudit.NormalizeEvent(event); err != nil {
				t.Fatalf("audit event does not normalize: %v", err)
			}
		})
	}
}

// TestAuthMiddlewareScopedRouteDenialOnMutationStaysReadAuthorization proves
// authenticated 403 scoped route-policy denials on mutating methods stay
// read_authorization rather than being mislabelled as api_mcp_authentication
// (eshu-hq/eshu#13594).
func TestAuthMiddlewareScopedRouteDenialOnMutationStaysReadAuthorization(t *testing.T) {
	t.Parallel()

	t.Run("scoped bearer POST denied by route policy", func(t *testing.T) {
		t.Parallel()

		audit := &fakeGovernanceAuditAppender{}
		resolver := &fakeScopedTokenResolver{
			context: AuthContext{
				Mode:                 AuthModeScoped,
				TenantID:             "tenant_a",
				WorkspaceID:          "workspace_a",
				SubjectClass:         "team",
				SubjectIDHash:        "sha256:abcdef12",
				PolicyRevisionHash:   "sha256:01234567",
				AllowedRepositoryIDs: []string{"repo_a"},
			},
			ok: true,
		}
		handler := authMiddleware("", resolver, nil, mockHandler(), audit, true, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/repositories", nil)
		req.Header.Set("Authorization", "Bearer scoped-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusForbidden, rec.Body.String())
		}
		if len(audit.events) != 1 {
			t.Fatalf("audit events = %d, want 1", len(audit.events))
		}
		event := audit.events[0]
		if event.Type != governanceaudit.EventTypeReadAuthorization {
			t.Fatalf("event.Type = %q, want %q", event.Type, governanceaudit.EventTypeReadAuthorization)
		}
		if event.Decision != governanceaudit.DecisionDenied {
			t.Fatalf("event.Decision = %q, want %q", event.Decision, governanceaudit.DecisionDenied)
		}
		if event.ReasonCode != "scoped_route_not_enabled" {
			t.Fatalf("event.ReasonCode = %q, want %q", event.ReasonCode, "scoped_route_not_enabled")
		}
		if _, err := governanceaudit.NormalizeEvent(event); err != nil {
			t.Fatalf("audit event does not normalize: %v", err)
		}
	})

	t.Run("browser session POST denied by route policy", func(t *testing.T) {
		t.Parallel()

		audit := &fakeGovernanceAuditAppender{}
		sessionResolver := &fakeBrowserSessionResolver{
			context: AuthContext{
				Mode:                 AuthModeBrowserSession,
				TenantID:             "tenant_a",
				WorkspaceID:          "workspace_a",
				SubjectClass:         "local_user",
				SubjectIDHash:        "sha256:abcdef12",
				PolicyRevisionHash:   "sha256:01234567",
				AllowedRepositoryIDs: []string{"repo_a"},
			},
			ok: true,
		}
		handler := AuthMiddlewareWithBrowserSessionsScopedTokensAndGovernanceAudit(
			"shared-token", nil, sessionResolver, mockHandler(), audit,
		)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/repositories", nil)
		req.AddCookie(&http.Cookie{Name: BrowserSessionCookieName, Value: "session-secret"})
		req.Header.Set(BrowserSessionCSRFHeaderName, "csrf-secret")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusForbidden, rec.Body.String())
		}
		if len(audit.events) != 1 {
			t.Fatalf("audit events = %d, want 1", len(audit.events))
		}
		event := audit.events[0]
		if event.Type != governanceaudit.EventTypeReadAuthorization {
			t.Fatalf("event.Type = %q, want %q", event.Type, governanceaudit.EventTypeReadAuthorization)
		}
		if event.Decision != governanceaudit.DecisionDenied {
			t.Fatalf("event.Decision = %q, want %q", event.Decision, governanceaudit.DecisionDenied)
		}
		if event.ReasonCode != "scoped_route_not_enabled" {
			t.Fatalf("event.ReasonCode = %q, want %q", event.ReasonCode, "scoped_route_not_enabled")
		}
		if _, err := governanceaudit.NormalizeEvent(event); err != nil {
			t.Fatalf("audit event does not normalize: %v", err)
		}
	})
}

// TestAuthMiddlewareUnavailableAndCSRFEventTypesOnMutation pins the event type
// contract for credential-resolution outages on mutating requests
// (api_mcp_authentication with DecisionUnavailable, because authentication
// never completed) and for ErrBrowserSessionCSRFInvalid 403 denials on POST
// (read_authorization with DecisionDenied, kept for compatibility with the
// pre-existing fast-fail in BrowserSessionStore.ResolveSessionHash where a
// missing X-Eshu-CSRF header returns ErrBrowserSessionCSRFInvalid before
// querying browser_sessions).
func TestAuthMiddlewareUnavailableAndCSRFEventTypesOnMutation(t *testing.T) {
	t.Parallel()

	t.Run("identity store unavailable on POST records api_mcp_authentication unavailable", func(t *testing.T) {
		t.Parallel()

		audit := &fakeGovernanceAuditAppender{}
		resolver := &fakeScopedTokenResolver{
			err: fmt.Errorf("resolve identity token: %w", querycontract.ErrIdentityStoreUnavailable),
		}
		handler := AuthMiddlewareWithScopedTokensGovernanceAuditAndEnforcement(
			"", resolver, mockHandler(), audit, true,
		)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/admin/role-assignments", nil)
		req.Header.Set("Authorization", "Bearer some-credential")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
		}
		if len(audit.events) != 1 {
			t.Fatalf("audit events = %d, want 1", len(audit.events))
		}
		event := audit.events[0]
		if event.Type != governanceaudit.EventTypeAPIMCPAuthentication {
			t.Fatalf("event.Type = %q, want %q", event.Type, governanceaudit.EventTypeAPIMCPAuthentication)
		}
		if event.Decision != governanceaudit.DecisionUnavailable {
			t.Fatalf("event.Decision = %q, want %q", event.Decision, governanceaudit.DecisionUnavailable)
		}
		if event.ReasonCode != identityStoreUnavailableReason {
			t.Fatalf("event.ReasonCode = %q, want %q", event.ReasonCode, identityStoreUnavailableReason)
		}
		if _, err := governanceaudit.NormalizeEvent(event); err != nil {
			t.Fatalf("audit event does not normalize: %v", err)
		}
	})

	t.Run("bearer grant resolution unavailable on POST records api_mcp_authentication unavailable", func(t *testing.T) {
		t.Parallel()

		audit := &fakeGovernanceAuditAppender{}
		resolver := &fakeScopedTokenResolver{
			err: bearerDenialOutcomeError{outcome: "grant_resolution_unavailable"},
		}
		handler := AuthMiddlewareWithScopedTokensGovernanceAuditAndEnforcement(
			"", resolver, mockHandler(), audit, true,
		)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/admin/role-assignments", nil)
		req.Header.Set("Authorization", "Bearer some-credential")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
		}
		if len(audit.events) != 1 {
			t.Fatalf("audit events = %d, want 1", len(audit.events))
		}
		event := audit.events[0]
		if event.Type != governanceaudit.EventTypeAPIMCPAuthentication {
			t.Fatalf("event.Type = %q, want %q", event.Type, governanceaudit.EventTypeAPIMCPAuthentication)
		}
		if event.Decision != governanceaudit.DecisionUnavailable {
			t.Fatalf("event.Decision = %q, want %q", event.Decision, governanceaudit.DecisionUnavailable)
		}
		if event.ReasonCode != "grant_resolution_unavailable" {
			t.Fatalf("event.ReasonCode = %q, want %q", event.ReasonCode, "grant_resolution_unavailable")
		}
		if _, err := governanceaudit.NormalizeEvent(event); err != nil {
			t.Fatalf("audit event does not normalize: %v", err)
		}
	})

	t.Run("browser session CSRF invalid on POST records read_authorization denied", func(t *testing.T) {
		t.Parallel()

		audit := &fakeGovernanceAuditAppender{}
		sessionResolver := &fakeBrowserSessionResolver{err: ErrBrowserSessionCSRFInvalid}
		handler := AuthMiddlewareWithBrowserSessionsScopedTokensAndGovernanceAudit(
			"shared-token", nil, sessionResolver, mockHandler(), audit,
		)

		req := httptest.NewRequest(http.MethodPost, "/api/v0/auth/browser-session/context", nil)
		req.AddCookie(&http.Cookie{Name: BrowserSessionCookieName, Value: "session-secret"})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusForbidden, rec.Body.String())
		}
		if len(audit.events) != 1 {
			t.Fatalf("audit events = %d, want 1", len(audit.events))
		}
		event := audit.events[0]
		if event.Type != governanceaudit.EventTypeReadAuthorization {
			t.Fatalf("event.Type = %q, want %q", event.Type, governanceaudit.EventTypeReadAuthorization)
		}
		if event.Decision != governanceaudit.DecisionDenied {
			t.Fatalf("event.Decision = %q, want %q", event.Decision, governanceaudit.DecisionDenied)
		}
		if event.ReasonCode != "authentication_required" {
			t.Fatalf("event.ReasonCode = %q, want %q", event.ReasonCode, "authentication_required")
		}
		if _, err := governanceaudit.NormalizeEvent(event); err != nil {
			t.Fatalf("audit event does not normalize: %v", err)
		}
	})
}
