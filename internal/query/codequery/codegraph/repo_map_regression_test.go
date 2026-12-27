// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/wirecontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

func TestRepoMapScanCapTruncationMarksPartialTruth(t *testing.T) {
	t.Parallel()

	t.Run("symbol scan cap sets partial truth and trims to cap", func(t *testing.T) {
		t.Parallel()
		graph := &stubGraphQuery{
			runSingleFn: func(context.Context, string, map[string]any) (map[string]any, error) {
				return map[string]any{"file_count": int64(10), "languages": []any{"go"}}, nil
			},
			runFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "-[rel:IMPORTS]->") {
					return nil, nil
				}
				if got, _ := params["symbol_scan_limit"].(int); got != repoMapSymbolScanLimit+1 {
					t.Errorf("symbol_scan_limit = %d, want %d (limit+1 probe)", got, repoMapSymbolScanLimit+1)
				}
				rows := make([]map[string]any, repoMapSymbolScanLimit+1)
				for i := range rows {
					rows[i] = map[string]any{
						"uid": fmt.Sprintf("u-%04d", i), "name": fmt.Sprintf("F%04d", i),
						"labels": []any{"Function"}, "path": "pkg/a.go", "start_line": int64(i + 1),
						"language": "go", "extractor": "scip", "in_degree": int64(1), "out_degree": int64(0),
					}
				}
				return rows, nil
			},
		}

		res, err := RepoMap(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.RepoMapRequest{RepoID: "repository:r1", MaxHubs: 5, MaxClusters: 5, MaxBytes: 6000})
		if err != nil {
			t.Fatalf("RepoMap() error = %v", err)
		}
		if res.Data.NodeCount != repoMapSymbolScanLimit {
			t.Fatalf("node_count = %d, want trimmed %d", res.Data.NodeCount, repoMapSymbolScanLimit)
		}
		if res.Truth.Level != querycontract.TruthLevelPartial || !res.Truth.Truncated {
			t.Fatalf("truth = %+v, want level=partial truncated=true", res.Truth)
		}
		if !strings.Contains(res.Truth.Reason, omissionDetailScanCap) || !strings.Contains(res.Truth.Reason, fmt.Sprintf("symbols=%d", repoMapSymbolScanLimit)) {
			t.Fatalf("truth.reason = %q, want %s and symbols=%d", res.Truth.Reason, omissionDetailScanCap, repoMapSymbolScanLimit)
		}
		assertRepoMapOmissionsConformToSchema(t, res.Truth.Omissions)
	})

	t.Run("import scan cap sets partial truth", func(t *testing.T) {
		t.Parallel()
		graph := &stubGraphQuery{
			runSingleFn: func(context.Context, string, map[string]any) (map[string]any, error) {
				return map[string]any{"file_count": int64(2), "languages": []any{"go"}}, nil
			},
			runFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "-[rel:IMPORTS]->") {
					if got, _ := params["import_scan_limit"].(int); got != repoMapImportScanLimit+1 {
						t.Errorf("import_scan_limit = %d, want %d (limit+1 probe)", got, repoMapImportScanLimit+1)
					}
					rows := make([]map[string]any, repoMapImportScanLimit+1)
					for i := range rows {
						rows[i] = map[string]any{
							"source_path":   "pkg/a.go",
							"target_module": fmt.Sprintf("ext/m%04d", i),
						}
					}
					return rows, nil
				}
				return []map[string]any{
					{"uid": "u1", "name": "F", "labels": []any{"Function"}, "path": "pkg/a.go", "start_line": int64(1), "language": "go", "extractor": "scip", "in_degree": int64(1), "out_degree": int64(0)},
				}, nil
			},
		}

		res, err := RepoMap(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.RepoMapRequest{RepoID: "repository:r1", MaxBytes: 6000})
		if err != nil {
			t.Fatalf("RepoMap() error = %v", err)
		}
		if res.Truth.Level != querycontract.TruthLevelPartial || !res.Truth.Truncated {
			t.Fatalf("truth = %+v, want level=partial truncated=true", res.Truth)
		}
		if !strings.Contains(res.Truth.Reason, omissionDetailScanCap) || !strings.Contains(res.Truth.Reason, fmt.Sprintf("imports=%d", repoMapImportScanLimit)) {
			t.Fatalf("truth.reason = %q, want %s and imports=%d", res.Truth.Reason, omissionDetailScanCap, repoMapImportScanLimit)
		}
		assertRepoMapOmissionsConformToSchema(t, res.Truth.Omissions)
	})
}

func assertRepoMapOmissionsConformToSchema(t *testing.T, omissions []querycontract.TruthOmission) {
	t.Helper()
	for _, o := range omissions {
		switch o.Section {
		case "hubs", "clusters", "metadata":
		default:
			t.Fatalf("truth.omissions contains non-schema section %q (must be hubs|clusters|metadata)", o.Section)
		}
		if o.Detail != omissionDetailByteBudget {
			t.Fatalf("truth.omissions[%s].detail = %q, want %q", o.Section, o.Detail, omissionDetailByteBudget)
		}
	}
}

func TestRepoMapNodeCountExcludesEmptyUIDRows(t *testing.T) {
	t.Parallel()

	data := buildRepoMapData(nil, []map[string]any{
		{"uid": "u1", "name": "A", "labels": []any{"Function"}, "path": "a.go", "start_line": int64(1)},
		{"uid": "", "name": "InvalidEmpty"},
		{"uid": "   ", "name": "InvalidSpaces"},
		{"uid": "u2", "name": "B", "labels": []any{"Function"}, "path": "b.go", "start_line": int64(2)},
	}, nil, 10, 10)
	if data.NodeCount != 2 {
		t.Fatalf("node_count = %d, want 2 valid non-empty-UID nodes", data.NodeCount)
	}
}

func TestRepoMapConvergeMatchesHTTPWireJSONWithHTMLCharsAndNewline(t *testing.T) {
	t.Parallel()

	graph := &stubGraphQuery{
		runSingleFn: func(context.Context, string, map[string]any) (map[string]any, error) {
			return map[string]any{"file_count": int64(1), "languages": []any{"go"}}, nil
		},
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "-[rel:IMPORTS]->") {
				return nil, nil
			}
			return []map[string]any{
				{
					"uid": "u1", "name": "Cache<T>&Lock", "qualified_name": "pkg/cache.Cache<T>&Lock",
					"labels": []any{"Struct"}, "path": "pkg/cache/cache.go", "start_line": int64(10),
					"language": "go", "extractor": "scip", "in_degree": int64(5), "out_degree": int64(1),
				},
			}, nil
		},
	}

	res, err := RepoMap(context.Background(), Dependencies{
		Graph:   graph,
		Profile: querycontract.ProfileProduction,
		Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
	}, sdkcg.RepoMapRequest{RepoID: "repository:r1", MaxBytes: 6000})
	if err != nil {
		t.Fatalf("RepoMap() error = %v", err)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(wirecontract.ResponseEnvelope{Data: res.Data, Truth: toWireTruth(res.Truth)}); err != nil {
		t.Fatalf("encode envelope: %v", err)
	}
	if res.Data.ByteSize != buf.Len() {
		t.Fatalf("byte_size = %d, want exact httpwire.WriteJSON length %d", res.Data.ByteSize, buf.Len())
	}
}

func TestRepoMapAuthzDeniedTruthIsFallbackAndUnavailable(t *testing.T) {
	t.Parallel()

	res, err := RepoMap(context.Background(), Dependencies{
		Graph:   &stubGraphQuery{},
		Profile: querycontract.ProfileProduction,
		Access:  querycontract.RepositoryAccessFilter{AllowedRepositoryIDs: []string{"repository:other"}},
	}, sdkcg.RepoMapRequest{RepoID: "repository:r1"})
	if err != nil {
		t.Fatalf("RepoMap() error = %v", err)
	}
	if !res.AuthzDenied {
		t.Fatal("AuthzDenied = false, want true")
	}
	if res.Truth.Level != querycontract.TruthLevelFallback {
		t.Fatalf("truth.level = %q, want %q", res.Truth.Level, querycontract.TruthLevelFallback)
	}
	if res.Truth.Freshness.State != querycontract.FreshnessUnavailable {
		t.Fatalf("truth.freshness.state = %q, want %q", res.Truth.Freshness.State, querycontract.FreshnessUnavailable)
	}
	if err := sdkcg.ValidateRepoMapTruth(toWireTruth(res.Truth), sdkcg.StoreNeo4j); err != nil {
		t.Fatalf("ValidateRepoMapTruth() failed: %v", err)
	}
}
