// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deltaunionread

import (
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Role is the database role the delta-union reader pool authenticates
// as. Provisioning creates it with LOGIN, grants it CONNECT ON DATABASE
// <core> plus ReadGrants, and never grants it anything else.
const Role = "eshu_api_delta_union_read"

// ReadGrants returns the manifest of the delta-union reader role: schema
// USAGE plus column SELECT on the two tables the ACTIVE read touches.
//
//   - scope_generations: the nine columns the four statements reference
//     (deltaunion.go): activated_at, delta_baseline_commit_sha,
//     delta_union_base_commit_sha, generation_id, ingested_at, is_delta,
//     scope_id, source_commit_sha, status.
//   - fact_records: fact_kind, generation_id, is_tombstone, payload,
//     scope_id, stable_fact_key.
//
// Every row names columns: whole-table SELECT is refused by Statement,
// so the role cannot gain future columns. payload is the whole JSONB
// column, so the role can read every fact payload (a column grant cannot
// narrow JSON keys); that residual is accepted for ops-qa only and is
// recorded in the census security checklist. The result is a deep copy.
//
// Provisioning SQL renders each row through Statement(Role), plus:
//
//	CREATE ROLE eshu_api_delta_union_read WITH LOGIN;
//	GRANT CONNECT ON DATABASE <core> TO eshu_api_delta_union_read;
func ReadGrants() []coreserve.AdminMutationGrant {
	return []coreserve.AdminMutationGrant{
		{
			Kind:      coreserve.AdminMutationObjectSchema,
			Schema:    "public",
			Privilege: coreserve.AdminMutationPrivilegeUsage,
		},
		{
			Kind:      coreserve.AdminMutationObjectTable,
			Schema:    "public",
			Table:     "scope_generations",
			Privilege: coreserve.AdminMutationPrivilegeSelect,
			Columns: []string{
				"activated_at",
				"delta_baseline_commit_sha",
				"delta_union_base_commit_sha",
				"generation_id",
				"ingested_at",
				"is_delta",
				"scope_id",
				"source_commit_sha",
				"status",
			},
		},
		{
			Kind:      coreserve.AdminMutationObjectTable,
			Schema:    "public",
			Table:     "fact_records",
			Privilege: coreserve.AdminMutationPrivilegeSelect,
			Columns: []string{
				"fact_kind",
				"generation_id",
				"is_tombstone",
				"payload",
				"scope_id",
				"stable_fact_key",
			},
		},
	}
}
