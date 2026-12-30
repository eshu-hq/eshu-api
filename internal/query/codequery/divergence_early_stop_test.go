// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codedivergence"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/codeprovenance"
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

func syntheticWrapperGraphFn(graphQueries *atomic.Int64, qualifiedFingerprints *[]string) func(context.Context, string, map[string]any) ([]map[string]any, error) {
	return func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
		if graphQueries != nil {
			graphQueries.Add(1)
		}
		switch {
		case strings.Contains(cypher, "UNWIND $source_ids AS sid"):
			ids := stringListParam(params, "source_ids")
			rows := make([]map[string]any, 0, len(ids))
			seen := false
			for _, id := range ids {
				prefix := strings.SplitN(id, "-w-", 2)[0]
				if !seen && qualifiedFingerprints != nil {
					*qualifiedFingerprints = append(*qualifiedFingerprints, prefix)
					seen = true
				}
				rows = append(rows, map[string]any{"source_id": id, "id": "target-" + prefix})
			}
			return rows, nil
		case strings.Contains(cypher, "UNWIND $target_ids AS tid"):
			ids := stringListParam(params, "target_ids")
			rows := make([]map[string]any, 0, len(ids)*2)
			for _, tid := range ids {
				prefix := strings.TrimPrefix(tid, "target-")
				rows = append(rows,
					map[string]any{
						"target_id": tid, "target_name": "targetFn",
						"id": prefix + "-w-a", "name": "recordAPICall", "file_path": "pkg/wrap/w.go",
						"edge_method": string(codeprovenance.MethodDeclared), "edge_confidence": 0.9, "complexity": 2,
					},
					map[string]any{
						"target_id": tid, "target_name": "targetFn",
						"id": prefix + "-bypass", "name": "callSite", "file_path": "other/client.go",
						"edge_method": string(codeprovenance.MethodDeclared), "edge_confidence": 0.85, "complexity": 30,
					},
				)
			}
			return rows, nil
		case strings.Contains(cypher, "UNWIND $entity_ids AS eid"):
			ids := stringListParam(params, "entity_ids")
			rows := make([]map[string]any, 0, len(ids))
			for _, id := range ids {
				fanIn := 1
				if strings.Contains(id, "-w-a") {
					fanIn = 5
				}
				rows = append(rows, map[string]any{"id": id, "fan_in": fanIn})
			}
			return rows, nil
		default:
			return nil, nil
		}
	}
}

// TestCodeHandlerDivergenceFindingsDefaultPageBoundsHydration proves that
// default kind="" limit=10 on a 1,000-group repo with <200 wrapper families
// stops early once the requested page is satisfied and bounded, rather than
// hydrating all 1,000 groups and qualifying every trailing wrapper family.
func TestCodeHandlerDivergenceFindingsDefaultPageBoundsHydration(t *testing.T) {
	t.Parallel()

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
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/divergence/findings",
		bytes.NewBufferString(`{"repo_id":"repo-x","kind":"","limit":10,"offset":0}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	var env struct {
		Data struct {
			Findings   []map[string]any    `json:"findings"`
			Truncated  bool                `json:"truncated"`
			NextOffset *int                `json:"next_offset"`
			Pagination pagination.Metadata `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(env.Data.Findings) != 10 {
		t.Fatalf("findings = %d, want 10", len(env.Data.Findings))
	}
	if !env.Data.Truncated {
		t.Fatal("expected truncated=true when early stop halts before all 1,000 groups")
	}
	if env.Data.Pagination.TotalCountAccuracy != pagination.AccuracyLowerBound {
		t.Fatalf("total_count_accuracy = %q, want lower_bound", env.Data.Pagination.TotalCountAccuracy)
	}
	if env.Data.NextOffset == nil || *env.Data.NextOffset != 10 {
		t.Fatalf("next_offset = %v, want 10", env.Data.NextOffset)
	}
	if got := hydrated.Load(); got > 64 {
		t.Fatalf("hydrated groups = %d (batches=%d, graph_queries=%d), want <= 64", got, batches.Load(), graphQueries.Load())
	}
	if got := graphQueries.Load(); got != 0 {
		t.Fatalf("graph queries = %d, want 0 for trailing low-score wrapper families", got)
	}
}

// scoredWrapperNominationStore yields wrapper families whose lexicographically
// later fingerprints have strictly higher GroupStat scores than earlier ones.
type scoredWrapperNominationStore struct {
	content.FakePortContentStore
	stats []codedivergence.GroupStat
}

func (s scoredWrapperNominationStore) DivergenceGroupStats(
	_ context.Context, _ string, kind codedivergence.Kind, _ int,
) ([]codedivergence.GroupStat, error) {
	if kind != codedivergence.KindExact {
		return nil, nil
	}
	return append([]codedivergence.GroupStat(nil), s.stats...), nil
}

func (scoredWrapperNominationStore) DivergenceMembers(
	_ context.Context, _ string, _ codedivergence.Kind, fingerprints []string,
) (map[string][]codedivergence.Member, error) {
	out := make(map[string][]codedivergence.Member, len(fingerprints))
	for _, fp := range fingerprints {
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
	}
	return out, nil
}

func (scoredWrapperNominationStore) DivergenceMembersByEntityID(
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

func (scoredWrapperNominationStore) DriftedFindingStats(context.Context, string) ([]codedivergence.GroupStat, error) {
	return nil, nil
}

func (scoredWrapperNominationStore) DriftedFindingRows(context.Context, string, []string) (map[string]codedivergence.DriftedRow, error) {
	return map[string]codedivergence.DriftedRow{}, nil
}

// TestHydrateDivergenceBatchOrdersWrapperNominationsByStatScore proves that
// when wrapperBudget caps a batch, higher-scoring wrapper families are
// qualified ahead of lexicographically earlier lower-scoring fingerprints.
func TestHydrateDivergenceBatchOrdersWrapperNominationsByStatScore(t *testing.T) {
	t.Parallel()

	window := []codedivergence.GroupStat{
		{Kind: codedivergence.KindExact, Fingerprint: "fp-aaa-low", Members: 5, Tokens: 10},   // score 50
		{Kind: codedivergence.KindExact, Fingerprint: "fp-bbb-mid", Members: 5, Tokens: 20},   // score 100
		{Kind: codedivergence.KindExact, Fingerprint: "fp-zzz-high", Members: 5, Tokens: 100}, // score 500
		{Kind: codedivergence.KindExact, Fingerprint: "fp-yyy-top", Members: 5, Tokens: 100},  // score 500 (tie-break before fp-zzz-high)
	}
	var qualified []string
	store := scoredWrapperNominationStore{stats: window}
	handler := &CodeHandler{
		Content:      store,
		Neo4j:        fakeGraphReader{run: syntheticWrapperGraphFn(nil, &qualified)},
		GraphBackend: querycontract.GraphBackendNeo4j,
		Profile:      ProfileLocalAuthoritative,
	}
	budget := &wrapperQualificationBudget{remaining: 2}
	_, err := handler.hydrateDivergenceBatch(
		context.Background(),
		store,
		DivergenceFindingsRequest{RepoID: "repo-x"},
		window,
		true,
		budget,
		func(map[string]int) {},
	)
	if err != nil {
		t.Fatalf("hydrateDivergenceBatch: %v", err)
	}
	if !budget.capped || budget.remaining != 0 {
		t.Fatalf("budget = %+v, want capped=true remaining=0", budget)
	}
	want := []string{"fp-yyy-top", "fp-zzz-high"}
	if len(qualified) != len(want) || qualified[0] != want[0] || qualified[1] != want[1] {
		t.Fatalf("qualified order = %v, want %v (score desc, fingerprint asc)", qualified, want)
	}
}

// BenchmarkCodeHandlerDivergenceFindingsDefaultPage measures default kind=""
// limit=10 over a 1,000-group synthetic repository with 50 wrapper families.
func BenchmarkCodeHandlerDivergenceFindingsDefaultPage(b *testing.B) {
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
}
