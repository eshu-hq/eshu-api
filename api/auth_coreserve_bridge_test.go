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

func assertNoZeroExportedFields(t *testing.T, path string, val any) {
	t.Helper()
	checkNoZeroExportedValue(t, path, reflect.ValueOf(val))
}

func checkNoZeroExportedValue(t *testing.T, path string, v reflect.Value) {
	t.Helper()
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			t.Errorf("%s is nil", path)
			return
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		if v.IsZero() {
			t.Errorf("%s is zero", path)
		}
		return
	}
	typ := v.Type()
	for i := range v.NumField() {
		sf := typ.Field(i)
		if !sf.IsExported() {
			continue
		}
		fv := v.Field(i)
		fieldPath := path + "." + sf.Name
		if fv.IsZero() {
			t.Errorf("%s is zero", fieldPath)
			continue
		}
		switch fv.Kind() {
		case reflect.Struct:
			if hasExportedFields(fv.Type()) {
				checkNoZeroExportedValue(t, fieldPath, fv)
			}
		case reflect.Slice:
			if fv.Len() == 0 {
				t.Errorf("%s is empty slice", fieldPath)
				continue
			}
			for j := range fv.Len() {
				elem := fv.Index(j)
				if elem.Kind() == reflect.Struct && hasExportedFields(elem.Type()) {
					checkNoZeroExportedValue(t, fieldPath, elem)
				}
			}
		}
	}
}

func hasExportedFields(typ reflect.Type) bool {
	for i := range typ.NumField() {
		if typ.Field(i).IsExported() {
			return true
		}
	}
	return false
}

// TestAuthContextCoreServeBridgeParity locks 1:1 exported field parity between
// local queryauth.AuthContext and coreserve.AuthContext (and governance audit
// events / governance status config / audit summary) so no field can drift
// silently during the Wave 2 transition bridge.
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
	assertStructFieldsMatch(t, "GovernanceAuditSummary",
		reflect.TypeFor[governanceaudit.Summary](),
		reflect.TypeFor[coreserve.GovernanceAuditSummary]())

	wantAuth := queryauth.AuthContext{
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
	csAuth := toCoreServeAuthContext(wantAuth)
	assertNoZeroExportedFields(t, "coreserve.AuthContext", csAuth)
	roundTrip := fromCoreServeAuthContext(csAuth)
	assertNoZeroExportedFields(t, "queryauth.AuthContext", roundTrip)
	if !reflect.DeepEqual(roundTrip, wantAuth) {
		t.Fatalf("AuthContext round-trip mismatch:\n got=%+v\nwant=%+v", roundTrip, wantAuth)
	}

	now := time.Date(2026, 12, 24, 15, 30, 0, 0, time.UTC)
	inEvent := coreserve.GovernanceAuditEvent{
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
	gotEvent := toLocalGovernanceAuditEvent(inEvent)
	assertNoZeroExportedFields(t, "governanceaudit.Event", gotEvent)
	wantEvent := governanceaudit.Event{
		Type:               governanceaudit.EventType("auth_denied"),
		ActorClass:         governanceaudit.ActorClass("scoped_token"),
		ActorIDHash:        "sha256:actor",
		ServicePrincipalID: "sp-1",
		ScopeClass:         governanceaudit.ScopeClass("repository"),
		ScopeIDHash:        "sha256:scope",
		Decision:           governanceaudit.Decision("deny"),
		ReasonCode:         "forbidden",
		CorrelationID:      "corr-1",
		PolicyRevisionHash: "sha256:pol",
		OccurredAt:         now,
		TenantID:           "t-1",
		WorkspaceID:        "w-1",
	}
	if !reflect.DeepEqual(gotEvent, wantEvent) {
		t.Fatalf("GovernanceAuditEvent conversion mismatch:\n got=%+v\nwant=%+v", gotEvent, wantEvent)
	}
}

func assertCoreServeCountSliceEqual[E ~struct {
	Name  string
	Count int
}](t *testing.T, label string, got []E, want []governanceaudit.Count) {
	t.Helper()
	if (got == nil) != (want == nil) {
		t.Fatalf("%s nil mismatch: got=%v want=%v", label, got == nil, want == nil)
	}
	if len(got) != len(want) {
		t.Fatalf("%s len = %d, want %d", label, len(got), len(want))
	}
	for i := range want {
		elem := struct {
			Name  string
			Count int
		}(got[i])
		if elem.Name != want[i].Name || elem.Count != want[i].Count {
			t.Fatalf("%s[%d] = %+v, want %+v", label, i, elem, want[i])
		}
	}
}

func TestToCoreServeGovernanceStatusConfigParity(t *testing.T) {
	t.Parallel()

	lastOccurred := time.Date(2026, 12, 24, 18, 45, 0, 0, time.UTC)
	in := authhttp.GovernanceStatusConfig{
		Mode:               "hosted_multi_tenant",
		State:              "enforcing",
		SourceKind:         "postgres",
		PolicyRevisionHash: "sha256:rev-1",
		AuthMode:           "scoped_token",
		TokenConfigured:    true,
		TenantMode:         "strict",
		WorkspaceMode:      "isolated",
		EgressMode:         "deny_by_default",
		RetentionMode:      "30d",
		RedactionState:     "active",
		AuditState:         "recording",
		ExtensionMode:      "allowlist",
		DeniedDecisions:    7,
		PolicySectionCount: 12,
		StaleSectionCount:  2,
		Reasons:            []string{"policy_loaded", "audit_enabled"},
		AuditSummary: governanceaudit.Summary{
			Total:            42,
			Allowed:          30,
			Denied:           10,
			Unavailable:      2,
			LastOccurredAt:   lastOccurred,
			EventTypeCounts:  []governanceaudit.Count{{Name: "auth_decision", Count: 35}, {Name: "egress", Count: 7}},
			DecisionCounts:   []governanceaudit.Count{{Name: "allow", Count: 30}, {Name: "deny", Count: 10}},
			ReasonCounts:     []governanceaudit.Count{{Name: "ok", Count: 30}, {Name: "forbidden", Count: 10}},
			ActorClassCounts: []governanceaudit.Count{{Name: "scoped_token", Count: 25}, {Name: "browser_session", Count: 17}},
			ScopeClassCounts: []governanceaudit.Count{{Name: "repository", Count: 40}, {Name: "tenant", Count: 2}},
		},
	}

	got := toCoreServeGovernanceStatusConfig(in)
	assertNoZeroExportedFields(t, "coreserve.GovernanceStatusConfig", got)

	if got.Mode != in.Mode ||
		got.State != in.State ||
		got.SourceKind != in.SourceKind ||
		got.PolicyRevisionHash != in.PolicyRevisionHash ||
		got.AuthMode != in.AuthMode ||
		got.TokenConfigured != in.TokenConfigured ||
		got.TenantMode != in.TenantMode ||
		got.WorkspaceMode != in.WorkspaceMode ||
		got.EgressMode != in.EgressMode ||
		got.RetentionMode != in.RetentionMode ||
		got.RedactionState != in.RedactionState ||
		got.AuditState != in.AuditState ||
		got.ExtensionMode != in.ExtensionMode ||
		got.DeniedDecisions != in.DeniedDecisions ||
		got.PolicySectionCount != in.PolicySectionCount ||
		got.StaleSectionCount != in.StaleSectionCount ||
		!reflect.DeepEqual(got.Reasons, in.Reasons) {
		t.Fatalf("GovernanceStatusConfig top-level mismatch:\n got=%+v\nwant=%+v", got, in)
	}

	gotSum := got.AuditSummary
	wantSum := in.AuditSummary
	if gotSum.Total != wantSum.Total ||
		gotSum.Allowed != wantSum.Allowed ||
		gotSum.Denied != wantSum.Denied ||
		gotSum.Unavailable != wantSum.Unavailable ||
		!gotSum.LastOccurredAt.Equal(wantSum.LastOccurredAt) {
		t.Fatalf("AuditSummary scalar mismatch:\n got=%+v\nwant=%+v", gotSum, wantSum)
	}
	assertCoreServeCountSliceEqual(t, "AuditSummary.EventTypeCounts", gotSum.EventTypeCounts, wantSum.EventTypeCounts)
	assertCoreServeCountSliceEqual(t, "AuditSummary.DecisionCounts", gotSum.DecisionCounts, wantSum.DecisionCounts)
	assertCoreServeCountSliceEqual(t, "AuditSummary.ReasonCounts", gotSum.ReasonCounts, wantSum.ReasonCounts)
	assertCoreServeCountSliceEqual(t, "AuditSummary.ActorClassCounts", gotSum.ActorClassCounts, wantSum.ActorClassCounts)
	assertCoreServeCountSliceEqual(t, "AuditSummary.ScopeClassCounts", gotSum.ScopeClassCounts, wantSum.ScopeClassCounts)

	// Nil slices remain nil; non-nil empty slices remain non-nil empty.
	zeroGot := toCoreServeGovernanceStatusConfig(authhttp.GovernanceStatusConfig{
		AuditSummary: governanceaudit.Summary{
			EventTypeCounts: nil,
			DecisionCounts:  []governanceaudit.Count{},
		},
	})
	assertCoreServeCountSliceEqual(t, "zero.EventTypeCounts", zeroGot.AuditSummary.EventTypeCounts, nil)
	assertCoreServeCountSliceEqual(t, "zero.DecisionCounts", zeroGot.AuditSummary.DecisionCounts, []governanceaudit.Count{})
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
