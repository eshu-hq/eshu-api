// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package replatformingread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege 2-table, 15-column grant manifest of
// the replatforming reader role (epic eshu-hq/eshu-api#69, issues #256,
// #435, #436, #437; census docs/decisions/replatforming-census.md),
// censused from every Postgres statement executed behind:
//
//   - GET /api/v0/replatforming/selectors (#256):
//     listActiveReplatformingScopesSQL / listScopedActiveReplatformingScopesSQL
//   - POST /api/v0/replatforming/ownership-packets (#435),
//     POST /api/v0/replatforming/plans (#436), and
//     POST /api/v0/replatforming/rollups (#437):
//     CountActiveFindings / ListActiveFindings
//
// Probe semantics are at-least only on sufficiency, not on
// destructive or uncensused privilege (#709); zero views, zero SQL
// functions, zero write privileges, and no eshu_schema_migrations
// read are included.
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_system"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "collector_kind", "scope_id", "scope_kind", "source_system", "status"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus column-level SELECT on exact 15 columns across
// public.fact_records (9) and public.ingestion_scopes (6). The boot
// probes the role against exactly these rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
