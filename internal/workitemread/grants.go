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
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public and column-level SELECT on fact_records (9 columns),
// ingestion_scopes (2 columns), and scope_generations (3 columns).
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
