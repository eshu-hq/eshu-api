// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entityread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege census of the entity reader role
// (epic eshu-hq/eshu-api#69 entities #220 and #408; record
// docs/decisions/entities-census.md), derived from the exact PostgreSQL
// statements executed by core's entities handlers and content fallback
// builders at the pinned parent (see grants_pin_test.go).
//
// Columns across the four public tables (22 total):
//   - content_entities (10): end_line, entity_id, entity_name,
//     entity_type, language, metadata, relative_path, repo_id,
//     source_cache, start_line
//   - content_files (7 — explicitly omits content and content_lower):
//     artifact_type, commit_sha, content_hash, language, line_count,
//     relative_path, repo_id
//   - content_substring_index_state (2): singleton, state
//   - ingestion_scopes (3): payload, scope_id, scope_kind
//
// Functions (EXECUTE + boot readiness probe):
//   - public.eshu_content_substring_indexes_valid()
//   - public.eshu_require_content_substring_indexes_ready()
//
// Nothing on this lane reads eshu_schema_migrations, content_files.content,
// or content_files.content_lower, so all three are excluded from the
// role's manifest and from Probe.
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_entities", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"end_line", "entity_id", "entity_name", "entity_type", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"artifact_type", "commit_sha", "content_hash", "language", "line_count", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_substring_index_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"singleton", "state"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"payload", "scope_id", "scope_kind"},
	},
	{Kind: coreserve.AdminMutationObjectFunction, Schema: "public", Table: "eshu_content_substring_indexes_valid", Privilege: coreserve.AdminMutationPrivilegeExecute},
	{Kind: coreserve.AdminMutationObjectFunction, Schema: "public", Table: "eshu_require_content_substring_indexes_ready", Privilege: coreserve.AdminMutationPrivilegeExecute},
}

// Grants returns the entity reader role's least-privilege manifest:
// USAGE on public, one column-level SELECT row per censused table (22
// columns across 4 tables, omitting content_files.content and
// content_files.content_lower), and EXECUTE on the 2 substring-index
// readiness functions. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
