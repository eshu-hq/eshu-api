// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestBoundDeadCodeInvestigationDeduplicatesOmissionsAcrossDoubleTrim proves F5:
// when active buckets are trimmed across passes or an omission section was
// already recorded, truth.Omissions records each section once with its
// original pre-trim Total.
func TestBoundDeadCodeInvestigationDeduplicatesOmissionsAcrossDoubleTrim(t *testing.T) {
	t.Parallel()

	ambig := make([]map[string]any, 0, 16)
	for i := range 16 {
		ambig = append(ambig, map[string]any{
			"id":       fmt.Sprintf("a%02d", i),
			"metadata": map[string]any{"bulky": strings.Repeat("x", 80)},
		})
	}
	data := map[string]any{
		"candidate_buckets": map[string]any{
			"cleanup_ready": []map[string]any{},
			"ambiguous":     ambig,
			"suppressed":    []map[string]any{{"id": "s0", "p": strings.Repeat("s", 120)}},
		},
		"root_policy": map[string]any{"modeled_framework_roots": []string{"a"}},
		"analysis":    map[string]any{"modeled_framework_roots": []string{"a"}, "notes": []string{"n"}},
	}
	truth := &querycontract.TruthEnvelope{
		Omissions: []querycontract.TruthOmission{
			{Section: "candidate_buckets.ambiguous", Detail: "budget_truncated", Total: 16},
		},
	}
	req := DeadCodeInvestigationRequest{RepoID: "r", Limit: 16, Offset: 0}

	boundDeadCodeInvestigationPayload(data, truth, req, nil, 1400)

	counts := map[string]int{}
	totals := map[string]int{}
	for _, o := range truth.Omissions {
		counts[o.Section]++
		if _, set := totals[o.Section]; !set {
			totals[o.Section] = o.Total
		}
	}
	for sec, n := range counts {
		if n != 1 {
			t.Errorf("truth.Omissions section %q appeared %d times, want 1 (omissions=%#v)", sec, n, truth.Omissions)
		}
	}
	if got := totals["candidate_buckets.ambiguous"]; got != 16 {
		t.Errorf("candidate_buckets.ambiguous omission total = %d, want original pre-trim 16", got)
	}
}
