// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

func TestDetectChangesRejectsLocalGitOnlyInputsInHostedMode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		req  sdkcg.DetectChangesRequest
	}{
		{
			name: "commit_range rejected in hosted mode",
			req: sdkcg.DetectChangesRequest{
				RepoID:      "repository:r1",
				CommitRange: "main..HEAD",
				ChangedFiles: []sdkcg.ChangedFile{
					{Path: "a.go", Status: sdkcg.FileStatusModified, Ranges: []sdkcg.LineRange{{Start: 1, End: 5}}},
				},
			},
		},
		{
			name: "include_untracked rejected in hosted mode",
			req: sdkcg.DetectChangesRequest{
				RepoID:           "repository:r1",
				IncludeUntracked: true,
				ChangedFiles: []sdkcg.ChangedFile{
					{Path: "a.go", Status: sdkcg.FileStatusUntracked, Ranges: []sdkcg.LineRange{{Start: 1, End: 5}}},
				},
			},
		},
		{
			name: "base_ref without changed_files rejected in hosted mode",
			req: sdkcg.DetectChangesRequest{
				RepoID:  "repository:r1",
				BaseRef: "origin/main",
			},
		},
		{
			name: "staged without changed_files rejected in hosted mode",
			req: sdkcg.DetectChangesRequest{
				RepoID: "repository:r1",
				Staged: true,
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			graph := &stubGraphQuery{}
			_, err := DetectChanges(context.Background(), Dependencies{
				Graph:   graph,
				Profile: querycontract.ProfileProduction,
				Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
			}, tc.req)
			if !errors.Is(err, sdkcg.ErrInvalidArgument) {
				t.Fatalf("DetectChanges() error = %v, want wrapped sdkcg.ErrInvalidArgument", err)
			}
			if graph.calls.Load() != 0 {
				t.Fatalf("graph.calls = %d, want 0 on rejected local-git-only request", graph.calls.Load())
			}
		})
	}
}

func TestDetectChangesEmptyDiffSkipsAffectedServicesQuery(t *testing.T) {
	t.Parallel()

	graph := &stubGraphQuery{
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "[:DEFINES]->(w:Workload)") {
				return []map[string]any{{"service_name": "spurious-svc"}}, nil
			}
			return nil, nil
		},
	}

	res, err := DetectChanges(context.Background(), Dependencies{
		Graph:   graph,
		Profile: querycontract.ProfileProduction,
		Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
	}, sdkcg.DetectChangesRequest{
		RepoID: "repository:r1",
	})
	if err != nil {
		t.Fatalf("DetectChanges() error = %v", err)
	}
	if graph.calls.Load() != 0 {
		t.Fatalf("graph.calls = %d, want 0 for empty changed_files diff", graph.calls.Load())
	}
	if len(res.Data.AffectedServices) != 0 {
		t.Fatalf("affected_services = %v, want empty for 0-file diff", res.Data.AffectedServices)
	}
}

func TestBuildUpstreamCallersCypherScopedCallSubqueryAndDeduplication(t *testing.T) {
	t.Parallel()

	cypher, params := BuildUpstreamCallersCypher(
		[]string{"sym-1", "sym-2"},
		3,
		15,
		querycontract.RepositoryAccessFilter{AllowedRepositoryIDs: []string{"repository:r1"}},
	)
	if !strings.Contains(cypher, "CALL (target) {") {
		t.Fatalf("cypher missing Neo4j 5.23+ scoped CALL (target) subquery:\n%s", cypher)
	}
	if !strings.Contains(cypher, "LIMIT $per_target_limit") {
		t.Fatalf("cypher missing per-target LIMIT $per_target_limit:\n%s", cypher)
	}
	if _, ok := params["per_target_limit"]; !ok {
		t.Fatalf("params missing per_target_limit: %v", params)
	}
	if !strings.Contains(cypher, "head(collect(") && !strings.Contains(cypher, "collect(head(rels))[0]") {
		t.Fatalf("cypher does not aggregate first_rel via head(collect(...)) / collect(...)[0]:\n%s", cypher)
	}
	if strings.Contains(cypher, "head(rels) AS first_rel") {
		t.Fatalf("cypher still uses head(rels) AS first_rel as a bare grouping key:\n%s", cypher)
	}
}

func TestDetectChangesPerTargetSubqueryNoStarvationAndScanCapTruncation(t *testing.T) {
	t.Parallel()

	t.Run("high fan-in target 1 does not starve target 2 and marks scan-cap partial truth", func(t *testing.T) {
		t.Parallel()
		var observedPerTargetLimit int
		graph := &stubGraphQuery{
			runFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "f.relative_path IN $changed_paths"):
					return []map[string]any{
						{"uid": "t1", "name": "Hot", "labels": []any{"Function"}, "path": "pkg/a.go", "language": "go", "start_line": int64(1), "end_line": int64(10), "repo_id": "repository:r1"},
						{"uid": "t2", "name": "Sibling", "labels": []any{"Function"}, "path": "pkg/a.go", "language": "go", "start_line": int64(12), "end_line": int64(20), "repo_id": "repository:r1"},
					}, nil
				case strings.Contains(cypher, "[rels:CALLS*1.."):
					limitVal, _ := params["per_target_limit"].(int)
					observedPerTargetLimit = limitVal
					rows := make([]map[string]any, 0, limitVal+1)
					for i := 0; i < limitVal; i++ {
						rows = append(rows, map[string]any{
							"target_uid": "t1", "caller_uid": fmt.Sprintf("hot-caller-%03d", i),
							"name": fmt.Sprintf("HotCaller%03d", i), "labels": []any{"Function"},
							"path": "pkg/b.go", "language": "go", "start_line": int64(i + 1), "end_line": int64(i + 2),
							"repo_id": "repository:r1", "depth": int64(1), "resolution_method": "scip", "call_line": int64(i + 1),
						})
					}
					rows = append(rows, map[string]any{
						"target_uid": "t2", "caller_uid": "sibling-caller-1",
						"name": "SiblingCaller", "labels": []any{"Function"},
						"path": "pkg/c.go", "language": "go", "start_line": int64(5), "end_line": int64(10),
						"repo_id": "repository:r1", "depth": int64(1), "resolution_method": "scip", "call_line": int64(7),
					})
					return rows, nil
				default:
					return nil, nil
				}
			},
		}

		res, err := DetectChanges(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.DetectChangesRequest{
			RepoID:              "repository:r1",
			MaxCallersPerSymbol: 2,
			ChangedFiles: []sdkcg.ChangedFile{
				{Path: "pkg/a.go", Status: sdkcg.FileStatusModified, Ranges: []sdkcg.LineRange{{Start: 1, End: 20}}},
			},
		})
		if err != nil {
			t.Fatalf("DetectChanges() error = %v", err)
		}
		if observedPerTargetLimit <= 0 {
			t.Fatalf("per_target_limit param not passed or <= 0: %d", observedPerTargetLimit)
		}
		if len(res.Data.ChangedSymbols) != 2 {
			t.Fatalf("changed_symbols = %d, want 2", len(res.Data.ChangedSymbols))
		}
		if len(res.Data.ChangedSymbols[1].Callers) != 1 || res.Data.ChangedSymbols[1].Callers[0].Symbol.UID != "sibling-caller-1" {
			t.Fatalf("target 2 callers = %+v, want sibling-caller-1 unstarved", res.Data.ChangedSymbols[1].Callers)
		}
		if res.Truth.Level != querycontract.TruthLevelPartial || !res.Truth.Truncated {
			t.Fatalf("truth = %+v, want level=partial truncated=true when per_target_limit cap hit", res.Truth)
		}
		if len(res.Truth.Omissions) == 0 {
			t.Fatal("truth.omissions empty, want graph_scan_cap omission")
		}
	})

	t.Run("changed file symbol scan cap sets partial truth and trims to cap", func(t *testing.T) {
		t.Parallel()
		graph := &stubGraphQuery{
			runFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "f.relative_path IN $changed_paths") {
					limitVal, _ := params["symbol_scan_limit"].(int)
					if limitVal != changedFileSymbolScanLimit+1 {
						t.Errorf("symbol_scan_limit = %d, want %d (limit+1 probe)", limitVal, changedFileSymbolScanLimit+1)
					}
					rows := make([]map[string]any, changedFileSymbolScanLimit+1)
					for i := range rows {
						rows[i] = map[string]any{
							"uid": fmt.Sprintf("sym-%04d", i), "name": fmt.Sprintf("Fn%04d", i),
							"labels": []any{"Function"}, "path": "pkg/a.go", "language": "go",
							"start_line": int64(i + 1), "end_line": int64(i + 1), "repo_id": "repository:r1",
						}
					}
					return rows, nil
				}
				return nil, nil
			},
		}

		res, err := DetectChanges(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.DetectChangesRequest{
			RepoID:       "repository:r1",
			ChangedFiles: []sdkcg.ChangedFile{{Path: "pkg/a.go", Status: sdkcg.FileStatusModified}},
		})
		if err != nil {
			t.Fatalf("DetectChanges() error = %v", err)
		}
		if res.Data.Total != changedFileSymbolScanLimit {
			t.Fatalf("total = %d, want trimmed %d", res.Data.Total, changedFileSymbolScanLimit)
		}
		if res.Truth.Level != querycontract.TruthLevelPartial || !res.Truth.Truncated {
			t.Fatalf("truth = %+v, want level=partial truncated=true", res.Truth)
		}
	})

	t.Run("affected services scan cap sets partial truth and trims to cap", func(t *testing.T) {
		t.Parallel()
		graph := &stubGraphQuery{
			runFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "[:DEFINES]->(w:Workload)") {
					limitVal, _ := params["service_limit"].(int)
					if limitVal != affectedServiceScanLimit+1 {
						t.Errorf("service_limit = %d, want %d (limit+1 probe)", limitVal, affectedServiceScanLimit+1)
					}
					rows := make([]map[string]any, affectedServiceScanLimit+1)
					for i := range rows {
						rows[i] = map[string]any{"service_name": fmt.Sprintf("svc-%04d", i)}
					}
					return rows, nil
				}
				return nil, nil
			},
		}

		res, err := DetectChanges(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.DetectChangesRequest{
			RepoID:       "repository:r1",
			ChangedFiles: []sdkcg.ChangedFile{{Path: "pkg/a.go", Status: sdkcg.FileStatusModified}},
		})
		if err != nil {
			t.Fatalf("DetectChanges() error = %v", err)
		}
		if len(res.Data.AffectedServices) != affectedServiceScanLimit {
			t.Fatalf("affected_services len = %d, want %d", len(res.Data.AffectedServices), affectedServiceScanLimit)
		}
		if res.Truth.Level != querycontract.TruthLevelPartial || !res.Truth.Truncated {
			t.Fatalf("truth = %+v, want level=partial truncated=true", res.Truth)
		}
	})
}

func TestDetectChangesAuthzDeniedTruthIsFallbackAndUnavailable(t *testing.T) {
	t.Parallel()

	res, err := DetectChanges(context.Background(), Dependencies{
		Graph:   &stubGraphQuery{},
		Profile: querycontract.ProfileProduction,
		Access:  querycontract.RepositoryAccessFilter{AllowedRepositoryIDs: []string{"repository:other"}},
	}, sdkcg.DetectChangesRequest{RepoID: "repository:r1"})
	if err != nil {
		t.Fatalf("DetectChanges() error = %v", err)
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
	if err := sdkcg.ValidateDetectChangesTruth(toWireTruth(res.Truth), sdkcg.StoreNeo4j); err != nil {
		t.Fatalf("ValidateDetectChangesTruth() failed: %v", err)
	}
}

type slowErrFreshnessStore struct {
	err error
}

func (s slowErrFreshnessStore) RepositoryFilesLastIndexedAt(context.Context, string) (time.Time, error) {
	time.Sleep(time.Millisecond)
	return time.Time{}, s.err
}

func TestFreshnessQueryLogsWarningOnErrorAndObservesPG(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	deps := Dependencies{
		Freshness: slowErrFreshnessStore{err: errors.New("pg pool timeout")},
		Logger:    slog.New(slog.NewJSONHandler(&logBuf, nil)),
	}
	ctx, stages := querycontract.WithRequestStages(context.Background())
	got := deps.resolveFreshness(ctx, "repository:r1")
	if got.State != querycontract.FreshnessUnavailable {
		t.Fatalf("resolveFreshness.State = %q, want %q", got.State, querycontract.FreshnessUnavailable)
	}
	if got.ObservedAt != "" {
		t.Fatalf("resolveFreshness.ObservedAt = %q, want empty on lookup failure", got.ObservedAt)
	}
	if !strings.Contains(got.Detail, "freshness lookup failed") {
		t.Fatalf("resolveFreshness.Detail = %q, want failure detail", got.Detail)
	}
	if !strings.Contains(logBuf.String(), "codegraph freshness query failed") {
		t.Fatalf("expected structured warning log on freshness error, got %q", logBuf.String())
	}
	if stages.PG() <= 0 {
		t.Fatalf("stages.PG() = %v, want > 0 (ObservePG must record freshness query)", stages.PG())
	}

	// Zero timestamp also surfaces unavailable instead of fabricating fresh/now.
	zeroDeps := Dependencies{Freshness: stubFreshnessStore{}}
	zeroFresh := zeroDeps.resolveFreshness(context.Background(), "repository:r1")
	if zeroFresh.State != querycontract.FreshnessUnavailable || zeroFresh.ObservedAt != "" {
		t.Fatalf("zero timestamp freshness = %+v, want unavailable with empty observed_at", zeroFresh)
	}
}
