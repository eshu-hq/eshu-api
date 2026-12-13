// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/openapi"
)

func ecoDepDoGET(h http.Handler, target, token, accept string) *httptest.ResponseRecorder {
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

// TestV0920EcosystemDependencyGraph_FlagOffUnreadyAndNilGraph proves:
//   - unauthenticated requests fail closed 401
//   - ESHU_API_ECOSYSTEM_COMPUTE=0 fails closed 503 (reason=unconfigured)
//     on exact, trailing-slash twin, and /api/v1 alias without touching library
//   - flag ON with nil library or graphReady=false answers 503 without Retry-After
//   - standalone coreserve mux with Graph=nil answers 503 without Retry-After.
func TestV0920EcosystemDependencyGraph_FlagOffUnreadyAndNilGraph(t *testing.T) {
	t.Parallel()

	var libHits int
	spyLib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		libHits++
		w.WriteHeader(http.StatusOK)
	})

	hOff := NewServer(skeletonTestKey).
		WithEcosystemCompute(false).
		WithEcosystemLibrary(spyLib).
		WithEcosystemGraphReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range []string{
		ecoDepGraphTestPath,
		ecoDepGraphTestPath + "/",
		ecoDepGraphTestPathV1,
	} {
		rec := ecoDepDoGET(hOff, target, skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("flag-off GET %s = %d %s, want 503", target, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") != "" {
			t.Fatalf("flag-off GET %s Retry-After = %q, want empty", target, rec.Header().Get("Retry-After"))
		}
		if !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("flag-off GET %s body = %s, want reason=unconfigured", target, rec.Body.String())
		}
	}
	if rec := ecoDepDoGET(hOff, ecoDepGraphTestPath, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GET %s = %d, want 401", ecoDepGraphTestPath, rec.Code)
	}
	if libHits != 0 {
		t.Fatalf("flag-off hit ecosystem library %d times, want 0", libHits)
	}

	hNoGraph := NewServer(skeletonTestKey).
		WithEcosystemCompute(true).
		WithEcosystemLibrary(spyLib).
		WithEcosystemGraphReady(false).
		Handler(DefaultV0Sunset)
	recNoGraph := ecoDepDoGET(hNoGraph, ecoDepGraphTestPath, skeletonTestKey, "")
	if recNoGraph.Code != http.StatusServiceUnavailable || recNoGraph.Header().Get("Retry-After") != "" {
		t.Fatalf("graph-unready = %d Retry-After=%q, want 503 without Retry-After", recNoGraph.Code, recNoGraph.Header().Get("Retry-After"))
	}

	hNilLib := NewServer(skeletonTestKey).
		WithEcosystemCompute(true).
		WithEcosystemGraphReady(true).
		Handler(DefaultV0Sunset)
	recNilLib := ecoDepDoGET(hNilLib, ecoDepGraphTestPath, skeletonTestKey, "")
	if recNilLib.Code != http.StatusServiceUnavailable || recNilLib.Header().Get("Retry-After") != "" {
		t.Fatalf("nil-library = %d Retry-After=%q, want 503 without Retry-After", recNilLib.Code, recNilLib.Header().Get("Retry-After"))
	}
	if libHits != 0 {
		t.Fatalf("unready/nil-lib hit spy library %d times, want 0", libHits)
	}

	nilGraphCoreMux, _ := newV0920EcoDepGraphCoreMux(t, nil, nil, nil)
	recNilCore := ecoDepDoGET(nilGraphCoreMux, ecoDepGraphTestPath, skeletonTestKey, EnvelopeMIME)
	if recNilCore.Code != http.StatusServiceUnavailable || recNilCore.Header().Get("Retry-After") != "" {
		t.Fatalf("nil-graph coreserve = %d Retry-After=%q %s, want 503 without Retry-After", recNilCore.Code, recNilCore.Header().Get("Retry-After"), recNilCore.Body.String())
	}

	if got := classifyFamily(ecoDepGraphTestPath); got != "infra" {
		t.Fatalf("classifyFamily(%q) = %q, want infra", ecoDepGraphTestPath, got)
	}
}

// TestV0920EcosystemDependencyGraph_ScopesMatchSummariesAndEnvelope proves
// GET /api/v0/ecosystem/dependency-graph returns 200 {data, truth, error}
// across scope=platform|connected|all, match globs, include_summaries=true|false,
// deterministic ordering, SATISFIED_BY crossplane source_tool, invalid 400s,
// /api/v1 alias, and zero WriteFindings across all emitted Cypher statements.
func TestV0920EcosystemDependencyGraph_ScopesMatchSummariesAndEnvelope(t *testing.T) {
	t.Parallel()

	fakeGraph := &ecoDepGraphFakeGraph{}
	fakeDB := &ecoDepSummaryFakeDB{}
	coreMux, _ := newV0920EcoDepGraphCoreMux(t, fakeGraph, fakeDB, nil)
	handler := NewServer(skeletonTestKey).
		WithEcosystemCompute(true).
		WithEcosystemLibrary(coreMux).
		WithEcosystemGraphReady(true).
		Handler(DefaultV0Sunset)

	// 1. Default scope=connected with include_summaries=true and envelope negotiation.
	rec := ecoDepDoGET(handler, ecoDepGraphTestPath, skeletonTestKey, EnvelopeMIME)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET connected envelope = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			Org          string `json:"org"`
			Scope        string `json:"scope"`
			TotalRepos   int    `json:"total_repos"`
			Truncated    bool   `json:"truncated"`
			Repositories []struct {
				Name         string   `json:"name"`
				RepoSlug     string   `json:"repo_slug"`
				FileCount    *int     `json:"file_count"`
				EntityCount  *int     `json:"entity_count"`
				Languages    []string `json:"languages"`
				EntityTypes  []string `json:"entity_types"`
				Dependencies []string `json:"dependencies"`
				Edges        []struct {
					Target     string `json:"target"`
					Verb       string `json:"verb"`
					SourceTool string `json:"source_tool"`
				} `json:"edges"`
			} `json:"repositories"`
		} `json:"data"`
		Truth map[string]any `json:"truth"`
		Error any            `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v (%s)", err, rec.Body.String())
	}
	if env.Error != nil {
		t.Fatalf("envelope error = %v, want nil", env.Error)
	}
	if env.Truth == nil || env.Truth["capability"] != "platform_impact.context_overview" {
		t.Fatalf("envelope truth = %+v, want capability platform_impact.context_overview", env.Truth)
	}
	if env.Data.Org != "acme" || env.Data.Scope != "connected" || env.Data.TotalRepos != 4 || env.Data.Truncated {
		t.Fatalf("connected header = org:%q scope:%q total:%d truncated:%v", env.Data.Org, env.Data.Scope, env.Data.TotalRepos, env.Data.Truncated)
	}
	// Deterministic alphabetical name ordering across connected repos.
	wantOrder := []string{"crossplane-xrd-rds", "iac-eks-addons", "payments-api", "secret-billing"}
	for i, wantName := range wantOrder {
		if env.Data.Repositories[i].Name != wantName {
			t.Fatalf("repo[%d].name = %q, want %q", i, env.Data.Repositories[i].Name, wantName)
		}
	}
	payments := env.Data.Repositories[2]
	if payments.FileCount == nil || *payments.FileCount != 42 || payments.EntityCount == nil || *payments.EntityCount != 310 {
		t.Fatalf("payments summaries = files:%v entities:%v, want 42/310", payments.FileCount, payments.EntityCount)
	}
	if len(payments.Edges) != 3 ||
		payments.Edges[0].Target != "crossplane-xrd-rds" || payments.Edges[0].Verb != "SATISFIED_BY" || payments.Edges[0].SourceTool != "crossplane" {
		t.Fatalf("payments edges = %+v, want sorted edges starting with crossplane-xrd-rds SATISFIED_BY crossplane", payments.Edges)
	}
	if fakeDB.queries.Load() != 1 {
		t.Fatalf("batch summary PG queries = %d, want 1", fakeDB.queries.Load())
	}

	// 2. scope=platform + include_summaries=false omits summary fields and skips PG.
	beforePG := fakeDB.queries.Load()
	recPlat := ecoDepDoGET(handler, ecoDepGraphTestPathV1+"?scope=platform&include_summaries=false", skeletonTestKey, EnvelopeMIME)
	if recPlat.Code != http.StatusOK {
		t.Fatalf("GET platform = %d %s, want 200", recPlat.Code, recPlat.Body.String())
	}
	if fakeDB.queries.Load() != beforePG {
		t.Fatalf("include_summaries=false ran PG query (%d -> %d)", beforePG, fakeDB.queries.Load())
	}
	if strings.Contains(recPlat.Body.String(), `"file_count"`) || !strings.Contains(recPlat.Body.String(), `"iac-eks-addons"`) || strings.Contains(recPlat.Body.String(), `"payments-api"`) {
		t.Fatalf("platform include_summaries=false body unexpected: %s", recPlat.Body.String())
	}

	// 3. scope=all + match glob narrows deterministically.
	recAll := ecoDepDoGET(handler, ecoDepGraphTestPath+"?scope=all&match=docs-*,iac-*", skeletonTestKey, EnvelopeMIME)
	if recAll.Code != http.StatusOK {
		t.Fatalf("GET all+match = %d %s, want 200", recAll.Code, recAll.Body.String())
	}
	if !strings.Contains(recAll.Body.String(), `"docs-handbook"`) || !strings.Contains(recAll.Body.String(), `"iac-eks-addons"`) || strings.Contains(recAll.Body.String(), `"payments-api"`) {
		t.Fatalf("all+match body unexpected: %s", recAll.Body.String())
	}

	// 4. Invalid params fail closed with 400.
	for _, bad := range []string{
		ecoDepGraphTestPath + "?scope=bogus",
		ecoDepGraphTestPath + "?include_summaries=maybe",
		ecoDepGraphTestPath + "?match=[invalid",
	} {
		recBad := ecoDepDoGET(handler, bad, skeletonTestKey, EnvelopeMIME)
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("GET %s = %d %s, want 400", bad, recBad.Code, recBad.Body.String())
		}
	}

	// 5. Every executed Cypher statement passes graphread.WriteFindings.
	stmts := fakeGraph.statements()
	if len(stmts) == 0 {
		t.Fatal("fake graph saw 0 statements")
	}
	for _, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("WriteFindings = %v for statement:\n%s", findings, stmt)
		}
	}
}

// TestV0920EcosystemDependencyGraph_TruncationTruth proves crossing the
// repository or edge bound marks data.truncated=true and downgrades
// truth.level to partial.
func TestV0920EcosystemDependencyGraph_TruncationTruth(t *testing.T) {
	t.Parallel()

	fakeGraph := &ecoDepGraphFakeGraph{truncateRepos: true}
	coreMux, _ := newV0920EcoDepGraphCoreMux(t, fakeGraph, nil, nil)
	handler := NewServer(skeletonTestKey).
		WithEcosystemCompute(true).
		WithEcosystemLibrary(coreMux).
		WithEcosystemGraphReady(true).
		Handler(DefaultV0Sunset)

	rec := ecoDepDoGET(handler, ecoDepGraphTestPath+"?scope=all&include_summaries=false", skeletonTestKey, EnvelopeMIME)
	if rec.Code != http.StatusOK {
		t.Fatalf("truncated GET = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			TotalRepos int    `json:"total_repos"`
			TotalCount int    `json:"total_count"`
			HasMore    bool   `json:"has_more"`
			NextCursor string `json:"next_cursor"`
			Truncated  bool   `json:"truncated"`
		} `json:"data"`
		Truth struct {
			Level  string `json:"level"`
			Reason string `json:"reason"`
		} `json:"truth"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal truncated envelope: %v", err)
	}
	if !env.Data.Truncated || !env.Data.HasMore || env.Data.NextCursor == "" || env.Data.TotalRepos != 200 || env.Data.TotalCount != 250 {
		t.Fatalf("truncated = %v has_more = %v next_cursor = %q total_repos = %d total_count = %d, want true / true / non-empty / 200 / 250",
			env.Data.Truncated, env.Data.HasMore, env.Data.NextCursor, env.Data.TotalRepos, env.Data.TotalCount)
	}
	if env.Truth.Level != "partial" || !strings.Contains(env.Truth.Reason, "next_cursor") {
		t.Fatalf("truth = %+v, want partial with next_cursor pagination reason", env.Truth)
	}
}

// TestV0920EcosystemDependencyGraph_ScopedTokenIsolation proves scoped tokens
// through unifiedAuth see only granted repos/edges, and zero-grant callers
// receive an empty 200 without hitting Neo4j or Postgres.
func TestV0920EcosystemDependencyGraph_ScopedTokenIsolation(t *testing.T) {
	t.Parallel()

	const (
		scopedGrantedToken = "eco-dep-scoped-granted"
		scopedEmptyToken   = "eco-dep-scoped-empty"
	)
	resolver := standaloneScopedResolver{
		tokens: map[string]coreserve.AuthContext{
			scopedGrantedToken: {
				Mode:                 coreserve.AuthModeScoped,
				TenantID:             "t-a",
				WorkspaceID:          "w-a",
				SubjectClass:         "service_principal",
				SubjectIDHash:        "sub-a",
				AllowedRepositoryIDs: []string{ecoRepoAppID, ecoRepoPlatformID},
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

	fakeGraph := &ecoDepGraphFakeGraph{}
	fakeDB := &ecoDepSummaryFakeDB{}
	coreMux, authDeps := newV0920EcoDepGraphCoreMux(t, fakeGraph, fakeDB, resolver)
	handler := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(authDeps).
		WithEcosystemCompute(true).
		WithEcosystemLibrary(coreMux).
		WithEcosystemGraphReady(true).
		Handler(DefaultV0Sunset)

	// Zero-grant caller gets empty 200 with zero backend reads.
	recEmpty := ecoDepDoGET(handler, ecoDepGraphTestPath, scopedEmptyToken, EnvelopeMIME)
	if recEmpty.Code != http.StatusOK {
		t.Fatalf("zero-grant GET = %d %s, want 200", recEmpty.Code, recEmpty.Body.String())
	}
	if !strings.Contains(recEmpty.Body.String(), `"total_repos":0`) || !strings.Contains(recEmpty.Body.String(), `"repositories":[]`) {
		t.Fatalf("zero-grant body = %s, want empty repositories", recEmpty.Body.String())
	}
	if fakeGraph.calls.Load() != 0 || fakeDB.queries.Load() != 0 {
		t.Fatalf("zero-grant touched backends: graph=%d pg=%d, want 0/0", fakeGraph.calls.Load(), fakeDB.queries.Load())
	}

	// Granted caller sees only payments-api and iac-eks-addons, never secret-billing or crossplane-xrd-rds.
	recGranted := ecoDepDoGET(handler, ecoDepGraphTestPath, scopedGrantedToken, EnvelopeMIME)
	if recGranted.Code != http.StatusOK {
		t.Fatalf("scoped granted GET = %d %s, want 200", recGranted.Code, recGranted.Body.String())
	}
	body := recGranted.Body.String()
	if !strings.Contains(body, `"payments-api"`) || !strings.Contains(body, `"iac-eks-addons"`) {
		t.Fatalf("scoped granted missing allowed repos: %s", body)
	}
	if strings.Contains(body, `"secret-billing"`) || strings.Contains(body, `"crossplane-xrd-rds"`) {
		t.Fatalf("scoped granted leaked ungranted repo/edge: %s", body)
	}
	if !strings.Contains(body, `"level":"derived"`) {
		t.Fatalf("scoped granted truth should downgrade to derived: %s", body)
	}
}

// TestZeroCore_V0920EcosystemDependencyGraphRoute statically certifies zero
// outbound core relay paths from the ecosystem local terminal.
func TestZeroCore_V0920EcosystemDependencyGraphRoute(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{
			Pattern:    "GET /api/v0/ecosystem/dependency-graph",
			Handler:    "Server.serveEcosystemLocal",
			Credential: "shared-key",
		},
	})
}

// TestOpenAPISpec_V0920EcosystemDependencyGraph pins the mirrored OpenAPI path
// and metadata for GET /api/v0/ecosystem/dependency-graph.
func TestOpenAPISpec_V0920EcosystemDependencyGraph(t *testing.T) {
	t.Parallel()

	raw := openapi.Spec()
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal openapi.Spec(): %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	item, ok := paths["/api/v0/ecosystem/dependency-graph"].(map[string]any)
	if !ok {
		t.Fatal("openapi.Spec() missing /api/v0/ecosystem/dependency-graph")
	}
	getOp, _ := item["get"].(map[string]any)
	if got, _ := getOp["operationId"].(string); got != "getEcosystemDependencyGraph" {
		t.Fatalf("operationId = %q, want getEcosystemDependencyGraph", got)
	}
	if scoped, _ := getOp["x-scoped-token-support"].(bool); !scoped {
		t.Fatal("x-scoped-token-support = false, want true")
	}
}
