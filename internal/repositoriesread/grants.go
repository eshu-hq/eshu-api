// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repositoriesread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the grant census of the repositories reader role (epic
// eshu-hq/eshu-api#69 wave L0, extended by the L6 story leaf and
// #198 catalog), taken from the store SQL the pinned coreserve mux
// runs for the 10 D4 repositories legs, the story single, and
// GET /api/v0/catalog (behind ESHU_API_CATALOG_COMPUTE) at the
// pinned parent (see grants_pin_test.go): the ContentReader file,
// listing, aggregate, coverage, resolve, and path-context
// methods, the freshness composite, the list-page selection and
// retirement annotations, the context manifest section
// (delta-overlay snapshot included), and the story legs — the
// read-model scope/workload/platform/dependency summary, the
// deployment-evidence read model, the CI/CD run correlations,
// the documentation findings with target-facts/source-only/
// page-state sub-reads, and the target-support evidence.
// coreserve v0.8.2 exports no repositories-read manifest, so the
// rows are dest-authored — but in core's own grant vocabulary:
// rendering goes through coreserve.AdminMutationGrant.Statement,
// so no GRANT text is copied. The boot probe is dest-owned
// (probe.go): the pinned coreserve probe refuses these columns
// as unshaped input.
//
// The exact SELECT set, per store (pin paths are under
// internal/query/ or internal/storage/postgres/ at the pinned
// parent):
//
//   - Content file legs — GetFileContent, GetFileContents (not in
//     the D4 pin but sharing the statement), ListRepoFiles,
//     ListRepoFilesByLanguage, ListRepoFilesByPath
//     (content/artifacts/statements.go GetFileStatement,
//     ListStatement, GetFilesStatement, NonBlankPathsStatement;
//     content_reader.go, content_reader_language.go):
//     content_files (artifact_type, commit_sha, content,
//     content_hash, indexed_at, language, line_count,
//     relative_path, repo_id). The D4 legs never select
//     template_dialect or iac_relevant.
//
//   - Content entity legs — RepositoryCoverage
//     (content_reader_coverage.go: O(1) lookup on the pre-computed
//     repository_content_coverage_summaries rollup table first
//     (#12420, migration 473: entity_count, entity_indexed_at,
//     entity_types, file_count, file_indexed_at, languages, repo_id),
//     falling back to content_files and content_entities grouping on
//     a rollup miss):
//     content_entities (end_line, entity_id, entity_name,
//     entity_type, indexed_at, language, metadata,
//     relative_path, repo_id, source_cache, start_line). The
//     D4 legs never project start_byte, end_byte, artifact_type,
//     template_dialect, or iac_relevant.
//
//   - Catalog resolve legs — ListRepositories,
//     ResolveRepository, the by-language and
//     language-inventory catalog CTEs
//     (content_reader_repository_catalog.go,
//     content_reader_language.go,
//     content_reader_language_inventory.go):
//     ingestion_scopes (active_generation_id — manifest and
//     overlay joins — payload, scope_id, scope_kind, source_key).
//     The list/search predicates read payload subfields only;
//     no other ingestion_scopes column is touched. Since the
//     v0.8.1 parent the freshness resolve also reads
//     ingestion_scopes (scope_id, active_generation_id,
//     scope_kind) for its candidate_scopes arms, all already
//     granted.
//
//   - Generation legs — freshness resolve/generation/counts
//     (the resolve reads each candidate scope's newest
//     generation through a LATERAL lookup since the v0.8.1
//     parent; at v0.8.0 it used LatestGenerationCTE in
//     backfill/generation_cte.go, which stays pinned),
//     manifest freshness, overlay targets and base lookup,
//     maxGenerationBatch: scope_generations (activated_at,
//     delta_baseline_commit_sha, delta_union_base_commit_sha,
//     generation_id, ingested_at, is_delta, observed_at,
//     scope_id, source_commit_sha, status, trigger_kind).
//
//   - Fact legs — freshness resolve (fact_kind =
//     'repository'), manifest dependency envelope
//     (manifest_dependency_read_sql.go, fact_kind =
//     'content_entity'), overlay inputs:
//     fact_records (collector_kind, fact_id, fact_kind,
//     fencing_token, generation_id, is_tombstone, observed_at,
//     payload, schema_version, scope_id, source_confidence,
//     source_fact_key, source_record_id, source_system,
//     source_uri, stable_fact_key).
//
//   - Freshness work legs
//     (repository_freshness_sql.go): fact_work_items
//     (generation_id, scope_id, stage, status),
//     shared_projection_intents (completed_at, generation_id,
//     projection_domain, repository_id), webhook_refresh_triggers
//     (received_at, ref, repository_full_name, status,
//     target_sha, trigger_id).
//
//   - Retirement legs — tombstone probe and page labels
//     (repository_freshness.go,
//     repository_retirement_reads.go): repository_retirements
//     (phase, readmitted_at, repo_id, retired_at,
//     retirement_id, scope_id, state). The index-status summary
//     (ReadRetirementSummary: requested_at) is not a D4 leg and
//     its column stays ungranted.
//
//   - Refs legs — the branches ref stream (L2 #260,
//     content_reader_repository_refs.go ListRepositoryRefs):
//     repository_refs (head_sha, indexed_at, is_default,
//     name, observed_at, ref_kind, repo_id).
//
//   - Selection legs — single-scope and batch live reads
//     (membership/live_read.go,
//     membership/batch_read.go): repository_selection_observations
//     (classified_at, evaluated_at, last_listed_at,
//     liveness_window_seconds, scope_id, selector_id, state,
//     state_cycle_count, state_since, successor_slug,
//     upstream_classification). The sweep join's
//     repository_selectors table is writer-side maintenance,
//     never read here.
//
//   - Overlay prune probe (delta_union_base.go, EXISTS only):
//     generation_retention_events (generation_id_hash,
//     scope_id_hash).
//
//   - Story relationship legs (L6 #266: the story summary
//     dependency count
//     (repository_read_model_summary.go
//     repositoryDependencyCountSQL), the relationship
//     overview/deployment-evidence read models
//     (repository_deployment_evidence_read_model.go
//     repositoryDeploymentEvidenceReadModelSQL), joined on
//     the active relationship generation, exactly like the
//     repository relationship readers (#10824):
//     resolved_relationships (resolved_id, generation_id,
//     source_repo_id, target_repo_id, source_entity_id,
//     target_entity_id, relationship_type, confidence,
//     evidence_count, rationale, resolution_source,
//     details — every column: the deployment-evidence CTE
//     selects r.*) and relationship_generations
//     (generation_id, scope, status).
//
//   - Catalog legs (#198, ESHU_API_CATALOG_COMPUTE):
//     ContentReader.ListWorkloadIdentities
//     (content_reader_repository_catalog.go: fact_records
//     scope_id/fact_kind/is_tombstone/payload + ingestion_scopes
//     scope_id/scope_kind/payload) and
//     PostgresServiceCatalogCorrelationStore.ListServiceCatalogCorrelations
//     (service/catalog_correlations.go: fact_records
//     fact_id/scope_id/generation_id/fact_kind/is_tombstone/payload,
//     ingestion_scopes scope_id/active_generation_id, and
//     scope_generations scope_id/generation_id/status). Every
//     column is already in the manifest below (0 new grants).
//
//   - Live Kubernetes enrichment (go/coreserve v0.9.14, eshu#12232,
//     eshu#12426): GET repositories/{repo_id}/deployed-infrastructure
//     attaches live_kubernetes through kubernetes.LiveEnricher.ForRepository
//     (repository/deployed/infra/live_kubernetes.go, handler.go). The
//     graph binder resolves the (cluster_id, object_id) keys; the
//     keyed lookup (kubernetes/resources_sql.go
//     BuildLookupLiveObjectsQuery) projects the 20 liveObjectColumns
//     and filters on cluster_id, object_id, and scope_id, all inside
//     the 20: kubernetes_live_objects_current (api_version,
//     argocd_app, cluster_id, desired_replicas, hostnames,
//     image_refs, kind, labels, lb_hostnames, name, namespace,
//     node_name, object_id, observed_at, owning_repo_id, pod_phase,
//     ready_replicas, scope_id, service_account, workload_id).
//     Without it the lookup fails and the section reports
//     read_failed instead of attached.
//
// Censused but NOT granted here (no D4 leg reads them; recorded
// so a later census cannot silently widen into them):
//
//   - content_substring_index_state: only the code-topic legs
//     (impact family) evaluate the readiness functions; no D4
//     repositories or catalog leg calls them.
//
// The role also holds the schema probe's own rows
// (coreserve.AdminMutationSchemaProbeGrants: USAGE plus SELECT on
// eshu_schema_migrations), granted by the live fixture exactly as
// the sibling reader lanes grant them. That last row is
// future-proofing only — nothing on this lane reads
// eshu_schema_migrations; it is held so a later pin whose probe
// shapes these columns can adopt core's probe without
// re-provisioning. The dest probe itself needs only USAGE (its
// presence reads ride pg_catalog).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_entities", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"end_line", "entity_id", "entity_name", "entity_type", "indexed_at", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"artifact_type", "commit_sha", "content", "content_hash", "indexed_at", "language", "line_count", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_work_items", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "stage", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "generation_retention_events", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id_hash", "scope_id_hash"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "payload", "scope_id", "scope_kind", "source_key"},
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
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "repository_content_coverage_summaries", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"entity_count", "entity_indexed_at", "entity_types", "file_count", "file_indexed_at", "languages", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "repository_refs", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"head_sha", "indexed_at", "is_default", "name", "observed_at", "ref_kind", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "repository_retirements", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"phase", "readmitted_at", "repo_id", "retired_at", "retirement_id", "scope_id", "state"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "repository_selection_observations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"classified_at", "evaluated_at", "last_listed_at", "liveness_window_seconds", "scope_id", "selector_id", "state", "state_cycle_count", "state_since", "successor_slug", "upstream_classification"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "relationship_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "resolved_relationships", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"confidence", "details", "evidence_count", "generation_id", "rationale", "relationship_type", "resolution_source", "resolved_id", "source_entity_id", "source_repo_id", "target_entity_id", "target_repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"activated_at", "delta_baseline_commit_sha", "delta_union_base_commit_sha", "generation_id", "ingested_at", "is_delta", "observed_at", "scope_id", "source_commit_sha", "status", "trigger_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "shared_projection_intents", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"completed_at", "generation_id", "projection_domain", "repository_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "webhook_refresh_triggers", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"received_at", "ref", "repository_full_name", "status", "target_sha", "trigger_id"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the 10 D4
// repositories legs', the story single's, and GET /api/v0/catalog's
// (behind ESHU_API_CATALOG_COMPUTE) store SQL reads.
// The boot probes the role
// against exactly these rows — Probe checks censusColumns (the
// table/column pairs flattened from this manifest) and nothing
// else; the schema-probe rows the fixture also grants
// (AdminMutationSchemaProbeGrants) are not probed here. The live
// fixture builds the role from this manifest plus those probe
// rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
