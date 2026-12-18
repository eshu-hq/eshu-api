// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impactread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the grant census of the impact reader role (epic
// eshu-hq/eshu-api#69 leaf L5 head, extended at L7 for the
// dual-pin pair #419/#425; arbiter ruling Q2.4), taken from the
// store SQL the pinned coreserve mux runs for the impact
// handlers' Postgres legs at the pinned parent (see
// grants_pin_test.go): the ContentReader methods the change-surface
// quartet (#417/#423/#420) and the exposure anchor (#426) reach,
// plus, at L7, the fact-table legs the dual-pin pair reaches
// through the Postgres K8s pod-template and ECS task stores and
// the exact TraceContext/Entity closure censused below.
// coreserve v0.8.2 exports no
// impact-read manifest, so the rows are dest-authored — but in
// core's own grant vocabulary: rendering goes through
// coreserve.AdminMutationGrant.Statement, so no GRANT text is
// copied. The boot probe is dest-owned (probe.go): the pinned
// coreserve probe refuses these columns as unshaped input.
//
// The exact SELECT set, per store (pin paths are under
// internal/query/ at the pinned parent):
//
//   - ContentReader entity reads — InvestigateCodeTopic's entity
//     probe (content_reader_code_topic.go, codetopicparallel/
//     reader.go ProbeSQL: e.repo_id, e.relative_path, e.entity_id,
//     e.entity_name, e.entity_type, e.language, e.start_line,
//     e.end_line projected; e.entity_name and e.source_cache in the
//     name/source pool predicates), ListRepoEntitiesByPaths
//     (content_reader_entities_by_paths.go), GetEntityContent
//     (content_reader_entity.go), SearchEntitiesByName
//     (content_reader.go), SearchEntitiesByExactNameAnyRepo
//     (content_reader_names.go searchEntitiesByExactName),
//     ListRepoEntities (content_reader.go),
//     ListRepoEntitiesByType (content_reader_by_type.go),
//     ListRepoEntitiesByIDs (content_reader_entities_by_ids.go),
//     and ListRepoK8sSelectCandidates
//     (content_reader_k8s_select_candidates.go: entity_id,
//     entity_name, and metadata subfields projected; repo_id,
//     entity_type predicates; relative_path, start_line ordering).
//     Every wide read projects the same ten content_entities
//     columns (entity_id, repo_id, relative_path, entity_type,
//     entity_name, start_line, end_line, language, source_cache,
//     metadata); the topic filters (content_reader_search_page.go
//     codeTopicFilters) add only repo_id and language predicates,
//     and the entity-type filter (elixir_semantic_types.go
//     contentEntityTypeFilter) reads entity_type and, for Elixir
//     semantic types, metadata — all inside the ten. The narrow
//     K8s candidate read is a subset. Union: content_entities
//     (end_line, entity_id, entity_name, entity_type, language,
//     metadata, relative_path, repo_id, source_cache, start_line).
//     The codetopicparallel ProbeSQL leg named above is unreachable
//     via the library mux at this pin (its sqlReadStore offers no
//     BeginReadOnlySnapshotSet, so the single-statement path always
//     runs); its columns are identical to the single-statement
//     probe's, so pinning its source is a harmless over-pin.
//   - InvestigateCodeTopic's file probe (content_reader.go
//     scopedCodeTopicFileBranch and codetopicparallel/reader.go
//     FileBranch/ScopedFileBranch, byte-identical pool accounting:
//     f.repo_id, f.relative_path, f.language, f.line_count
//     projected; f.relative_path and f.content in the path/content
//     pool predicates; the shared topic filters add repo_id and
//     language): content_files (content, language, line_count,
//     relative_path, repo_id). A corpus-wide topic read (no
//     explicit repo) evaluates
//     eshu_require_content_substring_indexes_ready() in the same
//     statement (codeTopicFilters); the function is
//     security-invoker (migration 057 declares no SECURITY
//     DEFINER), so the calling role reads its state table:
//     content_substring_index_state (singleton, state). Function
//     EXECUTE defaults to PUBLIC and needs no row here; the probe
//     still judges EXECUTE on both readiness functions
//     (censusFunctions in probe.go), so a REVOKE from PUBLIC probes
//     incompatible at boot instead of failing at request time.
//
// L7 legs (#419/#425), re-verified at this pin and granted below
// in exactly these columns — the closure the census owed
// (docs/decisions/impact-census.md REQUIRED TraceContext/Entity):
//
//   - ECS task reads, ListRunningTasks (impact/deployment/
//     ecs_task_store.go: the service CTE, the running-task
//     lateral, and the image-reference read): fact_records
//     (domain_family, fact_id, fact_kind, generation_id, is_tombstone,
//     payload, scope_id), ingestion_scopes (active_generation_id,
//     scope_id), scope_generations (generation_id, scope_id,
//     status).
//   - Live pod-template identity reads, HasLiveIdentityMatch and
//     ListLiveIdentityMatches in both anchor kinds
//     (impact/deployment/live_evidence_store.go and
//     live_evidence_store_declared.go): the ArgoCD anchor runs the
//     fact/scope/generation join with domain_family='kubernetes_runtime';
//     the declared-object anchor (eshu#12998) reads
//     kubernetes_live_objects_current joined to ingestion_scopes and
//     scope_generations, adding generation_id and group_version_resource
//     to the 20 liveObjectColumns below (22 columns total).
//   - The TraceContext backend (family_impact_trace_deployment.go
//     fetchServiceTraceContext, operation "deployment_trace"):
//     entity workload context (entity/workload_context.go) plus
//     service enrichment (service/query_enrichment.go). Its exact
//     ContentStore subset and SQL: ResolveRepository via
//     MatchRepositories (content_reader_repository_catalog.go:
//     ingestion_scopes payload, scope_id, scope_kind); the
//     RepositoryReadModelSummary facet
//     (repository_read_model_summary.go: ingestion_scopes
//     scope_id, scope_kind, source_key, payload; fact_records
//     scope_id, fact_kind, is_tombstone, payload; the dependency
//     count over resolved_relationships generation_id,
//     relationship_type, source_repo_id, target_repo_id joined
//     to relationship_generations generation_id, status);
//     ListRepoEntitiesByTypes (the wide ten, already granted);
//     ListFrameworkRoutes (content_reader_framework_routes.go:
//     fact_records fact_kind, payload); the file legs
//     ListRepoFiles, GetFileContent, GetFileContents, and
//     NonBlankRepoFilePaths (content/artifacts/statements.go via
//     content_reader.go and content_reader_language.go:
//     content_files repo_id, relative_path, commit_sha, content,
//     content_hash, line_count, language, artifact_type — the
//     commit_sha/content_hash/artifact_type columns doc.go named
//     as fail-closed before this census, now granted because
//     they are actually read); the consumer search
//     (impact/deployment/consumer_search.go, only when consumers
//     are included): the SearchFileReferenceAnyRepo facet
//     (content_reader_names.go: content_file_references
//     reference_kind, reference_value, repo_id, relative_path
//     joined to the content_files columns above) and the
//     SearchFileContentAnyRepo(/ExactCase) fallback (the same
//     content_files columns, content in the predicate, plus the
//     readiness function over content_substring_index_state,
//     already granted); provisioning chains (ListRepoEntities,
//     already granted, sequential per candidate — no fan-out);
//     and the RepositoryDeploymentEvidence facet fast path
//     (repository_deployment_evidence_read_model.go, read before
//     the graph fallback whenever a repo id is known): its CTE
//     selects r.* from resolved_relationships, so Postgres
//     requires SELECT on every one of that table's twelve
//     columns (migration 010), joined to
//     relationship_generations (generation_id, scope, status)
//     and lateral ingestion_scopes reads (payload, scope_id,
//     scope_kind, source_key). The deployment-evidence content
//     fallback (service/deployment_evidence.go into
//     repositoryartifacts) reads only through the file legs
//     above. Explicitly NOT in this closure, checked at the
//     pin: ServiceStoryTargetSupportEvidence and
//     DocumentationFindings are gated to operation
//     "service_story" (service/story_target_support_reads.go)
//     and never run under "deployment_trace";
//     ListCICDRunCorrelations is not called by the artifact
//     loader chain; the remaining Entity-pin reads
//     (SearchEntitiesByNameAnyRepo, SearchEntityNames,
//     SearchEntitiesReferencingComponent (wide-ten, fallback-only),
//     ListRepoEntitiesByKeys, MatchRepositories/ListRepositories
//     beyond ResolveRepository's own call, and the supply-chain
//     story reads) belong to entity routes this lane does not
//     serve. Union added at L7: content_files gains
//     artifact_type, commit_sha, content_hash; new rows for
//     content_file_references, fact_records, ingestion_scopes,
//     relationship_generations, resolved_relationships, and
//     scope_generations as rendered below.
//
// Live Kubernetes enrichment (go/coreserve v0.9.14, eshu#12232,
// eshu#12426): POST impact/resource-investigation and
// impact/trace-resource-to-code attach live_kubernetes through
// kubernetes.LiveEnricher.ForGraphTarget
// (impact/resource_investigation.go attachLiveKubernetes). The graph
// binder resolves the object keys; the keyed lookup
// (kubernetes/resources_sql.go BuildLookupLiveObjectsQuery) projects
// the 20 liveObjectColumns and filters on cluster_id, object_id,
// and scope_id, all inside the 20: kubernetes_live_objects_current.
// The v0.9.14 DevSecOps security reads ride the supply-chain lane
// (eshu-api#841) and are censused in internal/supplyread, not here.
//
// Wave 2 security findings coverage & CloudTrail activity reads (eshu#12851,
// eshu#12858, coreserve.SecurityFindingsCoverageReadGrants): GET
// /api/v0/security/findings/coverage, GET /api/v0/security/cloudtrail/activity,
// and coverage warning hydration on /security/findings and /security/findings/summary
// read ingestion_scopes (active_generation_id, scope_id, source_system, status)
// and fact_records (fact_id, fact_kind, generation_id, is_tombstone, observed_at,
// payload, scope_id). Unioning SecurityFindingsCoverageReadGrants adds three
// columns to this census: fact_records.observed_at, ingestion_scopes.source_system,
// and ingestion_scopes.status.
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
		Columns: []string{"end_line", "entity_id", "entity_name", "entity_type", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_file_references", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"reference_kind", "reference_value", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"artifact_type", "commit_sha", "content", "content_hash", "language", "line_count", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_substring_index_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"singleton", "state"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "payload", "scope_id", "scope_kind", "source_key", "source_system", "status"},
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
		Columns: []string{"generation_id", "scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "kubernetes_live_objects_current", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"api_version", "argocd_app", "cluster_id", "desired_replicas", "generation_id",
			"group_version_resource", "hostnames", "image_refs", "kind", "labels",
			"lb_hostnames", "name", "namespace", "node_name", "object_id", "observed_at",
			"owning_repo_id", "pod_phase", "ready_replicas", "scope_id", "service_account",
			"workload_id",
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
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the impact store
// SQL reads. The boot probes the role against exactly these rows —
// Probe checks censusColumns (the table/column pairs flattened from
// this manifest) and nothing else; the schema-probe rows the fixture
// also grants (AdminMutationSchemaProbeGrants) are not probed here.
// The live fixture builds the role from this manifest plus those
// probe rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
