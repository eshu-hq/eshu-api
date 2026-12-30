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

// scoredWrapperNominationStore serves configurable exact and wrapper-family
// stats with optional per-prefix entity token overrides so tests can craft
// thin wrapper families whose assembled wrapper_bypass score exceeds earlier
// exact groups or earlier wrapper families.
type scoredWrapperNominationStore struct {
	content.FakePortContentStore
	stats        []codedivergence.GroupStat
	entityTokens map[string]int
}

func (s scoredWrapperNominationStore) DivergenceGroupStats(
	_ context.Context, _ string, kind codedivergence.Kind, _ int,
) ([]codedivergence.GroupStat, error) {
	if kind != codedivergence.KindExact {
		return nil, nil
	}
	return append([]codedivergence.GroupStat(nil), s.stats...), nil
}

func (s scoredWrapperNominationStore) DivergenceMembers(
	_ context.Context, _ string, _ codedivergence.Kind, fingerprints []string,
) (map[string][]codedivergence.Member, error) {
	statByFP := make(map[string]codedivergence.GroupStat, len(s.stats))
	for _, st := range s.stats {
		statByFP[st.Fingerprint] = st
	}
	out := make(map[string][]codedivergence.Member, len(fingerprints))
	for _, fp := range fingerprints {
		if strings.HasPrefix(fp, "fp-exact-") {
			tokens := statByFP[fp].Tokens
			out[fp] = []codedivergence.Member{
				{EntityID: fp + "-a", EntityName: "dup_" + fp, EntityType: "Function", RelativePath: "pkg/a_" + fp + ".go", Language: "go", StartLine: 1, EndLine: 40, TokenCount: tokens},
				{EntityID: fp + "-b", EntityName: "dup_" + fp, EntityType: "Function", RelativePath: "pkg/b_" + fp + ".go", Language: "go", StartLine: 1, EndLine: 40, TokenCount: tokens},
			}
			continue
		}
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

func (s scoredWrapperNominationStore) DivergenceMembersByEntityID(
	_ context.Context, _ string, entityIDs []string,
) (map[string]codedivergence.Member, error) {
	out := make(map[string]codedivergence.Member, len(entityIDs))
	for _, id := range entityIDs {
		tokens := 80
		for prefix, override := range s.entityTokens {
			if strings.HasPrefix(id, prefix) {
				tokens = override
				break
			}
		}
		out[id] = codedivergence.Member{
			EntityID:     id,
			EntityName:   "fn_" + id,
			EntityType:   "Function",
			RelativePath: "pkg/" + id + ".go",
			Language:     "go",
			StartLine:    1,
			EndLine:      20,
			TokenCount:   tokens,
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

// TestCodeHandlerDivergenceFindingsMultiPageNoDuplicatesOrSkips proves that
// walking consecutive pages with fixed wrapper stat-prefix and family caps
// never inserts newly qualified high-score wrappers ahead of the current
// offset (which would skip the wrapper and duplicate prior-page findings).
func TestCodeHandlerDivergenceFindingsMultiPageNoDuplicatesOrSkips(t *testing.T) {
	t.Parallel()

	postPage := func(t *testing.T, handler *CodeHandler, kind string, limit, offset int) ([]string, bool, *int, pagination.Metadata) {
		t.Helper()
		mux := http.NewServeMux()
		handler.Mount(mux)
		body := fmt.Sprintf(`{"repo_id":"repo-x","kind":%q,"limit":%d,"offset":%d}`, kind, limit, offset)
		req := httptest.NewRequest(http.MethodPost, "/api/v0/code/divergence/findings", bytes.NewBufferString(body))
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data struct {
				Findings []struct {
					FindingID string `json:"finding_id"`
				} `json:"findings"`
				Truncated  bool                `json:"truncated"`
				NextOffset *int                `json:"next_offset"`
				Pagination pagination.Metadata `json:"pagination"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		ids := make([]string, 0, len(env.Data.Findings))
		for _, f := range env.Data.Findings {
			ids = append(ids, f.FindingID)
		}
		return ids, env.Data.Truncated, env.Data.NextOffset, env.Data.Pagination
	}

	t.Run("exact_prefix_followed_by_high_score_wrapper_at_index_64", func(t *testing.T) {
		t.Parallel()
		stats := make([]codedivergence.GroupStat, 0, 65)
		for i := range 64 {
			stats = append(stats, codedivergence.GroupStat{
				Kind:        codedivergence.KindExact,
				Fingerprint: fmt.Sprintf("fp-exact-%04d", i),
				Members:     2,
				Tokens:      250 - i, // scores 500 down to 374
			})
		}
		// Index 64: thin wrapper family (StatScore=60) whose assembled wrapper_bypass
		// score is 1000 (2 members * 500 tokens), outranking every exact finding.
		stats = append(stats, codedivergence.GroupStat{
			Kind:        codedivergence.KindExact,
			Fingerprint: "fp-wrap-0064",
			Members:     5,
			Tokens:      12,
		})
		handler := &CodeHandler{
			Content:      scoredWrapperNominationStore{stats: stats, entityTokens: map[string]int{"fp-wrap-0064": 500}},
			Neo4j:        fakeGraphReader{run: syntheticWrapperGraphFn(nil, nil)},
			GraphBackend: querycontract.GraphBackendNeo4j,
			Profile:      ProfileLocalAuthoritative,
		}
		page1, trunc1, next1, meta1 := postPage(t, handler, "", 10, 0)
		if len(page1) != 10 || !trunc1 || next1 == nil || *next1 != 10 {
			t.Fatalf("page1 len=%d trunc=%v next=%v, want 10/true/10", len(page1), trunc1, next1)
		}
		if meta1.TotalCountAccuracy != pagination.AccuracyLowerBound {
			t.Fatalf("page1 accuracy = %q, want lower_bound", meta1.TotalCountAccuracy)
		}
		page2, trunc2, next2, meta2 := postPage(t, handler, "", 10, *next1)
		if len(page2) != 10 || !trunc2 || next2 == nil || *next2 != 20 {
			t.Fatalf("page2 len=%d trunc=%v next=%v, want 10/true/20", len(page2), trunc2, next2)
		}
		if meta2.TotalCountAccuracy != pagination.AccuracyLowerBound {
			t.Fatalf("page2 accuracy = %q, want lower_bound", meta2.TotalCountAccuracy)
		}
		seen := make(map[string]int, 20)
		for idx, id := range append(append([]string(nil), page1...), page2...) {
			if prev, dup := seen[id]; dup {
				t.Fatalf("duplicate finding %q at combined positions %d and %d", id, prev, idx)
			}
			seen[id] = idx
			wantID := codedivergence.StatID("repo-x", codedivergence.KindExact, fmt.Sprintf("fp-exact-%04d", idx))
			if id != wantID {
				t.Fatalf("combined[%d] = %q, want %q (skipped or shifted finding)", idx, id, wantID)
			}
		}
	})

	t.Run("wrapper_only_with_high_score_families_past_cap_32", func(t *testing.T) {
		t.Parallel()
		stats := make([]codedivergence.GroupStat, 0, 42)
		entityTokens := make(map[string]int, 10)
		for i := range 42 {
			fp := fmt.Sprintf("fp-wrap-%04d", i)
			tokens := 20
			if i >= 32 {
				tokens = 12 // lower StatScore so families 32..41 sort after 0..31
				entityTokens[fp] = 500
			}
			stats = append(stats, codedivergence.GroupStat{
				Kind:        codedivergence.KindExact,
				Fingerprint: fp,
				Members:     5,
				Tokens:      tokens,
			})
		}
		handler := &CodeHandler{
			Content:      scoredWrapperNominationStore{stats: stats, entityTokens: entityTokens},
			Neo4j:        fakeGraphReader{run: syntheticWrapperGraphFn(nil, nil)},
			GraphBackend: querycontract.GraphBackendNeo4j,
			Profile:      ProfileLocalAuthoritative,
		}
		seen := map[string]int{}
		offset := 0
		for pageNum := range 6 {
			ids, trunc, next, meta := postPage(t, handler, "wrapper_bypass", 10, offset)
			if len(ids) == 0 {
				t.Fatalf("page %d at offset=%d returned empty page after non-nil next_offset", pageNum, offset)
			}
			if !trunc || meta.TotalCountAccuracy != pagination.AccuracyLowerBound {
				t.Fatalf("page %d trunc=%v accuracy=%q, want true/lower_bound", pageNum, trunc, meta.TotalCountAccuracy)
			}
			for _, id := range ids {
				if prev, dup := seen[id]; dup {
					t.Fatalf("duplicate wrapper finding %q on page %d (first seen on page %d)", id, pageNum, prev)
				}
				seen[id] = pageNum
			}
			if next == nil {
				if meta.HasMore {
					t.Fatalf("page %d next=nil yet pagination.has_more=true", pageNum)
				}
				break
			}
			offset = *next
		}
		if len(seen) != 32 {
			t.Fatalf("unique wrapper findings across pages = %d, want 32", len(seen))
		}
	})

	t.Run("blank_kind_over_64_exact_groups_emits_tail_outlier_and_no_empty_trailing_page", func(t *testing.T) {
		t.Parallel()
		stats := make([]codedivergence.GroupStat, 0, 65)
		for i := range 65 {
			stats = append(stats, codedivergence.GroupStat{
				Kind:        codedivergence.KindExact,
				Fingerprint: fmt.Sprintf("fp-exact-%04d", i),
				Members:     2,
				Tokens:      250 - i,
			})
		}
		handler := &CodeHandler{
			Content: exactWithOutlierTailStore{
				scoredWrapperNominationStore: scoredWrapperNominationStore{stats: stats},
				outlierMembers:               positiveOutlierMembers(),
			},
			Neo4j:        fakeGraphReader{run: positiveOutlierGraph().run},
			GraphBackend: querycontract.GraphBackendNeo4j,
			Profile:      ProfileLocalAuthoritative,
		}
		var sawOutlier bool
		offset := 0
		for pageNum := range 10 {
			code, env := postOutlierFindings(t, handler, fmt.Sprintf(`{"repo_id":"repo-x","kind":"","limit":10,"offset":%d}`, offset))
			if code != http.StatusOK {
				t.Fatalf("page %d status = %d, want 200", pageNum, code)
			}
			if len(env.Data.Findings) == 0 {
				t.Fatalf("page %d at offset=%d returned empty page after non-nil next_offset", pageNum, offset)
			}
			for _, f := range env.Data.Findings {
				if f.Kind == string(codedivergence.KindConventionOutlier) {
					sawOutlier = true
				}
			}
			if env.Data.NextOffset == nil {
				if !env.Data.Truncated {
					t.Fatalf("final page %d truncated=false, want true (wrapper prefix capped at 64)", pageNum)
				}
				break
			}
			offset = *env.Data.NextOffset
		}
		if !sawOutlier {
			t.Fatal("expected convention_outlier to emit on tail page even when len(ranked) > 64")
		}
	})
}

type exactWithOutlierTailStore struct {
	scoredWrapperNominationStore
	outlierMembers map[string]codedivergence.Member
}

func (s exactWithOutlierTailStore) DivergenceMembersByEntityID(
	_ context.Context, _ string, entityIDs []string,
) (map[string]codedivergence.Member, error) {
	out := make(map[string]codedivergence.Member, len(entityIDs))
	for _, id := range entityIDs {
		if m, ok := s.outlierMembers[id]; ok {
			out[id] = m
		}
	}
	return out, nil
}
