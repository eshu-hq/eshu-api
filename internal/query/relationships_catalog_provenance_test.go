// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestRelationshipsCatalogAndCloudResourceCypherProjectRulePackProvenance(t *testing.T) {
	t.Parallel()

	access := querycontract.RepositoryAccessFilter{AllScopes: true}

	// Single-anchor and multi-anchor (DEPENDS_ON) catalog edge queries.
	for _, verb := range []string{"CALLS", "DEPENDS_ON"} {
		entry, ok := resolveRelationshipVerbEntry(verb)
		if !ok {
			t.Fatalf("verb %q not found", verb)
		}
		cypher := relationshipEdgesCypher(entry, access)
		for _, col := range []string{
			"r.evidence_source AS evidence_source",
			"r.truth_level AS truth_level",
			"r.rule_pack AS rule_pack",
			"r.rule_pack_version AS rule_pack_version",
		} {
			if !strings.Contains(cypher, col) {
				t.Errorf("verb %s Cypher missing %q", verb, col)
			}
		}
	}

	edge := relationshipEdgeFromRow(map[string]any{
		"source_id":         "s1",
		"source_name":       "src",
		"target_id":         "t1",
		"target_name":       "dst",
		"evidence_source":   "reducer/rule-pack/ec2_uses_profile",
		"truth_level":       "derived",
		"rule_pack":         "ec2_uses_profile",
		"rule_pack_version": "1.0.0",
	})
	if edge.RulePack != "ec2_uses_profile" || edge.RulePackVersion != "1.0.0" ||
		edge.TruthLevel != "derived" || edge.EvidenceSource != "reducer/rule-pack/ec2_uses_profile" {
		t.Fatalf("edge flat provenance = %+v", edge)
	}
	if edge.RulePackProvenance == nil || edge.RulePackProvenance.Name != "ec2_uses_profile" || edge.RulePackProvenance.Version != "1.0.0" {
		t.Fatalf("edge.RulePackProvenance = %+v", edge.RulePackProvenance)
	}

	// Cloud resource 1-hop relationship traversal query + attribute decoder.
	cloudCypher, _ := buildCloudResourceRelationshipsQuery("uid-1", cloudResourceRelFilter{
		ID:        "uid-1",
		Direction: cloudResourceRelDirectionBoth,
		Limit:     10,
	}, nil, access)
	for _, col := range []string{
		"coalesce(r.evidence_source, '') AS evidence_source",
		"coalesce(r.truth_level, '') AS truth_level",
		"coalesce(r.rule_pack, '') AS rule_pack",
		"coalesce(r.rule_pack_version, '') AS rule_pack_version",
	} {
		if !strings.Contains(cloudCypher, col) {
			t.Errorf("cloud resource relationships Cypher missing %q", col)
		}
	}
	attrs := extractAllowlistedRelEdgeAttrs(map[string]any{
		"evidence_source":   "reducer/rule-pack/s3_logs_to",
		"truth_level":       "derived",
		"rule_pack":         "s3_logs_to",
		"rule_pack_version": "2.0.0",
	})
	rp, ok := attrs["rule_pack_provenance"].(map[string]any)
	if !ok || rp["name"] != "s3_logs_to" || rp["version"] != "2.0.0" || attrs["truth_level"] != "derived" {
		t.Fatalf("unexpected cloud resource edge attrs: %+v", attrs)
	}
}
