// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories flip sets (epic #69, repositories wave): one
// flipped-path set per landed leaf, plus the subtree twins.
// Extracted from api/repositories_compute_test.go to keep that
// file under the 500-line cap; the sets are read by the
// routed-forward matrix there.
// repositoriesL1FlippedPaths are the L1 PG legs: their
// shared-key class answers locally behind the flag, so the
// routed-forward matrix below skips them (their routing is
// pinned per leaf by the parity and zero suites).
var repositoriesL1FlippedPaths = map[string]bool{
	repositoriesListPath:      true,
	repositoriesFreshnessPath: true,
}

// repositoriesL2FlippedPaths are the L2 graph legs: the
// flipped branches route, skipped by the routed-forward
// matrix for the same reason (pinned per leaf instead).
var repositoriesL2FlippedPaths = map[string]bool{
	repositoriesBranchesPath: true,
}

// repositoriesL3FlippedPaths are the L3 content-A legs: the
// flipped by-language, by-language count (core v0.9.22),
// language-inventory, and tree routes, skipped by the routed-forward
// matrix for the same reason (pinned per leaf instead).
var repositoriesL3FlippedPaths = map[string]bool{
	repositoriesByLanguagePath:        true,
	repositoriesByLanguageCountPath:   true,
	repositoriesLanguageInventoryPath: true,
	repositoriesTreePath:              true,
}

// repositoriesL4FlippedPaths are the L4 content-B legs: the
// flipped content, coverage, and stats routes, skipped by the
// routed-forward matrix for the same reason (pinned per leaf
// instead).
var repositoriesL4FlippedPaths = map[string]bool{
	repositoriesContentPath:  true,
	repositoriesCoveragePath: true,
	repositoriesStatsPath:    true,
}

// repositoriesL5FlippedPaths are the L5 mixed leg: the flipped
// context route, skipped by the routed-forward matrix for the
// same reason (pinned per leaf instead).
var repositoriesL5FlippedPaths = map[string]bool{
	repositoriesContextPath: true,
}

// repositoriesL1LocalSubtreeTwins are the two d4SlashSkip
// spellings whose slash form rides the parent list-subtree
// registration (no exact twin is mounted): behind the flag they
// reach the flipped list terminal and answer the library, never
// core. Their equality is pinned per leaf by the parity suite.
var repositoriesL1LocalSubtreeTwins = map[string]bool{
	"/api/v0/repositories/by-language/":        true,
	"/api/v0/repositories/language-inventory/": true,
}
