// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-sdk/wirecontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

type codegraphStubGraph struct {
	runFn       func(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error)
	runSingleFn func(ctx context.Context, cypher string, params map[string]any) (map[string]any, error)
}

func (g *codegraphStubGraph) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	if g.runFn != nil {
		return g.runFn(ctx, cypher, params)
	}
	return nil, nil
}

func (g *codegraphStubGraph) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	if g.runSingleFn != nil {
		return g.runSingleFn(ctx, cypher, params)
	}
	return nil, nil
}

func TestCodeDetectChangesAndRepoMapBuildersRefuseNilGraph(t *testing.T) {
	t.Parallel()

	if h := codeDetectChangesHandler(localquery.GraphBackendNeo4j, codequery.CodeGraphDeps{}); h != nil {
		t.Fatal("codeDetectChangesHandler with nil Neo4j != nil")
	}
	if h := codeRepoMapHandler(localquery.GraphBackendNeo4j, codequery.CodeGraphDeps{}); h != nil {
		t.Fatal("codeRepoMapHandler with nil Neo4j != nil")
	}
	graph := &codegraphStubGraph{}
	if h := codeDetectChangesHandler(localquery.GraphBackendNeo4j, codequery.CodeGraphDeps{Neo4j: graph}); h == nil {
		t.Fatal("codeDetectChangesHandler with Neo4j == nil")
	}
	if h := codeRepoMapHandler(localquery.GraphBackendNeo4j, codequery.CodeGraphDeps{Neo4j: graph}); h == nil {
		t.Fatal("codeRepoMapHandler with Neo4j == nil")
	}
}

func TestCodeGraphHostedWaveUnconfiguredAndDenied(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	for _, tc := range []struct {
		path string
		body string
	}{
		{codeDetectChangesPath, `{"repo_id":"repository:r1"}`},
		{codeRepoMapPath, `{"repo_id":"repository:r1"}`},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, codeGraphAuthedPost(tc.path, tc.body, EnvelopeMIME))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s unconfigured status = %d, want 503", tc.path, rec.Code)
		}
	}

	// Exercise the deny seam on both handlers directly.
	denyRec := httptest.NewRecorder()
	srv.serveCodeDetectChangesLocalAs(denyRec, codeGraphAuthedPost(codeDetectChangesPath, `{}`, EnvelopeMIME), false)
	if denyRec.Code != http.StatusForbidden {
		t.Fatalf("detect-changes deny status = %d, want 403", denyRec.Code)
	}
	denyRec2 := httptest.NewRecorder()
	srv.serveCodeRepoMapLocalAs(denyRec2, codeGraphAuthedPost(codeRepoMapPath, `{}`, EnvelopeMIME), false)
	if denyRec2.Code != http.StatusForbidden {
		t.Fatalf("repo-map deny status = %d, want 403", denyRec2.Code)
	}

	// Unknown route fallback in codeGraphHostedWaveTerminal.
	nfRec := httptest.NewRecorder()
	srv.codeGraphHostedWaveTerminal(codeGraphRoute{Path: "/api/v0/code/unknown"})(nfRec, httptest.NewRequest(http.MethodPost, "/api/v0/code/unknown", nil))
	if nfRec.Code != http.StatusNotFound {
		t.Fatalf("unknown terminal status = %d, want 404", nfRec.Code)
	}
}

func TestCodeGraphHostedWaveEndToEndCanonicalEnvelope(t *testing.T) {
	t.Parallel()

	graph := &codegraphStubGraph{
		runSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
			return map[string]any{"file_count": int64(3), "languages": []any{"go"}}, nil
		},
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "f.relative_path IN $changed_paths"):
				return []map[string]any{
					{
						"uid": "sym-1", "name": "Compute", "labels": []any{"Function"},
						"path": "pkg/calc/calc.go", "language": "go",
						"start_line": int64(5), "end_line": int64(15),
						"repo_id": "repository:r1", "extractor": "scip", "exported": true,
					},
				}, nil
			case strings.Contains(cypher, "[rels:CALLS*1.."):
				return []map[string]any{
					{
						"target_uid": "sym-1", "caller_uid": "sym-2", "name": "Handle",
						"labels": []any{"Function"}, "path": "pkg/api/handler.go", "language": "go",
						"start_line": int64(10), "end_line": int64(20), "repo_id": "repository:r1",
						"depth": int64(1), "resolution_method": "scip", "call_line": int64(14),
					},
				}, nil
			case strings.Contains(cypher, "[:DEFINES]->(w:Workload)"):
				return []map[string]any{{"service_name": "calc-svc"}}, nil
			case strings.Contains(cypher, "-[rel:IMPORTS]->"):
				return []map[string]any{{"source_path": "pkg/api/handler.go", "target_module": "pkg/calc"}}, nil
			default:
				return []map[string]any{
					{
						"uid": "sym-1", "name": "Compute", "labels": []any{"Function"},
						"path": "pkg/calc/calc.go", "start_line": int64(5), "language": "go",
						"extractor": "scip", "in_degree": int64(4), "out_degree": int64(1),
					},
				}, nil
			}
		},
	}

	deps := codequery.CodeGraphDeps{
		Neo4j:   graph,
		Profile: localquery.QueryProfile("production"),
	}
	srv := NewServer(skeletonTestKey).
		WithTelemetry(NewTelemetry(nil)).
		WithCodeDetectChangesHandler(codeDetectChangesHandler(localquery.GraphBackendNeo4j, deps)).
		WithCodeRepoMapHandler(codeRepoMapHandler(localquery.GraphBackendNeo4j, deps))
	handler := srv.Handler(DefaultV0Sunset)

	t.Run("POST /api/v0/code/detect-changes", func(t *testing.T) {
		body := `{"repo_id":"repository:r1","changed_files":[{"path":"pkg/calc/calc.go","status":"modified","ranges":[{"start":6,"end":10}]}]}`
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, codeGraphAuthedPost(codeDetectChangesPath, body, EnvelopeMIME))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body = %s, want 200", rec.Code, rec.Body.String())
		}
		var env struct {
			Data  sdkcg.DetectChangesData     `json:"data"`
			Truth *wirecontract.TruthEnvelope `json:"truth"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if err := sdkcg.ValidateDetectChangesData(env.Data); err != nil {
			t.Fatalf("ValidateDetectChangesData: %v", err)
		}
		if err := sdkcg.ValidateDetectChangesTruth(env.Truth, sdkcg.StoreNeo4j); err != nil {
			t.Fatalf("ValidateDetectChangesTruth: %v", err)
		}
	})

	t.Run("POST /api/v1/code/repo-map", func(t *testing.T) {
		body := `{"repo_id":"repository:r1","max_bytes":5000}`
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, codeGraphAuthedPost("/api/v1/code/repo-map", body, EnvelopeMIME))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body = %s, want 200", rec.Code, rec.Body.String())
		}
		var env struct {
			Data  sdkcg.RepoMapData           `json:"data"`
			Truth *wirecontract.TruthEnvelope `json:"truth"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if err := sdkcg.ValidateRepoMapData(env.Data); err != nil {
			t.Fatalf("ValidateRepoMapData: %v", err)
		}
		if err := sdkcg.ValidateRepoMapTruth(env.Truth, sdkcg.StoreNeo4j); err != nil {
			t.Fatalf("ValidateRepoMapTruth: %v", err)
		}
	})
}
