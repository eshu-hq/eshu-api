// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/iac/portability"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// targetCloudGraph is a filtering fake: it excludes rogue rows whose
// provider (lower-cased) is bound in $target_providers, mirroring the
// Cypher predicate the handler must emit (#931 criterion 1). The accompanying
// cypher-string assertions pin the predicate itself, so the fake cannot hide
// a missing filter.
type targetCloudGraph struct {
	rogueRows []map[string]any
	groups    []map[string]any
	cyphers   []string
	params    []map[string]any
}

func (g *targetCloudGraph) filteredRogue(params map[string]any) []map[string]any {
	excluded, _ := params["target_providers"].([]string)
	out := make([]map[string]any, 0, len(g.rogueRows))
	for _, row := range g.rogueRows {
		provider := strings.ToLower(querycontract.StringVal(row, "provider"))
		if slices.Contains(excluded, provider) {
			continue
		}
		out = append(out, row)
	}
	return out
}

func (g *targetCloudGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.cyphers = append(g.cyphers, cypher)
	g.params = append(g.params, params)
	if strings.Contains(cypher, "AS iac_managed") {
		return g.groups, nil
	}
	rows := g.filteredRogue(params)
	limit, _ := params["limit"].(int)
	offset, _ := params["offset"].(int)
	if offset >= len(rows) {
		return nil, nil
	}
	rows = rows[offset:]
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

func (g *targetCloudGraph) RunSingle(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
	g.cyphers = append(g.cyphers, cypher)
	g.params = append(g.params, params)
	if strings.Contains(cypher, "total_count") {
		return map[string]any{"total_count": int64(len(g.filteredRogue(params)))}, nil
	}
	return map[string]any{}, nil
}

func rogueRow(uid, provider string) map[string]any {
	return map[string]any{
		"uid": uid, "name": uid, "resource_id": uid, "resource_type": "aws_s3_bucket",
		"provider": provider, "account_id": "111", "region": "us-east-1",
	}
}

func TestReplatformingTargetProvidersAliases(t *testing.T) {
	t.Parallel()
	cases := map[portability.Target][]string{
		portability.TargetGCP:        {"gcp", "google"},
		portability.TargetAzure:      {"azure"},
		portability.TargetKubernetes: {"kubernetes"},
	}
	for target, want := range cases {
		if got := replatformingTargetProviders(target); !slices.Equal(got, want) {
			t.Fatalf("providers(%s) = %v, want %v", target, got, want)
		}
	}
	// The helper is provider-generic even though ParseTarget rejects "aws"
	// as a target_cloud value: a future aws target would exclude aws rows.
	if got := replatformingTargetProviders("aws"); !slices.Equal(got, []string{"aws"}) {
		t.Fatalf("providers(aws) = %v, want [aws]", got)
	}
	if got := replatformingTargetProviders(""); len(got) != 0 {
		t.Fatalf("providers(empty) = %v, want none", got)
	}
}

func TestReplatformingRogueExcludesAlreadyOnTarget(t *testing.T) {
	t.Parallel()
	rows := []map[string]any{
		rogueRow("aws-1", "aws"),
		rogueRow("gcp-1", "gcp"),
		rogueRow("GCP-2", "GCP"),
		rogueRow("google-1", "google"),
		rogueRow("azure-1", "azure"),
	}
	cases := []struct {
		target  string
		wantUID []string
	}{
		{target: "gcp", wantUID: []string{"aws-1", "azure-1"}},
		{target: "azure", wantUID: []string{"aws-1", "gcp-1", "GCP-2", "google-1"}},
		{target: "kubernetes", wantUID: []string{"aws-1", "gcp-1", "GCP-2", "google-1", "azure-1"}},
	}
	for _, tc := range cases {
		g := &targetCloudGraph{rogueRows: rows}
		h := &Handler{Graph: g, Profile: querycontract.ProfileProduction}
		status, env := serveReplatforming(t, h, "/api/v0/replatforming/rogue-resources?target_cloud="+tc.target+"&limit=50", nil)
		if status != 200 {
			t.Fatalf("target=%s status = %d, want 200", tc.target, status)
		}
		data := dataMap(t, env)
		if data["total_count"] != float64(len(tc.wantUID)) {
			t.Fatalf("target=%s total_count = %v, want %d (data=%v)", tc.target, data["total_count"], len(tc.wantUID), data)
		}
		got := make([]string, 0)
		for _, item := range data["resources"].([]any) {
			got = append(got, item.(map[string]any)["uid"].(string))
		}
		if !slices.Equal(got, tc.wantUID) {
			t.Fatalf("target=%s uids = %v, want %v", tc.target, got, tc.wantUID)
		}
		for _, cypher := range g.cyphers[:2] {
			if !strings.Contains(cypher, "toLower(trim(coalesce(r.source_system, ''))) IN $target_providers") {
				t.Fatalf("target=%s rogue cypher missing already-on-target exclusion:\n%s", tc.target, cypher)
			}
		}
	}
}

func TestReplatformingPostureRogueExcludesAlreadyOnTarget(t *testing.T) {
	t.Parallel()
	groups := []map[string]any{
		postureGroup("aws", "111", "aws_s3_bucket", 10, 6, 0, 0, 6),
		postureGroup("gcp", "222", "google_compute_instance", 10, 0, 0, 0, 0),
		postureGroup("azure", "333", "azurerm_storage_account", 5, 0, 0, 0, 0),
	}
	cases := []struct {
		target      string
		wantRogue   float64
		wantBlocker string // resource_type expected among blockers; "" = none from gcp/azure
	}{
		{target: "gcp", wantRogue: 9, wantBlocker: "azurerm_storage_account"},
		{target: "azure", wantRogue: 14, wantBlocker: "google_compute_instance"},
	}
	for _, tc := range cases {
		g := &targetCloudGraph{groups: groups}
		h := &Handler{Graph: g, Profile: querycontract.ProfileProduction}
		status, env := serveReplatforming(t, h, "/api/v0/replatforming/posture?target_cloud="+tc.target, nil)
		if status != 200 {
			t.Fatalf("target=%s status = %d, want 200", tc.target, status)
		}
		data := dataMap(t, env)
		summary := data["summary"].(map[string]any)
		if summary["rogue_actionable_count"] != tc.wantRogue {
			t.Fatalf("target=%s rogue_actionable_count = %v, want %v (summary=%v)", tc.target, summary["rogue_actionable_count"], tc.wantRogue, summary)
		}
		if summary["rogue_ephemeral_count"] != float64(0) {
			t.Fatalf("target=%s rogue_ephemeral_count = %v, want 0", tc.target, summary["rogue_ephemeral_count"])
		}
		readiness := data["migration_readiness"].(map[string]any)
		if readiness["codify_first_blockers"] != tc.wantRogue {
			t.Fatalf("target=%s codify_first_blockers = %v, want %v", tc.target, readiness["codify_first_blockers"], tc.wantRogue)
		}
		found := false
		for _, item := range data["by_resource_type"].([]any) {
			row := item.(map[string]any)
			if row["resource_type"] == tc.wantBlocker {
				found = true
			}
			if tc.target == "gcp" && row["provider"] == "gcp" && row["rogue_count"] != float64(0) {
				t.Fatalf("target=gcp already-on-target row rogue_count = %v, want 0 (%v)", row["rogue_count"], row)
			}
			if tc.target == "azure" && row["provider"] == "azure" && row["rogue_count"] != float64(0) {
				t.Fatalf("target=azure already-on-target row rogue_count = %v, want 0 (%v)", row["rogue_count"], row)
			}
		}
		if !found {
			t.Fatalf("target=%s by_resource_type missing %s: %v", tc.target, tc.wantBlocker, data["by_resource_type"])
		}
	}
}
