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
