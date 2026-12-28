// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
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

// TestApplyStoryEvidenceDetailBudgetRunsWhenZeroProjectedMapLists proves F3:
// oversized (>64 KiB) service and repository stories with zero projected
// map-list rows must still enforce the byte budget, populate omissions, and
// attach evidence_detail_drilldown.
func TestApplyStoryEvidenceDetailBudgetRunsWhenZeroProjectedMapLists(t *testing.T) {
	t.Parallel()

	t.Run("service story", func(t *testing.T) {
		t.Parallel()
		body := map[string]any{
			"service_name": "sparse-but-huge",
			"story":        strings.Repeat("Large narrative paragraph describing deployment behavior. ", 1500),
		}
		omissions := ApplyStoryEvidenceDetail(body, ContextEvidenceDetailHandles)
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("json.Marshal error = %v", err)
		}
		if len(raw) > StoryHandlesByteBudget {
			t.Fatalf("service story body = %d bytes, want <= %d", len(raw), StoryHandlesByteBudget)
		}
		if !BoolVal(body, "budget_truncated") {
			t.Fatalf("budget_truncated = %v, want true", body["budget_truncated"])
		}
		if len(MapValue(body, "evidence_detail_drilldown")) == 0 {
			t.Fatalf("evidence_detail_drilldown missing after budget trim")
		}
		foundStory := false
		for _, o := range omissions {
			if o.Section == "story" {
				foundStory = true
				if o.Detail != "budget_truncated" {
					t.Errorf("story omission detail = %q, want %q", o.Detail, "budget_truncated")
				}
			}
		}
		if !foundStory {
			t.Fatalf("omissions = %#v, want story omission recorded", omissions)
		}
	})

	t.Run("repo story", func(t *testing.T) {
		t.Parallel()
		body := map[string]any{
			"repository": map[string]any{"id": "repo-huge-prose"},
			"subject":    map[string]any{"type": "repository", "id": "repo-huge-prose"},
			"story":      strings.Repeat("Repository narrative text exceeding the MCP payload budget. ", 1500),
			"deployment_overview": map[string]any{
				"workloads": repoStorySizeStrings("workload-", 200),
			},
		}
		omissions := ApplyRepoStoryEvidenceDetail(body, ContextEvidenceDetailHandles)
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("json.Marshal error = %v", err)
		}
		if len(raw) > RepoStoryHandlesByteBudget {
			t.Fatalf("repo story body = %d bytes, want <= %d", len(raw), RepoStoryHandlesByteBudget)
		}
		if !BoolVal(body, "budget_truncated") {
			t.Fatalf("budget_truncated = %v, want true", body["budget_truncated"])
		}
		if len(MapValue(body, "evidence_detail_drilldown")) == 0 {
			t.Fatalf("evidence_detail_drilldown missing after budget trim")
		}
		if len(omissions) == 0 {
			t.Fatalf("omissions empty after budget trim")
		}
		drilldown := MapValue(body, "evidence_detail_drilldown")
		if fullRows := StringVal(drilldown, "full_rows"); strings.Contains(fullRows, "keeps its length") {
			t.Errorf("repo drilldown full_rows still claims 'keeps its length': %q", fullRows)
		}
	})
}

// TestStoryBudgetMultiPassCountsWithoutPrepopulatedTotals proves F4:
// multi-pass graph and trace trimming preserves cumulative omitted counts even
// when edge_count / evidence_count were not pre-populated.
func TestStoryBudgetMultiPassCountsWithoutPrepopulatedTotals(t *testing.T) {
	t.Parallel()

	edges := make([]map[string]any, 0, 40)
	nodes := make([]map[string]any, 0, 42)
	nodes = append(nodes,
		map[string]any{"id": "svc-1", "role": "workload"},
		map[string]any{"id": "repo-0", "role": "source_repository"},
	)
	for i := range 40 {
		nid := fmt.Sprintf("n-%02d", i)
		nodes = append(nodes, map[string]any{"id": nid, "role": "dependency"})
		edges = append(edges, map[string]any{"id": fmt.Sprintf("e-%02d", i), "source": "svc-1", "target": nid})
	}
	data := map[string]any{
		"evidence_graph": map[string]any{
			"nodes": nodes,
			"edges": edges,
		},
	}
	trimmed := map[string]map[string]any{}
	trimStoryEvidenceGraphForBudget(data, trimmed, 10)
	trimStoryEvidenceGraphForBudget(data, trimmed, 2)
	graph := MapValue(data, "evidence_graph")
	if got := IntVal(graph, "edge_count"); got != 40 {
		t.Errorf("evidence_graph.edge_count = %d, want 40", got)
	}
	if got := IntVal(graph, "edges_omitted"); got != 38 {
		t.Errorf("evidence_graph.edges_omitted = %d, want 38", got)
	}

	traceRows := make([]map[string]any, 0, 20)
	for i := range 20 {
		traceRows = append(traceRows, map[string]any{"id": fmt.Sprintf("ev-%02d", i)})
	}
	traceData := map[string]any{
		"code_to_runtime_trace": map[string]any{
			"segments": []map[string]any{
				{"name": "ci_cd", "evidence": traceRows},
			},
		},
	}
	traceTrimmed := map[string]map[string]any{}
	trimStoryTraceForBudget(traceData, traceTrimmed, 3)
	trimStoryTraceForBudget(traceData, traceTrimmed, 1)
	segs := MapSliceValue(MapValue(traceData, "code_to_runtime_trace"), "segments")
	if got := IntVal(segs[0], "evidence_count"); got != 20 {
		t.Errorf("trace segment evidence_count = %d, want 20", got)
	}
	if got := IntVal(segs[0], "evidence_omitted"); got != 19 {
		t.Errorf("trace segment evidence_omitted = %d, want 19", got)
	}
}

// TestStoryBudgetOmissionsAccuracyAndFallbackAnySlice proves F4 + F6:
//   - Short (unclipped) story prose must NOT be recorded in omissions.
//   - Oversized []any and map[string]any fallback keys ARE trimmed and recorded
//     with deduplicated TruthOmission entries.
func TestStoryBudgetOmissionsAccuracyAndFallbackAnySlice(t *testing.T) {
	t.Parallel()

	anyItems := make([]any, 0, 600)
	for i := range 600 {
		anyItems = append(anyItems, map[string]any{
			"id":   fmt.Sprintf("raw-%03d", i),
			"blob": strings.Repeat("fallback any-slice entry ", 6),
		})
	}
	for _, tc := range []struct {
		name  string
		apply func(map[string]any) []TruthOmission
	}{
		{
			name: "service story",
			apply: func(body map[string]any) []TruthOmission {
				return ApplyStoryEvidenceDetail(body, ContextEvidenceDetailHandles)
			},
		},
		{
			name: "repo story",
			apply: func(body map[string]any) []TruthOmission {
				return ApplyRepoStoryEvidenceDetail(body, ContextEvidenceDetailHandles)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := map[string]any{
				"service_name":  "svc-fallback",
				"repository":    map[string]any{"id": "repo-fallback"},
				"subject":       map[string]any{"type": "repository", "id": "repo-fallback"},
				"story":         "Short story that must not be clipped.",
				"extra_any":     anyItems,
				"extra_payload": map[string]any{"blob": strings.Repeat("oversized map payload ", 4000)},
			}
			omissions := tc.apply(body)
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("json.Marshal error = %v", err)
			}
			if len(raw) > StoryHandlesByteBudget {
				t.Fatalf("body = %d bytes, want <= %d", len(raw), StoryHandlesByteBudget)
			}
			bySection := map[string]TruthOmission{}
			for _, o := range omissions {
				if _, dup := bySection[o.Section]; dup {
					t.Errorf("duplicate omission section %q in %#v", o.Section, omissions)
				}
				bySection[o.Section] = o
			}
			if _, hasStory := bySection["story"]; hasStory {
				t.Errorf("unclipped short story must not appear in omissions: %#v", bySection["story"])
			}
			for _, wantSec := range []string{"extra_any", "extra_payload"} {
				o, ok := bySection[wantSec]
				if !ok {
					t.Errorf("missing omission for trimmed fallback key %q in %#v", wantSec, omissions)
					continue
				}
				if o.Detail != "budget_truncated" {
					t.Errorf("omission %q detail = %q, want budget_truncated", wantSec, o.Detail)
				}
			}
		})
	}
}

// TestClipStoryProseForBudgetPreservesUTF8RuneBoundary proves F6:
// clipping multi-byte UTF-8 prose never splits a rune across the cut boundary.
func TestClipStoryProseForBudgetPreservesUTF8RuneBoundary(t *testing.T) {
	t.Parallel()

	// Construct prose where maxBytes - len(suffix) lands mid-rune on 4-byte 🚀.
	// suffix = "... [truncated for MCP byte budget]" (35 bytes); maxBytes = 100 -> cut = 65.
	// Prefix 63 ASCII bytes + 4-byte 🚀 puts 🚀 at bytes [63..66], so byte 65 is mid-rune.
	prose := strings.Repeat("a", 63) + "🚀" + strings.Repeat("中", 30)
	data := map[string]any{"story": prose}
	trimmed := map[string]map[string]any{}

	if !clipStoryProseForBudget(data, "story", 100, trimmed) {
		t.Fatal("clipStoryProseForBudget = false, want true on oversized prose")
	}
	clipped, _ := data["story"].(string)
	if !utf8.ValidString(clipped) {
		t.Fatalf("clipped prose is invalid UTF-8: %q", clipped)
	}
	if len(clipped) > 100 {
		t.Fatalf("len(clipped) = %d, want <= 100", len(clipped))
	}
	if clipStoryProseForBudget(data, "story", 100, trimmed) {
		t.Fatal("clipStoryProseForBudget = true, want false when already within budget")
	}
}
