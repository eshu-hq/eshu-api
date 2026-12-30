// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestRepositoryCoverageSkippedGraphKeepsLastErrorEmpty pins #13588:
// an intentional graph-stats skip (content coverage available) is not
// an error, so last_error stays empty and the explanation rides the
// non-error graph_stats_note field. Genuine unavailability still sets
// last_error.
func TestRepositoryCoverageSkippedGraphKeepsLastErrorEmpty(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 11, 12, 0, 0, 0, time.UTC)
	contentCov := querycontract.RepositoryContentCoverage{
		Available:       true,
		FileCount:       25,
		EntityCount:     120,
		FileIndexedAt:   now,
		EntityIndexedAt: now,
		Languages:       []querycontract.RepositoryLanguageCount{{Language: "go", FileCount: 25}},
	}

	resp := repositoryCoverageResponse(
		"repo-1",
		repositoryGraphCoverageStats{Skipped: true},
		contentCov,
		"graph coverage stats skipped because content store coverage is available",
	)
	if got := resp["last_error"]; got != "" {
		t.Fatalf("last_error = %#v, want empty when graph stats were intentionally skipped", got)
	}
	if got, want := resp["graph_stats_note"], "graph coverage stats skipped because content store coverage is available"; got != want {
		t.Fatalf("graph_stats_note = %#v, want %#v", got, want)
	}
	summary := querycontract.MapValue(resp, "summary")
	if got, want := summary["graph_stats_note"], "graph coverage stats skipped because content store coverage is available"; got != want {
		t.Fatalf("summary.graph_stats_note = %#v, want %#v", got, want)
	}

	unavailable := repositoryCoverageResponse(
		"repo-1",
		repositoryGraphCoverageStats{},
		querycontract.RepositoryContentCoverage{},
		"",
	)
	if got, want := unavailable["last_error"], "content store not available"; got != want {
		t.Fatalf("unavailable last_error = %#v, want %#v", got, want)
	}
	if _, present := unavailable["graph_stats_note"]; present {
		t.Fatalf("unavailable graph_stats_note present, want absent: %#v", unavailable["graph_stats_note"])
	}
}
