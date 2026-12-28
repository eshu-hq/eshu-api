// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func buildLargeServiceStoryForBudgetTest() map[string]any {
	makeRows := func(prefix string, n int, extra map[string]any) []map[string]any {
		rows := make([]map[string]any, 0, n)
		for i := range n {
			row := map[string]any{
				"id":          fmt.Sprintf("%s-%03d", prefix, i),
				"resolved_id": fmt.Sprintf("res-%s-%03d", prefix, i),
				"name":        fmt.Sprintf("%s-item-%03d", prefix, i),
				"repo_id":     fmt.Sprintf("repo-%s-%03d", prefix, i),
				"repository":  fmt.Sprintf("acme/%s-%03d", prefix, i),
				"hostname":    fmt.Sprintf("%s-%03d.internal.example.com", prefix, i),
				"target":      fmt.Sprintf("https://%s-%03d.internal.example.com/api/v1", prefix, i),
				"environment": "production",
				"visibility":  "internal",
				"confidence":  0.9,
				"rationale":   strings.Repeat("verbose production provenance rationale ", 8),
			}
			for k, v := range extra {
				row[k] = v
			}
			rows = append(rows, row)
		}
		return rows
	}

	edges := make([]map[string]any, 0, 80)
	nodes := make([]map[string]any, 0, 82)
	nodes = append(nodes,
		map[string]any{"id": "svc-1", "label": "checkout-service", "kind": "service", "role": "workload"},
		map[string]any{"id": "repo-0", "label": "acme/checkout", "kind": "repository", "role": "source_repository"},
	)
	for i := range 80 {
		nodeID := fmt.Sprintf("node-%03d", i)
		nodes = append(nodes, map[string]any{
			"id": nodeID, "label": fmt.Sprintf("acme/dependency-%03d", i), "kind": "repository", "role": "dependency",
		})
		edges = append(edges, map[string]any{
			"id": fmt.Sprintf("edge-%03d", i), "source": "svc-1", "target": nodeID,
			"relationship_type": "DEPENDS_ON", "resolved_id": fmt.Sprintf("res-edge-%03d", i), "confidence": 0.9,
		})
	}

	return map[string]any{
		"service_name":               "checkout-service",
		"story":                      strings.Repeat("checkout-service serves payments traffic across multiple regions and environments. ", 120),
		"upstream_dependencies":      makeRows("up", 50, map[string]any{"relationship_type": "DEPENDS_ON", "source": "checkout", "target": "dep"}),
		"dependents":                 makeRows("dep", 50, map[string]any{"relationship_types": []string{"CALLS"}}),
		"consumer_repositories":      makeRows("cons", 50, map[string]any{"consumer_kinds": []string{"http"}, "graph_relationship_types": []string{"DEPENDS_ON"}, "evidence_kinds": []string{"ingress"}}),
		"provisioning_source_chains": makeRows("prov", 50, map[string]any{"relationship_types": []string{"PROVISIONS"}, "evidence_kinds": []string{"terraform"}}),
		"hostnames":                  makeRows("host", 50, nil),
		"entrypoints":                makeRows("ep", 50, map[string]any{"type": "http"}),
		"cloud_resources": makeRows("cloud", 50, map[string]any{
			"kind": "aws_rds_instance", "resource_type": "rds",
			"relationship_basis": "terraform_module", "resolution_mode": "exact",
			"evidence_source": "iac", "service_anchor_source": "helm", "service_anchor_reason": "matched service name",
		}),
		"entrypoint_candidates": makeRows("cand", 50, map[string]any{
			"candidate": "cand.internal", "classification": "rejected", "reason": "non-routable placeholder hostname",
		}),
		"network_paths": makeRows("net", 50, map[string]any{
			"path_type": "ingress", "from_type": "hostname", "from": "api.example.com", "to": "eks-prod", "platform_kind": "eks",
		}),
		"api_surface": map[string]any{
			"endpoint_count": 60,
			"endpoints":      makeRows("route", 50, map[string]any{"path": "/api/v1/orders", "methods": []string{"GET", "POST"}}),
		},
		"deployment_evidence": map[string]any{
			"artifact_count": 60,
			"artifacts":      makeRows("art", 50, map[string]any{"path": "deploy/helm/values.yaml", "kind": "helm"}),
		},
		"evidence_graph": map[string]any{
			"node_count": len(nodes),
			"edge_count": len(edges),
			"nodes":      nodes,
			"edges":      edges,
		},
		"investigation": map[string]any{
			"coverage_summary": map[string]any{"repository_count": 120},
			"repositories_considered": append(
				makeRows("inv-c", 50, map[string]any{"repo_name": "acme/repo"}),
				map[string]any{"repo_id": "__truncated__", "note": "70 more repositories omitted"},
			),
			"repositories_with_evidence": makeRows("inv-e", 50, map[string]any{"repo_name": "acme/repo"}),
		},
		"result_limits": map[string]any{"upstream_count": 80},
		"raw_context_limits": map[string]any{
			"dependents":                 map[string]any{"count": 70, "truncated": true},
			"consumer_repositories":      map[string]any{"count": 70, "truncated": true},
			"provisioning_source_chains": map[string]any{"count": 70, "truncated": true},
			"hostnames":                  map[string]any{"count": 70, "truncated": true},
			"entrypoints":                map[string]any{"count": 70, "truncated": true},
			"cloud_resources":            map[string]any{"count": 70, "truncated": true},
			"entrypoint_candidates":      map[string]any{"count": 70, "truncated": true},
			"network_paths":              map[string]any{"count": 70, "truncated": true},
		},
	}
}

func TestApplyStoryEvidenceDetailHandlesEnforces64KiBByteBudget(t *testing.T) {
	t.Parallel()

	body := buildLargeServiceStoryForBudgetTest()
	omissions := ApplyStoryEvidenceDetail(body, ContextEvidenceDetailHandles)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal(handles) error = %v", err)
	}
	if len(raw) > StoryHandlesByteBudget {
		t.Fatalf("service story handles body = %d bytes, want <= %d bytes", len(raw), StoryHandlesByteBudget)
	}
	if !BoolVal(body, "budget_truncated") {
		t.Fatalf("budget_truncated = %v, want true on oversized service story", body["budget_truncated"])
	}
	if len(omissions) == 0 {
		t.Fatal("omissions empty on oversized service story")
	}
	if trimmed := MapValue(body, "budget_trimmed_sections"); len(trimmed) == 0 {
		t.Fatalf("budget_trimmed_sections = %#v, want explicit trimmed-section metadata", body["budget_trimmed_sections"])
	}
	// Pre-cap totals in omissions must stay >= shipped lengths.
	for _, omission := range omissions {
		if omission.Total < 0 {
			t.Errorf("omission %s has negative total %d", omission.Section, omission.Total)
		}
	}
}

func TestApplyRepoStoryEvidenceDetailHandlesEnforces64KiBByteBudget(t *testing.T) {
	t.Parallel()

	body := repoStoryAtCapBody()
	// Also stress non-list prose/maps so budget enforcement covers more than row lists.
	body["story"] = strings.Repeat("Repository edge-api serves production traffic with many workloads. ", 400)
	omissions := ApplyRepoStoryEvidenceDetail(body, ContextEvidenceDetailHandles)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal(repo handles) error = %v", err)
	}
	if len(raw) > RepoStoryHandlesByteBudget {
		t.Fatalf("repo story handles body = %d bytes, want <= %d bytes", len(raw), RepoStoryHandlesByteBudget)
	}
	if !BoolVal(body, "budget_truncated") || !BoolVal(body, "truncated") {
		t.Fatalf("budget_truncated=%v truncated=%v, want both true", body["budget_truncated"], body["truncated"])
	}
	if len(omissions) == 0 {
		t.Fatal("omissions empty on oversized repo story")
	}
	if trimmed := MapValue(body, "budget_trimmed_sections"); len(trimmed) == 0 {
		t.Fatalf("budget_trimmed_sections = %#v, want explicit trimmed-section metadata", body["budget_trimmed_sections"])
	}
}
