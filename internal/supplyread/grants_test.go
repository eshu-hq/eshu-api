// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the dest-authored manifest:
// every row renders through core's Statement, every table row is a
// column-level SELECT in public (the one L-IMPACT eshu_security row
// excepted), the schema rows are USAGE, and the full rendered set
// for the suggested role matches the census exactly.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	grants := Grants()
	if len(grants) == 0 {
		t.Fatal("Grants must not be empty")
	}
	var rendered []string
	for _, g := range grants {
		// The census lives in public; the only other schema is
		// eshu_security, and only for its USAGE row and the one
		// role_policy_state table row the impact authority SQL joins.
		if g.Schema != "public" && (g.Schema != "eshu_security" || (g.Table != "" && g.Table != "role_policy_state")) {
			t.Errorf("grant %+v: schema = %q, want public (eshu_security only for role_policy_state)", g, g.Schema)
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
		`GRANT SELECT ("account_id", "alias", "environment", "fencing_token", "generation_id", "observed_at", "org_unit_id", "org_unit_path", "provider", "scope_id", "status", "tags", "updated_at") ON TABLE "public"."cloud_account_metadata_current" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("account_id", "archived_count", "cve_id", "dedup_key", "epss_score", "exploit_available", "fencing_token", "finding_id", "finding_type", "first_seen_at", "fix_available", "fixed_version", "generation_id", "image_digest", "image_tags", "installed_version", "last_seen_at", "observed_at", "package_name", "platform", "provider", "record_state", "region", "remediation_action", "repository_name", "resource_arn", "resource_id", "resource_type", "scope_id", "severity_label", "severity_score", "source_service", "title", "updated_at") ON TABLE "public"."cloud_vulnerability_findings" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("account_id", "aws_service", "category", "check_id", "console_url", "dedup_key", "description", "error_count", "fencing_token", "generation_id", "last_updated_at", "name", "observed_at", "ok_count", "pillars", "provider", "recommendation_arn", "recommended_action", "region", "scope_id", "source", "status", "suppressed_count", "updated_at", "warning_count") ON TABLE "public"."cloud_trusted_advisor_checks_current" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("account_id", "aws_service", "check_id", "correlation_anchors", "dedup_key", "exclusion_status", "fencing_token", "generation_id", "is_excluded", "last_updated_at", "metadata", "observed_at", "provider", "recommendation_arn", "region", "resource_arn", "resource_id", "resource_type", "scope_id", "source", "status", "target_resource_id", "updated_at") ON TABLE "public"."cloud_trusted_advisor_resources_current" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("account_id", "captured_at", "cve_id", "exploit_available", "finding_key", "fix_available", "fixed_version", "generation_id", "image_digest", "installed_version", "last_scanned_at", "package_name", "platform", "provider", "region", "resource_active", "resource_id", "resource_type", "scan_status", "scope_id", "severity_label", "snapshot_date", "source_service", "truncated") ON TABLE "public"."cloud_vulnerability_snapshots" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("account_id", "critical_count", "critical_with_exploit_and_fix_count", "eol_status", "exposure_tier", "fencing_token", "fix_app_dep", "fix_kernel_reboot", "fix_os_update", "generation_id", "high_count", "image_digest", "image_tags", "informational_count", "last_scanned_at", "low_count", "medium_count", "no_fix_yet", "observed_at", "open_internet_ports", "platform", "provider", "public_exploit_count", "region", "repository_name", "resource_arn", "resource_id", "resource_type", "scan_status", "scan_status_reason", "scope_id", "source_service", "total_findings_count", "truncated", "updated_at") ON TABLE "public"."cloud_vulnerability_posture_current" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("activation_epoch", "active", "producer_instance_id", "published_generation_id", "source_scope_id") ON TABLE "public"."scanner_running_image_active_scopes" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("activation_epoch", "active_generation_id", "active_set_id", "cause", "collector_kind", "fencing_token", "ingested_at", "observed_at", "published_claim_epoch", "scope_id", "source_confidence", "source_fact_key", "source_system") ON TABLE "public"."container_image_identity_scope_state" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("activation_epoch", "base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_id", "canonical_writes", "cause", "collector_kind", "digest", "evidence_fact_ids", "fencing_token", "generation_id", "identity_id", "identity_strength", "image_ref", "ingested_at", "missing_evidence", "observed_at", "outcome", "published_claim_epoch", "reason", "repository_id", "scope_id", "service_ids", "set_id", "source_confidence", "source_fact_key", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "source_system", "support_id", "workload_ids") ON TABLE "public"."container_image_identity_current_supports" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("activation_epoch", "evidence_fact_id", "evidence_payload_sha256", "finding_fact_id", "generation_receipt_id", "impact_fencing_token", "registration_epoch", "registration_id") ON TABLE "public"."scanner_static_impact_public_advisory_evidence" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("active", "authority_epoch", "authority_key", "authority_kind") ON TABLE "public"."scanner_authority_epochs" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("active", "database_identity", "database_oid", "policy_revision", "singleton") ON TABLE "eshu_security"."role_policy_state" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("active", "grant_epoch", "observation_class", "principal_oid", "producer_class", "producer_instance_id", "source_scope_id") ON TABLE "public"."scanner_running_image_producer_grants" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("active_generation_id", "collector_kind", "payload", "scope_id", "scope_kind", "source_key", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("advisory_dependency_count", "finding_fact_id", "finding_payload_sha256", "impact_fencing_token", "impact_generation_id", "impact_scope_id", "pinned_database_identity", "pinned_role_policy_revision") ON TABLE "public"."scanner_static_impact_finding_authority_revisions" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("advisory_generation_id", "advisory_scope_id", "authority_epoch", "authority_id", "authority_kind", "publication_id") ON TABLE "public"."scanner_image_result_advisory_dependencies" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("advisory_id", "canonical_key", "cve_id", "detection_profile", "ecosystem", "fact_id", "finding_id", "generation_id", "has_payload_finding_id", "image_ref", "impact_status", "key_presence", "known_exploited", "match_reason", "observed_version", "owner_scope_id", "package_id", "payload", "priority_bucket", "priority_score", "repository_id", "scope_id", "severity_bucket", "source_confidence", "stable_fact_key", "subject_digest", "suppression_state") ON TABLE "public"."supply_chain_impact_finding_supports" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("advisory_id", "canonical_key", "cve_id", "detection_profile", "ecosystem", "finding_id", "image_ref", "impact_status", "match_reason", "observed_version", "owner_scope_id", "package_id", "payload", "priority_bucket", "priority_score", "repository_id", "severity_bucket", "source_confidence", "subject_digest", "suppression_expires_at", "suppression_state", "winner_fact_id", "winner_scope_id") ON TABLE "public"."supply_chain_impact_canonical_winners" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("advisory_key", "cve_id", "cvss_score", "ecosystems", "ghsa_id", "kev", "package_ids", "published_at", "severity_label", "sources") ON TABLE "public"."advisory_catalog_rollup" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("advisory_key", "token_lower") ON TABLE "public"."advisory_catalog_rollup_packages" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("authority_epoch", "authority_id", "authority_kind", "evidence_class", "evidence_fact_id", "finding_fact_id", "publication_id") ON TABLE "public"."scanner_image_result_evidence_associations" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("authorization_domain", "authorization_namespace", "manifest_digest", "scan_scope_id", "subject_class", "tenant_id", "workspace_id") ON TABLE "public"."scanner_image_targets" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("backfill_complete", "contract_version", "singleton") ON TABLE "public"."advisory_catalog_rollup_state" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_writes", "digest", "evidence_fact_ids", "identity_strength", "image_ref", "missing_evidence", "outcome", "reason", "repository_id", "service_ids", "set_id", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "support_id", "workload_ids") ON TABLE "public"."container_image_identity_supports" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("binding_id", "canonical_observation_id", "pinned_database_identity", "pinned_producer_grant_epoch", "pinned_registry_epoch", "pinned_role_policy_revision", "pinned_scope_grant_epoch", "pinned_source_activation_epoch", "pinned_source_instance_epoch", "pinned_tenant_epoch", "pinned_workspace_epoch", "policy_revision_hash", "registry", "registry_domain_config_sha256", "repository", "runtime_digest", "runtime_digest_kind", "runtime_image_reference", "scan_scope_id", "scanner_collector_instance_id", "source_collector_instance_id", "source_generation_id", "source_scope_id") ON TABLE "public"."scanner_image_target_sources" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("binding_id", "claim_fencing_token", "claim_id", "claim_owner_id", "completed_authority_vector", "result_receipt_id", "scan_generation_id", "scan_scope_id", "work_item_id") ON TABLE "public"."scanner_image_scan_results" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("binding_id", "claim_fencing_token", "claim_id", "claim_owner_id", "completed_authority_vector", "scan_scope_id", "status", "work_item_id") ON TABLE "public"."scanner_image_target_attempts" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("claims_enabled", "collector_kind", "configuration", "deactivated_at", "enabled", "instance_id", "last_observed_at") ON TABLE "public"."collector_instances" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("collector_instance_id", "ecosystem", "freshness_state", "last_attempt_at", "last_error_class", "last_success_at", "next_retry_at", "result_count", "scope_id", "source", "terminal_status", "updated_at", "warning_count", "window_end", "window_start") ON TABLE "public"."vulnerability_source_states" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("collector_instance_id", "ecosystem", "package_name", "scope_id") ON TABLE "public"."vulnerability_source_state_packages" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("completed_at", "contract_version", "marker_name") ON TABLE "public"."supply_chain_impact_finding_supports_backfill" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("content", "language", "relative_path", "repo_id") ON TABLE "public"."content_files" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("ecosystem", "fact_id", "generation_id", "package_id", "package_name", "scope_id") ON TABLE "public"."package_registry_identity_keys" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("ecosystem", "fact_id", "generation_id", "package_name", "repository_id", "scope_id") ON TABLE "public"."package_manifest_consumption_keys" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("effective_at", "expires_at", "policy_revision_hash", "scope_id", "subject_class", "tenant_id", "tombstoned_at", "workspace_id") ON TABLE "public"."tenant_scope_grants" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("fact_id", "fact_kind", "fencing_token", "payload_sha256", "result_receipt_id", "scan_generation_id", "scan_scope_id") ON TABLE "public"."scanner_image_scan_fact_associations" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("finding_fact_id", "lifecycle", "source_class") ON TABLE "public"."scanner_image_result_fact_classifications" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("finding_fact_id", "publication_id", "scan_generation_id", "scan_scope_id", "tenant_id", "workspace_id") ON TABLE "public"."scanner_image_result_fact_associations" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("finding_kind", "language", "line_number", "line_text", "relative_path", "repo_id", "suppressed") ON TABLE "public"."content_file_secret_lines" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("collector_instance_id", "collector_kind", "last_failure_class", "last_failure_terminal", "scope_id", "status", "updated_at", "work_item_id") ON TABLE "public"."workflow_work_items" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("domain", "scope_id", "status") ON TABLE "public"."fact_work_items" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("freshness_hint", "generation_id", "ingested_at", "payload", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("generation_id", "reason", "repository") ON TABLE "public"."security_alert_unread_repositories" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("generation_id", "unread_reasons", "unread_total") ON TABLE "public"."security_alert_target_read_states" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("marker_name") ON TABLE "public"."package_manifest_consumption_key_backfill_markers" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("materialized_at", "shard_count", "shard_id", "singleton") ON TABLE "public"."supply_chain_impact_winners_materialization" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("observation_class", "observation_id", "producer_class", "producer_instance_id", "registry", "repository", "runtime_digest", "runtime_digest_kind", "runtime_image_reference", "source_generation_id", "source_scope_id") ON TABLE "public"."scanner_running_image_observations" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("observation_class", "principal_oid", "producer_grant_epoch", "producer_instance_id", "publication_epoch", "source_generation_id", "source_scope_id", "status") ON TABLE "public"."scanner_running_image_generations" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("policy_revision_hash", "status", "tenant_id", "tombstoned_at") ON TABLE "public"."tenants" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("policy_revision_hash", "status", "tenant_id", "tombstoned_at", "workspace_id") ON TABLE "public"."workspaces" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("requested_collector", "requested_scope_set", "updated_at") ON TABLE "public"."workflow_runs" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("scope_id") ON TABLE "public"."package_manifest_consumption_key_dirty_scopes" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("scope_id") ON TABLE "public"."supply_chain_impact_finding_supports_dirty" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("singleton", "state") ON TABLE "public"."content_file_secret_lines_state" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("uid", "winning_row") ON TABLE "public"."graph_node_owner" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("component_id", "component_key", "component_type", "cpe", "dependency_scope", "document_id", "ecosystem", "fact_id", "licenses", "observed_at", "package_id", "package_name", "purl", "repository_ids", "scope_id", "subject_digest", "supplier_name", "version", "workload_ids") ON TABLE "public"."sbom_components_current" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("alert_key", "alert_kind", "category", "closed_at", "commit_sha", "cwes", "dismissed_reason", "end_line", "fact_id", "file_path", "location_type", "multi_repo", "observed_at", "provider", "provider_alert_id", "provider_alert_number", "provider_created_at", "provider_repository_id", "provider_updated_at", "publicly_leaked", "push_protection_bypassed", "ref", "repository_id", "repository_name", "resolution", "rule_id", "rule_name", "rule_severity", "scope_id", "secret_type", "secret_type_display_name", "severity", "source_url", "start_line", "state", "tool_name", "tool_version", "validity") ON TABLE "public"."security_scanning_alerts_current" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("alert_kind", "coverage_state", "generation_id", "incomplete_reasons", "observed_at", "provider", "scope_id", "truncated") ON TABLE "public"."security_scanning_alert_coverage_current" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("api_version", "cluster_id", "kind", "labels", "name", "namespace", "object_id", "observed_at", "scope_id") ON TABLE "public"."kubernetes_live_objects_current" TO "eshu_api_supply_chain_read"`,
		`GRANT USAGE ON SCHEMA "eshu_security" TO "eshu_api_supply_chain_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_supply_chain_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants differ:\ngot  %s\nwant %s", strings.Join(rendered, "\n"), strings.Join(want, "\n"))
	}
}

// TestGrantsReturnsACopy pins that a caller cannot mutate the manifest.
func TestGrantsReturnsACopy(t *testing.T) {
	first := Grants()
	first[0].Table = "mutated"
	for _, g := range Grants() {
		if g.Table == "mutated" {
			t.Fatal("Grants must return a copy")
		}
	}
}

// TestReaderRoleName pins the suggested login role the census names.
func TestReaderRoleName(t *testing.T) {
	if ReaderRole != "eshu_api_supply_chain_read" {
		t.Fatalf("ReaderRole = %q", ReaderRole)
	}
}
