// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package readmodel

import (
	"strings"
	"testing"
)

// TestDependabotPostureQueryJoinsActiveGenerationBeforeRanking pins the #930
// fix for the slow supply_chain_posture section: the candidate scan used to
// read a repository's reconciliation rows from EVERY retained generation,
// materialize them, and only then drop the superseded ones. The active
// scope/generation join now lives inside candidate_facts, so superseded
// history is never materialized or ranked.
func TestDependabotPostureQueryJoinsActiveGenerationBeforeRanking(t *testing.T) {
	t.Parallel()

	query, _ := buildDependabotPostureQuery("repository:r_1", Grant{})
	candidateStart := strings.Index(query, "candidate_facts AS MATERIALIZED (")
	candidateEnd := strings.Index(query, "current_alerts AS (")
	if candidateStart < 0 || candidateEnd < candidateStart {
		t.Fatalf("query lost its candidate_facts/current_alerts shape:\n%s", query)
	}
	candidate := query[candidateStart:candidateEnd]
	for _, want := range []string{
		"JOIN ingestion_scopes AS scope",
		"scope.active_generation_id = fact.generation_id",
		"JOIN scope_generations AS generation",
		"generation.status = 'active'",
	} {
		if !strings.Contains(candidate, want) {
			t.Fatalf("candidate_facts is missing %q; the active-generation join must precede ranking:\n%s", want, candidate)
		}
	}
	ranked := query[candidateEnd:]
	if strings.Contains(ranked, "JOIN ingestion_scopes") || strings.Contains(ranked, "JOIN scope_generations") {
		t.Fatalf("current_alerts still joins scopes after ranking; the join belongs in candidate_facts:\n%s", ranked)
	}
}
