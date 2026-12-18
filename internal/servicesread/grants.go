// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege grant census of the services reader role
// (epic eshu-hq/eshu-api#69, issues #277 api-surface/endpoints, #278 context,
// #279 downstream-consumers, #280 intelligence-report, #281 story; census
// docs/decisions/services-census.md), taken from the store SQL the pinned
// coreserve v0.9.3 mux runs across the four Wave 1 entity-wave services
// handlers plus MountServiceIntelligenceReport (pin paths are under
// internal/ at github.com/eshu-hq/eshu/go v0.0.0-20261206054943-17d640193f8d
// and coreserve v0.9.3; see grants_pin_test.go):
//
//   - Selector and repository catalog reads (ResolveRepository, MatchRepositories
//     in content_reader_repository_catalog.go; RepositoryReadModelSummary in
//     repository_read_model_summary.go): ingestion_scopes (payload, scope_id,
//     scope_kind, source_key), fact_records (fact_kind, is_tombstone, payload,
//     scope_id), resolved_relationships (generation_id, relationship_type,
//     source_repo_id, target_repo_id), relationship_generations (generation_id,
//     status).
//
//   - Repository deployment evidence fast path (RepositoryDeploymentEvidence in
//     repository_deployment_evidence_read_model.go): selects r.* from
//     resolved_relationships (all 12 columns), joined to relationship_generations
//     (generation_id, scope, status) and ingestion_scopes (payload, scope_id,
//     scope_kind, source_key).
//
//   - Content file and reference reads (ListRepoFiles, GetFileContent,
//     GetFileContents, NonBlankRepoFilePaths in content/artifacts/statements.go;
//     SearchFileReferenceAnyRepo and SearchFileContentAnyRepo/ExactCase in
//     content_reader_names.go via impact/deployment/consumer_search.go):
//     content_files (artifact_type, commit_sha, content, content_hash, language,
//     line_count, relative_path, repo_id — explicitly omitting content_lower,
//     which only SearchFiles/SearchFilesUnscoped reads),
//     content_file_references (reference_kind, reference_value, relative_path,
//     repo_id), and content_substring_index_state (singleton, state) read by the
//     security-invoker function eshu_require_content_substring_indexes_ready()
//     (migration 057; EXECUTE defaults to PUBLIC and is checked by Probe).
//
//   - Content entity reads (ListRepoEntities in content_reader.go for
//     provisioning source chains; ListRepoEntitiesByTypes in
//     content_reader_by_type.go for repository infrastructure): content_entities
//     (end_line, entity_id, entity_name, entity_type, language, metadata,
//     relative_path, repo_id, source_cache, start_line).
//
//   - Framework route reads (ListFrameworkRoutes in
//     content_reader_framework_routes.go): fact_records (fact_kind, payload).
//
//   - Service story CI/CD run correlations (ListCICDRunCorrelations in
//     cicd/run_correlations.go): fact_records (fact_id, fact_kind, generation_id,
//     is_tombstone, payload, scope_id), ingestion_scopes (active_generation_id,
//     scope_id), scope_generations (generation_id, scope_id, status).
//
//   - Service story target support (ServiceStoryTargetSupportEvidence in
//     service_story_target_support.go, service_story_target_support_source_only.go,
//     support/jira_issue_link.go, support/routing.go): fact_records adds
//     observed_at, source_record_id, source_system; joins ingestion_scopes and
//     scope_generations.
//
//   - Service story target documentation (DocumentationFindings ->
//     documentationTargetFacts + documentationSourceOnlySummary in
//     documentation_read_model.go, documentation_target_read_model.go,
//     documentation_source_only.go): fact_records adds source_uri; joins
//     ingestion_scopes and scope_generations.
//
//   - Service story supply-chain evidence (ListContainerImageIdentities in
//     container_image_identities.go + container_image_identity_v3_sql.go;
//     ListSBOMAttestationAttachments in sbom_attestation_attachments.go;
//     ExplainContainerImageCandidate in container_image_candidate_explanation.go):
//     reads the SECURITY INVOKER view container_image_identity_current_supports
//     (all 33 projected columns, migration 092a) plus its underlying
//     container_image_identity_supports (all 19 columns),
//     container_image_identity_scope_state (all 13 columns), and legacy-arm
//     fact_records columns (collector_kind, fencing_token, ingested_at,
//     observed_at, source_confidence, source_fact_key, source_system); and
//     ExplainContainerImageCandidate reads ingestion_scopes (adds collector_kind,
//     observed_at, status) and workflow_work_items (collector_kind,
//     last_failure_class, scope_id, status, updated_at).
//
//   - Service intelligence report durable incident evidence (#280,
//     ServiceCatalogIDResolver in service_catalog_id_resolver.go and
//     ServiceIncidentEvidenceLoader in service_incident_evidence_loader.go):
//     fact_records adds stable_fact_key alongside fact_kind, is_tombstone,
//     payload, scope_id, generation_id, and source_record_id; joins
//     ingestion_scopes and scope_generations.
//
//   - Service story live Kubernetes enrichment (go/coreserve v0.9.14,
//     eshu#12232): GET services/{service_name}/story attaches
//     live_kubernetes through attachServiceStoryLiveKubernetes
//     (entity/service_story_seam.go) and kubernetes.LiveEnricher.
//     The graph binder resolves the object keys; the keyed lookup
//     (kubernetes/resources_sql.go BuildLookupLiveObjectsQuery)
//     projects the 20 liveObjectColumns and filters on cluster_id,
//     object_id, and scope_id, all inside the 20:
//     kubernetes_live_objects_current (api_version, argocd_app,
//     cluster_id, desired_replicas, hostnames, image_refs, kind,
//     labels, lb_hostnames, name, namespace, node_name, object_id,
//     observed_at, owning_repo_id, pod_phase, ready_replicas,
//     scope_id, service_account, workload_id). The service story
//     never calls RepositoryCoverage, so the coverage rollup is not
//     granted.
//
// baseGrants: USAGE on public plus 17 relation SELECT rows (16 tables + 1
// SECURITY INVOKER view, 221 columns). grants adds the 7 supply-chain posture
// tables (38 columns, grants_supplychain_posture.go) for a total of 24
// relation rows (23 tables + 1 view, 259 columns). Probe also checks EXECUTE
// on eshu_content_substring_indexes_valid() and
// eshu_require_content_substring_indexes_ready().
var baseGrants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "container_image_identity_current_supports", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"activation_epoch", "base_image_for_repository_ids", "build_provenance_repository_ids",
			"canonical_id", "canonical_writes", "cause", "collector_kind", "digest",
			"evidence_fact_ids", "fencing_token", "generation_id", "identity_id",
			"identity_strength", "image_ref", "ingested_at", "missing_evidence",
			"observed_at", "outcome", "published_claim_epoch", "reason", "repository_id",
			"scope_id", "service_ids", "set_id", "source_confidence", "source_fact_key",
			"source_layers", "source_repository_ids", "source_revision",
			"source_revision_provenance", "source_system", "support_id", "workload_ids",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "container_image_identity_scope_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"activation_epoch", "active_generation_id", "active_set_id", "cause",
			"collector_kind", "fencing_token", "ingested_at", "observed_at",
			"published_claim_epoch", "scope_id", "source_confidence",
			"source_fact_key", "source_system",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "container_image_identity_supports", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"base_image_for_repository_ids", "build_provenance_repository_ids",
			"canonical_writes", "digest", "evidence_fact_ids", "identity_strength",
			"image_ref", "missing_evidence", "outcome", "reason", "repository_id",
			"service_ids", "set_id", "source_layers", "source_repository_ids",
			"source_revision", "source_revision_provenance", "support_id", "workload_ids",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_entities", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"end_line", "entity_id", "entity_name", "entity_type", "language",
			"metadata", "relative_path", "repo_id", "source_cache", "start_line",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_file_references", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"reference_kind", "reference_value", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"artifact_type", "commit_sha", "content", "content_hash",
			"language", "line_count", "relative_path", "repo_id",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_substring_index_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"singleton", "state"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token",
			"generation_id", "ingested_at", "is_tombstone", "observed_at", "payload",
			"scope_id", "source_confidence", "source_fact_key", "source_record_id",
			"source_system", "source_uri", "stable_fact_key",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"active_generation_id", "collector_kind", "observed_at",
			"payload", "scope_id", "scope_kind", "source_key", "status",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "kubernetes_live_objects_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"api_version", "argocd_app", "cluster_id", "desired_replicas", "hostnames",
			"image_refs", "kind", "labels", "lb_hostnames", "name", "namespace",
			"node_name", "object_id", "observed_at", "owning_repo_id", "pod_phase",
			"ready_replicas", "scope_id", "service_account", "workload_id",
		},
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
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "relationship_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "resolved_relationships", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"confidence", "details", "evidence_count", "generation_id", "rationale",
			"relationship_type", "resolution_source", "resolved_id", "source_entity_id",
			"source_repo_id", "target_entity_id", "target_repo_id",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "workflow_work_items", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_kind", "last_failure_class", "scope_id", "status", "updated_at"},
	},
}

// grants is the union of baseGrants and supplyChainPostureGrants.
var grants = slices.Concat(baseGrants, supplyChainPostureGrants)

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per censused table or view the
// four Wave 1 services handlers and #280 intelligence-report read. The boot
// probes the role against exactly these rows plus censusFunctions. It
// returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
