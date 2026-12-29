// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package evidencebundle

import (
	"testing"
	"time"
)

// #931 criterion 3: the bundle's queue headline counts fact work items only,
// while its domain table also lists shared-projection domains. The bundle
// now carries the domain-table totals and the derived shared-projection
// remainder so the two reconcile exactly on the same snapshot.
func TestBuildLiveBundleQueueTotalsReconcileDomains(t *testing.T) {
	t.Parallel()
	bundle := BuildLiveBundle(LiveSnapshot{
		HealthState: "progressing",
		Queue:       LiveQueueSnapshot{Total: 100, Outstanding: 23, InFlight: 2, Retrying: 3, Failed: 1, DeadLetter: 1},
		DomainBacklogs: []LiveDomainBacklogSnapshot{
			{Domain: "repository_projection", Outstanding: 23, InFlight: 2, Retrying: 3, Failed: 1, DeadLetter: 1},
			{Domain: "advisory_catalog_rollup", Outstanding: 7, InFlight: 1},
		},
	}, LiveBundleOptions{CreatedAt: time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)})
	if bundle.Contents.PipelineState == nil {
		t.Fatal("pipeline_state missing")
	}
	q := bundle.Contents.PipelineState.Queue
	if q.DomainBacklogOutstandingTotal != 30 {
		t.Fatalf("domain_backlog_outstanding_total = %d, want 30", q.DomainBacklogOutstandingTotal)
	}
	if q.DomainBacklogInFlightTotal != 3 {
		t.Fatalf("domain_backlog_in_flight_total = %d, want 3", q.DomainBacklogInFlightTotal)
	}
	if q.SharedProjectionOutstanding != 7 {
		t.Fatalf("shared_projection_outstanding = %d, want 7 (30-23)", q.SharedProjectionOutstanding)
	}
	if q.SharedProjectionInFlight != 1 {
		t.Fatalf("shared_projection_in_flight = %d, want 1 (3-2)", q.SharedProjectionInFlight)
	}
	if q.CombinedOutstanding != 30 || q.CombinedInFlight != 3 {
		t.Fatalf("combined = %d/%d, want 30/3", q.CombinedOutstanding, q.CombinedInFlight)
	}
	if err := Validate(bundle); err != nil {
		t.Fatalf("Validate(bundle) = %v, want nil", err)
	}
}

// Regression (#931 round-1 P2): when the display rows are truncated to the
// top 5 but the caller supplies complete raw domain totals (summed over
// ALL >5 backlogged domains, as the status endpoints do from
// raw.DomainBacklogs), the bundle's domain totals and the derived
// shared/combined figures must reflect every domain, not just the 5 rows
// shown. Only the row list is truncated; the reconciliation is not.
func TestBuildLiveBundleQueueTotalsUseCompleteTotalsWhenRowsTruncated(t *testing.T) {
	t.Parallel()
	// 7 backlogged domains in the raw snapshot; BuildReport caps the
	// display rows at 5, so only the first 5 reach DomainBacklogs.
	// Complete raw sums: outstanding 10+9+8+7+6+5+4 = 49, of which the
	// fact queue headline (first domain) is 10; in-flight sums to 7.
	rows := []LiveDomainBacklogSnapshot{
		{Domain: "repository_projection", Outstanding: 10, InFlight: 1},
		{Domain: "d2", Outstanding: 9, InFlight: 1},
		{Domain: "d3", Outstanding: 8, InFlight: 1},
		{Domain: "d4", Outstanding: 7, InFlight: 1},
		{Domain: "d5", Outstanding: 6, InFlight: 1},
	}
	bundle := BuildLiveBundle(LiveSnapshot{
		HealthState:                      "progressing",
		Queue:                            LiveQueueSnapshot{Outstanding: 10, InFlight: 1},
		DomainBacklogs:                   rows,
		DomainBacklogsTruncated:          true,
		CompleteDomainBacklogOutstanding: 49,
		CompleteDomainBacklogInFlight:    7,
		HasCompleteDomainBacklogs:        true,
	}, LiveBundleOptions{CreatedAt: time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)})
	q := bundle.Contents.PipelineState.Queue
	if q.DomainBacklogOutstandingTotal != 49 || q.DomainBacklogInFlightTotal != 7 {
		t.Fatalf("domain totals = %d/%d, want complete 49/7 over all 7 domains", q.DomainBacklogOutstandingTotal, q.DomainBacklogInFlightTotal)
	}
	if q.SharedProjectionOutstanding != 39 || q.SharedProjectionInFlight != 6 {
		t.Fatalf("shared = %d/%d, want 39/6 (complete minus fact headline)", q.SharedProjectionOutstanding, q.SharedProjectionInFlight)
	}
	if q.CombinedOutstanding != 49 || q.CombinedInFlight != 7 {
		t.Fatalf("combined = %d/%d, want 49/7", q.CombinedOutstanding, q.CombinedInFlight)
	}
	if !bundle.Bounds.Truncated || len(bundle.Bounds.TruncatedLayers) != 1 || bundle.Bounds.TruncatedLayers[0] != "domain_backlogs" {
		t.Fatalf("Bounds = %+v, want truncated domain_backlogs layer retained", bundle.Bounds)
	}
	if len(bundle.Contents.PipelineState.DomainBacklogs) != 5 {
		t.Fatalf("display rows = %d, want capped 5", len(bundle.Contents.PipelineState.DomainBacklogs))
	}
	if err := Validate(bundle); err != nil {
		t.Fatalf("Validate(bundle) = %v, want nil", err)
	}
}

func TestBuildLiveBundleQueueTotalsOmitSharedWhenTruncated(t *testing.T) {
	t.Parallel()
	bundle := BuildLiveBundle(LiveSnapshot{
		Queue:                   LiveQueueSnapshot{Outstanding: 23, InFlight: 2},
		DomainBacklogsTruncated: true,
		DomainBacklogs: []LiveDomainBacklogSnapshot{
			{Domain: "repository_projection", Outstanding: 10, InFlight: 1},
		},
	}, LiveBundleOptions{CreatedAt: time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)})
	q := bundle.Contents.PipelineState.Queue
	// Partial domain list: totals describe the returned rows only, and the
	// derived shared/combined fields stay zero-and-omitted rather than
	// presenting a subtraction against an incomplete table as truth. The
	// truncation itself is already recorded in Bounds.
	if q.SharedProjectionOutstanding != 0 || q.CombinedOutstanding != 0 {
		t.Fatalf("truncated bundle derived shared/combined = %d/%d, want omitted (0)", q.SharedProjectionOutstanding, q.CombinedOutstanding)
	}
	if !bundle.Bounds.Truncated {
		t.Fatal("truncated bundle must record Bounds.Truncated")
	}
}

func TestBuildLiveBundleQueueTotalsOmitSharedWhenCompleteTotalsIncoherent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name             string
		completeOut      int
		completeInFlight int
		queueOut         int
		queueInFlight    int
	}{
		{name: "zero_complete_with_nonzero_fact_headline", completeOut: 0, completeInFlight: 0, queueOut: 5, queueInFlight: 1},
		{name: "negative_shared_remainder", completeOut: 4, completeInFlight: 1, queueOut: 10, queueInFlight: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bundle := BuildLiveBundle(LiveSnapshot{
				HealthState:                      "progressing",
				Queue:                            LiveQueueSnapshot{Outstanding: tc.queueOut, InFlight: tc.queueInFlight},
				CompleteDomainBacklogOutstanding: tc.completeOut,
				CompleteDomainBacklogInFlight:    tc.completeInFlight,
				HasCompleteDomainBacklogs:        true,
			}, LiveBundleOptions{CreatedAt: time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)})
			q := bundle.Contents.PipelineState.Queue
			if q.DomainBacklogOutstandingTotal != tc.completeOut || q.DomainBacklogInFlightTotal != tc.completeInFlight {
				t.Fatalf("domain totals = %d/%d, want %d/%d", q.DomainBacklogOutstandingTotal, q.DomainBacklogInFlightTotal, tc.completeOut, tc.completeInFlight)
			}
			if q.SharedProjectionOutstanding != 0 || q.SharedProjectionInFlight != 0 || q.CombinedOutstanding != 0 || q.CombinedInFlight != 0 {
				t.Fatalf("incoherent remainder must omit derived shared/combined, got shared=%d/%d combined=%d/%d",
					q.SharedProjectionOutstanding, q.SharedProjectionInFlight, q.CombinedOutstanding, q.CombinedInFlight)
			}
		})
	}
}
