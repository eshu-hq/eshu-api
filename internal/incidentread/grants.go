// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package incidentread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege grant manifest of the incident reader role
// (issue eshu-hq/eshu-api#233, epic eshu-hq/eshu-api#69), censused from every
// Postgres statement executed behind GET /api/v0/incidents/{incident_id}/context
// and its /api/v1 alias in the pinned coreserve mux:
//
//   - IncidentHandler & Authorizer (internal/query/incident/sql/*.go,
//     internal/query/incident/store/{authorizer,context,review,routing,runtime,
//     runtime_cicd_runs,candidates}.go): reads fact_records (including
//     domain_family for partition pruning) joined with ingestion_scopes and
//     scope_generations, content_entities (declared PagerDuty routing),
//     webhook_refresh_triggers (merged pull requests for commit/review
//     correlation), and cicd_runs_current (16 columns for #12978 non-container
//     incident repository CI/CD run time-window evidence).
//   - Service catalog sub-store (internal/query/service/catalog_correlations.go):
//     reads fact_records joined with ingestion_scopes and scope_generations.
//   - CI/CD sub-store (internal/query/cicd/run_correlations.go): reads
//     fact_records joined with ingestion_scopes and scope_generations.
//   - Container image identity sub-store (internal/query/container_image_identities.go,
//     container_image_identity_v3_sql.go, internal/query/supply/chain/container_images.go,
//     migrations/092a_container_image_identity_support_current_view.sql): reads
//     the SECURITY INVOKER view container_image_identity_current_supports. On
//     PostgreSQL 18, SELECT privilege is required on both the view columns and
//     every column touched in BOTH UNION ALL arms of 092a:
//     container_image_identity_supports, container_image_identity_scope_state,
//     and fact_records (which adds collector_kind, fencing_token, ingested_at,
//     and source_fact_key to the 12 columns used by incident/sql queries).
//
// Note: unlike sibling lanes that call content_reader_repository_catalog.go,
// IncidentHandler reads neither ingestion_scopes.{payload,scope_kind,source_key,status}
// nor collector_instances. Probe semantics are at-least only on
// sufficiency, not on destructive or uncensused privilege (#709).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "cicd_runs_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"branch", "commit_sha", "environment", "event", "fact_id",
			"provider", "repository_id", "result", "run_attempt", "run_id",
			"scope_id", "started_at", "status", "url", "workflow_name",
			"workflow_path",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "container_image_identity_current_supports", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"activation_epoch", "base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_id", "canonical_writes", "cause", "collector_kind", "digest", "evidence_fact_ids", "fencing_token", "generation_id", "identity_id", "identity_strength", "image_ref", "ingested_at", "missing_evidence", "observed_at", "outcome", "published_claim_epoch", "reason", "repository_id", "scope_id", "service_ids", "set_id", "source_confidence", "source_fact_key", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "source_system", "support_id", "workload_ids"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "container_image_identity_scope_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"activation_epoch", "active_generation_id", "active_set_id", "cause", "collector_kind", "fencing_token", "ingested_at", "observed_at", "published_claim_epoch", "scope_id", "source_confidence", "source_fact_key", "source_system"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "container_image_identity_supports", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_writes", "digest", "evidence_fact_ids", "identity_strength", "image_ref", "missing_evidence", "outcome", "reason", "repository_id", "service_ids", "set_id", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "support_id", "workload_ids"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_entities", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"end_line", "entity_id", "entity_name", "entity_type", "metadata", "relative_path", "repo_id", "start_line"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "incidents_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"alert_count", "created_at", "escalation_policy_id", "escalation_policy_name",
			"incident_id", "incident_number", "incident_updated_at", "observed_at",
			"provider", "resolved_at", "sanitized_html_url", "scope_id", "service_id",
			"service_name", "severity", "status", "team_ids", "team_names", "title",
			"triggered_by_rule", "triggering_alerts", "urgency",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "observability_assets_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"asset_id", "asset_kind", "cluster_name", "datasource_uids", "environment",
			"folder_title", "labels", "metadata_summary", "name", "namespace",
			"observed_at", "provider", "provider_object_uid", "referenced_metrics",
			"sanitized_url", "scope_id", "service_name", "severity", "source_class",
			"source_instance_id", "state", "tags", "title",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "pagerduty_entities_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"description", "entity_id", "entity_kind", "escalation_policy_id",
			"escalation_policy_name", "metadata_summary", "name", "observed_at",
			"provider", "sanitized_html_url", "scope_id", "service_id", "service_name",
			"service_type", "supporting_service_id", "team_ids", "team_names",
			"vendor_id", "vendor_name",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "webhook_refresh_triggers", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"decision", "event_kind", "provider", "pull_request_number", "pull_request_title", "pull_request_url", "received_at", "repository_full_name", "target_sha", "trigger_id"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on public
// plus one column-level SELECT row per table or view the incident context
// handler's store SQL reads. The boot probes the role against exactly these
// rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
