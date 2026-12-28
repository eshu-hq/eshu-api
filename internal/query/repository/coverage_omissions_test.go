// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestRepositoryCoverageSkippedGraphIsContentOnlyNotGraphUnavailable proves
// #13451: intentionally skipping expensive Neo4j graph coverage stats when
// Postgres content-store coverage is available must report completeness_state
// "content_only" and graph_stats_skipped=true, never falsely claiming
// "graph_unavailable". Genuine unskipped graph unavailability stays
// "graph_unavailable".
func TestRepositoryCoverageSkippedGraphIsContentOnlyNotGraphUnavailable(t *testing.T) {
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

	skippedResp := repositoryCoverageResponse(
		"repo-1",
		repositoryGraphCoverageStats{Skipped: true},
		contentCov,
		"graph coverage stats skipped because content store coverage is available",
	)
	if got := skippedResp["completeness_state"]; got != "content_only" {
		t.Fatalf("completeness_state = %#v, want %q", got, "content_only")
	}
	if got := skippedResp["graph_stats_skipped"]; got != true {
		t.Fatalf("graph_stats_skipped = %#v, want true", got)
	}
	summary := querycontract.MapValue(skippedResp, "summary")
	if got := summary["completeness_state"]; got != "content_only" {
		t.Fatalf("summary.completeness_state = %#v, want %q", got, "content_only")
	}
	if got := summary["graph_stats_skipped"]; got != true {
		t.Fatalf("summary.graph_stats_skipped = %#v, want true", got)
	}

	// Unskipped missing graph still reports graph_unavailable.
	unavailableResp := repositoryCoverageResponse(
		"repo-1",
		repositoryGraphCoverageStats{Available: false, Skipped: false},
		contentCov,
		"",
	)
	if got := unavailableResp["completeness_state"]; got != "graph_unavailable" {
		t.Fatalf("unskipped completeness_state = %#v, want %q", got, "graph_unavailable")
	}
	if got := unavailableResp["graph_stats_skipped"]; got != false {
		t.Fatalf("unskipped graph_stats_skipped = %#v, want false", got)
	}
}

// TestRepositoryCoverageSurfacesUnsupportedVueAndUnknownFiles proves #13448:
// repositories containing unsupported/unparsed language files (such as .vue
// or unknown/empty language buckets in content_files) surface explicit
// unsupported_files and omissions metadata instead of silently appearing fully
// parsed.
func TestRepositoryCoverageSurfacesUnsupportedVueAndUnknownFiles(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 11, 12, 0, 0, 0, time.UTC)
	resp := repositoryCoverageResponse(
		"repo-vue",
		repositoryGraphCoverageStats{Skipped: true},
		querycontract.RepositoryContentCoverage{
			Available:       true,
			FileCount:       63,
			EntityCount:     180,
			FileIndexedAt:   now,
			EntityIndexedAt: now,
			Languages: []querycontract.RepositoryLanguageCount{
				{Language: "javascript", FileCount: 40},
				{Language: "vue", FileCount: 18},
				{Language: "unknown", FileCount: 5},
			},
		},
		"graph coverage stats skipped because content store coverage is available",
	)

	unsupported := querycontract.MapValue(resp, "unsupported_files")
	if got, want := querycontract.IntVal(unsupported, "file_count"), 23; got != want {
		t.Fatalf("unsupported_files.file_count = %d, want %d; resp=%#v", got, want, resp)
	}
	omissions := querycontract.MapSliceValue(resp, "omissions")
	if len(omissions) == 0 {
		t.Fatalf("omissions empty, want unsupported-language omission metadata; resp=%#v", resp)
	}
	summary := querycontract.MapValue(resp, "summary")
	if got, want := querycontract.IntVal(summary, "unsupported_file_count"), 23; got != want {
		t.Fatalf("summary.unsupported_file_count = %d, want %d", got, want)
	}

	// Clean Go-only repository with parsed entities emits no unsupported_files or omissions.
	cleanResp := repositoryCoverageResponse(
		"repo-go",
		repositoryGraphCoverageStats{Skipped: true},
		querycontract.RepositoryContentCoverage{
			Available:       true,
			FileCount:       10,
			EntityCount:     50,
			FileIndexedAt:   now,
			EntityIndexedAt: now,
			Languages:       []querycontract.RepositoryLanguageCount{{Language: "go", FileCount: 10}},
		},
		"graph coverage stats skipped because content store coverage is available",
	)
	if _, exists := cleanResp["unsupported_files"]; exists {
		t.Fatalf("clean repo should not emit unsupported_files: %#v", cleanResp["unsupported_files"])
	}
	if _, exists := cleanResp["omissions"]; exists {
		t.Fatalf("clean repo should not emit omissions: %#v", cleanResp["omissions"])
	}

	// Blank stored language ("") is surfaced in unsupported_files without
	// folding the raw "" language bucket into "unknown".
	blankResp := repositoryCoverageResponse(
		"repo-blank",
		repositoryGraphCoverageStats{Skipped: true},
		querycontract.RepositoryContentCoverage{
			Available:       true,
			FileCount:       6,
			EntityCount:     10,
			FileIndexedAt:   now,
			EntityIndexedAt: now,
			Languages: []querycontract.RepositoryLanguageCount{
				{Language: "go", FileCount: 2},
				{Language: "", FileCount: 4},
			},
		},
		"graph coverage stats skipped because content store coverage is available",
	)
	blankUnsupported := querycontract.MapValue(blankResp, "unsupported_files")
	if got, want := querycontract.IntVal(blankUnsupported, "file_count"), 4; got != want {
		t.Fatalf("blank unsupported_files.file_count = %d, want %d", got, want)
	}
	blankLangs := querycontract.MapSliceValue(blankUnsupported, "languages")
	if len(blankLangs) != 1 || querycontract.StringVal(blankLangs[0], "language") != "" {
		t.Fatalf("blank unsupported_files.languages = %#v, want single empty-string language entry", blankLangs)
	}

	// Files indexed with 0 parsed entities emit a no_parsed_entities omission.
	zeroEntitiesResp := repositoryCoverageResponse(
		"repo-zero-entities",
		repositoryGraphCoverageStats{Skipped: true},
		querycontract.RepositoryContentCoverage{
			Available:       true,
			FileCount:       12,
			EntityCount:     0,
			FileIndexedAt:   now,
			EntityIndexedAt: now,
			Languages:       []querycontract.RepositoryLanguageCount{{Language: "javascript", FileCount: 12}},
		},
		"graph coverage stats skipped because content store coverage is available",
	)
	zeroOmissions := querycontract.MapSliceValue(zeroEntitiesResp, "omissions")
	if len(zeroOmissions) != 1 || querycontract.StringVal(zeroOmissions[0], "reason") != "no_parsed_entities" {
		t.Fatalf("zero-entity omissions = %#v, want no_parsed_entities", zeroOmissions)
	}
}
