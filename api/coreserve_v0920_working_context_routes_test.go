// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/openapi"
)

const (
	workingContextTestRepoID = "repository:r_12345678"
	workingContextGitOpsID   = "repository:r_gitops01"
	workingContextSecretID   = "repository:r_secret01"
	workingContextOtherID    = "repository:r_other001"
	workingContextTestPath   = "/api/v0/repositories/" + workingContextTestRepoID + "/working-context"
	workingContextTestPathV1 = "/api/v1/repositories/" + workingContextTestRepoID + "/working-context"
)

// v0920WorkingContextReadSpecKeys claims the working-context GET path for
// TestD5Wiring_NoUndocumentedGETs.
var v0920WorkingContextReadSpecKeys = []string{
	"/api/v0/repositories/{repo_id}/working-context",
}

type v0920WorkingContextFakeGraph struct{}

func (v0920WorkingContextFakeGraph) allowedRepo(params map[string]any, id string) bool {
	raw, ok := params["allowed_repository_ids"]
	if !ok {
		return true
	}
	allowed, _ := raw.([]string)
	return slices.Contains(allowed, id)
}

func (g v0920WorkingContextFakeGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	repoID, _ := params["repo_id"].(string)
	if repoID != workingContextTestRepoID {
		return nil, nil
	}
	switch {
	case strings.Contains(cypher, "<-[rel:"):
		var rows []map[string]any
		if g.allowedRepo(params, workingContextGitOpsID) {
			rows = append(rows, map[string]any{
				"other_id":   workingContextGitOpsID,
				"other_name": "gitops-controller",
				"edges":      []any{[]any{"DEPLOYS_FROM", "argocd_application", "argocd", ""}},
			})
		}
		if g.allowedRepo(params, workingContextSecretID) {
			rows = append(rows, map[string]any{
				"other_id":   workingContextSecretID,
				"other_name": "secret-consumer",
				"edges":      []any{[]any{"DEPENDS_ON", "go_mod", "", ""}},
			})
		}
		return rows, nil
	case strings.Contains(cypher, "-[rel:"):
		if !g.allowedRepo(params, workingContextGitOpsID) {
			return nil, nil
		}
		return []map[string]any{{
			"other_id":   workingContextGitOpsID,
			"other_name": "gitops-controller",
			"edges":      []any{[]any{"DISCOVERS_CONFIG_IN", "kustomize_overlay", "kustomize", ""}},
		}}, nil
	case strings.Contains(cypher, "count(DISTINCT dependent.id)"):
		count := 0
		if g.allowedRepo(params, workingContextGitOpsID) {
			count++
		}
		if g.allowedRepo(params, workingContextSecretID) {
			count++
		}
		return []map[string]any{{"reverse_dependents": count}}, nil
	case strings.Contains(cypher, "WorkloadInstance"):
		return []map[string]any{
			{"environment": "prod", "workload_count": 2, "instance_count": 4},
			{"environment": "staging", "workload_count": 1, "instance_count": 2},
		}, nil
	case strings.Contains(cypher, "EVIDENCES_REPOSITORY_RELATIONSHIP"):
		if !g.allowedRepo(params, workingContextGitOpsID) {
			return nil, nil
		}
		return []map[string]any{
			{"environment": "production", "evidence_count": 3},
		}, nil
	default:
		return nil, nil
	}
}

func (g v0920WorkingContextFakeGraph) RunSingle(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
	if strings.Contains(cypher, "count(DISTINCT dependent.id)") {
		rows, err := g.Run(context.Background(), cypher, params)
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		return rows[0], nil
	}
	if strings.Contains(cypher, "MATCH (r:Repository {id: $repo_id})") {
		if id, _ := params["repo_id"].(string); id == workingContextTestRepoID {
			return map[string]any{
				"id":         workingContextTestRepoID,
				"name":       "payments-api",
				"repo_slug":  "example/payments-api",
				"remote_url": "https://github.com/example/payments-api",
			}, nil
		}
	}
	return nil, nil
}

func newV0920WorkingContextCoreMux(t *testing.T, scoped coreserve.ScopedTokenResolver) (http.Handler, coreserve.CoreServeDeps) {
	t.Helper()
	deps := coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     v0920WorkingContextFakeGraph{},
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       scoped,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
	}
	mux, err := coreserve.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux, deps
}

func workingContextDoGET(h http.Handler, target, token, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestV0920WorkingContext_FlagOffUnreadyAndGraphOnly proves:
//   - unauthenticated requests fail closed 401
//   - ESHU_API_REPOSITORIES_COMPUTE=0 fails closed 503 (reason=unconfigured)
//     on exact, trailing-slash twin, and /api/v1 alias without touching library
//   - flag ON without library or with repositoriesGraphReady=false fails 503
//   - flag ON with repositoriesGraphReady=true and repositoriesDBReady=false
//     serves locally (graph-only, needsDB=false).
func TestV0920WorkingContext_FlagOffUnreadyAndGraphOnly(t *testing.T) {
	t.Parallel()

	var libHits int
	spyLib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		libHits++
		w.WriteHeader(http.StatusOK)
	})

	hOff := NewServer(skeletonTestKey).
		WithRepositoriesCompute(false).
		WithRepositoriesLibrary(spyLib).
		WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range []string{
		workingContextTestPath,
		workingContextTestPath + "/",
		workingContextTestPathV1,
	} {
		rec := workingContextDoGET(hOff, target, skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("flag-off GET %s = %d %s, want 503", target, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("flag-off GET %s body = %s, want reason=unconfigured", target, rec.Body.String())
		}
	}
	if rec := workingContextDoGET(hOff, workingContextTestPath, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GET %s = %d, want 401", workingContextTestPath, rec.Code)
	}
	if libHits != 0 {
		t.Fatalf("flag-off hit repositories library %d times, want 0", libHits)
	}

	hNoGraph := NewServer(skeletonTestKey).
		WithRepositoriesCompute(true).
		WithRepositoriesLibrary(spyLib).
		WithRepositoriesGraphReady(false).
		WithRepositoriesDBReady(true).
		Handler(DefaultV0Sunset)
	if rec := workingContextDoGET(hNoGraph, workingContextTestPath, skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("graph-unready GET = %d, want 503", rec.Code)
	}
	if libHits != 0 {
		t.Fatalf("graph-unready hit repositories library %d times, want 0", libHits)
	}

	hNilLib := NewServer(skeletonTestKey).
		WithRepositoriesCompute(true).
		WithRepositoriesGraphReady(true).
		Handler(DefaultV0Sunset)
	if rec := workingContextDoGET(hNilLib, workingContextTestPath, skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil-library GET = %d, want 503", rec.Code)
	}

	// Graph-only readiness (repositoriesGraphReady=true, repositoriesDBReady=false)
	// must dispatch to the library without requiring Postgres.
	hGraphOnly := NewServer(skeletonTestKey).
		WithRepositoriesCompute(true).
		WithRepositoriesLibrary(spyLib).
		WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(false).
		Handler(DefaultV0Sunset)
	if rec := workingContextDoGET(hGraphOnly, workingContextTestPath, skeletonTestKey, ""); rec.Code != http.StatusOK {
		t.Fatalf("graph-only GET = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if libHits != 1 {
		t.Fatalf("graph-only library hits = %d, want 1", libHits)
	}
	if got := classifyFamily(workingContextTestPath); got != "repositories" {
		t.Fatalf("classifyFamily(%q) = %q, want repositories", workingContextTestPath, got)
	}
}

// TestV0920WorkingContext_CoreserveParity proves GET
// /api/v0/repositories/{repo_id}/working-context (plus ?environment=, /api/v1,
// envelope negotiation, trailing-slash twin, 400, and 404) answers
// byte-identically to standalone coreserve.NewCoreServeMux with DB=nil.
func TestV0920WorkingContext_CoreserveParity(t *testing.T) {
	t.Parallel()

	coreMux, _ := newV0920WorkingContextCoreMux(t, nil)
	armed := NewServer(skeletonTestKey).
		WithRepositoriesCompute(true).
		WithRepositoriesLibrary(coreMux).
		WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(false).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		v0Target   string
		v1Target   string
		accept     string
		wantStatus int
		wantSubs   []string
	}{
		{
			name:       "200 plain full working context",
			v0Target:   workingContextTestPath,
			v1Target:   workingContextTestPathV1,
			wantStatus: http.StatusOK,
			wantSubs:   []string{`"payments-api"`, `"gitops-controller"`, `"secret-consumer"`, `"reverse_dependents_count":2`, `"prod"`, `"stage"`},
		},
		{
			name:       "200 with canonical environment filter",
			v0Target:   workingContextTestPath + "?environment=production",
			v1Target:   workingContextTestPathV1 + "?environment=production",
			wantStatus: http.StatusOK,
			wantSubs:   []string{`"environment":"prod"`, `"evidence_count":3`, `"reverse_dependents_count":2`},
		},
		{
			name:       "200 envelope negotiation",
			v0Target:   workingContextTestPath + "?environment=production",
			v1Target:   workingContextTestPathV1 + "?environment=production",
			accept:     EnvelopeMIME,
			wantStatus: http.StatusOK,
			wantSubs:   []string{`"truth"`, `"payments-api"`, `"environment":"prod"`},
		},
		{
			name:       "400 overly long environment filter",
			v0Target:   workingContextTestPath + "?environment=" + strings.Repeat("a", 129),
			v1Target:   workingContextTestPathV1 + "?environment=" + strings.Repeat("a", 129),
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "404 unknown repository",
			v0Target:   "/api/v0/repositories/repository:r_missing0/working-context",
			v1Target:   "/api/v1/repositories/repository:r_missing0/working-context",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "trailing-slash twin parity",
			v0Target:   workingContextTestPath + "/",
			v1Target:   workingContextTestPathV1 + "/",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			want := workingContextDoGET(coreMux, tc.v0Target, skeletonTestKey, tc.accept)
			if want.Code != tc.wantStatus {
				t.Fatalf("standalone coreserve %s = %d (%s), want %d", tc.v0Target, want.Code, want.Body.String(), tc.wantStatus)
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(want.Body.String(), sub) {
					t.Fatalf("body missing %q: %s", sub, want.Body.String())
				}
			}
			gotV0 := workingContextDoGET(armed, tc.v0Target, skeletonTestKey, tc.accept)
			if gotV0.Code != want.Code || gotV0.Body.String() != want.Body.String() {
				t.Fatalf("v0 %s mismatch:\ngot  %d %s\nwant %d %s", tc.v0Target, gotV0.Code, gotV0.Body.String(), want.Code, want.Body.String())
			}
			gotV1 := workingContextDoGET(armed, tc.v1Target, skeletonTestKey, tc.accept)
			if gotV1.Code != want.Code || gotV1.Body.String() != want.Body.String() {
				t.Fatalf("v1 %s mismatch:\ngot  %d %s\nwant %d %s", tc.v1Target, gotV1.Code, gotV1.Body.String(), want.Code, want.Body.String())
			}
		})
	}
}

// TestV0920WorkingContext_ScopedTokenPropagation proves scoped tokens forward
// through unifiedAuth into coreserve working-context so granted repos return
// only granted related repositories and ungranted/empty tokens answer 404.
func TestV0920WorkingContext_ScopedTokenPropagation(t *testing.T) {
	t.Parallel()

	const (
		scopedGrantedToken   = "wc-scoped-granted"
		scopedUngrantedToken = "wc-scoped-other"
		scopedEmptyToken     = "wc-scoped-empty"
	)
	resolver := standaloneScopedResolver{
		tokens: map[string]coreserve.AuthContext{
			scopedGrantedToken: {
				Mode:                 coreserve.AuthModeScoped,
				TenantID:             "t-a",
				WorkspaceID:          "w-a",
				SubjectClass:         "service_principal",
				SubjectIDHash:        "sub-a",
				AllowedRepositoryIDs: []string{workingContextTestRepoID, workingContextGitOpsID},
			},
			scopedUngrantedToken: {
				Mode:                 coreserve.AuthModeScoped,
				TenantID:             "t-b",
				WorkspaceID:          "w-b",
				SubjectClass:         "service_principal",
				SubjectIDHash:        "sub-b",
				AllowedRepositoryIDs: []string{workingContextOtherID},
			},
			scopedEmptyToken: {
				Mode:          coreserve.AuthModeScoped,
				TenantID:      "t-empty",
				WorkspaceID:   "w-empty",
				SubjectClass:  "service_principal",
				SubjectIDHash: "sub-empty",
			},
		},
	}

	coreMux, authDeps := newV0920WorkingContextCoreMux(t, resolver)
	handler := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(authDeps).
		WithRepositoriesCompute(true).
		WithRepositoriesLibrary(coreMux).
		WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(false).
		Handler(DefaultV0Sunset)

	recGranted := workingContextDoGET(handler, workingContextTestPath, scopedGrantedToken, "")
	if recGranted.Code != http.StatusOK {
		t.Fatalf("scoped granted = %d %s, want 200", recGranted.Code, recGranted.Body.String())
	}
	body := recGranted.Body.String()
	if !strings.Contains(body, `"gitops-controller"`) {
		t.Fatalf("scoped granted missing allowed related repo: %s", body)
	}
	if strings.Contains(body, `"secret-consumer"`) {
		t.Fatalf("scoped granted leaked ungranted related repo: %s", body)
	}
	if !strings.Contains(body, `"reverse_dependents_count":1`) {
		t.Fatalf("scoped granted reverse_dependents_count should exclude ungranted repo: %s", body)
	}

	if recOther := workingContextDoGET(handler, workingContextTestPath, scopedUngrantedToken, ""); recOther.Code != http.StatusNotFound {
		t.Fatalf("scoped ungranted = %d %s, want 404", recOther.Code, recOther.Body.String())
	}
	if recEmpty := workingContextDoGET(handler, workingContextTestPath, scopedEmptyToken, ""); recEmpty.Code != http.StatusNotFound {
		t.Fatalf("scoped empty = %d %s, want 404", recEmpty.Code, recEmpty.Body.String())
	}
}

// TestZeroCore_V0920WorkingContextRoute statically certifies zero outbound
// core relay paths from the newly mounted working-context local terminal.
func TestZeroCore_V0920WorkingContextRoute(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{
			Pattern:    "GET /api/v0/repositories/{repo_id}/working-context",
			Handler:    "Server.serveRepositoriesWorkingContextLocal",
			Credential: "shared-key",
		},
	})
}

// TestOpenAPISpec_V0920WorkingContext pins the mirrored OpenAPI path and key
// metadata for GET /api/v0/repositories/{repo_id}/working-context.
func TestOpenAPISpec_V0920WorkingContext(t *testing.T) {
	t.Parallel()

	raw := openapi.Spec()
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal openapi.Spec(): %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	item, ok := paths["/api/v0/repositories/{repo_id}/working-context"].(map[string]any)
	if !ok {
		t.Fatal("openapi.Spec() missing /api/v0/repositories/{repo_id}/working-context")
	}
	getOp, _ := item["get"].(map[string]any)
	if got, _ := getOp["operationId"].(string); got != "getRepositoryWorkingContext" {
		t.Fatalf("operationId = %q, want getRepositoryWorkingContext", got)
	}
	if scoped, _ := getOp["x-scoped-token-support"].(bool); !scoped {
		t.Fatal("x-scoped-token-support = false, want true")
	}
}
