// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"
)

func TestAuthMiddlewareWithScopedTokensAllowsEntityContextRoute(t *testing.T) {
	t.Parallel()

	resolver := &fakeScopedTokenResolver{
		context: AuthContext{
			Mode:        AuthModeScoped,
			TenantID:    "tenant_a",
			WorkspaceID: "workspace_a",
			AllScopes:   true,
		},
		ok: true,
	}
	handler := AuthMiddlewareWithScopedTokensAndRoutePolicy("", resolver, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, ok := AuthContextFromContext(r.Context())
		if !ok {
			t.Fatal("AuthContextFromContext() ok = false, want true")
		}
		if !auth.AllScopes {
			t.Fatalf("auth.AllScopes = false, want true")
		}
		w.WriteHeader(http.StatusOK)
	}),
		// The permissive route policy is what an unset, local_no_policy or
		// hosted_single_tenant deployment derives. It is required because the
		// resolver returns an all-scope context, which since #6450's residual
		// item 1 closed is refused on a grant-bound route under a fail-closed
		// policy. What this test is for is the route being on the allowlist,
		// not which deployments open it -- that is the split table's job.
		BrowserSessionRoutePolicy{AllowTenantBoundAllScopes: true})

	req := httptest.NewRequest(http.MethodGet, "/api/v0/entities/service:payments/context", nil)
	req.Header.Set("Authorization", "Bearer scoped-token")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
}

func TestAuthMiddlewareWithScopedTokensRejectsAllScopeOnUnsupportedEntityRoute(t *testing.T) {
	t.Parallel()

	resolver := &fakeScopedTokenResolver{
		context: AuthContext{
			Mode:        AuthModeScoped,
			TenantID:    "tenant-a",
			WorkspaceID: "workspace-a",
			AllScopes:   true,
		},
		ok: true,
	}
	handler := AuthMiddlewareWithScopedTokens("", resolver, mockHandler())

	req := httptest.NewRequest(http.MethodGet, "/api/v0/entities/service:payments/relationships", nil)
	req.Header.Set("Authorization", "Bearer scoped-token")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got, want := rec.Code, http.StatusForbidden; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
}

func TestAuthMiddlewareWithScopedTokensAllowsServiceAndWorkloadContextRoutes(t *testing.T) {
	t.Parallel()

	routes := []string{
		"/api/v0/workloads/workload:payments/context",
		"/api/v0/workloads/workload:payments/story",
		"/api/v0/services/payments/context",
		"/api/v0/services/payments/story",
	}
	for _, route := range routes {
		t.Run(route, func(t *testing.T) {
			t.Parallel()

			resolver := &fakeScopedTokenResolver{
				context: AuthContext{
					Mode:        AuthModeScoped,
					TenantID:    "tenant-a",
					WorkspaceID: "workspace-a",
					AllScopes:   true,
				},
				ok: true,
			}
			handler := AuthMiddlewareWithScopedTokensAndRoutePolicy("", resolver, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, ok := AuthContextFromContext(r.Context()); !ok {
					t.Fatal("AuthContextFromContext() ok = false, want true")
				}
				w.WriteHeader(http.StatusOK)
			}),
				// The permissive route policy is what an unset, local_no_policy or
				// hosted_single_tenant deployment derives. It is required because the
				// resolver returns an all-scope context, which since #6450's residual
				// item 1 closed is refused on a grant-bound route under a fail-closed
				// policy. What this test is for is the route being on the allowlist,
				// not which deployments open it -- that is the split table's job.
				BrowserSessionRoutePolicy{AllowTenantBoundAllScopes: true})

			req := httptest.NewRequest(http.MethodGet, route, nil)
			req.Header.Set("Authorization", "Bearer scoped-token")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if got, want := rec.Code, http.StatusOK; got != want {
				t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
			}
		})
	}
}

func TestAuthMiddlewareWithScopedTokensAllowsServiceInvestigationRoute(t *testing.T) {
	t.Parallel()

	resolver := &fakeScopedTokenResolver{
		context: AuthContext{
			Mode:        AuthModeScoped,
			TenantID:    "tenant-a",
			WorkspaceID: "workspace-a",
			AllScopes:   true,
		},
		ok: true,
	}
	handler := AuthMiddlewareWithScopedTokensAndRoutePolicy("", resolver, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := AuthContextFromContext(r.Context()); !ok {
			t.Fatal("AuthContextFromContext() ok = false, want true")
		}
		w.WriteHeader(http.StatusOK)
	}),
		// The permissive route policy is what an unset, local_no_policy or
		// hosted_single_tenant deployment derives. It is required because the
		// resolver returns an all-scope context, which since #6450's residual
		// item 1 closed is refused on a grant-bound route under a fail-closed
		// policy. What this test is for is the route being on the allowlist,
		// not which deployments open it -- that is the split table's job.
		BrowserSessionRoutePolicy{AllowTenantBoundAllScopes: true})

	req := httptest.NewRequest(http.MethodGet, "/api/v0/investigations/services/payments", nil)
	req.Header.Set("Authorization", "Bearer scoped-token")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got, want := rec.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
}

func TestAuthMiddlewareWithScopedTokensAuditsUnsupportedScopedRoute(t *testing.T) {
	t.Parallel()

	audit := &fakeGovernanceAuditAppender{}
	resolver := &fakeScopedTokenResolver{
		context: AuthContext{
			Mode:               AuthModeScoped,
			TenantID:           "tenant_a",
			WorkspaceID:        "workspace_a",
			SubjectClass:       "team",
			SubjectIDHash:      "sha256:abcdef12",
			PolicyRevisionHash: "sha256:01234567",
			AllScopes:          true,
		},
		ok: true,
	}
	handler := authMiddleware("", resolver, nil, mockHandler(), audit, false, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/code/search", nil)
	req.Header.Set("Authorization", "Bearer scoped-token")
	req.Header.Set("X-Correlation-ID", "corr-scoped-route")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got, want := rec.Code, http.StatusForbidden; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
	}
	if got, want := len(audit.events), 1; got != want {
		t.Fatalf("len(audit.events) = %d, want %d", got, want)
	}
	event := audit.events[0]
	if got, want := event.Type, governanceaudit.EventTypeReadAuthorization; got != want {
		t.Fatalf("event.Type = %q, want %q", got, want)
	}
	if got, want := event.ActorClass, governanceaudit.ActorClassScopedToken; got != want {
		t.Fatalf("event.ActorClass = %q, want %q", got, want)
	}
	if got, want := event.ActorIDHash, "sha256:abcdef12"; got != want {
		t.Fatalf("event.ActorIDHash = %q, want %q", got, want)
	}
	if got, want := event.PolicyRevisionHash, "sha256:01234567"; got != want {
		t.Fatalf("event.PolicyRevisionHash = %q, want %q", got, want)
	}
	if got, want := event.ReasonCode, "scoped_route_not_enabled"; got != want {
		t.Fatalf("event.ReasonCode = %q, want %q", got, want)
	}
	// The bearer path shares the same denial helper, so it has to keep the tenant
	// attribution a tenant admin filters its audit reads on.
	if got, want := event.TenantID, "tenant_a"; got != want {
		t.Fatalf("event.TenantID = %q, want %q", got, want)
	}
	if got, want := event.WorkspaceID, "workspace_a"; got != want {
		t.Fatalf("event.WorkspaceID = %q, want %q", got, want)
	}
	if _, err := governanceaudit.NormalizeEvent(event); err != nil {
		t.Fatalf("governanceaudit.NormalizeEvent() error = %v, want nil", err)
	}
}
