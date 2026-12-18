// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package incidentread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	gs := Grants()
	if len(gs) == 0 {
		t.Fatal("Grants must not be empty")
	}
	var rendered []string
	for _, g := range gs {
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
	want := []string{
		`GRANT SELECT ("branch", "commit_sha", "environment", "event", "fact_id", "provider", "repository_id", "result", "run_attempt", "run_id", "scope_id", "started_at", "status", "url", "workflow_name", "workflow_path") ON TABLE "public"."cicd_runs_current" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("activation_epoch", "base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_id", "canonical_writes", "cause", "collector_kind", "digest", "evidence_fact_ids", "fencing_token", "generation_id", "identity_id", "identity_strength", "image_ref", "ingested_at", "missing_evidence", "observed_at", "outcome", "published_claim_epoch", "reason", "repository_id", "scope_id", "service_ids", "set_id", "source_confidence", "source_fact_key", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "source_system", "support_id", "workload_ids") ON TABLE "public"."container_image_identity_current_supports" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("activation_epoch", "active_generation_id", "active_set_id", "cause", "collector_kind", "fencing_token", "ingested_at", "observed_at", "published_claim_epoch", "scope_id", "source_confidence", "source_fact_key", "source_system") ON TABLE "public"."container_image_identity_scope_state" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_writes", "digest", "evidence_fact_ids", "identity_strength", "image_ref", "missing_evidence", "outcome", "reason", "repository_id", "service_ids", "set_id", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "support_id", "workload_ids") ON TABLE "public"."container_image_identity_supports" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("end_line", "entity_id", "entity_name", "entity_type", "metadata", "relative_path", "repo_id", "start_line") ON TABLE "public"."content_entities" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri") ON TABLE "public"."fact_records" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("alert_count", "created_at", "escalation_policy_id", "escalation_policy_name", "incident_id", "incident_number", "incident_updated_at", "observed_at", "provider", "resolved_at", "sanitized_html_url", "scope_id", "service_id", "service_name", "severity", "status", "team_ids", "team_names", "title", "triggered_by_rule", "triggering_alerts", "urgency") ON TABLE "public"."incidents_current" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("active_generation_id", "scope_id") ON TABLE "public"."ingestion_scopes" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("asset_id", "asset_kind", "cluster_name", "datasource_uids", "environment", "folder_title", "labels", "metadata_summary", "name", "namespace", "observed_at", "provider", "provider_object_uid", "referenced_metrics", "sanitized_url", "scope_id", "service_name", "severity", "source_class", "source_instance_id", "state", "tags", "title") ON TABLE "public"."observability_assets_current" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("description", "entity_id", "entity_kind", "escalation_policy_id", "escalation_policy_name", "metadata_summary", "name", "observed_at", "provider", "sanitized_html_url", "scope_id", "service_id", "service_name", "service_type", "supporting_service_id", "team_ids", "team_names", "vendor_id", "vendor_name") ON TABLE "public"."pagerduty_entities_current" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("generation_id", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_incident_read"`,
		`GRANT SELECT ("decision", "event_kind", "provider", "pull_request_number", "pull_request_title", "pull_request_url", "received_at", "repository_full_name", "target_sha", "trigger_id") ON TABLE "public"."webhook_refresh_triggers" TO "eshu_api_incident_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_incident_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants =\n%v\nwant\n%v", rendered, want)
	}
}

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
