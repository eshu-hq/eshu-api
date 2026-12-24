// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import "testing"

// TestPreciseStatusPruneNamesTheKeyParts pins the status prune the route V supplement
// applies: precise needs one of two statuses and a non-empty observed version.
func TestPreciseStatusPruneNamesTheKeyParts(t *testing.T) {
	t.Parallel()
	got := supplyChainImpactPreciseStatusPruneSQL("w")
	const want = "w.impact_status IN ('affected_exact', 'not_affected_known_fixed') AND w.observed_version <> ''"
	if got != want {
		t.Fatalf("prune = %q, want %q", got, want)
	}
}
