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

func TestApplyIndexedAtFreshnessPolicy(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)

	env := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	ApplyIndexedAtFreshness(env, indexedAt)
	if env.Freshness.State != FreshnessFresh || env.Freshness.ObservedAt != "2026-05-29T12:00:00Z" || env.Freshness.Cause != "" || env.Freshness.NextCheck != nil {
		t.Fatalf("indexedAt freshness = %+v, want fresh at observed_at without cause or next_check", env.Freshness)
	}

	zeroEnv := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	ApplyIndexedAtFreshness(zeroEnv, time.Time{})
	if zeroEnv.Freshness.State != FreshnessFresh || zeroEnv.Freshness.ObservedAt != "" || zeroEnv.Freshness.Cause != "" {
		t.Fatalf("zero indexedAt = %+v, want untouched fresh", zeroEnv.Freshness)
	}

	alreadyBuilding := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessBuilding}}
	ApplyIndexedAtFreshness(alreadyBuilding, indexedAt)
	if alreadyBuilding.Freshness.State != FreshnessBuilding || alreadyBuilding.Freshness.ObservedAt != "2026-05-29T12:00:00Z" || alreadyBuilding.Freshness.Cause != "" {
		t.Fatalf("already non-fresh envelope = %+v, want state preserved with observed_at stamped", alreadyBuilding.Freshness)
	}

	// Nil envelope must be a no-op.
	ApplyIndexedAtFreshness(nil, indexedAt)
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

	futureObs := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	ApplyObservedAtFreshness(futureObs, now.Add(time.Hour), now, DefaultSnapshotStaleAfter, FreshnessCauseMissingCollectorCompletion)
	if futureObs.Freshness.State != FreshnessFresh || futureObs.Freshness.ObservedAt != "2026-12-30T13:00:00Z" || futureObs.Freshness.Cause != "" {
		t.Fatalf("future observedAt = %+v, want fresh without cause", futureObs.Freshness)
	}

	alreadyBuilding := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessBuilding}}
	ApplyObservedAtFreshness(alreadyBuilding, now.Add(-48*time.Hour), now, DefaultSnapshotStaleAfter, FreshnessCauseMissingCollectorCompletion)
	if alreadyBuilding.Freshness.State != FreshnessBuilding || alreadyBuilding.Freshness.ObservedAt == "" || alreadyBuilding.Freshness.Cause != "" {
		t.Fatalf("already non-fresh envelope = %+v, want state/cause preserved with observed_at stamped", alreadyBuilding.Freshness)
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
		wantObs    string
	}{
		{"current recent", "current", recent, FreshnessFresh, "", recent.Format(time.RFC3339)},
		// #13681: a proven "current" verdict means the active generation
		// drained all stages, selection is not excluded, and zero unobserved
		// pushes exist. An older observed_at on a quiet Git repo records the
		// last commit/generation mint, not a missed collector run, so it stays
		// fresh without inventing missing_collector_completion.
		{"current quiet aged", "current", old, FreshnessFresh, "", old.Format(time.RFC3339)},
		{"building", "building", recent, FreshnessBuilding, FreshnessCausePendingRepoGeneration, recent.Format(time.RFC3339)},
		{"behind", "behind", recent, FreshnessStale, FreshnessCauseMissingCollectorCompletion, recent.Format(time.RFC3339)},
		{"unobserved", "unobserved", time.Time{}, FreshnessStale, FreshnessCauseMissingCollectorCompletion, ""},
		{"not_selected", "not_selected", old, FreshnessStale, FreshnessCauseMissingCollectorCompletion, old.Format(time.RFC3339)},
		{"retiring", "retiring", old, FreshnessStale, FreshnessCauseRetentionExpired, old.Format(time.RFC3339)},
		{"retired", "retired", old, FreshnessStale, FreshnessCauseRetentionExpired, old.Format(time.RFC3339)},
		{"retired without generation", "retired", time.Time{}, FreshnessStale, FreshnessCauseRetentionExpired, ""},
		{"unknown zero time", "unknown", time.Time{}, FreshnessFresh, "", ""},
		{"unknown aged", "unknown", old, FreshnessStale, "", old.Format(time.RFC3339)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
			ApplyRepositoryFreshnessVerdict(env, tc.verdict, tc.observedAt, now, DefaultSnapshotStaleAfter)
			if env.Freshness.State != tc.wantState || env.Freshness.Cause != tc.wantCause || env.Freshness.ObservedAt != tc.wantObs {
				t.Fatalf("verdict %q -> freshness = %+v, want state=%q cause=%q observed_at=%q", tc.verdict, env.Freshness, tc.wantState, tc.wantCause, tc.wantObs)
			}
			if tc.wantCause != "" && env.Freshness.NextCheck == nil {
				t.Fatalf("verdict %q missing bounded next_check for cause %q", tc.verdict, tc.wantCause)
			}
		})
	}
}
