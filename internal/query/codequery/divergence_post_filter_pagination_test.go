// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"context"
	"fmt"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codedivergence"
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
