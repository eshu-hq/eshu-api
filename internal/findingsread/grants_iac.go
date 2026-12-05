// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// iacGrants is the grant census of the IaC read family without the dead
// route (eshu-hq/eshu-api#230, #411–#414; docs/decisions/iac-census.md
// "SQL bodies: tables and columns"), taken from the store SQL the pinned
// coreserve mux runs for GET /api/v0/iac/resources and the four
// management POSTs at the pinned parent (see grants_iac_pin_test.go).
// The pin paths are under internal/ there.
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
//
// POST /api/v0/iac/dead is out of this manifest: its reachability rows
// (iac_reachability_rows), content fallback (content_files), and
// repository catalog columns (ingestion_scopes payload and scope_kind)
// join with the dead leaf behind ESHU_API_IAC_DEAD_COMPUTE. No statement
// calls a function that needs EXECUTE (only pg_catalog built-ins:
// count, row_number, strpos, lower, split_part, substr, coalesce, and the
// JSON operators), and the pinned migrations (001_ingestion_scopes.sql,
// 002_scope_generations.sql, 003_fact_records.sql,
// 109_infra_resource_entities.sql) define no view or row-level security
// over these tables. The resources graph leg reads Neo4j, not this role.
var iacGrants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_system"},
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
		Columns: []string{"active_generation_id", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "ingested_at", "scope_id", "status"},
	},
}

// IaCGrants returns the IaC family's census rows alone, a subset of
// Grants. The live proof sweeps these columns for necessity. It returns
// a deep copy.
func IaCGrants() []coreserve.AdminMutationGrant { return cloneGrants(iacGrants) }
