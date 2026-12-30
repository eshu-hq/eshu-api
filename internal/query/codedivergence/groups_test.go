// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codedivergence

import (
	"context"
	"testing"
)

type blankKindGroupStore struct{}

func (blankKindGroupStore) DivergenceGroupStats(_ context.Context, _ string, kind Kind, _ int) ([]GroupStat, error) {
	if kind != KindExact {
		return nil, nil
	}
	return []GroupStat{
		{Fingerprint: "fp-1", Members: 2, Tokens: 120},
	}, nil
}

func (blankKindGroupStore) DriftedFindingStats(_ context.Context, _ string) ([]GroupStat, error) {
	return nil, nil
}

func TestPhaseOneStatsStampsMissingKind(t *testing.T) {
	t.Parallel()

	stats, err := PhaseOneStats(context.Background(), blankKindGroupStore{}, "repo-x", []Kind{KindExact}, false, true)
	if err != nil {
		t.Fatalf("PhaseOneStats() error = %v", err)
	}
	if len(stats) != 1 {
		t.Fatalf("len(stats) = %d, want 1", len(stats))
	}
	if stats[0].Kind != KindExact {
		t.Fatalf("stats[0].Kind = %q, want %q", stats[0].Kind, KindExact)
	}
}
