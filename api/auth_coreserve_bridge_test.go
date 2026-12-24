// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/authhttp"
	queryauth "github.com/eshu-hq/eshu-api/internal/query/auth"
)

func assertStructFieldsMatch(t *testing.T, name string, a, b reflect.Type) {
	t.Helper()
	if a.NumField() != b.NumField() {
		t.Fatalf("%s field count mismatch: local=%d coreserve=%d", name, a.NumField(), b.NumField())
	}
	for i := range a.NumField() {
		fa, fb := a.Field(i), b.Field(i)
		if fa.Name != fb.Name {
			t.Fatalf("%s field[%d] name mismatch: local=%q coreserve=%q", name, i, fa.Name, fb.Name)
		}
	}
}

// TestAuthContextCoreServeBridgeParity locks 1:1 exported field parity between
// local queryauth.AuthContext and coreserve.AuthContext (and governance audit
// events / governance status config) so no field can drift silently during
// the Wave 2 transition bridge.
func TestAuthContextCoreServeBridgeParity(t *testing.T) {
	t.Parallel()

	assertStructFieldsMatch(t, "AuthContext",
		reflect.TypeFor[queryauth.AuthContext](),
		reflect.TypeFor[coreserve.AuthContext]())
	assertStructFieldsMatch(t, "GovernanceAuditEvent",
		reflect.TypeFor[governanceaudit.Event](),
		reflect.TypeFor[coreserve.GovernanceAuditEvent]())
	assertStructFieldsMatch(t, "GovernanceStatusConfig",
		reflect.TypeFor[authhttp.GovernanceStatusConfig](),
		reflect.TypeFor[coreserve.GovernanceStatusConfig]())

	want := queryauth.AuthContext{
		Mode:                         queryauth.AuthModeScoped,
		TenantID:                     "tenant-1",
		WorkspaceID:                  "ws-1",
		SubjectClass:                 "user",
		SubjectIDHash:                "sha256:sub",
		PolicyRevisionHash:           "sha256:pol",
		RoleIDs:                      []string{"role-a"},
		PermissionCatalogEnforced:    true,
		AllowedPermissionFeatures:    []string{"code_search"},
		AllowedPermissionDataClasses: []string{"code"},
		AllScopes:                    true,
		AllowedScopeIDs:              []string{"scope-1"},
		AllowedRepositoryIDs:         []string{"repo-1"},
		ExternalProviderConfigID:     "prov-1",
	}
	roundTrip := fromCoreServeAuthContext(toCoreServeAuthContext(want))
	if !reflect.DeepEqual(roundTrip, want) {
		t.Fatalf("AuthContext round-trip mismatch:\n got=%+v\nwant=%+v", roundTrip, want)
	}
}

type recordingLocalAuditAppender struct {
	events []governanceaudit.Event
}

func (r *recordingLocalAuditAppender) Append(_ context.Context, events []governanceaudit.Event) error {
	r.events = append(r.events, events...)
	return nil
}

func TestBridgeGovernanceAuditAppenderParity(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	rec := &recordingLocalAuditAppender{}
	deps := BridgeCoreServeAuthDeps(authhttp.AuthMiddlewareDeps{
		APIKey:                    "shared-k",
		AuthEnforcementConfigured: true,
		Governance: authhttp.GovernanceStatusConfig{
			Mode:               "hosted_single_tenant",
			State:              "enforcing",
			PolicyRevisionHash: "sha256:12345678",
			TokenConfigured:    true,
			Reasons:            []string{"shared_token_mode"},
		},
		GovernanceAudit: rec,
		CookieSecure:    authhttp.CookieSecureAlways,
	})
	if deps.Governance.Mode != "hosted_single_tenant" || deps.CookieSecure != coreserve.CookieSecureAlways {
		t.Fatalf("bridged deps metadata mismatch: %+v", deps)
	}
	in := coreserve.GovernanceAuditEvent{
		Type:               "auth_denied",
		ActorClass:         "scoped_token",
		ActorIDHash:        "sha256:actor",
		ServicePrincipalID: "sp-1",
		ScopeClass:         "repository",
		ScopeIDHash:        "sha256:scope",
		Decision:           "deny",
		ReasonCode:         "forbidden",
		CorrelationID:      "corr-1",
		PolicyRevisionHash: "sha256:pol",
		OccurredAt:         now,
		TenantID:           "t-1",
		WorkspaceID:        "w-1",
	}
	if err := deps.GovernanceAudit.Append(context.Background(), []coreserve.GovernanceAuditEvent{in}); err != nil {
		t.Fatalf("Append error: %v", err)
	}
	if len(rec.events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(rec.events))
	}
	got := rec.events[0]
	if string(got.Type) != string(in.Type) || got.ActorIDHash != in.ActorIDHash ||
		got.ServicePrincipalID != in.ServicePrincipalID || got.CorrelationID != in.CorrelationID ||
		got.TenantID != in.TenantID || got.WorkspaceID != in.WorkspaceID || !got.OccurredAt.Equal(now) {
		t.Fatalf("bridged audit event mismatch: got=%+v want=%+v", got, in)
	}
}

type localCountingScopedResolver struct {
	calls atomic.Int64
	token string
}

func (r *localCountingScopedResolver) ResolveScopedToken(_ context.Context, cred string) (queryauth.AuthContext, bool, error) {
	r.calls.Add(1)
	if cred == r.token {
		return queryauth.AuthContext{
			Mode:        queryauth.AuthModeScoped,
			TenantID:    "t-bridge",
			WorkspaceID: "w-bridge",
			AllScopes:   true,
		}, true, nil
	}
	return queryauth.AuthContext{}, false, nil
}

type localCountingSessionResolver struct {
	calls       atomic.Int64
	sessionHash string
}

func (r *localCountingSessionResolver) ResolveBrowserSession(_ context.Context, sessionHash, _ string, _ bool, _ time.Time) (queryauth.AuthContext, bool, error) {
	r.calls.Add(1)
	if sessionHash == r.sessionHash {
		return queryauth.AuthContext{
			Mode:        queryauth.AuthModeBrowserSession,
			TenantID:    "t-bridge",
			WorkspaceID: "w-bridge",
			AllScopes:   true,
		}, true, nil
	}
	return queryauth.AuthContext{}, false, nil
}

// TestBridgeSharesSinglePerRequestMemoAcrossLocalAndCoreServe proves that when
// a request traverses both a local authhttp gate and a Wave 3 coreserve gate
// via BridgeCoreServeAuthDeps, the underlying resolver executes at most once.
func TestBridgeSharesSinglePerRequestMemoAcrossLocalAndCoreServe(t *testing.T) {
	t.Parallel()

	scoped := &localCountingScopedResolver{token: "eshu_bridge_tok"}
	sessions := &localCountingSessionResolver{sessionHash: testSecretHash("bridge-sess")}
	localDeps := MemoizeLocalAuthDeps(authhttp.AuthMiddlewareDeps{
		APIKey:                    "shared-bridge-key",
		ScopedTokenResolver:       scoped,
		BrowserSessionResolver:    sessions,
		AuthEnforcementConfigured: true,
	})
	bridged := BridgeCoreServeAuthDeps(localDeps)

	// Inner coreserve gate nested inside outer local authhttp gate.
	inner := coreserve.WrapCoreAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := queryauth.AuthContextFromContext(r.Context()); !ok {
			t.Error("missing local queryauth.AuthContext")
		}
		if _, ok := coreserve.AuthContextFromContext(r.Context()); !ok {
			t.Error("missing bridged coreserve.AuthContext")
		}
		w.WriteHeader(http.StatusOK)
	}), bridged)

	srv := NewServer("shared-bridge-key").
		WithTelemetry(nil).
		WithUnifiedAuth(true).
		WithLocalUnifiedAuthDeps(localDeps)

	// 1. Scoped bearer token resolves once across both gates.
	req := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req.Header.Set("Authorization", "Bearer eshu_bridge_tok")
	rec := httptest.NewRecorder()
	srv.serveUnifiedLocalGate(rec, req, inner)
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped nested gate = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if got := scoped.calls.Load(); got != 1 {
		t.Fatalf("scoped resolver calls = %d, want 1", got)
	}

	// 2. Browser session resolves once across both gates.
	req2 := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req2.AddCookie(&http.Cookie{Name: "eshu_session", Value: "bridge-sess"})
	rec2 := httptest.NewRecorder()
	srv.serveUnifiedLocalGate(rec2, req2, inner)
	if rec2.Code != http.StatusOK {
		t.Fatalf("session nested gate = %d %q, want 200", rec2.Code, rec2.Body.String())
	}
	if got := sessions.calls.Load(); got != 1 {
		t.Fatalf("session resolver calls = %d, want 1", got)
	}

	// 3. Legacy shared-key mode dual-stamps BOTH local and coreserve AuthContext slots.
	legacySrv := NewServer("shared-bridge-key").WithUnifiedAuth(false)
	ctx := legacySrv.withLegacySharedAuthContext(context.Background())
	if a, ok := queryauth.AuthContextFromContext(ctx); !ok || a.Mode != queryauth.AuthModeShared {
		t.Fatalf("legacy local AuthContext = (%+v, %v), want shared", a, ok)
	}
	if a, ok := coreserve.AuthContextFromContext(ctx); !ok || a.Mode != coreserve.AuthModeShared {
		t.Fatalf("legacy coreserve AuthContext = (%+v, %v), want shared", a, ok)
	}
}
