// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impactread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the dest-authored manifest:
// every row renders through core's Statement, every table row is a
// column-level SELECT in public, the schema row is USAGE, and the full
// rendered set for the suggested role matches the census exactly.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	grants := Grants()
	if len(grants) == 0 {
		t.Fatal("Grants must not be empty")
	}
	var rendered []string
	for _, g := range grants {
		if g.Schema != "public" {
			t.Errorf("grant %+v: schema = %q, want public", g, g.Schema)
		}
		switch g.Kind {
		case coreserve.AdminMutationObjectSchema:
			if g.Privilege != coreserve.AdminMutationPrivilegeUsage || g.Table != "" || len(g.Columns) != 0 {
				t.Errorf("schema row = %+v, want bare USAGE", g)
			}
		case coreserve.AdminMutationObjectTable:
			if g.Privilege != coreserve.AdminMutationPrivilegeSelect || g.Table == "" || len(g.Columns) == 0 {
				t.Errorf("table row = %+v, want a column-level SELECT", g)
			}
			if !slices.IsSorted(g.Columns) {
				t.Errorf("table %s: columns %v are not sorted", g.Table, g.Columns)
			}
		default:
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	// The L7 rows (fact tables, relationship tables, file-leg
	// columns) are the exact TraceContext/Entity closure of
	// grants.go: resolved_relationships carries all twelve
	// columns because the evidence read model's CTE selects
	// r.*, and no other table is widened by it.
	want := []string{
		`GRANT SELECT ("artifact_type", "commit_sha", "content", "content_hash", "language", "line_count", "relative_path", "repo_id") ON TABLE "public"."content_files" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("end_line", "entity_id", "entity_name", "entity_type", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line") ON TABLE "public"."content_entities" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id") ON TABLE "public"."fact_records" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("api_version", "argocd_app", "cluster_id", "desired_replicas", "generation_id", "group_version_resource", "hostnames", "image_refs", "kind", "labels", "lb_hostnames", "name", "namespace", "node_name", "object_id", "observed_at", "owning_repo_id", "pod_phase", "ready_replicas", "scope_id", "service_account", "workload_id") ON TABLE "public"."kubernetes_live_objects_current" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("alert_count", "created_at", "escalation_policy_id", "escalation_policy_name", "incident_id", "incident_number", "incident_updated_at", "observed_at", "provider", "resolved_at", "sanitized_html_url", "scope_id", "service_id", "service_name", "severity", "status", "team_ids", "team_names", "title", "triggered_by_rule", "triggering_alerts", "urgency") ON TABLE "public"."incidents_current" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("asset_id", "asset_kind", "cluster_name", "datasource_uids", "environment", "folder_title", "labels", "metadata_summary", "name", "namespace", "observed_at", "provider", "provider_object_uid", "referenced_metrics", "sanitized_url", "scope_id", "service_name", "severity", "source_class", "source_instance_id", "state", "tags", "title") ON TABLE "public"."observability_assets_current" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("description", "entity_id", "entity_kind", "escalation_policy_id", "escalation_policy_name", "metadata_summary", "name", "observed_at", "provider", "sanitized_html_url", "scope_id", "service_id", "service_name", "service_type", "supporting_service_id", "team_ids", "team_names", "vendor_id", "vendor_name") ON TABLE "public"."pagerduty_entities_current" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("active_generation_id", "payload", "scope_id", "scope_kind", "source_key", "source_system", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("confidence", "details", "evidence_count", "generation_id", "rationale", "relationship_type", "resolution_source", "resolved_id", "source_entity_id", "source_repo_id", "target_entity_id", "target_repo_id") ON TABLE "public"."resolved_relationships" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("generation_id", "scope", "status") ON TABLE "public"."relationship_generations" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("generation_id", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("reference_kind", "reference_value", "relative_path", "repo_id") ON TABLE "public"."content_file_references" TO "eshu_api_impact_read"`,
		`GRANT SELECT ("singleton", "state") ON TABLE "public"."content_substring_index_state" TO "eshu_api_impact_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_impact_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants =\n%v\nwant\n%v", rendered, want)
	}
}

// TestGrantsReturnsADeepCopy pins that mutating a returned manifest
// cannot widen the census the probe and fixture read.
func TestGrantsReturnsADeepCopy(t *testing.T) {
	got := Grants()
	for i := range got {
		if len(got[i].Columns) > 0 {
			got[i].Columns[0] = "mutated"
		}
	}
	for _, g := range Grants() {
		if slices.Contains(g.Columns, "mutated") {
			t.Fatalf("Grants shares column storage with its caller: %v", g.Columns)
		}
	}
}
