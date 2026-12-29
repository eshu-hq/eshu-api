// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package advisory

import (
	"strings"
	"testing"
)

// cteBlock returns the text of the named top-level CTE in query: from its
// "name AS" header up to the next top-level ",\nname2 AS" header. It fails
// the test when the CTE is absent so a rename cannot silently weaken a
// shape assertion.
func cteBlock(t *testing.T, query, name, next string) string {
	t.Helper()
	start := strings.Index(query, name+" AS")
	if start < 0 {
		t.Fatalf("query has no %q CTE", name)
	}
	end := strings.Index(query[start:], "\n"+next+" AS")
	if end < 0 {
		t.Fatalf("query has no %q CTE after %q", next, name)
	}
	return query[start : start+end]
}

// TestEvidenceQueryNeverRanksTheWholeGHSACorpus pins eshu-hq/eshu-api#930:
// the evidence read used to splice the catalog's corpus-wide ghsa_newest_copy
// CTE ahead of every other CTE, so each request ranked every active GHSA
// vulnerability.cve fact (DISTINCT ON plus a correlated EXISTS per advisory)
// before it looked at the one advisory asked for, and hit the 10s Postgres
// deadline. The winners must instead be elected only among the copies of
// advisories the seed and matched candidate rows name, reached through the
// payload-leading lookup indexes.
func TestEvidenceQueryNeverRanksTheWholeGHSACorpus(t *testing.T) {
	t.Parallel()

	if strings.Contains(ListEvidenceQuery, "ghsa_newest_copy AS (") {
		t.Fatal("ListEvidenceQuery still carries the corpus-wide ghsa_newest_copy CTE")
	}
	for _, tc := range []struct{ winners, candidates, next string }{
		{"ghsa_seed_newest_copy", "seed_candidates", "seed"},
		{"ghsa_matched_newest_copy", "matched_candidates", "matched_facts"},
	} {
		if !strings.Contains(ListEvidenceQuery, tc.winners+" AS (") {
			t.Errorf("ListEvidenceQuery missing scoped winners CTE %q", tc.winners)
			continue
		}
		block := cteBlock(t, ListEvidenceQuery, tc.winners+"_ids", tc.next)
		for _, want := range []string{
			"FROM " + tc.candidates + " AS fact",
			"SELECT DISTINCT ON (ranked.advisory_norm)",
			"modified_ts DESC NULLS LAST",
			"payload->>'advisory_id' = lookup.value",
			"payload->>'ghsa_id' = lookup.value",
			"payload->>'cve_id' = lookup.value",
			"ranked.advisory_norm IN (SELECT advisory_norm FROM " + tc.winners + "_norms)",
		} {
			if !strings.Contains(block, want) {
				t.Errorf("%s block missing %q", tc.winners, want)
			}
		}
		// winner_has_package must stay one correlated probe per winner: an
		// unpinned EXISTS is rewritten into a hashed sub-plan that reads every
		// active affected_package fact in the corpus (#930).
		if !strings.Contains(block, "OFFSET 0\n        ) AS winner_has_package") {
			t.Errorf("%s winner_has_package probe is not pinned with OFFSET 0", tc.winners)
		}
		// Every read of fact_records in the scoped election is one of the
		// indexed lookup legs or the winner's own package probe; none is an
		// unanchored scan of the corpus.
		const lookupLegs = 3
		if got := strings.Count(block, "= lookup.value"); got != lookupLegs {
			t.Errorf("%s indexed lookup legs = %d, want %d", tc.winners, got, lookupLegs)
		}
		if got, want := strings.Count(block, "FROM fact_records AS fact"), lookupLegs; got != want {
			t.Errorf("%s reads fact_records %d times outside lookup legs, want %d", tc.winners, got, want)
		}
	}
	// The seed and matched reads must each consult their own scoped winners.
	if !strings.Contains(ListEvidenceQuery, "FROM ghsa_seed_newest_copy AS w") ||
		!strings.Contains(ListEvidenceQuery, "FROM ghsa_matched_newest_copy AS w") {
		t.Error("keep predicates do not read the scoped winners CTEs")
	}
}

// TestCatalogQueriesKeepTheCorpusWideGHSAElection documents that the catalog
// (which enumerates every advisory by design) keeps the corpus-wide election:
// only the evidence read, which is anchored on named advisories, is scoped.
func TestCatalogQueriesKeepTheCorpusWideGHSAElection(t *testing.T) {
	t.Parallel()

	for name, query := range map[string]string{
		"ListCatalogQuery":         ListCatalogQuery,
		"ListCatalogFilteredQuery": ListCatalogFilteredQuery,
	} {
		if !strings.Contains(query, "ghsa_newest_copy AS (") {
			t.Errorf("%s lost its corpus-wide ghsa_newest_copy CTE", name)
		}
	}
}
