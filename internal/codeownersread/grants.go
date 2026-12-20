// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeownersread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege grant census of the codeowners reader
// role (epic eshu-hq/eshu-api#69, issue #205, Option 3A; widened at
// go/coreserve v0.9.19 for eshu#12460/#12463), taken from the autocommit
// SELECTs the pinned coreserve mux runs inside GET /api/v0/codeowners/ownership
// and POST /api/v0/ownership/resolve (pin paths are under internal/query/
// at the pinned parent; see grants_pin_test.go):
//
//   - ListServiceCatalogCorrelationsQuery and
//     ListServiceCatalogCorrelationsBatchQuery
//     (service/catalog_correlations.go, reached from
//     codeowners/ownership_precedence.go and ownership/hydrate.go):
//     fact_records (domain_family, fact_id, fact_kind, generation_id,
//     is_tombstone, payload, scope_id) joined to ingestion_scopes
//     (active_generation_id, scope_id) and scope_generations
//     (generation_id, scope_id, status). All JSONB subfields
//     (provider, entity_ref, display_name, repository_id,
//     candidate_repository_ids, service_id, workload_id, owner_ref,
//     outcome, drift_status) are path reads over payload, so payload is
//     the only grant they need.
//   - Leg 1b Terraform-state ARN fallback (#12977, wired by
//     serve_ownership.go NewOwnershipHandler into ownership/tfstate_fallback.go):
//     listActiveTerraformStateMatchesForAWSARNsQuery
//     (cloud_inventory_evidence_sql.go) and listTerraformBackendCanonicalRowsQuery
//     (tfstate/backend_canonical.go) additionally read fact_records
//     (observed_at, source_system, source_uri) over the same three tables.
//     At coreserve v0.9.24 backend_canonical.go also joins
//     ingestion_scopes.collector_kind ('git' scope fence) and prunes on
//     fact_records.domain_family ('code'), widening ingestion_scopes by
//     collector_kind; domain_family was already granted at v0.9.23.
//   - ContentReader.ListRepositories and ContentReader.MatchRepositories
//     (content_reader_repository_catalog.go, reached from
//     codeowners/ownership.go, codeowners/ownership_bulk_selectors.go,
//     and ownership/hydrate.go for repository selector resolution):
//     ingestion_scopes (payload, scope_id, scope_kind).
//
// Total: USAGE on public plus 18 column SELECT grants across 3 tables,
// and 0 SQL functions (built-ins COALESCE, cardinality, ANY, and JSONB
// operators only). Probe semantics are at-least only on
// sufficiency, not on destructive or uncensused privilege (#709).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_system", "source_uri"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "collector_kind", "payload", "scope_id", "scope_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus the 18 column-level SELECT grants across 3 tables that
// ListServiceCatalogCorrelationsQuery,
// ListServiceCatalogCorrelationsBatchQuery, and ContentReader repository
// catalog lookups read. The boot probes the role against exactly these
// rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
