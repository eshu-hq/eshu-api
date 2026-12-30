// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"testing"
	"time"
)

// TestEvaluateFreshnessStalenessPolicy941 pins the #941 documented staleness
// policy: age alone never invents a closed FreshnessCause, the boundary age
// is still fresh, and a missing timestamp keeps the prior fresh shape.
func TestEvaluateFreshnessStalenessPolicy941(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		observedAt time.Time
		maxAge     time.Duration
		wantState  FreshnessState
		wantObs    string
	}{
		{"within bound", now.Add(-30 * time.Minute), LiveRuntimeStaleAfter, FreshnessFresh, "2026-12-30T11:30:00Z"},
		{"at bound", now.Add(-LiveRuntimeStaleAfter), LiveRuntimeStaleAfter, FreshnessFresh, "2026-12-30T11:00:00Z"},
		{"k8s seven hours old", time.Date(2026, 12, 29, 9, 29, 20, 0, time.UTC), LiveRuntimeStaleAfter, FreshnessStale, "2026-12-29T09:29:20Z"},
		{"repo two months old", time.Date(2026, 10, 30, 20, 13, 20, 0, time.UTC), RepoContentStaleAfter, FreshnessStale, "2026-10-30T20:13:20Z"},
		{"repo within bound", now.Add(-48 * time.Hour), RepoContentStaleAfter, FreshnessFresh, "2026-12-28T12:00:00Z"},
		{"future clock skew", now.Add(time.Hour), LiveRuntimeStaleAfter, FreshnessFresh, "2026-12-30T13:00:00Z"},
		{"non-UTC observed normalized", time.Date(2026, 12, 30, 13, 30, 0, 0, time.FixedZone("UTC+2", 2*60*60)), LiveRuntimeStaleAfter, FreshnessFresh, "2026-12-30T11:30:00Z"},
		{"zero observed", time.Time{}, LiveRuntimeStaleAfter, FreshnessFresh, ""},
	}
	for _, tc := range cases {
		got := EvaluateFreshness(tc.observedAt, now, tc.maxAge)
		if got.State != tc.wantState || got.ObservedAt != tc.wantObs {
			t.Fatalf("%s: got %+v, want state=%s observed_at=%q", tc.name, got, tc.wantState, tc.wantObs)
		}
		if got.Cause != "" {
			t.Fatalf("%s: age alone invented cause %q", tc.name, got.Cause)
		}
		if got.State == FreshnessStale && got.Detail == "" {
			t.Fatalf("%s: stale without detail", tc.name)
		}
		if got.State == FreshnessFresh && got.Detail != "" {
			t.Fatalf("%s: fresh carries detail %q", tc.name, got.Detail)
		}
	}
}

// TestApplyObservedFreshness941 proves the stamping helper only downgrades a
// fresh envelope and never rewrites a non-fresh state a handler already chose.
func TestApplyObservedFreshness941(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	old := time.Date(2026, 10, 30, 20, 13, 20, 0, time.UTC)

	truth := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	ApplyObservedFreshness(truth, old, now, RepoContentStaleAfter)
	if truth.Freshness.State != FreshnessStale || truth.Freshness.ObservedAt != "2026-10-30T20:13:20Z" {
		t.Fatalf("stamped = %+v, want stale at observed", truth.Freshness)
	}

	unavailable := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessUnavailable, Detail: "no rows"}}
	ApplyObservedFreshness(unavailable, old, now, RepoContentStaleAfter)
	if unavailable.Freshness.State != FreshnessUnavailable || unavailable.Freshness.Detail != "no rows" {
		t.Fatalf("unavailable rewritten: %+v", unavailable.Freshness)
	}

	zero := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	ApplyObservedFreshness(zero, time.Time{}, now, RepoContentStaleAfter)
	ApplyObservedFreshness(nil, old, now, RepoContentStaleAfter)
	if zero.Freshness.State != FreshnessFresh || zero.Freshness.ObservedAt != "" {
		t.Fatalf("zero observed changed envelope: %+v", zero.Freshness)
	}
}
