// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codemodel

import "testing"

func TestRelationshipStoryProvenanceProjectsRulePackFields(t *testing.T) {
	t.Parallel()

	row := map[string]any{
		"type":              "USES_PROFILE",
		"confidence":        0.95,
		"evidence_source":   "reducer/rule-pack/ec2_uses_profile",
		"truth_level":       "derived",
		"rule_pack":         "ec2_uses_profile",
		"rule_pack_version": "1.2.0",
		"pack_digest":       "sha256:deadbeef",
		"matched_rules":     []string{"admit-ec2-uses-profile"},
	}

	got := RelationshipStoryProvenance(row)
	if got["source_family"] != relationshipStoryProvenanceCorrelationEdge {
		t.Fatalf("source_family = %v, want %s", got["source_family"], relationshipStoryProvenanceCorrelationEdge)
	}
	if got["truth_state"] != relationshipStoryTruthDerived {
		t.Fatalf("truth_state = %v, want derived", got["truth_state"])
	}
	rp, ok := got["rule_pack"].(map[string]any)
	if !ok {
		t.Fatalf("provenance.rule_pack missing: %+v", got)
	}
	if rp["name"] != "ec2_uses_profile" || rp["version"] != "1.2.0" || rp["truth_level"] != "derived" ||
		rp["evidence_source"] != "reducer/rule-pack/ec2_uses_profile" || rp["pack_digest"] != "sha256:deadbeef" {
		t.Fatalf("unexpected provenance.rule_pack: %+v", rp)
	}

	// Heuristic truth_level maps to heuristic truth_state.
	heur := RelationshipStoryProvenance(map[string]any{
		"confidence":  0.6,
		"rule_pack":   "heuristic_pack",
		"truth_level": "heuristic",
	})
	if heur["truth_state"] != relationshipStoryTruthHeuristic {
		t.Fatalf("heuristic truth_state = %v, want heuristic", heur["truth_state"])
	}

	// Legacy row without rule_pack omits provenance.rule_pack.
	legacy := RelationshipStoryProvenance(map[string]any{
		"confidence":        0.9,
		"resolution_method": "scip",
	})
	if _, hasRP := legacy["rule_pack"]; hasRP {
		t.Fatalf("legacy provenance unexpectedly carried rule_pack: %+v", legacy)
	}
}
