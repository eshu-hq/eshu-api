// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/repositoriesread"
	"github.com/eshu-hq/eshu-api/openapi"
)

// TestDeploymentConfigQuery_AuthAndFlagMatrix pins the auth boundary,
// flag-OFF local 503, unwired/unready 503 gates, family-deny 403, and
// trailing-slash behavior for POST /api/v0/deployment-config/query.
func TestDeploymentConfigQuery_AuthAndFlagMatrix(t *testing.T) {
	t.Parallel()

	stub := &deployConfigDBStub{seed: newDeployConfigSeed()}
	counter := &repositoriesCountingMux{Handler: newDeployConfigCoreMux(t, stub, nil)}
	armed := NewServer(skeletonTestKey).
		WithRepositoriesCompute(true).
		WithRepositoriesLibrary(counter).
		WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(true).
		Handler(DefaultV0Sunset)

	for _, tc := range []struct {
		name   string
		header string
		cookie string
	}{
		{"keyless", "", ""},
		{"wrong key", "Bearer wrong-key", ""},
		{"foreign scoped token", "Bearer scoped-foreign-token", ""},
		{"session cookie without unified auth", "", "eshu_session=abc"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/deployment-config/query", strings.NewReader(`{}`))
		if tc.header != "" {
			req.Header.Set("Authorization", tc.header)
		}
		if tc.cookie != "" {
			req.Header.Set("Cookie", tc.cookie)
		}
		rec := httptest.NewRecorder()
		armed.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401", tc.name, rec.Code)
		}
	}
	if counter.calls.Load() != 0 {
		t.Fatalf("unauthenticated requests reached library %d times", counter.calls.Load())
	}

	off := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)
	for _, target := range []string{"/api/v0/deployment-config/query", "/api/v0/deployment-config/query/"} {
		rec := doDeployConfigPOST(off, target, `{}`, skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("flag OFF %s = %d %s, want 503", target, rec.Code, rec.Body.String())
		}
		assertBackendUnavailable(t, rec)
	}

	unready := []*Server{
		NewServer(skeletonTestKey).WithRepositoriesCompute(true).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true),
		NewServer(skeletonTestKey).WithRepositoriesCompute(true).WithRepositoriesLibrary(counter).WithRepositoriesDBReady(true),
		NewServer(skeletonTestKey).WithRepositoriesCompute(true).WithRepositoriesLibrary(counter).WithRepositoriesGraphReady(true),
	}
	for i, srv := range unready {
		rec := doDeployConfigPOST(srv.Handler(DefaultV0Sunset), "/api/v0/deployment-config/query", `{}`, skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("unready case %d = %d %s, want 503", i, rec.Code, rec.Body.String())
		}
		assertBackendUnavailable(t, rec)
	}
	if counter.calls.Load() != 0 {
		t.Fatalf("unready requests reached library %d times", counter.calls.Load())
	}

	denyRec := httptest.NewRecorder()
	armedSrv := NewServer(skeletonTestKey).WithRepositoriesCompute(true).WithRepositoriesLibrary(counter).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	armedSrv.serveRepositoriesLocalAs(denyRec, httptest.NewRequest(http.MethodPost, "/api/v0/deployment-config/query", strings.NewReader(`{}`)), false, true)
	if denyRec.Code != http.StatusForbidden || !strings.Contains(denyRec.Body.String(), d4FamilyDenyMessage) {
		t.Fatalf("family deny = %d %q, want 403 %q", denyRec.Code, denyRec.Body.String(), d4FamilyDenyMessage)
	}
}

// TestDeploymentConfigQuery_ParityAndValidation proves byte parity vs
// standalone coreserve across /api/v0, /api/v1, EnvelopeMIME, cursors,
// metadata secret stripping, and 400 validation paths, with zero
// http.DefaultTransport calls. Not parallel: swaps http.DefaultTransport.
func TestDeploymentConfigQuery_ParityAndValidation(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	stub := &deployConfigDBStub{seed: newDeployConfigSeed()}
	coreMux := newDeployConfigCoreMux(t, stub, nil)
	srv := NewServer(skeletonTestKey).
		WithRepositoriesCompute(true).
		WithRepositoriesLibrary(coreMux).
		WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(true)
	armed := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(v1PrefixAliasMiddleware(srv.instrumented(viaNative, coreMux)), DefaultV0Sunset)

	for _, tc := range []struct {
		name       string
		v0Target   string
		v1Target   string
		body       string
		accept     string
		wantStatus int
		wantParts  []string
		forbidPart string
	}{
		{"all repos", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{}`, "", http.StatusOK, []string{`"count":3`}, ""},
		{"envelope mime", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"config_kind":"datasource"}`, EnvelopeMIME, http.StatusOK, []string{`"count":1`, `"ent-1"`}, `"ent-2"`},
		{"service_name lookup", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"service_name":"payments"}`, "", http.StatusOK, []string{`"count":2`, `"ent-1"`, `"ent-2"`}, `"ent-3"`},
		{"service_id lookup", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"service_id":"svc-payments"}`, "", http.StatusOK, []string{`"count":2`, `"ent-1"`, `"ent-2"`, `"service_id":"svc-payments"`}, `"ent-3"`},
		{"service_id unknown 200", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"service_id":"svc-missing"}`, "", http.StatusOK, []string{`"count":0`, `"service_id":"svc-missing"`}, `"ent-1"`},
		{"service_id and service_name mismatch 200", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"service_id":"svc-payments","service_name":"billing"}`, "", http.StatusOK, []string{`"count":0`}, `"ent-1"`},
		{"repo_id valid", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"repo_id":"repo-a"}`, "", http.StatusOK, []string{`"count":2`}, `"ent-3"`},
		{"repo_id non-canonical selector", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"repo_id":"payments"}`, "", http.StatusOK, []string{`"count":2`, `"ent-1"`, `"ent-2"`}, `"ent-3"`},
		{"provider filter", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"provider":"postgres"}`, "", http.StatusOK, []string{`"count":1`, `"ent-1"`}, `"ent-2"`},
		{"jndi_name filter", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"jndi_name":"jdbc/OrdersDS"}`, "", http.StatusOK, []string{`"count":1`, `"ent-2"`}, `"ent-1"`},
		{"host filter", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"host":"db.internal"}`, "", http.StatusOK, []string{`"count":1`, `"ent-1"`}, `"ent-3"`},
		{"repo_id canonical unknown 200", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"repo_id":"repo-missing"}`, "", http.StatusOK, []string{`"count":0`}, ""},
		{"repo_id selector missing 404", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"repo_id":"missing-service"}`, "", http.StatusNotFound, nil, ""},
		{"trailing slash 404 parity", "/api/v0/deployment-config/query/", "/api/v1/deployment-config/query/", `{}`, "", http.StatusNotFound, nil, ""},
		{"empty body 400", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", ``, "", http.StatusBadRequest, nil, ""},
		{"malformed json 400", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{bad`, "", http.StatusBadRequest, nil, ""},
		{"unknown field 400", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"bogus":1}`, "", http.StatusBadRequest, nil, ""},
		{"bad config_kind 400", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"config_kind":"bogus"}`, "", http.StatusBadRequest, nil, ""},
		{"limit zero 400", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"limit":0}`, "", http.StatusBadRequest, nil, ""},
		{"limit over max 400", "/api/v0/deployment-config/query", "/api/v1/deployment-config/query", `{"limit":201}`, "", http.StatusBadRequest, nil, ""},
	} {
		want := doDeployConfigPOST(standalone, tc.v0Target, tc.body, skeletonTestKey, tc.accept)
		if want.Code != tc.wantStatus {
			t.Fatalf("%s standalone = %d %s, want %d", tc.name, want.Code, want.Body.String(), tc.wantStatus)
		}
		for _, sub := range tc.wantParts {
			if !strings.Contains(want.Body.String(), sub) {
				t.Fatalf("%s body missing %q: %s", tc.name, sub, want.Body.String())
			}
		}
		if tc.forbidPart != "" && strings.Contains(want.Body.String(), tc.forbidPart) {
			t.Fatalf("%s body unexpectedly contained %q: %s", tc.name, tc.forbidPart, want.Body.String())
		}
		gotV0 := doDeployConfigPOST(armed, tc.v0Target, tc.body, skeletonTestKey, tc.accept)
		if gotV0.Code != want.Code || gotV0.Body.String() != want.Body.String() {
			t.Fatalf("%s v0 mismatch:\ngot  %d %s\nwant %d %s", tc.name, gotV0.Code, gotV0.Body.String(), want.Code, want.Body.String())
		}
		wantV1 := doDeployConfigPOST(standalone, tc.v1Target, tc.body, skeletonTestKey, tc.accept)
		gotV1 := doDeployConfigPOST(armed, tc.v1Target, tc.body, skeletonTestKey, tc.accept)
		if gotV1.Code != wantV1.Code || gotV1.Body.String() != wantV1.Body.String() {
			t.Fatalf("%s v1 mismatch:\ngot  %d %s\nwant %d %s", tc.name, gotV1.Code, gotV1.Body.String(), wantV1.Code, wantV1.Body.String())
		}
	}

	page1 := doDeployConfigPOST(armed, "/api/v0/deployment-config/query", `{"limit":1}`, skeletonTestKey, "")
	if page1.Code != http.StatusOK || strings.Contains(page1.Body.String(), "must-not-leak") || !strings.Contains(page1.Body.String(), `"source_cache_withheld":true`) {
		t.Fatalf("page1 body failed redaction checks: %d %s", page1.Code, page1.Body.String())
	}
	var env struct {
		NextCursor string `json:"next_cursor"`
		Truncated  bool   `json:"truncated"`
	}
	if err := json.Unmarshal(page1.Body.Bytes(), &env); err != nil || !env.Truncated || env.NextCursor == "" {
		t.Fatalf("expected truncated=true and non-empty next_cursor, got %+v err=%v body=%s", env, err, page1.Body.String())
	}
	page2 := doDeployConfigPOST(armed, "/api/v0/deployment-config/query", `{"limit":1,"cursor":"`+env.NextCursor+`"}`, skeletonTestKey, "")
	if page2.Code != http.StatusOK || !strings.Contains(page2.Body.String(), `"ent-2"`) {
		t.Fatalf("page2 expected ent-2, got %d %s", page2.Code, page2.Body.String())
	}
	var env2 struct {
		NextCursor string `json:"next_cursor"`
		Truncated  bool   `json:"truncated"`
	}
	if err := json.Unmarshal(page2.Body.Bytes(), &env2); err != nil || !env2.Truncated || env2.NextCursor == "" {
		t.Fatalf("page2 expected truncated=true and non-empty next_cursor, got %+v err=%v body=%s", env2, err, page2.Body.String())
	}
	page3 := doDeployConfigPOST(armed, "/api/v0/deployment-config/query", `{"limit":1,"cursor":"`+env2.NextCursor+`"}`, skeletonTestKey, "")
	if page3.Code != http.StatusOK || !strings.Contains(page3.Body.String(), `"ent-3"`) || strings.Contains(page3.Body.String(), `"truncated":true`) {
		t.Fatalf("page3 expected ent-3 with truncated=false, got %d %s", page3.Code, page3.Body.String())
	}
	if tripwire.calls.Load() != 0 {
		t.Fatalf("unexpected http.DefaultClient calls = %d", tripwire.calls.Load())
	}
}

// TestDeploymentConfigQuery_UnifiedAuthScopedToken proves scoped tokens
// enforce tenant repository grants under unifiedAuth (filtered repo_id,
// cross-tenant 404 denial, multi-repo ANY($1::text[]), empty-grant
// zero-SQL shortcut, and AllScopes 403 refusal under hosted_multi_tenant).
func TestDeploymentConfigQuery_UnifiedAuthScopedToken(t *testing.T) {
	t.Parallel()

	const (
		scopedRepoAToken     = "deploy-cfg-scoped-repo-a"
		scopedMultiRepoToken = "deploy-cfg-scoped-multi"
		scopedEmptyToken     = "deploy-cfg-scoped-empty"
		scopedAllScopesToken = "deploy-cfg-scoped-all"
		sessionValue         = "deploy-cfg-session"
		csrfValue            = "deploy-cfg-csrf"
	)
	resolver := standaloneScopedResolver{
		tokens: map[string]coreserve.AuthContext{
			scopedRepoAToken: {
				Mode:                 coreserve.AuthModeScoped,
				TenantID:             "t-a",
				WorkspaceID:          "w-a",
				SubjectClass:         "service_principal",
				SubjectIDHash:        "sub-a",
				AllowedRepositoryIDs: []string{"repo-a"},
			},
			scopedMultiRepoToken: {
				Mode:                 coreserve.AuthModeScoped,
				TenantID:             "t-multi",
				WorkspaceID:          "w-multi",
				SubjectClass:         "service_principal",
				SubjectIDHash:        "sub-multi",
				AllowedRepositoryIDs: []string{"repo-a", "repo-b"},
			},
			scopedEmptyToken: {
				Mode:          coreserve.AuthModeScoped,
				TenantID:      "t-empty",
				WorkspaceID:   "w-empty",
				SubjectClass:  "service_principal",
				SubjectIDHash: "sub-empty",
			},
			scopedAllScopesToken: {
				Mode:          coreserve.AuthModeScoped,
				TenantID:      "t-all",
				WorkspaceID:   "w-all",
				SubjectClass:  "service_principal",
				SubjectIDHash: "sub-all",
				AllScopes:     true,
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
	multiTenantGov := coreserve.GovernanceStatusConfigFromEnv(func(k string) string {
		if k == "ESHU_GOVERNANCE_MODE" {
			return "hosted_multi_tenant"
		}
		return ""
	}, true)

	stub := &deployConfigDBStub{seed: newDeployConfigSeed()}
	var authDeps coreserve.CoreServeDeps
	coreMux := newDeployConfigCoreMux(t, stub, func(d *coreserve.CoreServeDeps) {
		d.ScopedTokenResolver = resolver
		d.BrowserSessionResolver = sessions
		d.Governance = multiTenantGov
		authDeps = *d
	})
	handler := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(authDeps).
		WithRepositoriesCompute(true).
		WithRepositoriesLibrary(coreMux).
		WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(true).
		Handler(DefaultV0Sunset)

	emptyRec := doDeployConfigPOST(handler, "/api/v0/deployment-config/query", `{}`, scopedEmptyToken, "")
	if emptyRec.Code != http.StatusOK || !strings.Contains(emptyRec.Body.String(), `"count":0`) {
		t.Fatalf("empty-grant scoped token = %d %s", emptyRec.Code, emptyRec.Body.String())
	}
	if got := len(stub.recordedQueries()); got != 0 {
		t.Fatalf("empty-grant scoped token ran %d SQL queries, want 0", got)
	}

	scopedRec := doDeployConfigPOST(handler, "/api/v0/deployment-config/query", `{}`, scopedRepoAToken, "")
	if scopedRec.Code != http.StatusOK {
		t.Fatalf("repo-a scoped token = %d %s", scopedRec.Code, scopedRec.Body.String())
	}
	if strings.Contains(scopedRec.Body.String(), `"repo-b"`) || !strings.Contains(scopedRec.Body.String(), `"repo-a"`) {
		t.Fatalf("repo-a scoped response did not isolate tenant grants: %s", scopedRec.Body.String())
	}
	if queries := stub.recordedQueries(); len(queries) != 1 || !strings.Contains(queries[0].query, "repo_id = $1") {
		t.Fatalf("expected scoped repo_id SQL predicate, got %+v", queries)
	}

	crossTenantRec := doDeployConfigPOST(handler, "/api/v0/deployment-config/query", `{"repo_id":"repo-b"}`, scopedRepoAToken, "")
	if crossTenantRec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant repo-b status = %d %s, want 404", crossTenantRec.Code, crossTenantRec.Body.String())
	}
	crossTenantNameRec := doDeployConfigPOST(handler, "/api/v0/deployment-config/query", `{"repo_id":"billing"}`, scopedRepoAToken, "")
	if crossTenantNameRec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant billing selector status = %d %s, want 404", crossTenantNameRec.Code, crossTenantNameRec.Body.String())
	}
	for _, q := range stub.recordedQueries()[1:] {
		if strings.Contains(q.query, "FROM content_entities") {
			t.Fatalf("cross-tenant denial ran unexpected content_entities query: %s", q.query)
		}
	}

	multiRec := doDeployConfigPOST(handler, "/api/v0/deployment-config/query", `{}`, scopedMultiRepoToken, "")
	if multiRec.Code != http.StatusOK || !strings.Contains(multiRec.Body.String(), `"count":3`) ||
		!strings.Contains(multiRec.Body.String(), `"repo-a"`) || !strings.Contains(multiRec.Body.String(), `"repo-b"`) {
		t.Fatalf("multi-repo scoped token = %d %s, want 200 with 3 items across repo-a and repo-b", multiRec.Code, multiRec.Body.String())
	}
	queries := stub.recordedQueries()
	lastQuery := queries[len(queries)-1].query
	if !strings.Contains(lastQuery, "repo_id = ANY($1::text[])") {
		t.Fatalf("expected ANY($1::text[]) SQL predicate for multi-repo grant, got %s", lastQuery)
	}
	queryCountBeforeDenials := len(queries)

	allScopesRec := doDeployConfigPOST(handler, "/api/v0/deployment-config/query", `{}`, scopedAllScopesToken, "")
	if allScopesRec.Code != http.StatusForbidden {
		t.Fatalf("hosted_multi_tenant AllScopes scoped token = %d %s, want 403", allScopesRec.Code, allScopesRec.Body.String())
	}

	sessReq := httptest.NewRequest(http.MethodPost, "/api/v0/deployment-config/query", strings.NewReader(`{}`))
	sessReq.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: sessionValue})
	sessReq.Header.Set("X-Eshu-CSRF", csrfValue)
	sessReq.Header.Set("Content-Type", "application/json")
	sessRec := httptest.NewRecorder()
	handler.ServeHTTP(sessRec, sessReq)
	if sessRec.Code != http.StatusForbidden {
		t.Fatalf("hosted_multi_tenant AllScopes browser session = %d %s, want 403", sessRec.Code, sessRec.Body.String())
	}
	if got := len(stub.recordedQueries()); got != queryCountBeforeDenials {
		t.Fatalf("AllScopes governance denials ran unexpected SQL queries (count=%d, want %d)", got, queryCountBeforeDenials)
	}
}

// TestDeploymentConfigQuery_GrantCensusCoverage verifies that every
// content_entities and ingestion_scopes column touched by the live
// coreserve SQL statements is declared in internal/repositoriesread.Grants().
func TestDeploymentConfigQuery_GrantCensusCoverage(t *testing.T) {
	t.Parallel()

	stub := &deployConfigDBStub{seed: newDeployConfigSeed()}
	coreMux := newDeployConfigCoreMux(t, stub, nil)
	handler := NewServer(skeletonTestKey).
		WithRepositoriesCompute(true).
		WithRepositoriesLibrary(coreMux).
		WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(true).
		Handler(DefaultV0Sunset)

	for _, body := range []string{
		`{"repo_id":"repo-a","config_kind":"datasource"}`,
		`{"repo_id":"payments"}`,
	} {
		rec := doDeployConfigPOST(handler, "/api/v0/deployment-config/query", body, skeletonTestKey, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d %s", body, rec.Code, rec.Body.String())
		}
	}

	grantedByTable := make(map[string][]string)
	for _, g := range repositoriesread.Grants() {
		if g.Table != "" {
			grantedByTable[g.Table] = g.Columns
		}
	}

	seenTables := make(map[string]bool)
	for _, q := range stub.recordedQueries() {
		var table string
		switch {
		case strings.Contains(q.query, "FROM content_entities"):
			table = "content_entities"
		case strings.Contains(q.query, "FROM ingestion_scopes"):
			table = "ingestion_scopes"
		default:
			continue
		}
		seenTables[table] = true
		cols := extractSQLColumns(q.query)
		if len(cols) == 0 {
			t.Fatalf("parsed 0 columns from %s SQL:\n%s", table, q.query)
		}
		granted := grantedByTable[table]
		for _, col := range cols {
			if !slices.Contains(granted, col) {
				t.Fatalf("column %q referenced by %s query is missing from repositoriesread.Grants()\nSQL:\n%s", col, table, q.query)
			}
		}
	}
	for _, wantTable := range []string{"content_entities", "ingestion_scopes"} {
		if !seenTables[wantTable] {
			t.Fatalf("expected recorded SQL query against %s", wantTable)
		}
	}
}

// TestDeploymentConfigQuery_FamilyTelemetryZeroCoreAndOpenAPI pins family
// classification, static AssertNoCorePath closure safety, and OpenAPI
// presence for #12308 and #12310 findings fields.
func TestDeploymentConfigQuery_FamilyTelemetryZeroCoreAndOpenAPI(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/api/v0/deployment-config/query", "/api/v0/deployment-config/query/"} {
		if got := classifyFamily(path); got != "repositories" {
			t.Fatalf("classifyFamily(%q) = %q, want repositories", path, got)
		}
	}

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/deployment-config/query", Handler: "Server.serveRepositoriesDeploymentConfigLocal", Credential: "shared-key"},
	})

	raw := openapi.Spec()
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal openapi.Spec(): %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	dcItem, _ := paths["/api/v0/deployment-config/query"].(map[string]any)
	dcPost, _ := dcItem["post"].(map[string]any)
	if opID, _ := dcPost["operationId"].(string); opID != "listDeploymentConfigInventory" {
		t.Fatalf("POST /api/v0/deployment-config/query operationId = %q, want listDeploymentConfigInventory", opID)
	}
	findingsItem, _ := paths["/api/v0/supply-chain/impact/findings"].(map[string]any)
	if findingsItem == nil || !strings.Contains(raw, `"eol_risk"`) {
		t.Fatal("openapi.Spec() missing /api/v0/supply-chain/impact/findings or eol_risk")
	}
}
