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

// TestRepositoryCoverageMixedZeroEntitiesAndDuplicateUnsupportedBuckets proves
// F7:
//   - Mixed repos (supported + unsupported files) with 0 parsed entities emit
//     BOTH unsupported_or_unparsed_languages AND no_parsed_entities.
//   - 100%-unsupported repos with 0 parsed entities emit ONLY
//     unsupported_or_unparsed_languages.
//   - Mixed-case/whitespace duplicate unsupported buckets aggregate cleanly
//     while preserving the raw "" key for blank buckets.
func TestRepositoryCoverageMixedZeroEntitiesAndDuplicateUnsupportedBuckets(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 11, 12, 0, 0, 0, time.UTC)

	// 1. Mixed repo with 0 parsed entities emits both omissions.
	mixedResp := repositoryCoverageResponse(
		"repo-mixed-zero",
		repositoryGraphCoverageStats{Skipped: true},
		querycontract.RepositoryContentCoverage{
			Available:       true,
			FileCount:       15,
			EntityCount:     0,
			FileIndexedAt:   now,
			EntityIndexedAt: now,
			Languages: []querycontract.RepositoryLanguageCount{
				{Language: "go", FileCount: 10},
				{Language: "vue", FileCount: 5},
			},
		},
		"graph coverage stats skipped because content store coverage is available",
	)
	mixedOmissions := querycontract.MapSliceValue(mixedResp, "omissions")
	reasons := map[string]bool{}
	for _, o := range mixedOmissions {
		reasons[querycontract.StringVal(o, "reason")] = true
	}
	if !reasons["unsupported_or_unparsed_languages"] || !reasons["no_parsed_entities"] {
		t.Fatalf("mixed 0-entity repo omissions = %#v, want both unsupported_or_unparsed_languages and no_parsed_entities", mixedOmissions)
	}

	// 2. 100%-unsupported repo with 0 parsed entities emits ONLY unsupported_or_unparsed_languages.
	allUnsupportedResp := repositoryCoverageResponse(
		"repo-all-unsupported",
		repositoryGraphCoverageStats{Skipped: true},
		querycontract.RepositoryContentCoverage{
			Available:       true,
			FileCount:       8,
			EntityCount:     0,
			FileIndexedAt:   now,
			EntityIndexedAt: now,
			Languages: []querycontract.RepositoryLanguageCount{
				{Language: "vue", FileCount: 5},
				{Language: "unknown", FileCount: 3},
			},
		},
		"graph coverage stats skipped because content store coverage is available",
	)
	allUnsupportedOmissions := querycontract.MapSliceValue(allUnsupportedResp, "omissions")
	if len(allUnsupportedOmissions) != 1 || querycontract.StringVal(allUnsupportedOmissions[0], "reason") != "unsupported_or_unparsed_languages" {
		t.Fatalf("100%%-unsupported repo omissions = %#v, want only unsupported_or_unparsed_languages", allUnsupportedOmissions)
	}

	// 3. Mixed-case and whitespace duplicate unsupported buckets aggregate without duplicates.
	dupResp := repositoryCoverageResponse(
		"repo-dup-unsupported",
		repositoryGraphCoverageStats{Skipped: true},
		querycontract.RepositoryContentCoverage{
			Available:       true,
			FileCount:       14,
			EntityCount:     20,
			FileIndexedAt:   now,
			EntityIndexedAt: now,
			Languages: []querycontract.RepositoryLanguageCount{
				{Language: "go", FileCount: 4},
				{Language: "Vue", FileCount: 3},
				{Language: " vue ", FileCount: 2},
				{Language: "", FileCount: 4},
				{Language: "   ", FileCount: 1},
			},
		},
		"graph coverage stats skipped because content store coverage is available",
	)
	dupUnsupported := querycontract.MapValue(dupResp, "unsupported_files")
	if got := querycontract.IntVal(dupUnsupported, "file_count"); got != 10 {
		t.Fatalf("dup unsupported_files.file_count = %d, want 10", got)
	}
	dupLangs := querycontract.MapSliceValue(dupUnsupported, "languages")
	if len(dupLangs) != 2 {
		t.Fatalf("dup unsupported_files.languages = %#v, want 2 aggregated entries (\"\" and \"vue\")", dupLangs)
	}
	gotByLang := map[string]int{}
	for _, entry := range dupLangs {
		gotByLang[querycontract.StringVal(entry, "language")] = querycontract.IntVal(entry, "file_count")
	}
	if gotByLang[""] != 5 || gotByLang["vue"] != 5 {
		t.Fatalf("aggregated unsupported languages = %#v, want {\"\":5, \"vue\":5}", gotByLang)
	}
	dupOmissions := querycontract.MapSliceValue(dupResp, "omissions")
	if len(dupOmissions) != 1 {
		t.Fatalf("dup omissions = %#v, want 1 omission", dupOmissions)
	}
	omissionLangs := querycontract.StringSliceVal(dupOmissions[0], "languages")
	if len(omissionLangs) != 2 || omissionLangs[0] != "(unclassified)" || omissionLangs[1] != "vue" {
		t.Fatalf("omission languages = %#v, want [\"(unclassified)\", \"vue\"]", omissionLangs)
	}
}
