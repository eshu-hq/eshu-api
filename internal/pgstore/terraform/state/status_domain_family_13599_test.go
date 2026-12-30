// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package statestore

import (
	"strings"
	"testing"
)

// TestTerraformStateRecentWarningsQueryPrunesCloudInfra13599 pins the
// domain_family partition-pruning predicate the core writer's statement
// carries. Without it this binary's SummarySourceSHA256 differs from the
// digest stored in status_summary_snapshots, every summary read misses with
// reason "version", and /index-status falls back to the unpruned live scan.
func TestTerraformStateRecentWarningsQueryPrunesCloudInfra13599(t *testing.T) {
	t.Parallel()

	if !strings.Contains(terraformStateRecentWarningsQuery, "      AND domain_family = 'cloud_infra'") {
		t.Fatalf("terraformStateRecentWarningsQuery missing cloud_infra pruning line:\n%s", terraformStateRecentWarningsQuery)
	}
	if got := SummarySourceSHA256(); !strings.HasPrefix(got, "c403e6ba0f277dc8") {
		t.Fatalf("SummarySourceSHA256() = %q, want prefix c403e6ba0f277dc8 (stored snapshot digest)", got)
	}
}
