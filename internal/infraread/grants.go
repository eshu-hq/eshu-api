// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package infraread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege 3-table grant manifest of the infra
// aggregate reader role (epic eshu-hq/eshu-api#69), censused from every
// Postgres statement executed behind:
//
//   - GET /api/v0/infra/resources/count (#235) and
//     GET /api/v0/infra/resources/inventory (#236):
//     infra_resource_entities (9 TEXT cols: data_type, environment, kind,
//     label, provider, resource_category, resource_service, resource_type,
//     service_kind),
//     infra_resource_entity_backfill_markers (1 TEXT col: marker_name),
//     and infra_resource_entity_dirty_repos (1 TEXT col: repo_id, granting
//     column-level SELECT so ReadModelReady's EXISTS (SELECT 1 ...) check
//     succeeds without table-wide grants).
//
// POST /api/v0/infra/relationships (#428) and
// POST /api/v0/infra/resources/search (#429) are Neo4j-only and never
// touch PostgreSQL.
//
// Probe semantics are at-least only on sufficiency, not on
// destructive or uncensused privilege (#709); zero JSONB columns,
// zero views, zero SQL functions, and zero write privileges are
// included.
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "infra_resource_entities", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"data_type", "environment", "kind", "label", "provider", "resource_category", "resource_service", "resource_type", "service_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "infra_resource_entity_backfill_markers", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"marker_name"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "infra_resource_entity_dirty_repos", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"repo_id"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the infra aggregate
// handlers read. The boot probes the role against exactly these rows.
// It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
