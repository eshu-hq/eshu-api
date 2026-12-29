// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package evidence

import (
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/evidencebundle"
	statuspkg "github.com/eshu-hq/eshu-sdk/runtimecontract/status"
)

// Regression (#931 round-1 P2): with >5 backlogged domains, BuildReport
// truncates report.DomainBacklogs to the top 5 for display. The bundle's
// queue reconciliation must still total ALL raw domains — the same sums
// the status endpoints publish from raw.DomainBacklogs — rather than the
// capped rows.
func TestLiveEvidenceSnapshotQueueTotalsCoverAllDomainsBeyondCap(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	raw := statuspkg.RawSnapshot{
		AsOf: fixed,
		Queue: statuspkg.QueueSnapshot{
			Total: 100, Outstanding: 10, Pending: 9, InFlight: 1, Succeeded: 90,
		},
	}
	// 7 domains: outstanding 10+9+8+7+6+5+4 = 49, in-flight 1 each = 7.
	for i, outstanding := range []int{10, 9, 8, 7, 6, 5, 4} {
		raw.DomainBacklogs = append(raw.DomainBacklogs, statuspkg.DomainBacklog{
			Domain:      "domain_" + string(rune('a'+i)),
			Outstanding: outstanding,
			InFlight:    1,
			OldestAge:   time.Second,
		})
	}
	report := statuspkg.BuildReport(raw, statuspkg.DefaultOptions())
	if !report.DomainBacklogsTruncated || len(report.DomainBacklogs) != statuspkg.DefaultOptions().DomainLimit {
		t.Fatalf("report rows = %d truncated=%v, want capped at %d", len(report.DomainBacklogs), report.DomainBacklogsTruncated, statuspkg.DefaultOptions().DomainLimit)
	}
	bundle := evidencebundle.BuildLiveBundle(
		liveEvidenceSnapshotFromReport(raw, report, 3),
		evidencebundle.LiveBundleOptions{CreatedAt: fixed})
	if err := evidencebundle.Validate(bundle); err != nil {
		t.Fatalf("Validate(bundle) = %v, want nil", err)
	}
	q := bundle.Contents.PipelineState.Queue
	if q.DomainBacklogOutstandingTotal != 49 || q.DomainBacklogInFlightTotal != 7 {
		t.Fatalf("domain totals = %d/%d, want 49/7 over all 7 raw domains", q.DomainBacklogOutstandingTotal, q.DomainBacklogInFlightTotal)
	}
	if q.SharedProjectionOutstanding != 39 || q.SharedProjectionInFlight != 6 {
		t.Fatalf("shared = %d/%d, want 39/6 (complete 49/7 minus fact 10/1)", q.SharedProjectionOutstanding, q.SharedProjectionInFlight)
	}
	if q.CombinedOutstanding != 49 || q.CombinedInFlight != 7 {
		t.Fatalf("combined = %d/%d, want 49/7", q.CombinedOutstanding, q.CombinedInFlight)
	}
	if len(bundle.Contents.PipelineState.DomainBacklogs) != statuspkg.DefaultOptions().DomainLimit {
		t.Fatalf("display rows = %d, want capped %d", len(bundle.Contents.PipelineState.DomainBacklogs), statuspkg.DefaultOptions().DomainLimit)
	}
	found := false
	for _, layer := range bundle.Bounds.TruncatedLayers {
		found = found || layer == "domain_backlogs"
	}
	if !bundle.Bounds.Truncated || !found {
		t.Fatalf("Bounds = %+v, want truncated domain_backlogs layer", bundle.Bounds)
	}
}
