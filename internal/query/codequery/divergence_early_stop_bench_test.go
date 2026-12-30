// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codedivergence"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

// largeMixedRepoDivergenceStore models a 1,000-group repository with high-score
// exact groups plus a modest number of wrapper families (< 200) so tests and
// benchmarks measure default kind="" limit=10 hydration and graph fan-out.
type largeMixedRepoDivergenceStore struct {
	content.FakePortContentStore
	totalGroups    int
	wrapperGroups  int
	hydratedGroups *atomic.Int64
	memberBatches  *atomic.Int64
}

func (s largeMixedRepoDivergenceStore) DivergenceGroupStats(
	_ context.Context, _ string, kind codedivergence.Kind, _ int,
) ([]codedivergence.GroupStat, error) {
	if kind != codedivergence.KindExact {
		return nil, nil
	}
	stats := make([]codedivergence.GroupStat, 0, s.totalGroups)
	exactCount := s.totalGroups - s.wrapperGroups
	for i := range exactCount {
		stats = append(stats, codedivergence.GroupStat{
			Kind:        codedivergence.KindExact,
			Fingerprint: fmt.Sprintf("fp-exact-%04d", i),
			Members:     2,
			Tokens:      500 - (i % 400),
		})
	}
	for i := range s.wrapperGroups {
		stats = append(stats, codedivergence.GroupStat{
			Kind:        codedivergence.KindExact,
			Fingerprint: fmt.Sprintf("fp-wrap-%04d", i),
			Members:     5,
			Tokens:      12,
		})
	}
	return stats, nil
}

func (s largeMixedRepoDivergenceStore) DivergenceMembers(
	_ context.Context, _ string, _ codedivergence.Kind, fingerprints []string,
) (map[string][]codedivergence.Member, error) {
	if s.hydratedGroups != nil {
		s.hydratedGroups.Add(int64(len(fingerprints)))
	}
	if s.memberBatches != nil {
		s.memberBatches.Add(1)
	}
	out := make(map[string][]codedivergence.Member, len(fingerprints))
	for _, fp := range fingerprints {
		if strings.HasPrefix(fp, "fp-wrap-") {
			members := make([]codedivergence.Member, 0, 5)
			for _, pkg := range []string{"a", "b", "c", "d", "e"} {
				members = append(members, codedivergence.Member{
					EntityID:     fp + "-w-" + pkg,
					EntityName:   "recordAPICall",
					EntityType:   "Function",
					RelativePath: "svc-" + pkg + "/telemetry.go",
					Language:     "go",
					StartLine:    10,
					EndLine:      16,
					TokenCount:   12,
				})
			}
			out[fp] = members
			continue
		}
		var idx int
		_, _ = fmt.Sscanf(fp, "fp-exact-%04d", &idx)
		tokens := 500 - (idx % 400)
		out[fp] = []codedivergence.Member{
			{EntityID: fp + "-a", EntityName: fmt.Sprintf("dupFn%04d", idx), EntityType: "Function", RelativePath: fmt.Sprintf("pkg/a_%04d.go", idx), Language: "go", StartLine: 1, EndLine: 40, TokenCount: tokens},
			{EntityID: fp + "-b", EntityName: fmt.Sprintf("dupFn%04d", idx), EntityType: "Function", RelativePath: fmt.Sprintf("pkg/b_%04d.go", idx), Language: "go", StartLine: 1, EndLine: 40, TokenCount: tokens},
		}
	}
	return out, nil
}

func (largeMixedRepoDivergenceStore) DivergenceMembersByEntityID(
	_ context.Context, _ string, entityIDs []string,
) (map[string]codedivergence.Member, error) {
	out := make(map[string]codedivergence.Member, len(entityIDs))
	for _, id := range entityIDs {
		out[id] = codedivergence.Member{
			EntityID:     id,
			EntityName:   "fn_" + id,
			EntityType:   "Function",
			RelativePath: "pkg/" + id + ".go",
			Language:     "go",
			StartLine:    1,
			EndLine:      20,
			TokenCount:   80,
		}
	}
	return out, nil
}

func (largeMixedRepoDivergenceStore) DriftedFindingStats(context.Context, string) ([]codedivergence.GroupStat, error) {
	return nil, nil
}

func (largeMixedRepoDivergenceStore) DriftedFindingRows(context.Context, string, []string) (map[string]codedivergence.DriftedRow, error) {
	return map[string]codedivergence.DriftedRow{}, nil
}

// BenchmarkCodeHandlerDivergenceFindingsDefaultPage measures synthetic
// in-memory kind="" limit=10 hydration and graph fan-out.
func BenchmarkCodeHandlerDivergenceFindingsDefaultPage(b *testing.B) {
	b.Run("mixed_1000_groups_trailing_wrappers", func(b *testing.B) {
		var hydrated, batches, graphQueries atomic.Int64
		handler := &CodeHandler{
			Content: largeMixedRepoDivergenceStore{
				totalGroups:    1000,
				wrapperGroups:  50,
				hydratedGroups: &hydrated,
				memberBatches:  &batches,
			},
			Neo4j:        fakeGraphReader{run: syntheticWrapperGraphFn(&graphQueries, nil)},
			GraphBackend: querycontract.GraphBackendNeo4j,
			Profile:      ProfileLocalAuthoritative,
		}
		req := DivergenceFindingsRequest{RepoID: "repo-x", Kind: "", Limit: 10, Offset: 0}
		ctx := context.Background()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := handler.divergenceFindingsData(ctx, req); err != nil {
				b.Fatalf("divergenceFindingsData: %v", err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(hydrated.Load())/float64(b.N), "hydrated_groups/op")
		b.ReportMetric(float64(batches.Load())/float64(b.N), "member_batches/op")
		b.ReportMetric(float64(graphQueries.Load())/float64(b.N), "graph_queries/op")
	})

	b.Run("high_score_wrapper_families_capped_32", func(b *testing.B) {
		stats := make([]codedivergence.GroupStat, 0, 50)
		entityTokens := make(map[string]int, 50)
		for i := range 50 {
			fp := fmt.Sprintf("fp-wrap-%04d", i)
			stats = append(stats, codedivergence.GroupStat{
				Kind:        codedivergence.KindExact,
				Fingerprint: fp,
				Members:     5,
				Tokens:      20 - (i / 10),
			})
			entityTokens[fp] = 500
		}
		var graphQueries atomic.Int64
		handler := &CodeHandler{
			Content:      scoredWrapperNominationStore{stats: stats, entityTokens: entityTokens},
			Neo4j:        fakeGraphReader{run: syntheticWrapperGraphFn(&graphQueries, nil)},
			GraphBackend: querycontract.GraphBackendNeo4j,
			Profile:      ProfileLocalAuthoritative,
		}
		req := DivergenceFindingsRequest{RepoID: "repo-x", Kind: "", Limit: 10, Offset: 0}
		ctx := context.Background()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := handler.divergenceFindingsData(ctx, req); err != nil {
				b.Fatalf("divergenceFindingsData: %v", err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(graphQueries.Load())/float64(b.N), "graph_queries/op")
	})
}
