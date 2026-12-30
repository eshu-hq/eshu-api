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
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codedivergence"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

// mixedSuppressionDivergenceStore yields 20 exact fingerprint groups where
// even-indexed groups are fully suppressed (generated files) and odd-indexed
// groups survive as 10 real findings.
type mixedSuppressionDivergenceStore struct {
	content.FakePortContentStore
}

func (mixedSuppressionDivergenceStore) DivergenceGroupStats(
	_ context.Context, _ string, kind codedivergence.Kind, _ int,
) ([]codedivergence.GroupStat, error) {
	if kind != codedivergence.KindExact {
		return nil, nil
	}
	stats := make([]codedivergence.GroupStat, 20)
	for i := range stats {
		stats[i] = codedivergence.GroupStat{
			Kind:        codedivergence.KindExact,
			Fingerprint: fmt.Sprintf("fp-%02d", i),
			Members:     2,
			Tokens:      300 - i*5,
		}
	}
	return stats, nil
}

func (mixedSuppressionDivergenceStore) DivergenceMembers(
	_ context.Context, _ string, _ codedivergence.Kind, fingerprints []string,
) (map[string][]codedivergence.Member, error) {
	out := make(map[string][]codedivergence.Member, len(fingerprints))
	for _, fp := range fingerprints {
		var idx int
		_, _ = fmt.Sscanf(fp, "fp-%02d", &idx)
		tokens := 300 - idx*5
		if idx%2 == 0 {
			// Generated copies -> fully suppressed.
			out[fp] = []codedivergence.Member{
				{EntityID: fmt.Sprintf("g-%02d-a", idx), EntityName: "genCopy", EntityType: "Function", RelativePath: "gen/a.pb.go", Language: "go", StartLine: 1, EndLine: 40, TokenCount: tokens},
				{EntityID: fmt.Sprintf("g-%02d-b", idx), EntityName: "genCopy", EntityType: "Function", RelativePath: "gen/b.pb.go", Language: "go", StartLine: 1, EndLine: 40, TokenCount: tokens},
			}
			continue
		}
		out[fp] = []codedivergence.Member{
			{EntityID: fmt.Sprintf("r-%02d-a", idx), EntityName: fmt.Sprintf("realFn%02d", idx), EntityType: "Function", RelativePath: fmt.Sprintf("pkg/a_%02d.go", idx), Language: "go", StartLine: 1, EndLine: 40, TokenCount: tokens},
			{EntityID: fmt.Sprintf("r-%02d-b", idx), EntityName: fmt.Sprintf("realFn%02d", idx), EntityType: "Function", RelativePath: fmt.Sprintf("pkg/b_%02d.go", idx), Language: "go", StartLine: 1, EndLine: 40, TokenCount: tokens},
		}
	}
	return out, nil
}

func (mixedSuppressionDivergenceStore) DivergenceMembersByEntityID(
	context.Context, string, []string,
) (map[string]codedivergence.Member, error) {
	return map[string]codedivergence.Member{}, nil
}

func (mixedSuppressionDivergenceStore) DriftedFindingStats(context.Context, string) ([]codedivergence.GroupStat, error) {
	return nil, nil
}

func (mixedSuppressionDivergenceStore) DriftedFindingRows(context.Context, string, []string) (map[string]codedivergence.DriftedRow, error) {
	return map[string]codedivergence.DriftedRow{}, nil
}

// TestCodeHandlerDivergenceFindingsPostFilterPagination proves limit and
// offset are applied after suppression filtering so limit=3/5/10 return full
// pages and walking next_offset covers every finding without skips or dupes
// (eshu#13597).
func TestCodeHandlerDivergenceFindingsPostFilterPagination(t *testing.T) {
	t.Parallel()

	store := mixedSuppressionDivergenceStore{}

	for _, limit := range []int{3, 5, 10} {
		page := postDivergenceFindings(t, store, fmt.Sprintf(`{"repo_id":"repo-x","kind":"exact","limit":%d,"offset":0}`, limit))
		if got := len(page.Findings); got != limit {
			t.Fatalf("limit=%d: count = %d, want %d", limit, got, limit)
		}
		wantTruncated := limit < 10
		if page.Truncated != wantTruncated {
			t.Fatalf("limit=%d: truncated = %v, want %v", limit, page.Truncated, wantTruncated)
		}
		if wantTruncated {
			if got := page.NextOffset; got != float64(limit) {
				t.Fatalf("limit=%d: next_offset = %v, want %d", limit, got, limit)
			}
		} else if page.NextOffset != nil {
			t.Fatalf("limit=%d: next_offset = %v, want nil", limit, page.NextOffset)
		}
	}

	// Walk all 10 findings with limit=3 and verify zero skips and zero duplicates.
	seen := map[string]bool{}
	offset := 0
	for range 6 {
		page := postDivergenceFindings(t, store, fmt.Sprintf(`{"repo_id":"repo-x","kind":"exact","limit":3,"offset":%d}`, offset))
		for _, f := range page.Findings {
			if seen[f.FindingID] {
				t.Fatalf("duplicate finding %q at offset=%d", f.FindingID, offset)
			}
			seen[f.FindingID] = true
		}
		if !page.Truncated {
			if page.NextOffset != nil {
				t.Fatalf("terminal page must omit next_offset, got %v", page.NextOffset)
			}
			break
		}
		next, ok := page.NextOffset.(float64)
		if !ok {
			t.Fatalf("truncated page missing numeric next_offset: %#v", page.NextOffset)
		}
		offset = int(next)
	}
	if len(seen) != 10 {
		t.Fatalf("walked %d unique findings, want 10", len(seen))
	}
}

// TestCodeHandlerDivergenceFindingsDegradedOutlierStaysLowerBound proves an
// unavailable outlier graph keeps total_count_accuracy at lower_bound rather
// than falsely asserting exact totals (review P2-blocking).
func TestCodeHandlerDivergenceFindingsDegradedOutlierStaysLowerBound(t *testing.T) {
	t.Parallel()

	handler := &CodeHandler{
		Content: fakeDivergenceStore{},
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
			Suppressions map[string]int      `json:"suppressions"`
			Pagination   pagination.Metadata `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Data.Suppressions[codedivergence.RuleOutlierGraphUnavailable] == 0 {
		t.Fatalf("expected outlier_graph_unavailable suppression, got %+v", env.Data.Suppressions)
	}
	if env.Data.Pagination.TotalCountAccuracy != pagination.AccuracyLowerBound {
		t.Fatalf("total_count_accuracy = %q, want lower_bound when outlier graph is unavailable", env.Data.Pagination.TotalCountAccuracy)
	}
}

// TestCodeHandlerDivergenceFindingsDegradedWrapperStaysLowerBound proves an
// unavailable wrapper graph keeps total_count_accuracy at lower_bound rather
// than falsely asserting exact totals (R2 review P2-blocking).
func TestCodeHandlerDivergenceFindingsDegradedWrapperStaysLowerBound(t *testing.T) {
	t.Parallel()

	handler := &CodeHandler{
		Content: wrapperFixtureStore{membersByID: positiveWrapperMembers()},
		Profile: ProfileLocalAuthoritative,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/divergence/findings",
		bytes.NewBufferString(`{"repo_id":"repo-x","kind":"wrapper_bypass","limit":10,"offset":0}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			Suppressions map[string]int      `json:"suppressions"`
			Pagination   pagination.Metadata `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Data.Suppressions[codedivergence.RuleWrapperGraphUnavailable] == 0 {
		t.Fatalf("expected wrapper_graph_unavailable suppression, got %+v", env.Data.Suppressions)
	}
	if env.Data.Pagination.TotalCountAccuracy != pagination.AccuracyLowerBound {
		t.Fatalf("total_count_accuracy = %q, want lower_bound when wrapper graph is unavailable", env.Data.Pagination.TotalCountAccuracy)
	}
}
