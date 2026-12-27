// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-sdk/wirecontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

type changeMapGraphStub struct {
	runFn       func(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error)
	runSingleFn func(ctx context.Context, cypher string, params map[string]any) (map[string]any, error)
}

func (g *changeMapGraphStub) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	if g.runFn != nil {
		return g.runFn(ctx, cypher, params)
	}
	return nil, nil
}

func (g *changeMapGraphStub) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	if g.runSingleFn != nil {
		return g.runSingleFn(ctx, cypher, params)
	}
	return nil, nil
}

func TestMountCodeDetectChangesAndRepoMapNilMux(t *testing.T) {
	t.Parallel()

	if detectChangesCapability != sdkcg.CapabilityHostedDetectChanges {
		t.Fatalf("detectChangesCapability = %q, want %q", detectChangesCapability, sdkcg.CapabilityHostedDetectChanges)
	}
	if repoMapCapability != sdkcg.CapabilityHostedGetRepoMap {
		t.Fatalf("repoMapCapability = %q, want %q", repoMapCapability, sdkcg.CapabilityHostedGetRepoMap)
	}
	if err := MountCodeDetectChanges(nil, CodeGraphDeps{}); err == nil {
		t.Fatal("MountCodeDetectChanges(nil, _) = nil, want error")
	}
	if err := MountCodeRepoMap(nil, CodeGraphDeps{}); err == nil {
		t.Fatal("MountCodeRepoMap(nil, _) = nil, want error")
	}
}

func TestCodeDetectChangesHTTPContractAndAuthz(t *testing.T) {
	t.Parallel()

	graph := &changeMapGraphStub{
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "f.relative_path IN $changed_paths"):
				return []map[string]any{
					{
						"uid": "u1", "name": "Serve", "labels": []any{"Function"},
						"path": "pkg/api/serve.go", "language": "go",
						"start_line": int64(10), "end_line": int64(25),
						"repo_id": "repository:r1", "extractor": "scip", "exported": true,
					},
				}, nil
			case strings.Contains(cypher, "[rels:CALLS*1.."):
				return []map[string]any{
					{
						"target_uid": "u1", "caller_uid": "u2", "name": "Main",
						"labels": []any{"Function"}, "path": "cmd/main.go", "language": "go",
						"start_line": int64(1), "end_line": int64(10), "repo_id": "repository:r1",
						"depth": int64(1), "resolution_method": "scip", "call_line": int64(5),
					},
				}, nil
			case strings.Contains(cypher, "[:DEFINES]->(w:Workload)"):
				return []map[string]any{{"service_name": "edge-api"}}, nil
			default:
				return nil, nil
			}
		},
	}

	var logBuf bytes.Buffer
	handler := &CodeHandler{
		Neo4j:   graph,
		Profile: ProfileProduction,
		Logger:  slog.New(slog.NewJSONHandler(&logBuf, nil)),
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	t.Run("envelope response validates against wirecontract/codegraph", func(t *testing.T) {
		body := `{"repo_id":"repository:r1","base_ref":"origin/main","changed_files":[{"path":"pkg/api/serve.go","status":"modified","ranges":[{"start":12,"end":15}]}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(body))
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body = %s, want 200", rec.Code, rec.Body.String())
		}
		var env struct {
			Data  sdkcg.DetectChangesData     `json:"data"`
			Truth *wirecontract.TruthEnvelope `json:"truth"`
			Error *wirecontract.ErrorEnvelope `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal envelope: %v", err)
		}
		if err := sdkcg.ValidateDetectChangesData(env.Data); err != nil {
			t.Fatalf("ValidateDetectChangesData: %v", err)
		}
		if err := sdkcg.ValidateDetectChangesTruth(env.Truth, sdkcg.StoreNeo4j); err != nil {
			t.Fatalf("ValidateDetectChangesTruth: %v", err)
		}
		if env.Truth.Backend != wirecontract.GraphBackendNeo4j || env.Truth.Basis != wirecontract.TruthBasisAuthoritativeGraph {
			t.Fatalf("unexpected truth: %+v", env.Truth)
		}
		if !strings.Contains(logBuf.String(), "codegraph detect-changes completed") {
			t.Fatalf("expected structured slog entry, got %q", logBuf.String())
		}
	})

	t.Run("explicit zero limit rejected with 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(`{"repo_id":"repository:r1","limit":0}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("local_lightweight profile answers 501", func(t *testing.T) {
		localMux := http.NewServeMux()
		if err := MountCodeDetectChanges(localMux, CodeGraphDeps{Neo4j: graph, Profile: querycontract.ProfileLocalLightweight}); err != nil {
			t.Fatalf("MountCodeDetectChanges: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(`{"repo_id":"repository:r1"}`))
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		localMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("status = %d body = %s, want 501", rec.Code, rec.Body.String())
		}
	})

	t.Run("ungranted repository fails closed with 400", func(t *testing.T) {
		auth := testutil.CodeGrantScopedAuthContext([]string{"repository:r1"})
		req := newCodeGrantRouteRequest(t, "/api/v0/code/detect-changes", map[string]any{"repo_id": "repository:secret"}, &auth)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d body = %s, want 400", rec.Code, rec.Body.String())
		}
	})

	t.Run("nil neo4j answers 503", func(t *testing.T) {
		nilMux := http.NewServeMux()
		if err := MountCodeDetectChanges(nilMux, CodeGraphDeps{Profile: ProfileProduction}); err != nil {
			t.Fatalf("MountCodeDetectChanges: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(`{"repo_id":"repository:r1"}`))
		rec := httptest.NewRecorder()
		nilMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
	})

	t.Run("graph read error answers fixed 500", func(t *testing.T) {
		errMux := http.NewServeMux()
		errGraph := &changeMapGraphStub{runFn: func(context.Context, string, map[string]any) ([]map[string]any, error) {
			return nil, errors.New("secret neo4j credentials host:7687")
		}}
		if err := MountCodeDetectChanges(errMux, CodeGraphDeps{Neo4j: errGraph}); err != nil {
			t.Fatalf("MountCodeDetectChanges: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(`{"repo_id":"repository:r1","changed_files":[{"path":"a.go","status":"modified"}]}`))
		rec := httptest.NewRecorder()
		errMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "credentials") {
			t.Fatalf("backend error leaked into body: %s", rec.Body.String())
		}
	})

	t.Run("validation rejects bad JSON, missing repo_id, and explicit zero bounds", func(t *testing.T) {
		for _, body := range []string{
			`{`,
			`{"unknown_field":1}`,
			`{}`,
			`{"repo_id":"repository:r1","max_depth":0}`,
			`{"repo_id":"repository:r1","max_callers_per_symbol":0}`,
			`{"repo_id":"repository:r1","max_depth":9}`,
		} {
			req := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(body))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("body %s: status = %d, want 400", body, rec.Code)
			}
		}
	})
}

func TestCodeRepoMapHTTPContractAndTrimming(t *testing.T) {
	t.Parallel()

	graph := &changeMapGraphStub{
		runSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
			return map[string]any{"file_count": int64(4), "languages": []any{"go"}}, nil
		},
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "-[rel:IMPORTS]->") {
				return []map[string]any{{"source_path": "cmd/app/main.go", "target_module": "pkg/core"}}, nil
			}
			return []map[string]any{
				{
					"uid": "u1", "name": "Engine", "labels": []any{"Struct"},
					"path": "pkg/core/engine.go", "start_line": int64(12),
					"language": "go", "extractor": "scip", "in_degree": int64(9), "out_degree": int64(2),
				},
			}, nil
		},
	}

	mux := http.NewServeMux()
	if err := MountCodeRepoMap(mux, CodeGraphDeps{Neo4j: graph}); err != nil {
		t.Fatalf("MountCodeRepoMap: %v", err)
	}

	t.Run("envelope response validates against wirecontract/codegraph", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/repo-map", strings.NewReader(`{"repo_id":"repository:r1","max_bytes":4000}`))
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body = %s, want 200", rec.Code, rec.Body.String())
		}
		var env struct {
			Data  sdkcg.RepoMapData           `json:"data"`
			Truth *wirecontract.TruthEnvelope `json:"truth"`
			Error *wirecontract.ErrorEnvelope `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal envelope: %v", err)
		}
		if err := sdkcg.ValidateRepoMapData(env.Data); err != nil {
			t.Fatalf("ValidateRepoMapData: %v", err)
		}
		if err := sdkcg.ValidateRepoMapTruth(env.Truth, sdkcg.StoreNeo4j); err != nil {
			t.Fatalf("ValidateRepoMapTruth: %v", err)
		}
		if env.Data.ByteSize > 4000 || env.Data.TokenEstimateMethod != sdkcg.TokenEstimateMethodBytesDiv4 {
			t.Fatalf("unexpected byte budget fields: %+v", env.Data)
		}
	})

	t.Run("invalid max_bytes rejected with 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/repo-map", strings.NewReader(`{"repo_id":"repository:r1","max_bytes":6001}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("local_lightweight profile answers 501", func(t *testing.T) {
		localMux := http.NewServeMux()
		if err := MountCodeRepoMap(localMux, CodeGraphDeps{Neo4j: graph, Profile: querycontract.ProfileLocalLightweight}); err != nil {
			t.Fatalf("MountCodeRepoMap: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/repo-map", strings.NewReader(`{"repo_id":"repository:r1"}`))
		rec := httptest.NewRecorder()
		localMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("status = %d, want 501", rec.Code)
		}
	})

	t.Run("nil neo4j answers 503", func(t *testing.T) {
		nilMux := http.NewServeMux()
		if err := MountCodeRepoMap(nilMux, CodeGraphDeps{}); err != nil {
			t.Fatalf("MountCodeRepoMap: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/repo-map", strings.NewReader(`{"repo_id":"repository:r1"}`))
		rec := httptest.NewRecorder()
		nilMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
	})

	t.Run("validation, ungranted repo, graph error, and logging", func(t *testing.T) {
		for _, body := range []string{
			`{`,
			`{}`,
			`{"repo_id":"repository:r1","max_hubs":0}`,
			`{"repo_id":"repository:r1","max_clusters":0}`,
			`{"repo_id":"repository:r1","max_bytes":100}`,
		} {
			req := httptest.NewRequest(http.MethodPost, "/api/v0/code/repo-map", strings.NewReader(body))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("body %s: status = %d, want 400", body, rec.Code)
			}
		}

		var logBuf bytes.Buffer
		loggedHandler := &CodeHandler{
			Neo4j:   graph,
			Profile: ProfileProduction,
			Logger:  slog.New(slog.NewJSONHandler(&logBuf, nil)),
		}
		loggedMux := http.NewServeMux()
		loggedHandler.Mount(loggedMux)

		auth := testutil.CodeGrantScopedAuthContext([]string{"repository:r1"})
		deniedReq := newCodeGrantRouteRequest(t, "/api/v0/code/repo-map", map[string]any{"repo_id": "repository:secret"}, &auth)
		deniedRec := httptest.NewRecorder()
		loggedMux.ServeHTTP(deniedRec, deniedReq)
		if deniedRec.Code != http.StatusBadRequest {
			t.Fatalf("ungranted status = %d, want 400", deniedRec.Code)
		}

		okReq := httptest.NewRequest(http.MethodPost, "/api/v0/code/repo-map", strings.NewReader(`{"repo_id":"repository:r1","max_bytes":512}`))
		okReq.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		okRec := httptest.NewRecorder()
		loggedMux.ServeHTTP(okRec, okReq)
		if okRec.Code != http.StatusOK {
			t.Fatalf("logged status = %d body = %s, want 200", okRec.Code, okRec.Body.String())
		}
		if !strings.Contains(logBuf.String(), "codegraph repo-map completed") {
			t.Fatalf("expected repo-map structured log, got %q", logBuf.String())
		}

		errMux := http.NewServeMux()
		errGraph := &changeMapGraphStub{runSingleFn: func(context.Context, string, map[string]any) (map[string]any, error) {
			return nil, errors.New("neo4j internal fault")
		}}
		if err := MountCodeRepoMap(errMux, CodeGraphDeps{Neo4j: errGraph}); err != nil {
			t.Fatalf("MountCodeRepoMap: %v", err)
		}
		errReq := httptest.NewRequest(http.MethodPost, "/api/v0/code/repo-map", strings.NewReader(`{"repo_id":"repository:r1"}`))
		errRec := httptest.NewRecorder()
		errMux.ServeHTTP(errRec, errReq)
		if errRec.Code != http.StatusInternalServerError {
			t.Fatalf("error status = %d, want 500", errRec.Code)
		}
	})
}
