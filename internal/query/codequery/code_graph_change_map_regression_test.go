// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cg "github.com/eshu-hq/eshu-api/internal/query/codequery/codegraph"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-sdk/wirecontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

func TestCodeDetectChangesHostedLocalGitFlagsRejectedAndEmptyDiffNoServices(t *testing.T) {
	t.Parallel()

	svcQueries := 0
	graph := &changeMapGraphStub{
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "[:DEFINES]->(w:Workload)") {
				svcQueries++
				return []map[string]any{{"service_name": "should-not-appear"}}, nil
			}
			return nil, nil
		},
	}

	mux := http.NewServeMux()
	if err := MountCodeDetectChanges(mux, CodeGraphDeps{Neo4j: graph}); err != nil {
		t.Fatalf("MountCodeDetectChanges: %v", err)
	}

	for _, body := range []string{
		`{"repo_id":"repository:r1","commit_range":"HEAD~1..HEAD","changed_files":[{"path":"a.go","status":"modified","ranges":[]}]}`,
		`{"repo_id":"repository:r1","include_untracked":true,"changed_files":[{"path":"a.go","status":"untracked","ranges":[]}]}`,
		`{"repo_id":"repository:r1","base_ref":"origin/main"}`,
		`{"repo_id":"repository:r1","staged":true}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s: status = %d body=%s, want 400", body, rec.Code, rec.Body.String())
		}
	}

	emptyReq := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(`{"repo_id":"repository:r1"}`))
	emptyRec := httptest.NewRecorder()
	mux.ServeHTTP(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusOK {
		t.Fatalf("empty diff status = %d body = %s, want 200", emptyRec.Code, emptyRec.Body.String())
	}
	if svcQueries != 0 {
		t.Fatalf("BuildAffectedServicesCypher called %d times for empty diff, want 0", svcQueries)
	}
	var payload sdkcg.DetectChangesData
	if err := json.Unmarshal(emptyRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(payload.AffectedServices) != 0 {
		t.Fatalf("affected_services = %v, want empty", payload.AffectedServices)
	}
}

func TestCodeGraphEndpointsHonorJSONBodyFieldsAndRejectInvalid(t *testing.T) {
	t.Parallel()

	graph := &changeMapGraphStub{
		runSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
			return map[string]any{"file_count": int64(3), "languages": []any{"go"}}, nil
		},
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
				return nil, nil
			case strings.Contains(cypher, "-[rel:IMPORTS]->"):
				return nil, nil
			default:
				return []map[string]any{
					{
						"uid": "u1", "name": "Engine", "labels": []any{"Struct"},
						"path": "pkg/core/engine.go", "start_line": int64(12),
						"language": "go", "extractor": "scip", "in_degree": int64(9), "out_degree": int64(2),
					},
				}, nil
			}
		},
	}

	mux := http.NewServeMux()
	if err := MountCodeDetectChanges(mux, CodeGraphDeps{Neo4j: graph}); err != nil {
		t.Fatalf("MountCodeDetectChanges: %v", err)
	}
	if err := MountCodeRepoMap(mux, CodeGraphDeps{Neo4j: graph}); err != nil {
		t.Fatalf("MountCodeRepoMap: %v", err)
	}

	t.Run("detect-changes projects top-level fields from req.Fields", func(t *testing.T) {
		body := `{"repo_id":"repository:r1","fields":["risk","summary"],"changed_files":[{"path":"pkg/api/serve.go","status":"modified","ranges":[{"start":12,"end":15}]}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if _, ok := out["risk"]; !ok {
			t.Fatalf("projected detect-changes missing requested risk: %v", out)
		}
		if _, ok := out["changed_files"]; ok {
			t.Fatalf("projected detect-changes did not drop unselected changed_files: %v", out)
		}
	})

	t.Run("detect-changes projects changed_symbols row fields from req.Fields", func(t *testing.T) {
		body := `{"repo_id":"repository:r1","fields":["symbol.name","total_callers"],"changed_files":[{"path":"pkg/api/serve.go","status":"modified","ranges":[{"start":12,"end":15}]}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		rows, _ := out["changed_symbols"].([]any)
		if len(rows) != 1 {
			t.Fatalf("changed_symbols len = %d, want 1", len(rows))
		}
		row := rows[0].(map[string]any)
		sym := row["symbol"].(map[string]any)
		if sym["name"] != "Serve" {
			t.Fatalf("symbol.name = %v, want Serve", sym["name"])
		}
		if _, hasPath := sym["path"]; hasPath {
			t.Fatalf("unselected symbol.path survived projection: %v", sym)
		}
		if _, hasCallers := row["callers"]; hasCallers {
			t.Fatalf("unselected row.callers survived projection: %v", row)
		}
	})

	t.Run("repo-map projects hubs row fields and keeps byte_size exact", func(t *testing.T) {
		body := `{"repo_id":"repository:r1","max_bytes":4000,"fields":["name","in_degree"]}`
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/repo-map", strings.NewReader(body))
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
		var env struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		hubs, _ := env.Data["hubs"].([]any)
		if len(hubs) != 1 {
			t.Fatalf("hubs len = %d, want 1", len(hubs))
		}
		hub := hubs[0].(map[string]any)
		if hub["name"] != "Engine" {
			t.Fatalf("hub.name = %v, want Engine", hub["name"])
		}
		if _, hasPath := hub["path"]; hasPath {
			t.Fatalf("unselected hub.path survived projection: %v", hub)
		}
		byteSize := int(env.Data["byte_size"].(float64))
		if byteSize != len(rec.Body.Bytes()) {
			t.Fatalf("projected byte_size = %d, want exact HTTP body length %d", byteSize, len(rec.Body.Bytes()))
		}
	})

	t.Run("both endpoints reject invalid fields with 400", func(t *testing.T) {
		for _, tc := range []struct {
			path string
			body string
		}{
			{"/api/v0/code/detect-changes", `{"repo_id":"repository:r1","fields":["a..b"]}`},
			{"/api/v0/code/detect-changes", `{"repo_id":"repository:r1","fields":["a.b.c.d.e"]}`},
			{"/api/v0/code/repo-map", `{"repo_id":"repository:r1","fields":["bad field"]}`},
			{"/api/v0/code/repo-map", `{"repo_id":"repository:r1","fields":[".leading"]}`},
		} {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s %s: status = %d, want 400", tc.path, tc.body, rec.Code)
			}
		}
	})
}

func TestCodeRepoMapHTTPBodyMatchesByteSizeExactlyAcrossBudgetsAndGenerics(t *testing.T) {
	t.Parallel()

	symbolRows := make([]map[string]any, 0, 50)
	for i := 0; i < 50; i++ {
		symbolRows = append(symbolRows, map[string]any{
			"uid":            fmt.Sprintf("uid-%02d", i),
			"name":           fmt.Sprintf("Cache<T>&Lock%02d", i),
			"qualified_name": fmt.Sprintf("pkg/cache%02d.Cache<T>&Lock%02d", i%10, i),
			"labels":         []any{"Struct"},
			"path":           fmt.Sprintf("pkg/cache%02d/cache.go", i%10),
			"start_line":     int64(i + 1),
			"language":       "go",
			"extractor":      "scip",
			"in_degree":      int64(100 - i),
			"out_degree":     int64(2),
		})
	}
	graph := &changeMapGraphStub{
		runSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
			return map[string]any{"file_count": int64(10), "languages": []any{"go"}}, nil
		},
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "-[rel:IMPORTS]->") {
				return nil, nil
			}
			return symbolRows, nil
		},
	}

	mux := http.NewServeMux()
	if err := MountCodeRepoMap(mux, CodeGraphDeps{Neo4j: graph}); err != nil {
		t.Fatalf("MountCodeRepoMap: %v", err)
	}

	for _, maxBytes := range []int{6000, 512} {
		req := httptest.NewRequest(
			http.MethodPost,
			"/api/v0/code/repo-map",
			strings.NewReader(fmt.Sprintf(`{"repo_id":"repository:r1","max_hubs":50,"max_bytes":%d}`, maxBytes)),
		)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("max_bytes=%d status=%d body=%s, want 200", maxBytes, rec.Code, rec.Body.String())
		}
		var env struct {
			Data  sdkcg.RepoMapData           `json:"data"`
			Truth *wirecontract.TruthEnvelope `json:"truth"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		bodyLen := len(rec.Body.Bytes())
		if bodyLen > maxBytes {
			t.Fatalf("max_bytes=%d: HTTP body length = %d exceeds max_bytes", maxBytes, bodyLen)
		}
		if bodyLen != env.Data.ByteSize {
			t.Fatalf("max_bytes=%d: HTTP body length = %d != data.byte_size %d", maxBytes, bodyLen, env.Data.ByteSize)
		}
	}
}

func TestMountCodeDetectChangesAndRepoMapWireProductionLogger(t *testing.T) {
	t.Parallel()

	graph := &changeMapGraphStub{
		runSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
			return map[string]any{"file_count": int64(1), "languages": []any{"go"}}, nil
		},
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "-[rel:IMPORTS]->") {
				return nil, nil
			}
			return []map[string]any{
				{
					"uid": "u1", "name": "Engine", "labels": []any{"Struct"},
					"path": "pkg/core/engine.go", "start_line": int64(10),
					"language": "go", "extractor": "scip", "in_degree": int64(4), "out_degree": int64(1),
				},
			}, nil
		},
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	mux := http.NewServeMux()
	if err := MountCodeDetectChanges(mux, CodeGraphDeps{Neo4j: graph, Logger: logger}); err != nil {
		t.Fatalf("MountCodeDetectChanges: %v", err)
	}
	if err := MountCodeRepoMap(mux, CodeGraphDeps{Neo4j: graph, Logger: logger}); err != nil {
		t.Fatalf("MountCodeRepoMap: %v", err)
	}

	dcReq := httptest.NewRequest(http.MethodPost, "/api/v0/code/detect-changes", strings.NewReader(`{"repo_id":"repository:r1"}`))
	dcRec := httptest.NewRecorder()
	mux.ServeHTTP(dcRec, dcReq)
	if dcRec.Code != http.StatusOK {
		t.Fatalf("detect-changes status = %d body = %s, want 200", dcRec.Code, dcRec.Body.String())
	}

	rmReq := httptest.NewRequest(http.MethodPost, "/api/v0/code/repo-map", strings.NewReader(`{"repo_id":"repository:r1"}`))
	rmRec := httptest.NewRecorder()
	mux.ServeHTTP(rmRec, rmReq)
	if rmRec.Code != http.StatusOK {
		t.Fatalf("repo-map status = %d body = %s, want 200", rmRec.Code, rmRec.Body.String())
	}

	logged := logBuf.String()
	if !strings.Contains(logged, "codegraph detect-changes completed") {
		t.Fatalf("MountCodeDetectChanges did not emit structured log: %q", logged)
	}
	if !strings.Contains(logged, "codegraph repo-map completed") {
		t.Fatalf("MountCodeRepoMap did not emit structured log: %q", logged)
	}
}

func TestClassifySelectorFailureOutcome(t *testing.T) {
	t.Parallel()

	unscopedCtx := context.Background()
	scopedAuth := testutil.CodeGrantScopedAuthContext([]string{"repository:r1"})
	scopedCtx := newCodeGrantRouteRequest(t, "/api/v0/code/repo-map", map[string]any{"repo_id": "repository:r2"}, &scopedAuth).Context()

	cases := []struct {
		name   string
		ctx    context.Context
		status int
		want   string
	}{
		{"503 unavailable", unscopedCtx, http.StatusServiceUnavailable, cg.MetricOutcomeUnavailable},
		{"504 gateway timeout", unscopedCtx, http.StatusGatewayTimeout, cg.MetricOutcomeUnavailable},
		{"500 internal error", unscopedCtx, http.StatusInternalServerError, cg.MetricOutcomeError},
		{"499 client closed", unscopedCtx, querycontract.StatusClientClosedRequest, cg.MetricOutcomeError},
		{"403 forbidden", unscopedCtx, http.StatusForbidden, cg.MetricOutcomeAuthzDenied},
		{"400 scoped grant rejected", scopedCtx, http.StatusBadRequest, cg.MetricOutcomeAuthzDenied},
		{"400 unscoped selector rejected", unscopedCtx, http.StatusBadRequest, cg.MetricOutcomeSelectorRejected},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := classifySelectorFailureOutcome(tc.ctx, tc.status); got != tc.want {
				t.Fatalf("classifySelectorFailureOutcome(status=%d) = %q, want %q", tc.status, got, tc.want)
			}
		})
	}
}
