// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entity

import "testing"

func TestPlatformTopologyEdgeProjectsRulePackProvenance(t *testing.T) {
	t.Parallel()

	edge := directPlatformTopologyEdge(map[string]any{
		"instance_id":   "wi-1",
		"platform_id":   "plat-1",
		"platform_name": "eks-prod",
		"platform_edge": map[string]any{
			"confidence":        0.95,
			"reason":            "matched by rule pack",
			"evidence_source":   "reducer/rule-pack/k8s_platform",
			"truth_level":       "derived",
			"rule_pack":         "k8s_platform",
			"rule_pack_version": "1.3.0",
		},
	})
	if edge["evidence_source"] != "reducer/rule-pack/k8s_platform" ||
		edge["truth_level"] != "derived" ||
		edge["rule_pack"] != "k8s_platform" ||
		edge["rule_pack_version"] != "1.3.0" {
		t.Fatalf("unexpected flat provenance on topology edge: %+v", edge)
	}
	rp, ok := edge["rule_pack_provenance"].(map[string]any)
	if !ok || rp["name"] != "k8s_platform" || rp["version"] != "1.3.0" || rp["truth_level"] != "derived" {
		t.Fatalf("unexpected rule_pack_provenance: %+v", edge["rule_pack_provenance"])
	}
}
