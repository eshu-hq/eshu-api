// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// iacGrants is the grant census of the IaC read family including
// POST /api/v0/iac/dead (eshu-hq/eshu-api#230, #410–#414;
// docs/decisions/iac-census.md "SQL bodies: tables and columns") and
// GET /api/v0/terraform/providers + GET /api/v0/terraform/modules
// (eshu-hq/eshu#12225/#12342), taken from the store SQL the pinned
// coreserve mux runs at v0.9.18 (parent ea3186af0e61, see
// grants_iac_pin_test.go). The pin paths are under internal/ there.
//
// The statements and the columns they reference anywhere (select list,
// join, filter, order, expression):
//
//   - readModelReadySQL (storage/postgres/infra/inventory/fence.go):
//     EXISTS over infra_resource_entity_backfill_markers.marker_name and
//     NOT EXISTS (SELECT 1 FROM infra_resource_entity_dirty_repos). The
//     second reads no named column, but PostgreSQL refuses SELECT 1 from
//     a table the role holds no column privilege on, so the role needs
//     one column there: repo_id, its primary key. The live proof shows a
//     revoked repo_id turns resources into the fixed 500.
//   - iacSearchSQL and iacSummarySQL (…/inventory/list.go, the read
//     model once ready): infra_resource_entities entity_id, entity_name,
//     generation_id, label, relative_path, resource_type, data_type,
//     provider, repo_id.
//   - inventorySearchSQL and inventorySummarySQL over currentInventoryCTE
//     (query/iac/inventory_postgres.go, before the read model is ready):
//     scope_generations scope_id, generation_id, status, ingested_at;
//     fact_records scope_id, generation_id, fact_kind, is_tombstone,
//     payload, fact_id.
//   - the AWS runtime drift count and list
//     (storage/postgres/aws_cloud_runtime_drift_findings.go, behind
//     unmanaged-resources, management-status, explain, import-plan
//     candidates, and POST /api/v0/aws/runtime-drift/findings): fact_records
//     fact_id, scope_id, generation_id, source_system, observed_at,
//     payload, fact_kind, is_tombstone; ingestion_scopes scope_id,
//     active_generation_id.
//   - POST /api/v0/iac/dead (#410):
//   - materialized reachability (storage/postgres/iac/reachability.go):
//     iac_reachability_rows (all 13 columns: artifact_name,
//     artifact_path, confidence, evidence, family, finding,
//     generation_id, limitations, observed_at, reachability, repo_id,
//     scope_id, updated_at) joined with scope_generations (scope_id,
//     generation_id, status).
//   - content fallback via ListRepoFilePaths and GetFileBodies
//     (query/content_reader_language.go, content/artifacts/statements.go):
//     content_files (content, relative_path, repo_id ONLY; never
//     artifact_type, commit_sha, content_hash, content_lower,
//     language, or line_count).
//   - repository catalog resolution and name enrichment via
//     MatchRepositories and ListRepositories
//     (query/content_reader_repository_catalog.go): ingestion_scopes
//     (payload, scope_id, scope_kind).
//   - GET /api/v0/terraform/providers and GET /api/v0/terraform/modules
//     (storage/postgres/terraform/catalog/*.go, #12225/#12342):
//     terraform_provider_declarations (all 17 columns),
//     terraform_module_declarations (all 15 columns),
//     relationship_generations (generation_id, status),
//     resolved_relationships (details, generation_id, relationship_type,
//     resolved_id, source_repo_id, target_repo_id), plus active-generation
//     joins on ingestion_scopes and scope_generations.
//
// No statement calls a function that needs EXECUTE (only pg_catalog
// built-ins: count, row_number, strpos, lower, split_part, substr,
// coalesce, and the JSON operators), and the pinned migrations
// (001_ingestion_scopes.sql, 002_scope_generations.sql,
// 003_fact_records.sql, 004_content_store.sql, 016_iac_reachability.sql,
// 109_infra_resource_entities.sql, 452_terraform_catalog_declarations.sql)
// define no view or row-level security over these tables. The resources
// graph leg reads Neo4j, not this role.
var iacGrants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"content", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_system"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "iac_reachability_rows", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"artifact_name", "artifact_path", "confidence", "evidence", "family", "finding", "generation_id", "limitations", "observed_at", "reachability", "repo_id", "scope_id", "updated_at"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "infra_resource_entities", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"data_type", "entity_id", "entity_name", "generation_id", "label", "provider", "relative_path", "repo_id", "resource_type"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "infra_resource_entity_backfill_markers", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"marker_name"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "infra_resource_entity_dirty_repos", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "payload", "scope_id", "scope_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "relationship_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "resolved_relationships", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"details", "generation_id", "relationship_type", "resolved_id", "source_repo_id", "target_repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "ingested_at", "scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "terraform_module_declarations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "line_number", "module_name", "normalized_source", "raw_version", "relative_path", "repo_id", "scope_id", "source", "source_kind", "spec_kind", "updated_at", "version_major", "version_minor", "version_patch"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "terraform_provider_declarations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"constraints", "generation_id", "hash_count", "line_number", "provider_alias", "provider_name", "provider_source", "raw_version", "relative_path", "repo_id", "scope_id", "source_kind", "spec_kind", "updated_at", "version_major", "version_minor", "version_patch"},
	},
}

// IaCGrants returns the IaC family's census rows alone, a subset of
// Grants. The live proof sweeps these columns for necessity. It returns
// a deep copy.
func IaCGrants() []coreserve.AdminMutationGrant { return cloneGrants(iacGrants) }
