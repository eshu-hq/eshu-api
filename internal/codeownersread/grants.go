// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeownersread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege grant census of the codeowners reader
// role (epic eshu-hq/eshu-api#69, issue #205, Option 3A), taken from
// the single autocommit SELECT the pinned coreserve mux runs inside
// resolveEffectiveRepositoryOwner (pin paths are under internal/query/
// at the pinned parent; see grants_pin_test.go):
//
//   - ListServiceCatalogCorrelationsQuery
//     (service/catalog_correlations.go, reached from
//     codeowners/ownership_precedence.go):
//     fact_records (fact_id, fact_kind, generation_id, is_tombstone,
//     payload, scope_id) joined to ingestion_scopes
//     (active_generation_id, scope_id) and scope_generations
//     (generation_id, scope_id, status). All JSONB subfields
//     (provider, entity_ref, repository_id, candidate_repository_ids,
//     service_id, workload_id, owner_ref, outcome, drift_status) are
//     path reads over payload, so payload is the only grant they need.
//
// Total: USAGE on public plus 11 column SELECT grants across 3 tables,
// and 0 SQL functions (built-ins COALESCE, cardinality, ANY, and JSONB
// operators only). Probe semantics are at-least only on
// sufficiency, not on destructive or uncensused privilege (#709).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"fact_id", "fact_kind", "generation_id", "is_tombstone", "payload", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus the 11 column-level SELECT grants across 3 tables that
// ListServiceCatalogCorrelationsQuery reads. The boot probes the role
// against exactly these rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
