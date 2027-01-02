// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package compare

import (
	"context"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/service"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func TestCompareEnvironmentSnapshotProjectsRulePackProvenance(t *testing.T) {
	t.Parallel()

	var capturedCypher string
	h := &Handler{
		Neo4j: graph.FakeGraphReader{
			RunSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
				return map[string]any{
					"id":          "wi-prod",
					"name":        "api-prod",
					"kind":        "Deployment",
					"environment": "prod",
					"workload_id": "wl-1",
				}, nil
			},
			RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
				capturedCypher = cypher
				return []map[string]any{{
					"id":                "cr-1",
					"name":              "orders-bucket",
					"environment":       "prod",
					"kind":              "s3_bucket",
					"provider":          "aws",
					"confidence":        0.95,
					"evidence_source":   "reducer/rule-pack/s3_logs_to",
					"truth_level":       "derived",
					"rule_pack":         "s3_logs_to",
					"rule_pack_version": "1.0.0",
				}}, nil
			},
		},
	}

	snap, _, err := h.environmentSnapshot(context.Background(), map[string]any{"id": "wl-1"}, "prod", service.QueryEvidence{}, 10, 0)
	if err != nil {
		t.Fatalf("environmentSnapshot() error = %v", err)
	}
	for _, col := range []string{"r.truth_level as truth_level", "r.rule_pack as rule_pack", "r.rule_pack_version as rule_pack_version"} {
		if !strings.Contains(capturedCypher, col) {
			t.Errorf("resourcesCypher missing %q", col)
		}
	}
	resources := compareMapSlice(snap, "cloud_resources")
	if len(resources) != 1 {
		t.Fatalf("expected 1 cloud resource, got %d", len(resources))
	}
	rp, ok := resources[0]["rule_pack_provenance"].(map[string]any)
	if !ok || rp["name"] != "s3_logs_to" || rp["version"] != "1.0.0" || resources[0]["truth_level"] != "derived" {
		t.Fatalf("unexpected cloud resource provenance: %+v", resources[0])
	}
}
