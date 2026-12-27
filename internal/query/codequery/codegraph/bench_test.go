// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

// BenchmarkDetectChangesScaled measures end-to-end DetectChanges attribution,
// caller grouping, risk classification, and wirecontract validation across a
// 200-symbol / 1,000-caller blast-radius graph.
func BenchmarkDetectChangesScaled(b *testing.B) {
	const numSymbols = 200
	const callersPerSymbol = 5

	symRows := make([]map[string]any, numSymbols)
	callerRows := make([]map[string]any, 0, numSymbols*callersPerSymbol)
	changedFiles := make([]sdkcg.ChangedFile, 0, 20)
	for i := 0; i < 20; i++ {
		changedFiles = append(changedFiles, sdkcg.ChangedFile{
			Path:   fmt.Sprintf("pkg/m%02d/core.go", i),
			Status: sdkcg.FileStatusModified,
			Ranges: []sdkcg.LineRange{{Start: 1, End: 500}},
		})
	}
	for i := 0; i < numSymbols; i++ {
		uid := fmt.Sprintf("sym-%03d", i)
		path := fmt.Sprintf("pkg/m%02d/core.go", i%20)
		symRows[i] = map[string]any{
			"uid": uid, "name": fmt.Sprintf("Fn%03d", i), "qualified_name": fmt.Sprintf("pkg/m%02d.Fn%03d", i%20, i),
			"labels": []any{"Function"}, "path": path, "language": "go",
			"start_line": int64(1 + (i%10)*20), "end_line": int64(15 + (i%10)*20),
			"repo_id": "repository:r1", "extractor": "scip", "exported": true,
		}
		for c := 0; c < callersPerSymbol; c++ {
			callerRows = append(callerRows, map[string]any{
				"target_uid": uid, "caller_uid": fmt.Sprintf("caller-%03d-%d", i, c),
				"name": fmt.Sprintf("Caller%03d_%d", i, c), "labels": []any{"Function"},
				"path": fmt.Sprintf("pkg/c%02d/use.go", c), "language": "go",
				"start_line": int64(10), "end_line": int64(20),
				"repo_id": "repository:r1", "extractor": "scip", "depth": int64(1 + c%3),
				"resolution_method": "scip", "call_line": int64(14),
			})
		}
	}
	svcRows := []map[string]any{{"service_name": "api-gateway"}, {"service_name": "worker"}}
	graph := &stubGraphQuery{
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "f.relative_path IN $changed_paths"):
				return symRows, nil
			case strings.Contains(cypher, "CALL (target)"):
				return callerRows, nil
			case strings.Contains(cypher, "[:DEFINES]->(w:Workload)"):
				return svcRows, nil
			default:
				return nil, nil
			}
		},
	}
	deps := Dependencies{
		Graph:     graph,
		Freshness: stubFreshnessStore{ts: time.Date(2026, 12, 27, 6, 0, 0, 0, time.UTC)},
		Profile:   querycontract.ProfileProduction,
		Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
	}
	req := sdkcg.DetectChangesRequest{
		RepoID:              "repository:r1",
		MaxDepth:            3,
		MaxCallersPerSymbol: 15,
		Limit:               50,
		ChangedFiles:        changedFiles,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := DetectChanges(context.Background(), deps, req)
		if err != nil {
			b.Fatalf("DetectChanges() error = %v", err)
		}
		if res.Data.Summary.ChangedSymbolsCount != numSymbols {
			b.Fatalf("changed_symbols_count = %d, want %d", res.Data.Summary.ChangedSymbolsCount, numSymbols)
		}
	}
}

// BenchmarkRepoMapScaled measures end-to-end RepoMap hub ranking, cluster
// materialization, and strict <= 6,000-byte wire-budget trimming over 500
// symbols and 300 inter-module import edges.
func BenchmarkRepoMapScaled(b *testing.B) {
	const numSymbols = 500
	const numImports = 300

	symRows := make([]map[string]any, numSymbols)
	for i := 0; i < numSymbols; i++ {
		mod := fmt.Sprintf("pkg/mod%02d", i%40)
		symRows[i] = map[string]any{
			"uid": fmt.Sprintf("u-%04d", i), "name": fmt.Sprintf("ServiceHandler%04d", i),
			"qualified_name": fmt.Sprintf("%s.ServiceHandler%04d", mod, i),
			"labels":         []any{"Function"}, "path": fmt.Sprintf("%s/file%02d.go", mod, i%5),
			"start_line": int64(1 + i), "language": "go", "extractor": "scip",
			"module_path": mod, "in_degree": int64(numSymbols - i), "out_degree": int64(3),
		}
	}
	impRows := make([]map[string]any, numImports)
	for i := 0; i < numImports; i++ {
		impRows[i] = map[string]any{
			"source_path":   fmt.Sprintf("pkg/mod%02d/file00.go", i%40),
			"target_module": fmt.Sprintf("pkg/mod%02d", (i+7)%40),
		}
	}
	graph := &stubGraphQuery{
		runSingleFn: func(context.Context, string, map[string]any) (map[string]any, error) {
			return map[string]any{"file_count": int64(200), "languages": []any{"go"}}, nil
		},
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "-[rel:IMPORTS]->") {
				return impRows, nil
			}
			return symRows, nil
		},
	}
	deps := Dependencies{
		Graph:     graph,
		Freshness: stubFreshnessStore{ts: time.Date(2026, 12, 27, 6, 0, 0, 0, time.UTC)},
		Profile:   querycontract.ProfileProduction,
		Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
	}
	req := sdkcg.RepoMapRequest{
		RepoID:      "repository:r1",
		MaxHubs:     60,
		MaxClusters: 40,
		MaxBytes:    6000,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := RepoMap(context.Background(), deps, req)
		if err != nil {
			b.Fatalf("RepoMap() error = %v", err)
		}
		if res.Data.ByteSize > 6000 {
			b.Fatalf("byte_size = %d, exceeds 6000", res.Data.ByteSize)
		}
	}
}
