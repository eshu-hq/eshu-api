// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/querycontract/fields"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

func TestDetectChangesPaginationRiskLevelsAndErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("pagination callers truncation and medium/low risk", func(t *testing.T) {
		t.Parallel()
		graph := &stubGraphQuery{
			runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "f.relative_path IN $changed_paths"):
					return []map[string]any{
						{"uid": "s1", "name": "alpha", "labels": []any{"Class"}, "path": "a.py", "language": "python", "start_line": int64(0), "end_line": int64(0), "extractor": "lexical"},
						{"uid": "s1", "name": "alpha", "labels": []any{"Class"}, "path": "a.py", "language": "python", "start_line": int64(1), "end_line": int64(5)}, // dup
						{"uid": "", "name": "empty"},
						{"uid": "s2", "name": "_beta", "labels": []any{"Struct"}, "path": "b.go", "language": "go", "start_line": int64(10), "end_line": int64(20), "extractor": "tree_sitter"},
						{"uid": "s3", "name": "gamma", "labels": []any{"Interface"}, "path": "b.go", "language": "go", "start_line": int64(25), "end_line": int64(30)},
					}, nil
				case strings.Contains(cypher, "[rels:CALLS*1.."):
					return []map[string]any{
						{"target_uid": "", "caller_uid": "x"},
						{"target_uid": "s1", "caller_uid": ""},
						{"target_uid": "s1", "caller_uid": "c1", "name": "caller1", "labels": []any{"TypeAlias"}, "path": "a.py", "depth": int64(0), "call_line": int64(-1), "resolution_method": "unknown_legacy"},
						{"target_uid": "s1", "caller_uid": "c2", "name": "caller2", "labels": []any{"File"}, "path": "other/c.py", "depth": int64(2), "resolution_method": "same_file"},
						{"target_uid": "s1", "caller_uid": "c1", "name": "caller1", "labels": []any{"Function"}, "path": "a.py", "depth": int64(3)}, // worse depth dup
					}, nil
				case strings.Contains(cypher, "[:DEFINES]->(w:Workload)"):
					return []map[string]any{
						{"service_name": ""},
						{"service_name": "svc-a"},
						{"service_name": "svc-a"},
					}, nil
				default:
					return nil, nil
				}
			},
		}

		res, err := DetectChanges(context.Background(), Dependencies{
			Graph:     graph,
			Freshness: stubFreshnessStore{err: errors.New("freshness unavailable")},
			Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.DetectChangesRequest{
			RepoID:              "repository:r1",
			MaxCallersPerSymbol: 1,
			Limit:               1,
			Offset:              0,
			ChangedFiles: []sdkcg.ChangedFile{
				{Path: "a.py", Status: sdkcg.FileStatusAdded},
				{Path: "a.py", Status: sdkcg.FileStatusAdded},
				{Path: "b.go", Status: sdkcg.FileStatusModified, Ranges: []sdkcg.LineRange{{Start: 12, End: 26}}},
			},
		})
		if err != nil {
			t.Fatalf("DetectChanges() error = %v", err)
		}
		if !res.Data.Truncated || res.Data.NextOffset == nil || *res.Data.NextOffset != 1 {
			t.Fatalf("pagination = truncated:%v next:%v, want true/1", res.Data.Truncated, res.Data.NextOffset)
		}
		if !res.Data.ChangedSymbols[0].CallersTruncated {
			t.Fatal("expected CallersTruncated = true when MaxCallersPerSymbol=1 and 2 callers exist")
		}
		if res.Data.Risk != sdkcg.RiskMedium {
			t.Fatalf("risk = %q, want medium", res.Data.Risk)
		}
	})

	t.Run("graph errors propagate wrapped at each step", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("neo4j boom")
		for _, failOn := range []string{"f.relative_path IN $changed_paths", "[rels:CALLS*1..", "[:DEFINES]->(w:Workload)"} {
			failOn := failOn
			t.Run(failOn, func(t *testing.T) {
				t.Parallel()
				graph := &stubGraphQuery{
					runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
						if strings.Contains(cypher, failOn) {
							return nil, boom
						}
						if strings.Contains(cypher, "f.relative_path IN $changed_paths") {
							return []map[string]any{{"uid": "s1", "name": "f", "path": "a.go", "start_line": int64(1), "end_line": int64(10)}}, nil
						}
						return nil, nil
					},
				}
				_, err := DetectChanges(context.Background(), Dependencies{
					Graph:   graph,
					Profile: querycontract.ProfileProduction,
					Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
				}, sdkcg.DetectChangesRequest{
					RepoID:       "repository:r1",
					ChangedFiles: []sdkcg.ChangedFile{{Path: "a.go", Status: sdkcg.FileStatusModified}},
				})
				if !errors.Is(err, boom) {
					t.Fatalf("err = %v, want wrapped boom", err)
				}
			})
		}
	})

	t.Run("risk classifier covers every threshold", func(t *testing.T) {
		t.Parallel()
		if risk, _ := classifyChangeRisk(sdkcg.DetectChangesSummary{TotalCallersCount: 10, ExportedTouched: 3, CrossModuleCallers: 5}, 0); risk != sdkcg.RiskHigh {
			t.Fatalf("risk = %q, want high", risk)
		}
		if risk, _ := classifyChangeRisk(sdkcg.DetectChangesSummary{ChangedSymbolsCount: 5}, 0); risk != sdkcg.RiskMedium {
			t.Fatalf("risk = %q, want medium", risk)
		}
		if risk, reasons := classifyChangeRisk(sdkcg.DetectChangesSummary{}, 0); risk != sdkcg.RiskLow || len(reasons) != 0 {
			t.Fatalf("risk=%q reasons=%v, want low/empty", risk, reasons)
		}
	})
}

func TestRepoMapErrorPathsAndHelperBranches(t *testing.T) {
	t.Parallel()

	boom := errors.New("neo4j failed")
	for _, step := range []string{"summary", "symbols", "imports"} {
		step := step
		t.Run("error on "+step, func(t *testing.T) {
			t.Parallel()
			graph := &stubGraphQuery{
				runSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
					if step == "summary" {
						return nil, boom
					}
					return map[string]any{"file_count": int64(0), "languages": []any{""}}, nil
				},
				runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
					if step == "imports" && strings.Contains(cypher, "-[rel:IMPORTS]->") {
						return nil, boom
					}
					if step == "symbols" && !strings.Contains(cypher, "-[rel:IMPORTS]->") {
						return nil, boom
					}
					return nil, nil
				},
			}
			_, err := RepoMap(context.Background(), Dependencies{
				Graph:   graph,
				Profile: querycontract.ProfileProduction,
				Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
			}, sdkcg.RepoMapRequest{RepoID: "repository:r1"})
			if !errors.Is(err, boom) {
				t.Fatalf("err = %v, want wrapped boom", err)
			}
		})
	}

	t.Run("missing repo_id rejected", func(t *testing.T) {
		t.Parallel()
		_, err := RepoMap(context.Background(), Dependencies{
			Graph:   &stubGraphQuery{},
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.RepoMapRequest{})
		if !errors.Is(err, sdkcg.ErrInvalidArgument) {
			t.Fatalf("err = %v, want ErrInvalidArgument", err)
		}
	})

	t.Run("cluster sorting, duplicate imports, top symbols cap, and edge clamping", func(t *testing.T) {
		t.Parallel()
		syms := make([]map[string]any, 0, 12)
		for i := 0; i < 8; i++ {
			syms = append(syms, map[string]any{
				"uid":        fmt.Sprintf("u%d", i),
				"name":       fmt.Sprintf("Fn%d", i%6),
				"labels":     []any{"UnknownLabel"},
				"path":       "modA/a.go",
				"start_line": int64(0),
				"in_degree":  int64(-1),
				"out_degree": int64(-2),
			})
		}
		syms = append(syms, map[string]any{"uid": ""}) // skipped
		imps := make([]map[string]any, 0, 14)
		for i := 0; i < 12; i++ {
			imps = append(imps, map[string]any{
				"source_path":   "modA/a.go",
				"target_module": fmt.Sprintf("ext/m%02d", i),
			})
		}
		imps = append(imps,
			map[string]any{"source_path": "", "target_module": "x"},
			map[string]any{"source_path": "modA/a.go", "target_module": "modA"},
			map[string]any{"source_path": "modA/a.go", "target_module": "ext/m00"}, // dup
		)
		data := buildRepoMapData(nil, syms, imps, 2, 1)
		if len(data.Hubs) != 2 || len(data.Clusters) != 1 {
			t.Fatalf("hubs=%d clusters=%d, want 2/1", len(data.Hubs), len(data.Clusters))
		}
		if len(data.Clusters[0].TopSymbols) > maxClusterTopSymbols || len(data.Clusters[0].ImportsOut) > maxClusterImportsOut {
			t.Fatalf("cluster caps exceeded: top=%d imports=%d", len(data.Clusters[0].TopSymbols), len(data.Clusters[0].ImportsOut))
		}
	})

	t.Run("helpers and metrics emit cleanly", func(t *testing.T) {
		t.Parallel()
		if got := deriveModulePath("", ""); got != "." {
			t.Fatalf("deriveModulePath('', '') = %q, want .", got)
		}
		if got := deriveExported(map[string]any{}, "go", ""); got {
			t.Fatal("empty name should not be exported")
		}
		if !deriveExported(map[string]any{}, "go", "Public") {
			t.Fatal("Go uppercase name should be exported")
		}
		if deriveIsTest(map[string]any{}, "pkg/app.go", "Run") {
			t.Fatal("non-test symbol flagged as test")
		}
		if !deriveIsTest(map[string]any{}, "pkg/app.spec.ts", "check") {
			t.Fatal("spec file should be flagged as test")
		}
		if toWireTruthEnvelope(nil) != nil {
			t.Fatal("toWireTruthEnvelope(nil) != nil")
		}
		if extractAffectedServices([]map[string]any{{"service_name": ""}}) != nil {
			t.Fatal("expected nil for empty service names")
		}
		ctx := context.Background()
		RecordRequest(ctx, MetricEndpointDetectChanges, MetricOutcomeOK, 0.01, 2)
		RecordByteBudgetTrim(ctx)
		RecordAuthzDenial(ctx, MetricEndpointRepoMap)

		bigUIDs := make([]string, 300)
		for i := range bigUIDs {
			bigUIDs[i] = fmt.Sprintf("u-%d", i)
		}
		_, bigParams := BuildUpstreamCallersCypher(bigUIDs, 3, 0, querycontract.RepositoryAccessFilter{AllScopes: true})
		wantLimit := maxUpstreamCallerScanLimit/len(bigUIDs) + 1
		if bigParams["per_target_limit"] != wantLimit {
			t.Fatalf("per_target_limit = %v, want %d", bigParams["per_target_limit"], wantLimit)
		}

		syms := sortedSymbols(map[string]sdkcg.SymbolRecord{
			"u2": {UID: "u2", Path: "b.go", StartLine: 5},
			"u1": {UID: "u1", Path: "a.go", StartLine: 10},
			"u3": {UID: "u3", Path: "a.go", StartLine: 2},
			"u0": {UID: "u0", Path: "a.go", StartLine: 2},
		})
		if len(syms) != 4 || syms[0].UID != "u0" || syms[1].UID != "u3" || syms[2].UID != "u1" || syms[3].UID != "u2" {
			t.Fatalf("sortedSymbols order = %+v", syms)
		}

		hits := sortedTraversalHits(map[string]sdkcg.TraversalHit{
			"h2": {Depth: 1, Symbol: sdkcg.SymbolRecord{UID: "h2", RepoID: "r2", Path: "b.go"}},
			"h1": {Depth: 1, Symbol: sdkcg.SymbolRecord{UID: "h1", RepoID: "r1", Path: "b.go"}},
			"h0": {Depth: 1, Symbol: sdkcg.SymbolRecord{UID: "h0", RepoID: "r1", Path: "a.go"}},
			"h3": {Depth: 1, Symbol: sdkcg.SymbolRecord{UID: "h3", RepoID: "r1", Path: "a.go"}},
		})
		if len(hits) != 4 || hits[0].Symbol.UID != "h0" || hits[1].Symbol.UID != "h3" || hits[2].Symbol.UID != "h1" {
			t.Fatalf("sortedTraversalHits order = %+v", hits)
		}

		tinyData := sdkcg.RepoMapData{
			Store:               sdkcg.StoreNeo4j,
			Hubs:                []sdkcg.RepoMapHub{},
			Clusters:            []sdkcg.ModuleCluster{},
			TokenEstimateMethod: sdkcg.TokenEstimateMethodBytesDiv4,
		}
		tinyTruth := hostedTruthEnvelope(querycontract.ProfileProduction, sdkcg.CapabilityHostedGetRepoMap, querycontract.TruthFreshness{
			State:      querycontract.FreshnessFresh,
			ObservedAt: "2026-12-27T00:00:00Z",
		}, "reason")
		if _, _, err := fitRepoMapToBudget(&tinyData, tinyTruth, 50, fields.Set{}); err == nil {
			t.Fatal("fitRepoMapToBudget(50) = nil, want error")
		}
	})
}
