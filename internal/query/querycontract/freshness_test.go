// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"testing"
	"time"
)

func TestFreshnessCauseNextCheckCoversEveryEnumValue(t *testing.T) {
	for cause := range freshnessCauses {
		check, ok := FreshnessCauseNextCheck(cause)
		if !ok {
			t.Fatalf("cause %q has no next-check mapping", cause)
		}
		if check.Tool == "" && check.Route == "" {
			t.Fatalf("cause %q next-check has neither tool nor route", cause)
		}
		if check.Reason == "" {
			t.Fatalf("cause %q next-check has no reason", cause)
		}
	}
}

func TestApplyObservedAtFreshnessPolicy(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	freshEnv := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	ApplyObservedAtFreshness(freshEnv, now.Add(-2*time.Hour), now, DefaultSnapshotStaleAfter, FreshnessCauseMissingCollectorCompletion)
	if freshEnv.Freshness.State != FreshnessFresh || freshEnv.Freshness.ObservedAt != "2026-12-30T10:00:00Z" || freshEnv.Freshness.Cause != "" {
		t.Fatalf("recent snapshot freshness = %+v, want fresh without cause", freshEnv.Freshness)
	}

	staleEnv := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	ApplyObservedAtFreshness(staleEnv, now.Add(-60*24*time.Hour), now, DefaultSnapshotStaleAfter, FreshnessCauseMissingCollectorCompletion)
	if staleEnv.Freshness.State != FreshnessStale || staleEnv.Freshness.Cause != FreshnessCauseMissingCollectorCompletion || staleEnv.Freshness.NextCheck == nil {
		t.Fatalf("2-month-old snapshot freshness = %+v, want stale with missing_collector_completion + next_check", staleEnv.Freshness)
	}

	staleNoCause := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	ApplyObservedAtFreshness(staleNoCause, now.Add(-48*time.Hour), now, DefaultSnapshotStaleAfter, "")
	if staleNoCause.Freshness.State != FreshnessStale || staleNoCause.Freshness.Cause != "" || staleNoCause.Freshness.NextCheck != nil {
		t.Fatalf("stale without proven cause = %+v, want stale with empty cause", staleNoCause.Freshness)
	}

	zeroObs := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	ApplyObservedAtFreshness(zeroObs, time.Time{}, now, DefaultSnapshotStaleAfter, FreshnessCauseMissingCollectorCompletion)
	if zeroObs.Freshness.State != FreshnessFresh || zeroObs.Freshness.ObservedAt != "" || zeroObs.Freshness.Cause != "" {
		t.Fatalf("zero observedAt = %+v, want untouched fresh", zeroObs.Freshness)
	}
}

func TestApplyRepositoryFreshnessVerdictPolicy(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-time.Hour)
	old := now.Add(-48 * time.Hour)

	cases := []struct {
		name       string
		verdict    string
		observedAt time.Time
		wantState  FreshnessState
		wantCause  FreshnessCause
	}{
		{"current recent", "current", recent, FreshnessFresh, ""},
		{"current stale", "current", old, FreshnessStale, FreshnessCauseMissingCollectorCompletion},
		{"building", "building", recent, FreshnessBuilding, FreshnessCausePendingRepoGeneration},
		{"behind", "behind", recent, FreshnessStale, FreshnessCauseMissingCollectorCompletion},
		{"unobserved", "unobserved", time.Time{}, FreshnessStale, FreshnessCauseMissingCollectorCompletion},
		{"not_selected", "not_selected", old, FreshnessStale, FreshnessCauseMissingCollectorCompletion},
		{"retiring", "retiring", old, FreshnessStale, FreshnessCauseRetentionExpired},
		{"retired", "retired", old, FreshnessStale, FreshnessCauseRetentionExpired},
		{"unknown", "unknown", time.Time{}, FreshnessFresh, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
			ApplyRepositoryFreshnessVerdict(env, tc.verdict, tc.observedAt, now, DefaultSnapshotStaleAfter)
			if env.Freshness.State != tc.wantState || env.Freshness.Cause != tc.wantCause {
				t.Fatalf("verdict %q -> freshness = %+v, want state=%q cause=%q", tc.verdict, env.Freshness, tc.wantState, tc.wantCause)
			}
			if tc.wantCause != "" && env.Freshness.NextCheck == nil {
				t.Fatalf("verdict %q missing bounded next_check for cause %q", tc.verdict, tc.wantCause)
			}
		})
	}
}
