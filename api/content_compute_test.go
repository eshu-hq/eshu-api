// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"slices"
	"testing"
)

// TestContentComputeRoutesMatchTheWaves pins that the table covers
// exactly the routes of the two frozen content waves: no route outside
// them can ever be armed, and no wave route is missing an entry.
func TestContentComputeRoutesMatchTheWaves(t *testing.T) {
	t.Parallel()

	var wave []string
	for _, e := range contentWave {
		wave = append(wave, e.Method+" "+e.Path)
	}
	for _, e := range contentSearchWave {
		wave = append(wave, e.Method+" "+e.Path)
	}
	var table []string
	for _, r := range contentComputeRoutes {
		table = append(table, "POST "+r.path)
	}
	if !slices.Equal(wave, table) {
		t.Fatalf("content compute table %v, want the wave routes %v", table, wave)
	}
}
