// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workitemread

import (
	"slices"

	"github.com/eshu-hq/eshu/go/coreserve"
)

// censusSchema is the schema every work-item evidence read resolves into.
const censusSchema = "public"

var manifest = []coreserve.AdminMutationGrant{
	{
		Kind:      coreserve.AdminMutationObjectSchema,
		Schema:    censusSchema,
		Privilege: coreserve.AdminMutationPrivilegeUsage,
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "fact_records",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"domain_family",
			"fact_id",
			"fact_kind",
			"generation_id",
			"is_tombstone",
			"observed_at",
			"payload",
			"schema_version",
			"scope_id",
			"source_confidence",
		},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "ingestion_scopes",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"active_generation_id",
			"scope_id",
		},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "scope_generations",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"generation_id",
			"scope_id",
			"status",
		},
	},
	// Goal 5 indexed Jira work-items read model (#12262/#12264, migration
	// 501): 29 read columns for GET /api/v0/work-items and
	// GET /api/v0/work-items/{work_item_key}. Reducer bookkeeping columns
	// (fencing_token, row_updated_at) stay ungranted and are refused 42501.
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "work_items_current",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"components",
			"created_at",
			"epic_key",
			"external_links",
			"fact_id",
			"fix_versions",
			"generation_id",
			"issue_links",
			"issue_type",
			"labels",
			"linked_repository_ids",
			"observed_at",
			"parent_key",
			"priority",
			"project_key",
			"project_name",
			"provider",
			"provider_work_item_id",
			"resolution",
			"resolved_at",
			"scope_id",
			"source_url",
			"sprint_name",
			"sprint_state",
			"status",
			"subtask_keys",
			"summary",
			"updated_at",
			"work_item_key",
		},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public and column-level SELECT on fact_records (10 columns),
// ingestion_scopes (2 columns), scope_generations (3 columns), and
// work_items_current (29 columns, excluding fencing_token and
// row_updated_at) — 44 columns across 4 tables.
// Probe judges the role against exactly these rows, and the live fixture
// builds the role from exactly these rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(manifest))
	for i, g := range manifest {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
