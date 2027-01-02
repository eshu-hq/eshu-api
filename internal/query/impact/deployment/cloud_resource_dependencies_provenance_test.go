// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deployment

import (
	"context"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

func TestLoadMaterializedServiceCloudResourceDependenciesProjectsRulePackProvenance(t *testing.T) {
	t.Parallel()

	reader := graph.FakeGraphReader{
		RunFn: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
			return []map[string]any{{
				"id":                "cr-1",
				"name":              "app-db",
				"kind":              "rds_instance",
				"evidence_source":   "reducer/rule-pack/rds_bind",
				"truth_level":       "derived",
				"rule_pack":         "rds_bind",
				"rule_pack_version": "1.1.0",
			}}, nil
		},
	}

	got, err := LoadMaterializedServiceCloudResourceDependencies(t.Context(), reader, "repo:1", "wl:1", 10)
	if err != nil {
		t.Fatalf("LoadMaterializedServiceCloudResourceDependencies() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1", len(got))
	}
	rp, ok := got[0]["rule_pack_provenance"].(map[string]any)
	if !ok || rp["name"] != "rds_bind" || rp["version"] != "1.1.0" || got[0]["truth_level"] != "derived" {
		t.Fatalf("unexpected dependency provenance: %+v", got[0])
	}
}
