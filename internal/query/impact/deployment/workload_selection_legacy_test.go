// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deployment

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func TestResolveWorkloadSelectorLegacyTwinPrecedence(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		selector  string
		nameRows  []map[string]any
		wantID    string
		wantAmbig bool
	}{
		{
			name:     "same_repo_legacy_and_canonical_resolves_to_canonical",
			selector: "payments",
			nameRows: []map[string]any{
				{"id": "workload:payments", "name": "payments", "repo_id": "repo:a", "defining": []any{"repo:a"}},
				{"id": "workload:repo:a:payments", "name": "payments", "repo_id": "repo:a", "defining": []any{"repo:a"}},
			},
			wantID: "workload:repo:a:payments",
		},
		{
			name:     "same_repo_with_whitespace_resolves_to_canonical",
			selector: "payments",
			nameRows: []map[string]any{
				{"id": "workload:payments", "name": "payments", "repo_id": " repo:a ", "defining": []any{"repo:a"}},
				{"id": "workload:repo:a:payments", "name": "payments", "repo_id": "repo:a", "defining": []any{"repo:a"}},
			},
			wantID: "workload:repo:a:payments",
		},
		{
			name:     "two_distinct_canonical_workloads_stay_ambiguous",
			selector: "payments",
			nameRows: []map[string]any{
				{"id": "workload:repo:a:payments", "name": "payments", "repo_id": "repo:a", "defining": []any{"repo:a"}},
				{"id": "workload:repo:b:payments", "name": "payments", "repo_id": "repo:b", "defining": []any{"repo:b"}},
			},
			wantAmbig: true,
		},
		{
			name:     "legacy_plus_two_canonical_workloads_stay_ambiguous",
			selector: "payments",
			nameRows: []map[string]any{
				{"id": "workload:payments", "name": "payments", "repo_id": "repo:a", "defining": []any{"repo:a"}},
				{"id": "workload:repo:a:payments", "name": "payments", "repo_id": "repo:a", "defining": []any{"repo:a"}},
				{"id": "workload:repo:b:payments", "name": "payments", "repo_id": "repo:b", "defining": []any{"repo:b"}},
			},
			wantAmbig: true,
		},
		{
			name:     "cross_repo_legacy_and_canonical_stay_ambiguous",
			selector: "payments",
			nameRows: []map[string]any{
				{"id": "workload:payments", "name": "payments", "repo_id": "repo:a", "defining": []any{"repo:a"}},
				{"id": "workload:repo:b:payments", "name": "payments", "repo_id": "repo:b", "defining": []any{"repo:b"}},
			},
			wantAmbig: true,
		},
		{
			name:     "blank_repo_legacy_and_canonical_stay_ambiguous",
			selector: "payments",
			nameRows: []map[string]any{
				{"id": "workload:payments", "name": "payments", "repo_id": "", "defining": []any{}},
				{"id": "workload:repo:a:payments", "name": "payments", "repo_id": "repo:a", "defining": []any{"repo:a"}},
			},
			wantAmbig: true,
		},
		{
			name:     "legacy_only_still_resolves",
			selector: "payments",
			nameRows: []map[string]any{
				{"id": "workload:payments", "name": "payments", "repo_id": "repo:a", "defining": []any{"repo:a"}},
			},
			wantID: "workload:payments",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reader := graph.FakeGraphReaderWithSingle{
				RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
					if strings.Contains(cypher, "w.name = $service_name") {
						return tc.nameRows, nil
					}
					return nil, nil
				},
			}
			got, err := ResolveWorkloadSelector(context.Background(), reader, tc.selector, nil, nil)
			if tc.wantAmbig {
				if !errors.Is(err, ErrAmbiguousWorkloadSelector) {
					t.Fatalf("ResolveWorkloadSelector() = (%q, %v), want ErrAmbiguousWorkloadSelector", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveWorkloadSelector() unexpected error: %v", err)
			}
			if got != tc.wantID {
				t.Fatalf("ResolveWorkloadSelector() = %q, want %q", got, tc.wantID)
			}
		})
	}
}
