// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type standaloneZeroRowsConnector struct{}

func (standaloneZeroRowsConnector) Connect(context.Context) (driver.Conn, error) {
	return standaloneZeroRowsConn{}, nil
}
func (standaloneZeroRowsConnector) Driver() driver.Driver { return nil }

type standaloneZeroRowsConn struct{}

func (standaloneZeroRowsConn) Prepare(string) (driver.Stmt, error) { return nil, nil }
func (standaloneZeroRowsConn) Close() error                        { return nil }
func (standaloneZeroRowsConn) Begin() (driver.Tx, error)           { return nil, nil }
func (standaloneZeroRowsConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}

func testSecretHash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return "sha256:" + hex.EncodeToString(sum[:])
}

type standaloneAuditRecorder struct {
	mu     sync.Mutex
	events []coreserve.GovernanceAuditEvent
}

func (r *standaloneAuditRecorder) Append(_ context.Context, events []coreserve.GovernanceAuditEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, events...)
	return nil
}

func (r *standaloneAuditRecorder) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

type standaloneScopedResolver struct {
	tokens map[string]coreserve.AuthContext
}

func (r standaloneScopedResolver) ResolveScopedToken(_ context.Context, raw string) (coreserve.AuthContext, bool, error) {
	ctx, ok := r.tokens[raw]
	return ctx, ok, nil
}

type standaloneSessionResolver struct {
	sessHash  string
	csrfHash  string
	ctx       coreserve.AuthContext
	csrfCheck coreserve.BrowserSessionResolver
}

func (r standaloneSessionResolver) ResolveBrowserSession(ctx context.Context, sessHash, csrfHash string, requireCSRF bool, now time.Time) (coreserve.AuthContext, bool, error) {
	if sessHash != r.sessHash {
		return coreserve.AuthContext{}, false, nil
	}
	if requireCSRF && csrfHash != r.csrfHash {
		return r.csrfCheck.ResolveBrowserSession(ctx, sessHash, "", true, now)
	}
	return r.ctx, true, nil
}

type standaloneAdminStore struct{}

func (standaloneAdminStore) ListDeadLetterWorkItems(context.Context, apilibadmin.DeadLetterListFilter) ([]apilibadmin.DeadLetterWorkItem, error) {
	return nil, nil
}

func (standaloneAdminStore) ListWorkItems(context.Context, apilibadmin.WorkItemFilter) ([]apilibadmin.WorkItem, error) {
	return nil, nil
}

func (standaloneAdminStore) CheckDeltaUnionCompleteness(context.Context, []string) (apilibadmin.DeltaUnionCompletenessReport, error) {
	return apilibadmin.DeltaUnionCompletenessReport{}, nil
}

func (standaloneAdminStore) ListTerminalFailures(context.Context, apilibadmin.TerminalFailureListFilter) (apilibadmin.TerminalFailureListPage, error) {
	return apilibadmin.TerminalFailureListPage{}, nil
}

func (standaloneAdminStore) ListTerminalFailureAcks(context.Context, apilibadmin.TerminalFailureAckListFilter) ([]apilibadmin.TerminalFailureAckRecord, error) {
	return nil, nil
}

type standaloneAuthProviderStore struct{}

func (standaloneAuthProviderStore) ListLoginProviders(context.Context, string) ([]coreserve.AuthProviderItem, error) {
	return nil, nil
}

func (standaloneAuthProviderStore) GetRequireSSO(context.Context, string) (bool, error) {
	return false, nil
}

func (standaloneAuthProviderStore) GetPublicRequireSSO(context.Context, string) (bool, error) {
	return false, nil
}

func (standaloneAuthProviderStore) SetupNeeded(context.Context) (bool, error) {
	return false, nil
}

// TestUnifiedAuthStandaloneZeroRelay proves Stage-1 standalone mode
// (coreBaseURL == "", s.core == nil, unifiedAuth == true) routes every
// credential class locally across representative routes from every wave
// family without any core contact or nil-core 503s.
func TestUnifiedAuthStandaloneZeroRelay(t *testing.T) {
	t.Parallel()

	const (
		sharedKey    = "standalone-shared-key"
		scopedToken  = "standalone-scoped-token"
		oidcToken    = "standalone-oidc-token"
		sessionValue = "standalone-session-cookie"
		csrfValue    = "standalone-csrf-secret"
	)

	audit := &standaloneAuditRecorder{}
	resolver := standaloneScopedResolver{
		tokens: map[string]coreserve.AuthContext{
			scopedToken: {
				Mode:                 coreserve.AuthModeScoped,
				TenantID:             "t-scoped",
				WorkspaceID:          "w-scoped",
				SubjectClass:         "service_principal",
				SubjectIDHash:        "sub-scoped",
				AllowedRepositoryIDs: []string{"repo-1"},
			},
			oidcToken: {
				Mode:                     coreserve.AuthModeScoped,
				TenantID:                 "t-oidc",
				WorkspaceID:              "w-oidc",
				SubjectClass:             "oidc_user",
				SubjectIDHash:            "sub-oidc",
				ExternalProviderConfigID: "oidc-provider-1",
				AllScopes:                false,
			},
		},
	}
	zeroRowsDB := sql.OpenDB(standaloneZeroRowsConnector{})
	t.Cleanup(func() { _ = zeroRowsDB.Close() })
	sessions := standaloneSessionResolver{
		sessHash:  testSecretHash(sessionValue),
		csrfHash:  testSecretHash(csrfValue),
		csrfCheck: coreserve.NewBrowserSessionResolver(zeroRowsDB, nil),
		ctx: coreserve.AuthContext{
			Mode:          coreserve.AuthModeBrowserSession,
			TenantID:      "t-sess",
			WorkspaceID:   "w-sess",
			SubjectClass:  "browser_user",
			SubjectIDHash: "sub-sess",
			AllScopes:     true,
		},
	}
	deps := coreserve.CoreServeDeps{
		APIKey:                    sharedKey,
		ScopedTokenResolver:       resolver,
		BrowserSessionResolver:    sessions,
		AuthEnforcementConfigured: true,
		GovernanceAudit:           audit,
	}

	var mu sync.Mutex
	var observedAuths []coreserve.AuthContext
	echoMux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ctx, ok := coreserve.AuthContextFromContext(r.Context()); ok {
			mu.Lock()
			observedAuths = append(observedAuths, ctx)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	wrappedMount := coreserve.WrapCoreAuth(echoMux, deps)
	wrappedLibrary := coreserve.WrapCoreAuth(echoMux, deps)
	store := standaloneAdminStore{}
	authProviders := standaloneAuthProviderStore{}

	srv := NewServer("", sharedKey).
		WithTelemetry(nil).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(deps).
		WithAuthCompute(true).
		WithAuthProviderStore(authProviders).
		WithAuthG2Library(wrappedLibrary).
		WithAuthG3Library(wrappedLibrary).
		WithAuthG5aLibrary(wrappedLibrary).
		WithAuthG6aLibrary(wrappedLibrary).
		WithAuthG6bLibrary(wrappedLibrary).
		WithDeadLetterStore(store).
		WithWorkItemStore(store).
		WithDeltaUnionCompute(true).WithDeltaUnionStore(store, 100).
		WithCollectorFailuresCompute(true).WithCollectorFailureStore(store).
		WithCollectorAcksCompute(true).WithCollectorAckStore(store).
		WithAdminMutationCompute(AdminMutationRecoverGenerations, true).
		WithAdminMutationHandler(AdminMutationRecoverGenerations, wrappedMount).
		WithSupplyChainCompute(true).WithSupplyChainLibrary(wrappedLibrary).WithSupplyChainStoreReady(true).
		WithSupplyChainSuppressionCompute(true).WithSupplyChainSuppressionLibrary(wrappedLibrary).WithSupplyChainSuppressionWriteReady(true).
		WithStatusCompute(true).WithStatusLibrary(wrappedLibrary).WithStatusStoreReady(true).WithStatusGraphReady(true).
		WithRepositoriesCompute(true).WithRepositoriesLibrary(wrappedLibrary).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true).
		WithImpactCompute(true).WithImpactLibrary(wrappedLibrary).WithImpactGraphReady(true).WithImpactDBReady(true).
		WithFindingsFlags(FindingsFlags{SecretsIAM: true}).WithFindingsLibrary(wrappedLibrary).WithFindingsDBReady(true).WithFindingsGraphReady(true).
		WithDependenciesCompute(true).WithDependenciesLibrary(wrappedLibrary).WithDependenciesGraphReady(true).
		WithComponentExtensionsCompute(true).WithComponentExtensionsLibrary(wrappedLibrary).
		WithSurfaceInventoryCompute(true).WithSurfaceInventoryLibrary(wrappedLibrary).
		WithFreshnessCompute(true).WithFreshnessComputeLibrary(wrappedLibrary).WithFreshnessDBReady(true).
		WithEntitiesCompute(true).WithEntitiesLibrary(wrappedLibrary).WithEntitiesGraphReady(true).WithEntitiesDBReady(true).
		WithCompareCompute(true).WithCompareLibrary(wrappedLibrary).WithCompareGraphReady(true).WithCompareDBReady(true).
		WithWaveCompute(WaveLaneCloudRuntimeDrift, true).WithWaveComputeHandler(WaveLaneCloudRuntimeDrift, wrappedLibrary).WithWaveComputeReady(WaveLaneCloudRuntimeDrift, true).
		WithWaveCompute(WaveLaneInvestigationsSupplyChainImpact, true).WithWaveComputeHandler(WaveLaneInvestigationsSupplyChainImpact, wrappedLibrary).WithWaveComputeReady(WaveLaneInvestigationsSupplyChainImpact, true).
		WithWaveCompute(WaveLaneRelationshipsCatalog, true).WithWaveComputeHandler(WaveLaneRelationshipsCatalog, wrappedLibrary).WithWaveComputeReady(WaveLaneRelationshipsCatalog, true).
		WithWaveCompute(WaveLaneAnswerQualityScore, true).WithWaveComputeHandler(WaveLaneAnswerQualityScore, wrappedMount).WithWaveComputeReady(WaveLaneAnswerQualityScore, true).
		WithCapabilitiesCompute(true).WithCapabilitiesLibrary(wrappedLibrary).
		WithAskCompute(true).WithAskHandler(wrappedMount).
		WithServiceReportCompute(true).WithServiceReportLibrary(wrappedMount).
		WithContentComputeFlags(func(string) string { return "1" }).WithContentLibrary(wrappedLibrary).
		WithCodeBundlesCompute(true).WithCodeBundlesHandler(wrappedMount).
		WithCodeCypherCompute(true).WithCodeCypherHandler(wrappedMount).
		WithCodeCallChainCompute(true).WithCodeCallChainHandler(wrappedMount).
		WithDeadCodeCompute(true).WithDeadCodeHandler(wrappedMount).
		WithCodeSecretsCompute(true).WithCodeSecretsHandler(wrappedMount).
		WithCodeLanguageQueryCompute(true).WithCodeLanguageQueryHandler(wrappedMount).
		WithCodeSearchCompute(true).WithCodeSearchHandler(wrappedMount).
		WithCodeDivergenceFindingsCompute(true).WithCodeDivergenceFindingsHandler(wrappedMount).
		WithCodeTopicsInvestigateCompute(true).WithCodeTopicsInvestigateHandler(wrappedMount).
		WithCodeFlowCfgSummaryCompute(true).WithCodeFlowCfgSummaryHandler(wrappedMount)

	coreCounter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	// Shared key reaches every wave family locally with zero core calls & zero nil-core 503s.
	sharedRoutes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v0/admin/dead-letters/query", `{"limit":5,"timeout_ms":1000}`},
		{http.MethodPost, "/api/v0/admin/work-items/query", `{"limit":5,"timeout_ms":1000}`},
		{http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s1", ""},
		{http.MethodPost, "/api/v0/admin/collector-failures/query", `{"collector_kind":"git","instance_id":"inst-1","limit":5}`},
		{http.MethodPost, "/api/v0/admin/collector-failures/acknowledgements/query", `{"collector_kind":"git","instance_id":"inst-1","limit":5}`},
		{http.MethodPost, "/api/v0/admin/recover-generations", `{}`},
		{http.MethodPost, "/api/v0/supply-chain/impact/suppressions", `{}`},
		{http.MethodGet, "/api/v0/index-status", ""},
		{http.MethodGet, "/api/v0/supply-chain/advisories", ""},
		{http.MethodGet, "/api/v0/repositories", ""},
		{http.MethodPost, "/api/v0/impact/blast-radius", `{}`},
		{http.MethodGet, "/api/v0/secrets-iam/posture-summary", ""},
		{http.MethodGet, "/api/v0/dependencies", ""},
		{http.MethodGet, "/api/v0/component-extensions", ""},
		{http.MethodGet, "/api/v0/surface-inventory", ""},
		{http.MethodGet, "/api/v0/freshness/changed-since", ""},
		{http.MethodPost, "/api/v0/entities/resolve", `{}`},
		{http.MethodPost, "/api/v0/compare/environments", `{}`},
		{http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{}`},
		{http.MethodGet, "/api/v0/investigations/supply-chain/impact/packet", ""},
		{http.MethodPost, "/api/v0/relationships/catalog", `{}`},
		{http.MethodPost, "/api/v0/answer-quality/score", `{}`},
		{http.MethodGet, "/api/v0/capabilities", ""},
		{http.MethodPost, "/api/v0/ask", `{}`},
		{http.MethodPost, "/api/v0/service/report/compose", `{}`},
		{http.MethodPost, "/api/v0/content/files/read", `{}`},
		{http.MethodPost, "/api/v0/content/files/search", `{}`},
		{http.MethodPost, "/api/v0/code/bundles", `{}`},
		{http.MethodPost, "/api/v0/code/cypher", `{}`},
		{http.MethodPost, "/api/v0/code/call-chain", `{}`},
		{http.MethodPost, "/api/v0/code/dead-code", `{}`},
		{http.MethodPost, "/api/v0/code/security/secrets/investigate", `{}`},
		{http.MethodPost, "/api/v0/code/language-query", `{}`},
		{http.MethodPost, "/api/v0/code/search", `{}`},
		{http.MethodPost, "/api/v0/code/divergence/findings", `{}`},
		{http.MethodPost, "/api/v0/code/topics/investigate", `{}`},
		{http.MethodPost, "/api/v0/code/flow/cfg-summary", `{}`},
		{http.MethodGet, "/api/v0/auth/sessions", ""},
		{http.MethodGet, "/api/v0/auth/admin/sign-in-policy", ""},
		{http.MethodPatch, "/api/v0/auth/admin/sign-in-policy", `{}`},
	}
	for _, rt := range sharedRoutes {
		req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
		req.Header.Set("Authorization", "Bearer "+sharedKey)
		if rt.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("shared-key %s %s = %d %q, want 200", rt.method, rt.path, rec.Code, rec.Body.String())
		}
	}

	// Foreign scoped + OIDC credentials are NEVER overwritten with ContextWithSharedAuthContext
	// and reach allowlisted routes locally while non-allowlisted admin/mutation routes fail closed 403.
	mu.Lock()
	observedAuths = nil
	mu.Unlock()

	for _, tc := range []struct {
		name   string
		token  string
		method string
		path   string
		body   string
		wantID string
		want   int
	}{
		{name: "scoped_allowlisted_d3", token: scopedToken, method: http.MethodPost, path: "/api/v0/admin/dead-letters/query", body: `{"limit":5,"timeout_ms":1000}`, want: http.StatusOK},
		{name: "scoped_mount_code_bundles", token: scopedToken, method: http.MethodPost, path: "/api/v0/code/bundles", body: `{}`, wantID: "sub-scoped", want: http.StatusOK},
		{name: "oidc_mount_code_search", token: oidcToken, method: http.MethodPost, path: "/api/v0/code/search", body: `{}`, wantID: "sub-oidc", want: http.StatusOK},
		{name: "scoped_denied_work_items", token: scopedToken, method: http.MethodPost, path: "/api/v0/admin/work-items/query", body: `{"limit":5,"timeout_ms":1000}`, want: http.StatusForbidden},
		{name: "scoped_denied_admin_mutation", token: scopedToken, method: http.MethodPost, path: "/api/v0/admin/recover-generations", body: `{}`, want: http.StatusForbidden},
		{name: "scoped_denied_answer_quality_score", token: scopedToken, method: http.MethodPost, path: "/api/v0/answer-quality/score", body: `{}`, want: http.StatusForbidden},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+tc.token)
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s (%s %s) = %d %q, want %d", tc.name, tc.method, tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
	mu.Lock()
	sawScoped, sawOIDC := false, false
	for _, ctx := range observedAuths {
		if ctx.SubjectIDHash == "sub-scoped" && ctx.Mode == coreserve.AuthModeScoped && ctx.TenantID == "t-scoped" {
			sawScoped = true
		}
		if ctx.SubjectIDHash == "sub-oidc" && ctx.Mode == coreserve.AuthModeScoped && ctx.ExternalProviderConfigID == "oidc-provider-1" {
			sawOIDC = true
		}
		if ctx.Mode == coreserve.AuthModeShared {
			t.Fatalf("foreign credential was overwritten with shared AuthContext: %+v", ctx)
		}
	}
	mu.Unlock()
	if !sawScoped || !sawOIDC {
		t.Fatalf("missing preserved caller AuthContext (sawScoped=%v, sawOIDC=%v)", sawScoped, sawOIDC)
	}

	// Browser session cookie: GET allowed, POST without CSRF 403, POST with CSRF 200 preserving session ctx.
	sessGet := httptest.NewRequest(http.MethodGet, "/api/v0/repositories", nil)
	sessGet.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: sessionValue})
	sessGetRec := httptest.NewRecorder()
	h.ServeHTTP(sessGetRec, sessGet)
	if sessGetRec.Code != http.StatusOK {
		t.Fatalf("browser session GET /api/v0/repositories = %d %q, want 200", sessGetRec.Code, sessGetRec.Body.String())
	}

	sessNoCSRF := httptest.NewRequest(http.MethodPost, "/api/v0/code/bundles", strings.NewReader(`{}`))
	sessNoCSRF.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: sessionValue})
	sessNoCSRFRec := httptest.NewRecorder()
	h.ServeHTTP(sessNoCSRFRec, sessNoCSRF)
	if sessNoCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("browser session POST without CSRF = %d %q, want 403", sessNoCSRFRec.Code, sessNoCSRFRec.Body.String())
	}

	sessCSRF := httptest.NewRequest(http.MethodPost, "/api/v0/admin/recover-generations", strings.NewReader(`{}`))
	sessCSRF.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: sessionValue})
	sessCSRF.Header.Set("X-Eshu-CSRF", csrfValue)
	sessCSRFRec := httptest.NewRecorder()
	h.ServeHTTP(sessCSRFRec, sessCSRF)
	if sessCSRFRec.Code != http.StatusOK {
		t.Fatalf("browser session POST with valid CSRF = %d %q, want 200", sessCSRFRec.Code, sessCSRFRec.Body.String())
	}

	// Credential-less protected requests return 401 with Bearer challenge and record audit events.
	beforeAudit := audit.len()
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/api/v0/repositories", nil))
	if unauth.Code != http.StatusUnauthorized || !strings.Contains(unauth.Header().Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("credential-less GET /api/v0/repositories = %d headers=%v, want 401 Bearer", unauth.Code, unauth.Header())
	}
	if audit.len() <= beforeAudit {
		t.Fatal("credential-less 401 did not record a governance audit event")
	}

	// Public & pre-auth credential-less routes succeed with zero bearer token and zero core calls.
	t.Run("public_and_login_routes_unauthenticated", func(t *testing.T) {
		beforeCore := coreCounter.Calls()
		for _, pub := range []struct {
			method string
			path   string
			body   string
		}{
			{http.MethodGet, "/health", ""},
			{http.MethodGet, "/readyz", ""},
			{http.MethodGet, "/metrics", ""},
			{http.MethodGet, "/api/v0/docs", ""},
			{http.MethodGet, "/api/v0/redoc", ""},
			{http.MethodGet, "/api/v0/openapi.json", ""},
			{http.MethodGet, "/api/v0/auth/providers", ""},
			{http.MethodGet, "/api/v0/auth/sign-in-policy", ""},
			{http.MethodGet, "/api/v0/auth/setup-state", ""},
			{http.MethodPost, "/api/v0/auth/local/login", `{}`},
		} {
			req := httptest.NewRequest(pub.method, pub.path, strings.NewReader(pub.body))
			if pub.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("public %s %s = %d %q, want 200", pub.method, pub.path, rec.Code, rec.Body.String())
			}
		}
		if got := coreCounter.Calls(); got != beforeCore {
			t.Fatalf("public routes triggered %d core calls, want 0", got-beforeCore)
		}
	})

	// Standalone /readyz reflects localReadyCheck errors cleanly.
	srv.WithLocalReadyCheck(func(context.Context) error { return errors.New("db down") })
	badReady := httptest.NewRecorder()
	h.ServeHTTP(badReady, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if badReady.Code != http.StatusServiceUnavailable {
		t.Fatalf("standalone /readyz with failing localReadyCheck = %d, want 503", badReady.Code)
	}

	if gotCalls := coreCounter.Calls(); gotCalls != 0 {
		t.Fatalf("forwardToCore called %d times in standalone unified auth mode, want 0", gotCalls)
	}
}

// TestUnifiedAuthHybridReadyz proves hybrid unified-auth mode (non-nil core
// origin) checks BOTH localReadyCheck and the core TCP dial on /readyz.
func TestUnifiedAuthHybridReadyz(t *testing.T) {
	t.Parallel()

	core := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(core.Close)

	srv := NewServer(core.URL, "shared-key").WithUnifiedAuth(true).WithTelemetry(nil)
	h := srv.Handler(DefaultV0Sunset)

	srv.WithLocalReadyCheck(func(context.Context) error { return nil })
	okRec := httptest.NewRecorder()
	h.ServeHTTP(okRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if okRec.Code != http.StatusOK {
		t.Fatalf("hybrid /readyz healthy local+core = %d %q, want 200", okRec.Code, okRec.Body.String())
	}

	srv.WithLocalReadyCheck(func(context.Context) error { return errors.New("local auth pool down") })
	badLocal := httptest.NewRecorder()
	h.ServeHTTP(badLocal, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if badLocal.Code != http.StatusServiceUnavailable {
		t.Fatalf("hybrid /readyz failing localReadyCheck = %d %q, want 503", badLocal.Code, badLocal.Body.String())
	}

	srv.WithLocalReadyCheck(func(context.Context) error { return nil })
	core.Close()
	badCore := httptest.NewRecorder()
	h.ServeHTTP(badCore, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if badCore.Code != http.StatusServiceUnavailable {
		t.Fatalf("hybrid /readyz dead core = %d %q, want 503", badCore.Code, badCore.Body.String())
	}
}
