// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cicdread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege 5-table, 24-column grant manifest of the
// CI/CD reader role (epic eshu-hq/eshu-api#69), censused from every
// Postgres statement executed behind:
//
//   - GET /api/v0/ci-cd/run-correlations (#199):
//     collector_instances (3 cols), content_files (8 cols),
//     fact_records (6 cols), ingestion_scopes (4 cols), and
//     scope_generations (3 cols).
//   - GET /api/v0/ci-cd/run-correlations/count (#200) and
//     GET /api/v0/ci-cd/run-correlations/inventory (#201):
//     fact_records, ingestion_scopes, and scope_generations (all subsets
//     of #199).
//
// Probe semantics are at-least only on sufficiency, not on
// destructive or uncensused privilege (#709); zero views, zero
// custom SQL functions, and zero write privileges are included.
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "collector_instances", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_kind", "deactivated_at", "enabled"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"artifact_type", "commit_sha", "content", "content_hash", "language", "line_count", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"fact_id", "fact_kind", "generation_id", "is_tombstone", "payload", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "payload", "scope_id", "scope_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the CI/CD handlers
// read. The boot probes the role against exactly these rows. It returns
// a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
