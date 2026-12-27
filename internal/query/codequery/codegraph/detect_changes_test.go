// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/wirecontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

type stubGraphQuery struct {
	runFn       func(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error)
	runSingleFn func(ctx context.Context, cypher string, params map[string]any) (map[string]any, error)
	calls       atomic.Int64
}

func (s *stubGraphQuery) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	s.calls.Add(1)
	if s.runFn != nil {
		return s.runFn(ctx, cypher, params)
	}
	return nil, nil
}

func (s *stubGraphQuery) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	s.calls.Add(1)
	if s.runSingleFn != nil {
		return s.runSingleFn(ctx, cypher, params)
	}
	return nil, nil
}

type stubFreshnessStore struct {
	ts  time.Time
	err error
}

func (s stubFreshnessStore) RepositoryFilesLastIndexedAt(context.Context, string) (time.Time, error) {
	return s.ts, s.err
}

func toWireTruth(t *querycontract.TruthEnvelope) *wirecontract.TruthEnvelope {
	if t == nil {
		return nil
	}
	omissions := make([]wirecontract.TruthOmission, 0, len(t.Omissions))
	for _, o := range t.Omissions {
		omissions = append(omissions, wirecontract.TruthOmission{
			Section: o.Section,
			Detail:  o.Detail,
			Total:   o.Total,
		})
	}
	return &wirecontract.TruthEnvelope{
		Level:      wirecontract.TruthLevel(t.Level),
		Capability: t.Capability,
		Profile:    wirecontract.QueryProfile(t.Profile),
		Basis:      wirecontract.TruthBasis(t.Basis),
		Backend:    wirecontract.GraphBackend(t.Backend),
		Freshness: wirecontract.TruthFreshness{
			State:      wirecontract.FreshnessState(t.Freshness.State),
			ObservedAt: t.Freshness.ObservedAt,
			Detail:     t.Freshness.Detail,
			Cause:      wirecontract.FreshnessCause(t.Freshness.Cause),
		},
		Reason:    t.Reason,
		Truncated: t.Truncated,
		Omissions: omissions,
	}
}

func TestDetectChangesHappyPathCrossRepoAndRiskHigh(t *testing.T) {
	t.Parallel()

	observed := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	graph := &stubGraphQuery{
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "f.relative_path IN $changed_paths"):
				return []map[string]any{
					{
						"uid":            "sym-add",
						"name":           "Add",
						"qualified_name": "pkg/calc.Add",
						"labels":         []any{"Function"},
						"path":           "pkg/calc/calc.go",
						"language":       "go",
						"start_line":     int64(10),
						"end_line":       int64(20),
						"repo_id":        "repository:r1",
						"signature":      "func Add(a, b int) int",
						"module_path":    "pkg/calc",
						"extractor":      "scip",
						"exported":       true,
						"is_test":        false,
						"content_hash":   "abc123",
					},
					{
						"uid":        "sym-untouched",
						"name":       "Untouched",
						"labels":     []any{"Function"},
						"path":       "pkg/calc/calc.go",
						"language":   "go",
						"start_line": int64(50),
						"end_line":   int64(60),
						"repo_id":    "repository:r1",
					},
				}, nil
			case strings.Contains(cypher, "[rels:CALLS*1.."):
				return []map[string]any{
					{
						"target_uid":        "sym-add",
						"caller_uid":        "sym-run",
						"name":              "Run",
						"qualified_name":    "pkg/app.Run",
						"labels":            []any{"Function"},
						"path":              "pkg/app/run.go",
						"language":          "go",
						"start_line":        int64(5),
						"end_line":          int64(15),
						"repo_id":           "repository:r1",
						"module_path":       "pkg/app",
						"extractor":         "go_ast",
						"exported":          true,
						"is_test":           false,
						"depth":             int64(1),
						"resolution_method": "import_binding",
						"call_line":         int64(9),
					},
					{
						"target_uid":        "sym-add",
						"caller_uid":        "sym-cross",
						"name":              "BillingHandler",
						"labels":            []any{"Function"},
						"path":              "cmd/billing/handler.go",
						"language":          "go",
						"start_line":        int64(12),
						"end_line":          int64(30),
						"repo_id":           "repository:r2",
						"module_path":       "cmd/billing",
						"extractor":         "scip",
						"exported":          true,
						"is_test":           false,
						"depth":             int64(2),
						"resolution_method": "scip",
						"call_line":         int64(18),
					},
					{
						"target_uid":        "sym-add",
						"caller_uid":        "sym-test",
						"name":              "TestAdd",
						"labels":            []any{"Function"},
						"path":              "pkg/calc/calc_test.go",
						"language":          "go",
						"start_line":        int64(1),
						"end_line":          int64(12),
						"repo_id":           "repository:r1",
						"module_path":       "pkg/calc",
						"extractor":         "go_ast",
						"exported":          true,
						"is_test":           true,
						"depth":             int64(1),
						"resolution_method": "same_file",
						"call_line":         int64(6),
					},
				}, nil
			case strings.Contains(cypher, "[:DEFINES]->(w:Workload)"):
				return []map[string]any{
					{"service_name": "billing-api"},
					{"service_name": "calc-worker"},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	req := sdkcg.DetectChangesRequest{
		RepoID:  "repository:r1",
		BaseRef: "origin/main",
		ChangedFiles: []sdkcg.ChangedFile{
			{
				Path:   "pkg/calc/calc.go",
				Status: sdkcg.FileStatusModified,
				Ranges: []sdkcg.LineRange{{Start: 12, End: 14}},
			},
		},
	}
	res, err := DetectChanges(context.Background(), Dependencies{
		Graph:     graph,
		Freshness: stubFreshnessStore{ts: observed},
		Profile:   querycontract.ProfileProduction,
		Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
	}, req)
	if err != nil {
		t.Fatalf("DetectChanges() error = %v", err)
	}
	if err := sdkcg.ValidateDetectChangesData(res.Data); err != nil {
		t.Fatalf("ValidateDetectChangesData() failed: %v", err)
	}
	if err := sdkcg.ValidateDetectChangesTruth(toWireTruth(res.Truth), sdkcg.StoreNeo4j); err != nil {
		t.Fatalf("ValidateDetectChangesTruth() failed: %v", err)
	}

	if res.Data.Store != sdkcg.StoreNeo4j {
		t.Fatalf("store = %q, want neo4j", res.Data.Store)
	}
	if res.Data.Risk != sdkcg.RiskHigh {
		t.Fatalf("risk = %q, want high (reasons=%v)", res.Data.Risk, res.Data.RiskReasons)
	}
	if len(res.Data.ChangedSymbols) != 1 || res.Data.ChangedSymbols[0].Symbol.UID != "sym-add" {
		t.Fatalf("changed_symbols = %+v, want only sym-add", res.Data.ChangedSymbols)
	}
	if len(res.Data.ChangedSymbols[0].Callers) != 2 {
		t.Fatalf("production callers = %d, want 2", len(res.Data.ChangedSymbols[0].Callers))
	}
	if len(res.Data.AffectedTests) != 1 || res.Data.AffectedTests[0].UID != "sym-test" {
		t.Fatalf("affected_tests = %+v, want sym-test", res.Data.AffectedTests)
	}
	if len(res.Data.CrossRepoCallers) != 1 || res.Data.CrossRepoCallers[0].Symbol.RepoID != "repository:r2" {
		t.Fatalf("cross_repo_callers = %+v, want repository:r2 caller", res.Data.CrossRepoCallers)
	}
	if len(res.Data.AffectedServices) != 2 || res.Data.AffectedServices[0] != "billing-api" {
		t.Fatalf("affected_services = %v, want [billing-api calc-worker]", res.Data.AffectedServices)
	}
	if res.Truth.Backend != querycontract.GraphBackendNeo4j {
		t.Fatalf("truth.backend = %q, want neo4j", res.Truth.Backend)
	}
	if res.Truth.Freshness.ObservedAt != "2026-12-27T04:00:00Z" {
		t.Fatalf("truth.freshness.observed_at = %q, want 2026-12-27T04:00:00Z", res.Truth.Freshness.ObservedAt)
	}
}

func TestDetectChangesFailClosedAuthorizationAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("nil graph returns ErrGraphUnavailable", func(t *testing.T) {
		t.Parallel()
		_, err := DetectChanges(context.Background(), Dependencies{
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.DetectChangesRequest{RepoID: "repository:r1"})
		if !errors.Is(err, ErrGraphUnavailable) {
			t.Fatalf("err = %v, want ErrGraphUnavailable", err)
		}
	})

	t.Run("empty grant returns empty valid response without touching graph", func(t *testing.T) {
		t.Parallel()
		graph := &stubGraphQuery{}
		res, err := DetectChanges(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{}, // empty scoped grant
		}, sdkcg.DetectChangesRequest{
			RepoID: "repository:r1",
			ChangedFiles: []sdkcg.ChangedFile{
				{Path: "a.go", Status: sdkcg.FileStatusModified, Ranges: []sdkcg.LineRange{{Start: 1, End: 5}}},
			},
		})
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if graph.calls.Load() != 0 {
			t.Fatalf("graph.calls = %d, want 0 for empty grant", graph.calls.Load())
		}
		if !res.AuthzDenied {
			t.Fatalf("AuthzDenied = false, want true")
		}
		if err := sdkcg.ValidateDetectChangesData(res.Data); err != nil {
			t.Fatalf("ValidateDetectChangesData() failed: %v", err)
		}
	})

	t.Run("ungranted repository returns empty without touching graph", func(t *testing.T) {
		t.Parallel()
		graph := &stubGraphQuery{}
		res, err := DetectChanges(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllowedRepositoryIDs: []string{"repository:other"}},
		}, sdkcg.DetectChangesRequest{RepoID: "repository:r1"})
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if graph.calls.Load() != 0 || !res.AuthzDenied {
			t.Fatalf("calls=%d authzDenied=%v, want 0 / true", graph.calls.Load(), res.AuthzDenied)
		}
	})

	t.Run("invalid request fails validation", func(t *testing.T) {
		t.Parallel()
		_, err := DetectChanges(context.Background(), Dependencies{
			Graph:   &stubGraphQuery{},
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.DetectChangesRequest{RepoID: "repository:r1", MaxDepth: 9})
		if !errors.Is(err, sdkcg.ErrInvalidArgument) {
			t.Fatalf("err = %v, want ErrInvalidArgument", err)
		}
	})

	t.Run("missing repo_id fails validation", func(t *testing.T) {
		t.Parallel()
		_, err := DetectChanges(context.Background(), Dependencies{
			Graph:   &stubGraphQuery{},
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.DetectChangesRequest{})
		if !errors.Is(err, sdkcg.ErrInvalidArgument) {
			t.Fatalf("err = %v, want ErrInvalidArgument", err)
		}
	})
}
