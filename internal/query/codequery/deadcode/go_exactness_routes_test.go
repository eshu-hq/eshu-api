// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-api/internal/query/codequery/deadcode"
	"github.com/eshu-hq/eshu-api/internal/query/codeshaping"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/code"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/repository"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/codeprovenance"
)

type exactnessDeadCodeStore struct {
	content.FakePortContentStore
	rows             []map[string]any
	entities         map[string]deadcode.EntityContent
	incoming         map[string]deadcode.DeadCodeIncomingEdge
	exactness        deadcode.DeadCodeScopeExactness
	exactnessErr     error
	consumerEvidence map[string][]deadcode.CrossRepoDeadCodeEvidence
	hiddenConsumers  code.CrossRepoDeadCodeHiddenConsumers
	coverage         code.CrossRepoDeadCodeCoverage
	coverageErr      error
	rootPaths        map[string]string
	boundaryModel    repository.RepositoryRelationshipReadModel
}

func (s *exactnessDeadCodeStore) DeadCodeCandidateRows(_ context.Context, q codeshaping.DeadCodeCandidateQuery) ([]map[string]any, error) {
	if q.Label != "Function" || q.Offset > 0 {
		return nil, nil
	}
	return s.rows, nil
}

func (s *exactnessDeadCodeStore) GetEntityContent(_ context.Context, entityID string) (*deadcode.EntityContent, error) {
	if ent, ok := s.entities[entityID]; ok {
		copyEnt := ent
		return &copyEnt, nil
	}
	return nil, nil
}

func (s *exactnessDeadCodeStore) DeadCodeIncomingEntityIDs(_ context.Context, _ string, entityIDs []string) (map[string]deadcode.DeadCodeIncomingEdge, error) {
	out := make(map[string]deadcode.DeadCodeIncomingEdge)
	for _, id := range entityIDs {
		if edge, ok := s.incoming[id]; ok {
			out[id] = edge
		}
	}
	return out, nil
}

func (s *exactnessDeadCodeStore) DeadCodeScopeExactness(_ context.Context, _ string, _ string) (deadcode.DeadCodeScopeExactness, error) {
	if s.exactnessErr != nil {
		return deadcode.DeadCodeScopeExactness{}, s.exactnessErr
	}
	return s.exactness, nil
}

func (s *exactnessDeadCodeStore) CrossRepoDeadCodeConsumerEvidence(
	_ context.Context,
	_ string,
	_ []string,
	_ code.CrossRepoDeadCodeConsumerReads,
) (map[string][]deadcode.CrossRepoDeadCodeEvidence, code.CrossRepoDeadCodeHiddenConsumers, error) {
	ev := s.consumerEvidence
	if ev == nil {
		ev = map[string][]deadcode.CrossRepoDeadCodeEvidence{}
	}
	hid := s.hiddenConsumers
	if hid == nil {
		hid = code.CrossRepoDeadCodeHiddenConsumers{}
	}
	return ev, hid, nil
}

func (s *exactnessDeadCodeStore) CrossRepoDeadCodeConsumerCoverage(
	_ context.Context,
	_ code.CrossRepoDeadCodeCoverageRequest,
) (code.CrossRepoDeadCodeCoverage, error) {
	if s.coverageErr != nil {
		return code.CrossRepoDeadCodeCoverage{}, s.coverageErr
	}
	return s.coverage, nil
}

func (s *exactnessDeadCodeStore) CrossRepoDeadCodeConsumerRootPaths(_ context.Context, rootIDs []string, _ []string) (map[string]string, error) {
	out := make(map[string]string, len(rootIDs))
	for _, id := range rootIDs {
		if p, ok := s.rootPaths[id]; ok {
			out[id] = p
		}
	}
	return out, nil
}

func (s *exactnessDeadCodeStore) RepositoryRelationshipReadModel(_ context.Context, _ string) (repository.RepositoryRelationshipReadModel, error) {
	return s.boundaryModel, nil
}

func newCleanGoExactnessStore() *exactnessDeadCodeStore {
	return &exactnessDeadCodeStore{
		FakePortContentStore: content.FakePortContentStore{
			Repositories: []querycontract.RepositoryCatalogEntry{
				{ID: "repo-go", Name: "go-payments"},
				{ID: "repo-consumer", Name: "go-consumer"},
			},
		},
		rows: []map[string]any{
			{
				"entity_id": "go-dead-1", "name": "unusedHelper", "labels": []any{"Function"},
				"file_path": "internal/payments/helper.go", "repo_id": "repo-go", "repo_name": "go-payments",
				"language": "go", "start_line": 10, "end_line": 15,
			},
		},
		entities: map[string]deadcode.EntityContent{
			"go-dead-1": {
				EntityID: "go-dead-1", RepoID: "repo-go", RelativePath: "internal/payments/helper.go",
				EntityType: "Function", EntityName: "unusedHelper", Language: "go",
				StartLine: 10, EndLine: 15, SourceCache: "func unusedHelper() {}",
			},
		},
		exactness: deadcode.DeadCodeScopeExactness{
			Available:                  true,
			TotalCodeFiles:             4,
			ExactCoveredFiles:          4,
			Languages:                  []string{"go"},
			ExactSources:               []string{"go_types"},
			ProducerGenerationComplete: true,
			PendingReducerWork:         false,
		},
	}
}

func postExactnessRoute(t *testing.T, store deadcode.ContentStore, path string, body map[string]any, authCtx *auth.AuthContext) (int, map[string]any) {
	t.Helper()
	handler := &codequery.CodeHandler{
		Profile: querycontract.ProfileLocalAuthoritative,
		Content: store,
		Neo4j:   graph.FakeGraphReader{},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := newCodeGrantRouteRequest(t, path, body, authCtx)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var decoded map[string]any
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &decoded)
	}
	return rec.Code, decoded
}

func certificationFromResponse(t *testing.T, resp map[string]any) (truth map[string]any, data map[string]any, cert map[string]any, blockers []string) {
	t.Helper()
	truth = resp["truth"].(map[string]any)
	data = resp["data"].(map[string]any)
	analysis := data["analysis"].(map[string]any)
	cert = analysis["dead_code_exactness_certification"].(map[string]any)
	rawBlockers := cert["blockers"].([]any)
	blockers = make([]string, 0, len(rawBlockers))
	for _, b := range rawBlockers {
		blockers = append(blockers, b.(string))
	}
	return truth, data, cert, blockers
}

func TestHandleDeadCodeExcludesGoGinEchoFiberAndTestRoots(t *testing.T) {
	t.Parallel()

	store := newCleanGoExactnessStore()
	store.exactness.Frameworks = []string{"gin", "echo", "fiber"}
	store.rows = []map[string]any{
		{"entity_id": "go-gin-meta", "name": "GinMeta", "labels": []any{"Function"}, "file_path": "internal/http/gin.go", "repo_id": "repo-go", "repo_name": "go-payments", "language": "go"},
		{"entity_id": "go-gin-src", "name": "GinSrc", "labels": []any{"Function"}, "file_path": "internal/http/gin.go", "repo_id": "repo-go", "repo_name": "go-payments", "language": "go"},
		{"entity_id": "go-echo-meta", "name": "EchoMeta", "labels": []any{"Function"}, "file_path": "internal/http/echo.go", "repo_id": "repo-go", "repo_name": "go-payments", "language": "go"},
		{"entity_id": "go-echo-src", "name": "EchoSrc", "labels": []any{"Function"}, "file_path": "internal/http/echo.go", "repo_id": "repo-go", "repo_name": "go-payments", "language": "go"},
		{"entity_id": "go-fiber-meta", "name": "FiberMeta", "labels": []any{"Function"}, "file_path": "internal/http/fiber.go", "repo_id": "repo-go", "repo_name": "go-payments", "language": "go"},
		{"entity_id": "go-fiber-src", "name": "FiberSrc", "labels": []any{"Function"}, "file_path": "internal/http/fiber.go", "repo_id": "repo-go", "repo_name": "go-payments", "language": "go"},
		{"entity_id": "go-test-meta", "name": "TestMeta", "labels": []any{"Function"}, "file_path": "internal/http/gin_test.go", "repo_id": "repo-go", "repo_name": "go-payments", "language": "go"},
		{"entity_id": "go-bench-src", "name": "BenchmarkGin", "labels": []any{"Function"}, "file_path": "internal/http/gin_test.go", "repo_id": "repo-go", "repo_name": "go-payments", "language": "go"},
		{"entity_id": "go-dead-1", "name": "unusedHelper", "labels": []any{"Function"}, "file_path": "internal/payments/helper.go", "repo_id": "repo-go", "repo_name": "go-payments", "language": "go"},
	}
	store.entities = map[string]deadcode.EntityContent{
		"go-gin-meta": {
			EntityID: "go-gin-meta", RepoID: "repo-go", RelativePath: "internal/http/gin.go", EntityType: "Function", Language: "go",
			Metadata: map[string]any{"dead_code_root_kinds": []string{"go.gin_handler"}, "framework": "gin"},
		},
		"go-gin-src": {
			EntityID: "go-gin-src", RepoID: "repo-go", RelativePath: "internal/http/gin.go", EntityType: "Function", Language: "go",
			SourceCache: "func GinSrc(c *gin.Context) {}", Metadata: map[string]any{"framework": "gin"},
		},
		"go-echo-meta": {
			EntityID: "go-echo-meta", RepoID: "repo-go", RelativePath: "internal/http/echo.go", EntityType: "Function", Language: "go",
			Metadata: map[string]any{"dead_code_root_kinds": []string{"go.echo_handler"}, "framework": "echo"},
		},
		"go-echo-src": {
			EntityID: "go-echo-src", RepoID: "repo-go", RelativePath: "internal/http/echo.go", EntityType: "Function", Language: "go",
			SourceCache: "func EchoSrc(c echo.Context) error { return nil }", Metadata: map[string]any{"framework": "echo"},
		},
		"go-fiber-meta": {
			EntityID: "go-fiber-meta", RepoID: "repo-go", RelativePath: "internal/http/fiber.go", EntityType: "Function", Language: "go",
			Metadata: map[string]any{"dead_code_root_kinds": []string{"go.fiber_handler"}, "framework": "fiber"},
		},
		"go-fiber-src": {
			EntityID: "go-fiber-src", RepoID: "repo-go", RelativePath: "internal/http/fiber.go", EntityType: "Function", Language: "go",
			SourceCache: "func FiberSrc(c *fiber.Ctx) error { return nil }", Metadata: map[string]any{"framework": "fiber"},
		},
		"go-test-meta": {
			EntityID: "go-test-meta", RepoID: "repo-go", RelativePath: "internal/http/gin_test.go", EntityType: "Function", Language: "go",
			Metadata: map[string]any{"dead_code_root_kinds": []string{"go.test_function"}},
		},
		"go-bench-src": {
			EntityID: "go-bench-src", RepoID: "repo-go", RelativePath: "internal/http/gin_test.go", EntityType: "Function", Language: "go",
			SourceCache: "func BenchmarkGin(b *testing.B) {}",
		},
		"go-dead-1": {
			EntityID: "go-dead-1", RepoID: "repo-go", RelativePath: "internal/payments/helper.go", EntityType: "Function", Language: "go",
			SourceCache: "func unusedHelper() {}",
		},
	}

	status, resp := postExactnessRoute(t, store, "/api/v0/code/dead-code", map[string]any{"repo_id": "repo-go", "limit": 20}, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 resp=%#v", status, resp)
	}
	truth, data, cert, blockers := certificationFromResponse(t, resp)
	results := data["results"].([]any)
	if len(results) != 1 || results[0].(map[string]any)["entity_id"] != "go-dead-1" {
		t.Fatalf("results = %#v, want only go-dead-1", results)
	}
	analysis := data["analysis"].(map[string]any)
	unmodeled := analysis["frameworks_without_root_model"].(map[string]any)
	if len(unmodeled) != 0 {
		t.Fatalf("frameworks_without_root_model = %#v, want empty for gin/echo/fiber", unmodeled)
	}
	if cert["certified"] != true || len(blockers) != 0 || truth["level"] != string(querycontract.TruthLevelExact) {
		t.Fatalf("want certified exact for modeled Go frameworks, got level=%v cert=%#v", truth["level"], cert)
	}
}

func TestHandleCrossRepoDeadCodeGoTestOnlyConsumers(t *testing.T) {
	t.Parallel()

	t.Run("positive: Go test consumer sets test_only_consumers true", func(t *testing.T) {
		t.Parallel()
		store := newCleanGoExactnessStore()
		store.consumerEvidence = map[string][]deadcode.CrossRepoDeadCodeEvidence{
			"go-dead-1": {{
				ConsumerRepoID:   "repo-consumer",
				ConsumerRepoName: "go-consumer",
				ConsumerEntityID: "consumer-test-root",
				RelationshipType: "CALLS",
				EvidenceFamily:   "direct_code",
				Citation:         "code_reachability_rows:g1/repo-consumer/consumer-test-root/go-dead-1",
				Confidence:       codeprovenance.Confidence(codeprovenance.MethodSCIP),
				ConfidenceLabel:  "high",
				ResolutionMethod: codeprovenance.MethodSCIP,
				Depth:            1,
				GenerationID:     "g1",
				GenerationStatus: "active",
			}},
		}
		store.rootPaths = map[string]string{
			"consumer-test-root": "pkg/payments/service_test.go",
		}

		status, resp := postExactnessRoute(t, store, "/api/v0/code/dead-code/cross-repo", map[string]any{"repo_id": "repo-go", "limit": 10}, nil)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 resp=%#v", status, resp)
		}
		truth, data, cert, blockers := certificationFromResponse(t, resp)
		buckets := data["candidate_buckets"].(map[string]any)
		row := assertCrossRepoDeadCodeBucketEntity(t, buckets, "live_by_consumer", "go-dead-1")
		if row["test_only_consumers"] != true {
			t.Fatalf("test_only_consumers = %#v, want true for Go *_test.go consumer root", row["test_only_consumers"])
		}
		if truth["level"] != string(querycontract.TruthLevelExact) || cert["certified"] != true || len(blockers) != 0 {
			t.Fatalf("want exact truth when all 9 conditions hold, got level=%v cert=%#v", truth["level"], cert)
		}
	})

	t.Run("negative: production Go consumer omits test_only_consumers", func(t *testing.T) {
		t.Parallel()
		store := newCleanGoExactnessStore()
		store.consumerEvidence = map[string][]deadcode.CrossRepoDeadCodeEvidence{
			"go-dead-1": {
				{
					ConsumerRepoID:   "repo-consumer",
					ConsumerRepoName: "go-consumer",
					ConsumerEntityID: "consumer-test-root",
					RelationshipType: "CALLS",
					EvidenceFamily:   "direct_code",
					Confidence:       codeprovenance.Confidence(codeprovenance.MethodSCIP),
					ConfidenceLabel:  "high",
					ResolutionMethod: codeprovenance.MethodSCIP,
					Depth:            1,
					GenerationID:     "g1",
					GenerationStatus: "active",
				},
				{
					ConsumerRepoID:   "repo-consumer",
					ConsumerRepoName: "go-consumer",
					ConsumerEntityID: "consumer-prod-root",
					RelationshipType: "CALLS",
					EvidenceFamily:   "direct_code",
					Confidence:       codeprovenance.Confidence(codeprovenance.MethodSCIP),
					ConfidenceLabel:  "high",
					ResolutionMethod: codeprovenance.MethodSCIP,
					Depth:            1,
					GenerationID:     "g1",
					GenerationStatus: "active",
				},
			},
		}
		store.rootPaths = map[string]string{
			"consumer-test-root": "pkg/payments/service_test.go",
			"consumer-prod-root": "internal/http/handler.go",
		}

		status, resp := postExactnessRoute(t, store, "/api/v0/code/dead-code/cross-repo", map[string]any{"repo_id": "repo-go", "limit": 10}, nil)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 resp=%#v", status, resp)
		}
		_, data, _, _ := certificationFromResponse(t, resp)
		buckets := data["candidate_buckets"].(map[string]any)
		row := assertCrossRepoDeadCodeBucketEntity(t, buckets, "live_by_consumer", "go-dead-1")
		if _, present := row["test_only_consumers"]; present {
			t.Fatalf("test_only_consumers = %#v, want omitted when production Go caller exists", row["test_only_consumers"])
		}
	})
}

func TestHandleDeadCodeExactnessStoreErrorsFailRequest(t *testing.T) {
	t.Parallel()

	routes := []string{
		"/api/v0/code/dead-code",
		"/api/v0/code/dead-code/investigate",
		"/api/v0/code/dead-code/cross-repo",
	}
	for _, route := range routes {
		t.Run("exactness_error:"+route, func(t *testing.T) {
			t.Parallel()
			store := newCleanGoExactnessStore()
			store.exactnessErr = errors.New("db failure")
			status, _ := postExactnessRoute(t, store, route, map[string]any{"repo_id": "repo-go", "limit": 10}, nil)
			if status != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", status)
			}
		})
		t.Run("coverage_error:"+route, func(t *testing.T) {
			t.Parallel()
			store := newCleanGoExactnessStore()
			store.coverageErr = errors.New("coverage db failure")
			status, _ := postExactnessRoute(t, store, route, map[string]any{"repo_id": "repo-go", "limit": 10}, nil)
			if status != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", status)
			}
		})
	}
}
