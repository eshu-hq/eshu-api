// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package story

import (
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codemodel"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestGraphCypherProjectsRulePackProvenanceColumns(t *testing.T) {
	t.Parallel()

	req := codemodel.RelationshipStoryRequest{
		EntityID:         "entity:1",
		RelationshipType: "CALLS",
	}
	for _, direction := range []string{"incoming", "outgoing"} {
		cypher, _ := GraphCypher(req, nil, direction, querycontract.RepositoryAccessFilter{AllScopes: true})
		for _, col := range []string{
			"rel.evidence_source as evidence_source",
			"rel.truth_level as truth_level",
			"rel.rule_pack as rule_pack",
			"rel.rule_pack_version as rule_pack_version",
		} {
			if !strings.Contains(cypher, col) {
				t.Errorf("%s GraphCypher missing %q", direction, col)
			}
		}
	}
}

func TestRowsWithHandlesAttachesRulePackAndDropsBlankLegacyKeys(t *testing.T) {
	t.Parallel()

	rows := RowsWithHandles([]map[string]any{
		{
			"source_id":         "fn:1",
			"target_id":         "fn:2",
			"confidence":        0.95,
			"evidence_source":   "reducer/rule-pack/demo",
			"truth_level":       "derived",
			"rule_pack":         "demo",
			"rule_pack_version": "1.0.0",
		},
		{
			"source_id":         "fn:3",
			"target_id":         "fn:4",
			"truth_level":       nil,
			"rule_pack":         "",
			"rule_pack_version": "   ",
		},
	})
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(rows))
	}
	prov, _ := rows[0]["provenance"].(map[string]any)
	rp, _ := prov["rule_pack"].(map[string]any)
	if rp["name"] != "demo" || rp["version"] != "1.0.0" {
		t.Fatalf("expected provenance.rule_pack on rule-pack edge, got %+v", prov)
	}
	for _, dropped := range []string{"truth_level", "rule_pack", "rule_pack_version"} {
		if _, exists := rows[1][dropped]; exists {
			t.Errorf("legacy row should drop empty %q, got %+v", dropped, rows[1])
		}
	}
}
