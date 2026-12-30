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

// outlierAndExactStore serves one low-scoring exact finding alongside
// entity-id member rows for the convention_outlier track.
type outlierAndExactStore struct {
	content.FakePortContentStore
	membersByID map[string]codedivergence.Member
}

func (outlierAndExactStore) DivergenceGroupStats(
	_ context.Context, _ string, kind codedivergence.Kind, _ int,
) ([]codedivergence.GroupStat, error) {
	if kind != codedivergence.KindExact {
		return nil, nil
	}
	return []codedivergence.GroupStat{
		{Kind: codedivergence.KindExact, Fingerprint: "fp-exact-low", Members: 2, Tokens: 60},
	}, nil
}

func (outlierAndExactStore) DivergenceMembers(
	_ context.Context, _ string, _ codedivergence.Kind, fingerprints []string,
) (map[string][]codedivergence.Member, error) {
	out := map[string][]codedivergence.Member{}
	for _, fp := range fingerprints {
		if fp == "fp-exact-low" {
			out[fp] = []codedivergence.Member{
				{EntityID: "ex-1", EntityName: "smallExact", EntityType: "Function", RelativePath: "pkg/a.go", Language: "go", StartLine: 1, EndLine: 20, TokenCount: 60},
				{EntityID: "ex-2", EntityName: "smallExact", EntityType: "Function", RelativePath: "pkg/b.go", Language: "go", StartLine: 1, EndLine: 20, TokenCount: 60},
			}
		}
	}
	return out, nil
}

func (s outlierAndExactStore) DivergenceMembersByEntityID(
	_ context.Context, _ string, entityIDs []string,
) (map[string]codedivergence.Member, error) {
	out := map[string]codedivergence.Member{}
	for _, id := range entityIDs {
		if member, ok := s.membersByID[id]; ok {
			out[id] = member
		}
	}
	return out, nil
}

func (outlierAndExactStore) DriftedFindingStats(context.Context, string) ([]codedivergence.GroupStat, error) {
	return nil, nil
}

func (outlierAndExactStore) DriftedFindingRows(context.Context, string, []string) (map[string]codedivergence.DriftedRow, error) {
	return map[string]codedivergence.DriftedRow{}, nil
}

// TestCodeHandlerDivergenceFindingsSortsOutliersWithStatFindings proves
// convention_outlier findings are sorted together with stat-derived findings
// before page slicing, so a higher-scoring outlier precedes a lower-scoring
// exact finding both on the same page and across paged slices.
func TestCodeHandlerDivergenceFindingsSortsOutliersWithStatFindings(t *testing.T) {
	t.Parallel()

	graph := positiveOutlierGraph()
	handler := &CodeHandler{
		Content:      outlierAndExactStore{membersByID: positiveOutlierMembers()},
		Neo4j:        fakeGraphReader{run: graph.run},
		GraphBackend: querycontract.GraphBackendNeo4j,
		Profile:      ProfileLocalAuthoritative,
	}

	// Same page (limit=10): outlier must precede exact in score-descending order.
	code, env := postOutlierFindings(t, handler, `{"repo_id":"repo-x","kind":"","limit":10,"offset":0}`)
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if len(env.Data.Findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(env.Data.Findings))
	}
	if env.Data.Findings[0].Kind != string(codedivergence.KindConventionOutlier) {
		t.Fatalf("first finding kind = %q (score=%d), want convention_outlier before exact", env.Data.Findings[0].Kind, env.Data.Findings[0].Score)
	}
	if env.Data.Findings[1].Kind != string(codedivergence.KindExact) {
		t.Fatalf("second finding kind = %q (score=%d), want exact", env.Data.Findings[1].Kind, env.Data.Findings[1].Score)
	}
	if env.Data.Findings[0].Score <= env.Data.Findings[1].Score {
		t.Fatalf("expected outlier score (%d) > exact score (%d)", env.Data.Findings[0].Score, env.Data.Findings[1].Score)
	}

	// Paged placement (limit=1): page 0 gets the higher-scoring outlier, page 1 gets exact.
	code0, page0 := postOutlierFindings(t, handler, `{"repo_id":"repo-x","kind":"","limit":1,"offset":0}`)
	if code0 != http.StatusOK || len(page0.Data.Findings) != 1 {
		t.Fatalf("page0 status=%d len=%d", code0, len(page0.Data.Findings))
	}
	if page0.Data.Findings[0].Kind != string(codedivergence.KindConventionOutlier) {
		t.Fatalf("page0 kind = %q, want convention_outlier", page0.Data.Findings[0].Kind)
	}
	if !page0.Data.Truncated || page0.Data.NextOffset == nil || *page0.Data.NextOffset != 1 {
		t.Fatalf("page0 truncated=%v next_offset=%v, want true and 1", page0.Data.Truncated, page0.Data.NextOffset)
	}

	code1, page1 := postOutlierFindings(t, handler, `{"repo_id":"repo-x","kind":"","limit":1,"offset":1}`)
	if code1 != http.StatusOK || len(page1.Data.Findings) != 1 {
		t.Fatalf("page1 status=%d len=%d", code1, len(page1.Data.Findings))
	}
	if page1.Data.Findings[0].Kind != string(codedivergence.KindExact) {
		t.Fatalf("page1 kind = %q, want exact", page1.Data.Findings[0].Kind)
	}
	if page1.Data.Truncated || page1.Data.NextOffset != nil {
		t.Fatalf("page1 truncated=%v next_offset=%v, want false and nil", page1.Data.Truncated, page1.Data.NextOffset)
	}
}

// manyWrapperFamiliesStore returns N nominated thin wrapper families so tests
// can verify the per-request wrapper-family graph qualification cap.
type manyWrapperFamiliesStore struct {
	content.FakePortContentStore
	familyCount int
}

func (s manyWrapperFamiliesStore) DivergenceGroupStats(
	_ context.Context, _ string, kind codedivergence.Kind, _ int,
) ([]codedivergence.GroupStat, error) {
	if kind != codedivergence.KindExact {
		return nil, nil
	}
	stats := make([]codedivergence.GroupStat, s.familyCount)
	for i := range stats {
		stats[i] = codedivergence.GroupStat{
			Kind:        codedivergence.KindExact,
			Fingerprint: fmt.Sprintf("fp-wrap-%04d", i),
			Members:     5,
			Tokens:      12,
		}
	}
	return stats, nil
}

func (manyWrapperFamiliesStore) DivergenceMembers(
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

func (manyWrapperFamiliesStore) DivergenceMembersByEntityID(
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

func (manyWrapperFamiliesStore) DriftedFindingStats(context.Context, string) ([]codedivergence.GroupStat, error) {
	return nil, nil
}

func (manyWrapperFamiliesStore) DriftedFindingRows(context.Context, string, []string) (map[string]codedivergence.DriftedRow, error) {
	return map[string]codedivergence.DriftedRow{}, nil
}

// TestCodeHandlerDivergenceFindingsCapsWrapperFamilyFanOut proves default
// kind="" enforces the fixed divergenceFindingsWrapperFamilyCap across both
// small and deep pages so wrapper graph queries stay strictly bounded and
// cross-page wrapper selection stays deterministic, setting truncated=true
// and lower_bound total_count_accuracy when capped.
func TestCodeHandlerDivergenceFindingsCapsWrapperFamilyFanOut(t *testing.T) {
	t.Parallel()

	var wrapperFamilyQueries atomic.Int64
	graphFn := func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
		switch {
		case strings.Contains(cypher, "UNWIND $source_ids AS sid"):
			wrapperFamilyQueries.Add(1)
			ids := stringListParam(params, "source_ids")
			rows := make([]map[string]any, 0, len(ids))
			for _, id := range ids {
				prefix := strings.SplitN(id, "-w-", 2)[0]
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

	handler := &CodeHandler{
		Content:      manyWrapperFamiliesStore{familyCount: divergenceFindingsWrapperStatCap + 15},
		Neo4j:        fakeGraphReader{run: graphFn},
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
	// Small page (limit=10, offset=0) obeys the fixed wrapper family cap (32).
	wantCap := int64(divergenceFindingsWrapperFamilyCap)
	if got := wrapperFamilyQueries.Load(); got != wantCap {
		t.Fatalf("small-page wrapper family graph fan-out = %d, want fixed cap %d", got, wantCap)
	}
	if len(env.Data.Findings) != 10 {
		t.Fatalf("findings = %d, want 10", len(env.Data.Findings))
	}
	if !env.Data.Truncated {
		t.Fatal("expected truncated=true when wrapper family cap is hit")
	}
	if env.Data.Pagination.TotalCountAccuracy != pagination.AccuracyLowerBound {
		t.Fatalf("total_count_accuracy = %q, want lower_bound when capped", env.Data.Pagination.TotalCountAccuracy)
	}
	if env.Data.NextOffset == nil || *env.Data.NextOffset != 10 {
		t.Fatalf("next_offset = %v, want 10", env.Data.NextOffset)
	}

	// Deep page (limit=100, offset=50) obeys the exact same fixed cap (32) so
	// pagination never widens the wrapper set across offsets or limits.
	wrapperFamilyQueries.Store(0)
	deepReq := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/divergence/findings",
		bytes.NewBufferString(`{"repo_id":"repo-x","kind":"","limit":100,"offset":50}`),
	)
	deepReq.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	deepRec := httptest.NewRecorder()
	mux.ServeHTTP(deepRec, deepReq)
	if deepRec.Code != http.StatusOK {
		t.Fatalf("deep status = %d, want 200; body=%s", deepRec.Code, deepRec.Body.String())
	}
	if got := wrapperFamilyQueries.Load(); got != wantCap {
		t.Fatalf("deep-page wrapper family graph fan-out = %d, want fixed cap %d", got, wantCap)
	}
}

// cappedStatGroupsStore counts how many stat groups are hydrated across calls.
type cappedStatGroupsStore struct {
	content.FakePortContentStore
	totalGroups int
	hydrated    *atomic.Int64
}

func (s cappedStatGroupsStore) DivergenceGroupStats(
	_ context.Context, _ string, kind codedivergence.Kind, _ int,
) ([]codedivergence.GroupStat, error) {
	if kind != codedivergence.KindExact {
		return nil, nil
	}
	stats := make([]codedivergence.GroupStat, s.totalGroups)
	for i := range stats {
		stats[i] = codedivergence.GroupStat{
			Kind:        codedivergence.KindExact,
			Fingerprint: fmt.Sprintf("fp-dead-%05d", i),
			Members:     2,
			Tokens:      100,
		}
	}
	return stats, nil
}

func (s cappedStatGroupsStore) DivergenceMembers(
	_ context.Context, _ string, _ codedivergence.Kind, fingerprints []string,
) (map[string][]codedivergence.Member, error) {
	s.hydrated.Add(int64(len(fingerprints)))
	out := make(map[string][]codedivergence.Member, len(fingerprints))
	for _, fp := range fingerprints {
		out[fp] = []codedivergence.Member{
			{EntityID: fp + "-a", EntityName: "gen", EntityType: "Function", RelativePath: "gen/a.pb.go", Language: "go", StartLine: 1, EndLine: 20, TokenCount: 100},
			{EntityID: fp + "-b", EntityName: "gen", EntityType: "Function", RelativePath: "gen/b.pb.go", Language: "go", StartLine: 1, EndLine: 20, TokenCount: 100},
		}
	}
	return out, nil
}

func (cappedStatGroupsStore) DivergenceMembersByEntityID(context.Context, string, []string) (map[string]codedivergence.Member, error) {
	return map[string]codedivergence.Member{}, nil
}

func (cappedStatGroupsStore) DriftedFindingStats(context.Context, string) ([]codedivergence.GroupStat, error) {
	return nil, nil
}

func (cappedStatGroupsStore) DriftedFindingRows(context.Context, string, []string) (map[string]codedivergence.DriftedRow, error) {
	return map[string]codedivergence.DriftedRow{}, nil
}

// TestCodeHandlerDivergenceFindingsCapsStatGroupHydration proves a request
// never hydrates more than divergenceFindingsMaxStatGroups ranked groups even
// when every group suppresses away, and marks truncated=true / lower_bound.
func TestCodeHandlerDivergenceFindingsCapsStatGroupHydration(t *testing.T) {
	t.Parallel()

	var hydrated atomic.Int64
	handler := &CodeHandler{
		Content: cappedStatGroupsStore{
			totalGroups: divergenceFindingsMaxStatGroups + 25,
			hydrated:    &hydrated,
		},
		Profile: ProfileLocalAuthoritative,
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
			Truncated  bool                `json:"truncated"`
			NextOffset *int                `json:"next_offset"`
			Pagination pagination.Metadata `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := hydrated.Load(); got != int64(divergenceFindingsMaxStatGroups) {
		t.Fatalf("hydrated stat groups = %d, want cap %d", got, divergenceFindingsMaxStatGroups)
	}
	if !env.Data.Truncated {
		t.Fatal("expected truncated=true when stat hydration cap is hit")
	}
	if env.Data.Pagination.TotalCountAccuracy != pagination.AccuracyLowerBound {
		t.Fatalf("total_count_accuracy = %q, want lower_bound", env.Data.Pagination.TotalCountAccuracy)
	}
	if env.Data.NextOffset != nil || env.Data.Pagination.NextArgs != nil {
		t.Fatalf("expected nil next_offset and next_args on empty capped page, got %v / %+v", env.Data.NextOffset, env.Data.Pagination.NextArgs)
	}
}

// TestNextDivergenceOffsetClampsAtMaxOffset verifies nextDivergenceOffset
// returns 10000 at offset+consumed == 10000 and nil (with nil next_args)
// whenever offset+consumed exceeds divergenceFindingsMaxOffset (10000).
func TestNextDivergenceOffsetClampsAtMaxOffset(t *testing.T) {
	t.Parallel()

	if got := nextDivergenceOffset(9990, 10, true); got != 10000 {
		t.Fatalf("nextDivergenceOffset(9990, 10, true) = %#v, want 10000", got)
	}
	if got := nextDivergenceOffset(9995, 10, true); got != nil {
		t.Fatalf("nextDivergenceOffset(9995, 10, true) = %#v, want nil", got)
	}
	if got := nextDivergenceOffset(10000, 1, true); got != nil {
		t.Fatalf("nextDivergenceOffset(10000, 1, true) = %#v, want nil", got)
	}
	if got := nextDivergenceOffset(9990, 10, false); got != nil {
		t.Fatalf("nextDivergenceOffset(9990, 10, false) = %#v, want nil", got)
	}
	if got := nextDivergenceOffset(9990, 0, true); got != nil {
		t.Fatalf("nextDivergenceOffset(9990, 0, true) = %#v, want nil", got)
	}

	atBoundData := divergenceFindingsData{
		findings:   make([]map[string]any, 10),
		truncated:  true,
		hasMore:    true,
		consumed:   10,
		totalFound: 10050,
		exactTotal: true,
	}
	nextAtBound, metaAtBound := buildDivergencePagination(9990, 10, atBoundData)
	if nextAtBound != 10000 {
		t.Fatalf("at bound next_offset = %#v, want 10000", nextAtBound)
	}
	if metaAtBound.NextArgs["offset"] != 10000 {
		t.Fatalf("at bound pagination.next_args = %#v, want offset=10000", metaAtBound.NextArgs)
	}

	pastBoundData := divergenceFindingsData{
		findings:   make([]map[string]any, 10),
		truncated:  true,
		hasMore:    true,
		consumed:   10,
		totalFound: 10050,
		exactTotal: true,
	}
	nextPastBound, metaPastBound := buildDivergencePagination(9995, 10, pastBoundData)
	if nextPastBound != nil {
		t.Fatalf("past bound next_offset = %#v, want nil", nextPastBound)
	}
	if metaPastBound.NextArgs != nil {
		t.Fatalf("past bound pagination.next_args = %#v, want nil", metaPastBound.NextArgs)
	}
}
